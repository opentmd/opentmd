package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	tsgrep "github.com/odvcencio/gotreesitter/grep"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

const astGrepMaxFileSize = 1 << 20

type astGrepArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Lang    string `json:"lang"`
	Glob    string `json:"glob"`
	Limit   int    `json:"limit"`
	Rewrite string `json:"rewrite"`
}

type astGrepHit struct {
	rel      string
	line     int
	col      int
	text     string
	captures []string
}

// astEngine wraps either the library's compiled query or the host-wrapped
// fallback matcher, exposing one search/rewrite surface.
type astEngine struct {
	lang    *gotreesitter.Language
	pattern string
	cp      *tsgrep.CompiledPattern
	wp      *wrappedPattern
}

func newAstEngine(entry *grammars.LangEntry, pattern string) (*astEngine, error) {
	lang := entry.Language()
	cp, cerr := tsgrep.CompilePattern(lang, pattern)
	if cerr == nil && !strings.Contains(cp.SExpr, "ERROR") {
		return &astEngine{lang: lang, pattern: pattern, cp: cp}, nil
	}
	if wp, err := compileWrappedPattern(entry.Name, pattern); err == nil {
		return &astEngine{lang: lang, pattern: pattern, wp: wp}, nil
	}
	if cerr == nil {
		return &astEngine{lang: lang, pattern: pattern, cp: cp}, nil
	}
	return nil, fmt.Errorf("invalid %s pattern: %w", entry.Name, cerr)
}

func (e *astEngine) Close() {
	if e != nil && e.wp != nil {
		e.wp.Close()
	}
}

func (e *astEngine) search(src []byte, limit int) ([]astMatch, error) {
	if e.wp == nil {
		results, err := e.cp.Match(src)
		if err != nil {
			return nil, err
		}
		out := make([]astMatch, 0, len(results))
		for _, r := range results {
			binds := astBindings{}
			for name, cap := range r.Captures {
				if name == "_" || strings.HasPrefix(name, "_lit_") {
					continue
				}
				binds[name] = string(cap.Text)
			}
			out = append(out, astMatch{start: r.StartByte, end: r.EndByte, bindings: binds})
			if len(out) >= limit {
				break
			}
		}
		return out, nil
	}
	parser := gotreesitter.NewParser(e.lang)
	tree, err := parser.Parse(src)
	if err != nil {
		return nil, err
	}
	defer tree.Release()
	return e.wp.searchTree(tree.RootNode(), src, limit), nil
}

func (e *astEngine) rewrite(src []byte, template string) ([]byte, int, []string, error) {
	if e.wp == nil {
		res, err := tsgrep.Replace(e.lang, e.pattern, template, src)
		if err != nil {
			return nil, 0, nil, err
		}
		var diags []string
		for _, d := range res.Diagnostics {
			diags = append(diags, d.Message)
		}
		return tsgrep.ApplyEdits(src, res.Edits), len(res.Edits), diags, nil
	}
	matches, err := e.search(src, 1000)
	if err != nil {
		return nil, 0, nil, err
	}
	if len(matches) == 0 {
		return src, 0, nil, nil
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].start < matches[j].start })
	var out []byte
	cursor := uint32(0)
	count := 0
	for _, m := range matches {
		if m.start < cursor {
			continue
		}
		out = append(out, src[cursor:m.start]...)
		out = append(out, substituteTemplate(template, m.bindings)...)
		cursor = m.end
		count++
	}
	out = append(out, src[cursor:]...)
	return out, count, nil, nil
}

func (r *Runtime) registerAstGrepTool() {
	r.Register(llm.ToolDefinition{
		Name: "ast_grep",
		Description: "Structural (AST) code search using tree-sitter patterns with metavariables: " +
			"$NAME matches one node, $$$ARGS matches a sequence of nodes, $_ matches and discards. " +
			"Examples: `$X.Close()`, `if $E != nil { $$$BODY }`, `func $NAME($$$P) error`, `$OBJ.$METHOD($$$A)`. " +
			"Unlike grep this matches code structure, ignoring formatting, comments and argument order details. " +
			"Set rewrite to preview the rewritten files; nothing is written.",
		Parameters: objParam(map[string]any{
			"pattern": strParam("Code pattern with optional metavariables ($NAME, $$$ARGS, $_)"),
			"path":    strParam("File or directory to search (default: project root)"),
			"lang":    strParam("Force a language (go, rust, python, javascript, typescript, ...); default: by file extension"),
			"glob":    strParam("Only scan files matching this glob, e.g. *.go or internal/**/*.ts"),
			"limit":   intParam("Max matches (default 100)"),
			"rewrite": strParam("Optional replacement template using the same metavariables; only previewed"),
		}, "pattern"),
	}, r.astGrep)
}

func (r *Runtime) astGrep(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[astGrepArgs](args, "ast_grep")
	if err != nil {
		return "", err
	}
	pattern := strings.TrimSpace(a.Pattern)
	if pattern == "" {
		return "", fmt.Errorf("ast_grep: pattern is required")
	}
	root := r.WorkDir()
	if strings.TrimSpace(a.Path) != "" {
		if root, err = r.resolve(a.Path); err != nil {
			return "", err
		}
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("ast_grep: %s: %w", a.Path, err)
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 100
	}
	forced := strings.TrimSpace(strings.ToLower(a.Lang))
	if forced != "" && grammars.DetectLanguageByName(forced) == nil {
		return "", fmt.Errorf("ast_grep: unsupported language %q", forced)
	}
	rewriteTemplate := strings.TrimSpace(a.Rewrite)

	engines := map[string]*astEngine{}
	defer func() {
		for _, e := range engines {
			e.Close()
		}
	}()
	engineFor := func(langName string, entry *grammars.LangEntry) (*astEngine, error) {
		if e, ok := engines[langName]; ok {
			return e, nil
		}
		e, err := newAstEngine(entry, pattern)
		if err != nil {
			return nil, err
		}
		engines[langName] = e
		return e, nil
	}

	var hits []astGrepHit
	scanned, unsupported, rewrites := 0, 0, 0
	var diff strings.Builder

	handleFile := func(path string) error {
		if len(hits) >= limit {
			return fs.SkipAll
		}
		langName, entry := langForPath(path, forced)
		if entry == nil {
			unsupported++
			return nil
		}
		st, err := os.Stat(path)
		if err != nil || st.Size() > astGrepMaxFileSize {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil || isBinary(src) {
			return nil
		}
		engine, err := engineFor(langName, entry)
		if err != nil {
			return err
		}
		scanned++
		rel := relPath(r.WorkDir(), path)

		if rewriteTemplate != "" {
			out, n, diags, err := engine.rewrite(src, rewriteTemplate)
			if err != nil {
				return fmt.Errorf("ast_grep: %s: %w", rel, err)
			}
			if n == 0 {
				return nil
			}
			rewrites += n
			hits = append(hits, astGrepHit{rel: rel})
			fmt.Fprintf(&diff, "--- %s\n+++ %s (preview, not written)\n", rel, rel)
			writeLineDiff(&diff, string(src), string(out))
			for _, d := range diags {
				fmt.Fprintf(&diff, "! %s: %s\n", rel, d)
			}
			return nil
		}

		matches, err := engine.search(src, limit-len(hits))
		if err != nil {
			return fmt.Errorf("ast_grep: %s: %w", rel, err)
		}
		for _, m := range matches {
			line, col := lineCol(src, m.start)
			hits = append(hits, astGrepHit{
				rel:      rel,
				line:     line,
				col:      col,
				text:     oneLine(string(src[m.start:m.end])),
				captures: formatBindings(m.bindings),
			})
			if len(hits) >= limit {
				break
			}
		}
		return nil
	}

	if !info.IsDir() {
		if err := handleFile(root); err != nil && err != fs.SkipAll {
			return "", err
		}
	} else {
		glob := strings.TrimSpace(a.Glob)
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d.IsDir() {
				if path != root && skipDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			if glob != "" && !globMatch(glob, relPath(root, path)) {
				return nil
			}
			return handleFile(path)
		})
		if err != nil && err != fs.SkipAll {
			return "", err
		}
	}

	if rewriteTemplate != "" {
		if rewrites == 0 {
			return fmt.Sprintf("ast_grep: no matches to rewrite (scanned %d file(s))", scanned), nil
		}
		head := fmt.Sprintf("%d rewrite(s) in %d file(s) — preview only, apply with edit_file/search_replace\n\n",
			rewrites, len(hits))
		return head + strings.TrimRight(diff.String(), "\n"), nil
	}
	if len(hits) == 0 {
		return fmt.Sprintf("no structural matches for %q (scanned %d file(s), %d unsupported)", pattern, scanned, unsupported), nil
	}

	var out strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&out, "%s:%d:%d: %s\n", h.rel, h.line, h.col, h.text)
		if len(h.captures) > 0 {
			fmt.Fprintf(&out, "    %s\n", strings.Join(h.captures, ", "))
		}
	}
	if len(hits) >= limit {
		fmt.Fprintf(&out, "(truncated at %d matches)\n", limit)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

func formatBindings(b astBindings) []string {
	if len(b) == 0 {
		return nil
	}
	names := make([]string, 0, len(b))
	for name := range b {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, fmt.Sprintf("%s=%s", name, oneLine(b[name])))
	}
	return out
}

func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "" {
		rel = path
	}
	return filepath.ToSlash(rel)
}

// langForPath maps a file path to a tree-sitter language name and grammar
// entry. forced, when set, wins over the extension.
func langForPath(path, forced string) (string, *grammars.LangEntry) {
	if forced != "" {
		entry := grammars.DetectLanguageByName(forced)
		if entry == nil {
			return "", nil
		}
		return entry.Name, entry
	}
	entry := grammars.DetectLanguage(path)
	if entry == nil {
		return "", nil
	}
	return entry.Name, entry
}

func globMatch(pattern, rel string) bool {
	pattern = strings.TrimPrefix(pattern, "./")
	if ok, _ := filepath.Match(pattern, rel); ok {
		return true
	}
	if ok, _ := filepath.Match(pattern, filepath.Base(rel)); ok {
		return true
	}
	if strings.Contains(pattern, "**") {
		suffix := strings.TrimPrefix(pattern, "**/")
		if suffix != pattern {
			if ok, _ := filepath.Match(suffix, rel); ok {
				return true
			}
			if ok, _ := filepath.Match(suffix, filepath.Base(rel)); ok {
				return true
			}
		}
	}
	return false
}

func isBinary(src []byte) bool {
	for _, b := range src {
		if b == 0 {
			return true
		}
	}
	return false
}

func lineCol(src []byte, offset uint32) (int, int) {
	if int(offset) > len(src) {
		offset = uint32(len(src))
	}
	line, col := 1, 1
	for _, b := range src[:offset] {
		if b == '\n' {
			line++
			col = 1
			continue
		}
		col++
	}
	return line, col
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// writeLineDiff renders a minimal per-line diff between two versions of a file.
func writeLineDiff(sb *strings.Builder, before, after string) {
	oldLines := strings.Split(before, "\n")
	newLines := strings.Split(after, "\n")
	limit := len(oldLines)
	if len(newLines) < limit {
		limit = len(newLines)
	}
	first := -1
	for i := 0; i < limit; i++ {
		if oldLines[i] != newLines[i] {
			first = i
			break
		}
	}
	if first < 0 {
		if len(oldLines) == len(newLines) {
			return
		}
		first = limit
	}
	lastOld, lastNew := len(oldLines)-1, len(newLines)-1
	for lastOld >= first && lastNew >= first && oldLines[lastOld] == newLines[lastNew] {
		lastOld--
		lastNew--
	}
	for i := first; i <= lastOld; i++ {
		fmt.Fprintf(sb, "-%d: %s\n", i+1, oldLines[i])
	}
	for i := first; i <= lastNew; i++ {
		fmt.Fprintf(sb, "+%d: %s\n", i+1, newLines[i])
	}
}
