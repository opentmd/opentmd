package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/opentmd/opentmd-cli/internal/fileio"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/memory"
	"github.com/opentmd/opentmd-cli/internal/schedule"
	"github.com/opentmd/opentmd-cli/internal/session"
)

// AskRequest is a question the agent poses to the user through the host UI.
type AskRequest struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Default  string   `json:"default"`
}

// AskHandler presents a question to the user and returns the answer. An empty
// answer with a nil error means the user dismissed the prompt.
type AskHandler func(ctx context.Context, req AskRequest) (string, error)

// Finding is one review finding reported by the model via report_finding.
type Finding struct {
	ID       int       `json:"id"`
	Severity string    `json:"severity"`
	File     string    `json:"file"`
	Line     int       `json:"line,omitempty"`
	Title    string    `json:"title"`
	Detail   string    `json:"detail,omitempty"`
	At       time.Time `json:"at"`
}

type findingLog struct {
	mu    sync.Mutex
	items []Finding
}

// SetAskHandler installs the interactive question handler used by ask_user.
func (r *Runtime) SetAskHandler(h AskHandler) { r.opts.OnAsk = h }

// Findings returns a copy of the findings reported in this session.
func (r *Runtime) Findings() []Finding {
	r.findings.mu.Lock()
	defer r.findings.mu.Unlock()
	return append([]Finding(nil), r.findings.items...)
}

// FindingsSummary renders the reported findings for display.
func (r *Runtime) FindingsSummary() string {
	items := r.Findings()
	if len(items) == 0 {
		return "No findings reported. Use report_finding during a code review to record them."
	}
	var sb strings.Builder
	for _, f := range items {
		loc := f.File
		if f.Line > 0 {
			loc = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		if loc == "" {
			loc = "-"
		}
		fmt.Fprintf(&sb, "%d. [%s] %s — %s", f.ID, strings.ToUpper(f.Severity), f.Title, loc)
		if f.Detail != "" {
			sb.WriteString("\n   " + f.Detail)
		}
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func (r *Runtime) registerExtraTools() {
	r.registerRecallTools()
	r.registerMemoryTool()
	r.registerArchitectureTool()
	r.registerParallelEditTool()
	r.registerImportPatchTool()
	r.registerReportFindingTool()
	r.registerAskUserTool()
	r.registerScheduleTools()
	r.registerTodoSourcesTool()
	r.registerAstGrepTool()
	r.registerSystemTools()
	// todowrite is atomcode's spelling of the task-list tool; keep both names.
	if entry, ok := r.tools["todo"]; ok {
		r.Register(llm.ToolDefinition{
			Name:        "todowrite",
			Description: entry.def.Description,
			Parameters:  entry.def.Parameters,
		}, r.todoTool)
	}
}

// --- recall / list_sessions -------------------------------------------------

func (r *Runtime) registerRecallTools() {
	r.Register(llm.ToolDefinition{
		Name: "recall",
		Description: "Search earlier sessions for a keyword and return the matching messages with their session id. " +
			"Use it to recover context from previous conversations before asking the user to repeat themselves.",
		Parameters: objParam(map[string]any{
			"query":        strParam("Case-insensitive text to look for"),
			"limit":        intParam("Max matches (default 10)"),
			"session":      strParam("Restrict to one session id (optional)"),
			"max_sessions": intParam("Max sessions to scan (default 50, newest first)"),
		}, "query"),
	}, r.recall)
	r.Register(llm.ToolDefinition{
		Name:        "list_sessions",
		Description: "List saved sessions, newest first, with id, title, message count and last update time.",
		Parameters: objParam(map[string]any{
			"limit": intParam("Max sessions (default 20)"),
		}),
	}, r.listSessions)
}

type recallArgs struct {
	Query       string `json:"query"`
	Limit       int    `json:"limit"`
	Session     string `json:"session"`
	MaxSessions int    `json:"max_sessions"`
}

func (r *Runtime) recall(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[recallArgs](args, "recall")
	if err != nil {
		return "", err
	}
	query := strings.ToLower(strings.TrimSpace(a.Query))
	if query == "" {
		return "", fmt.Errorf("recall: query is required")
	}
	sessions, err := r.sessionList()
	if err != nil {
		return "", err
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 10
	}
	maxSessions := a.MaxSessions
	if maxSessions <= 0 {
		maxSessions = 50
	}
	var sb strings.Builder
	hits := 0
	scanned := 0
	for _, sess := range sessions {
		if a.Session != "" && sess.ID != a.Session && !strings.HasPrefix(sess.ID, a.Session) {
			continue
		}
		scanned++
		if scanned > maxSessions {
			break
		}
		for _, m := range sess.Messages {
			idx := strings.Index(strings.ToLower(m.Content), query)
			if idx < 0 {
				continue
			}
			hits++
			fmt.Fprintf(&sb, "[%s] %s (%s): …%s…\n", shortID(sess.ID), sess.Title, m.Role, snippet(m.Content, idx, len(query)))
			if hits >= limit {
				return strings.TrimRight(sb.String(), "\n"), nil
			}
		}
	}
	if hits == 0 {
		return fmt.Sprintf("no matches for %q in %d session(s)", a.Query, scanned), nil
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

func (r *Runtime) listSessions(_ context.Context, args json.RawMessage) (string, error) {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	a, err := parseArgs[struct {
		Limit int `json:"limit"`
	}](args, "list_sessions")
	if err != nil {
		return "", err
	}
	sessions, err := r.sessionList()
	if err != nil {
		return "", err
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 20
	}
	current := ""
	if r.opts.Sessions != nil {
		if cur := r.opts.Sessions.Current(); cur != nil {
			current = cur.ID
		}
	}
	var sb strings.Builder
	for i, s := range sessions {
		if i >= limit {
			break
		}
		mark := " "
		if s.ID == current {
			mark = "*"
		}
		fmt.Fprintf(&sb, "%s %s  %s  (%d msgs, %s)\n", mark, shortID(s.ID), s.Title, len(s.Messages),
			s.UpdatedAt.Format("2006-01-02 15:04"))
	}
	if sb.Len() == 0 {
		return "no saved sessions", nil
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

func (r *Runtime) sessionList() ([]session.Session, error) {
	if r.opts.Sessions == nil {
		return nil, fmt.Errorf("session store is not available in this runtime")
	}
	return r.opts.Sessions.List()
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func snippet(s string, idx, qlen int) string {
	start := idx - 60
	if start < 0 {
		start = 0
	}
	end := idx + qlen + 60
	if end > len(s) {
		end = len(s)
	}
	out := strings.ReplaceAll(s[start:end], "\n", " ")
	return strings.TrimSpace(out)
}

// --- memory -----------------------------------------------------------------

type memoryArgs struct {
	Action  string `json:"action"`
	Content string `json:"content"`
	Scope   string `json:"scope"`
	Keyword string `json:"keyword"`
}

func (r *Runtime) registerMemoryTool() {
	r.Register(llm.ToolDefinition{
		Name: "memory",
		Description: "Read or edit persistent memory that is injected into every turn. " +
			"action=add stores a bullet, action=list shows them, action=forget removes matching entries. " +
			"scope=global (~/.opentmd/memory.md) or project (<workspace>/.opentmd/memory.md, default).",
		Parameters: objParam(map[string]any{
			"action":  strParam("Action: add, list, or forget"),
			"content": strParam("Text to remember (for add)"),
			"scope":   strParam("global or project (default: project)"),
			"keyword": strParam("Substring to remove (for forget)"),
		}, "action"),
	}, r.memoryTool)
}

func (r *Runtime) memoryStore(scope string) *memory.Store {
	if strings.EqualFold(scope, "global") {
		return memory.Global()
	}
	return memory.Project(r.WorkDir())
}

func (r *Runtime) memoryTool(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[memoryArgs](args, "memory")
	if err != nil {
		return "", err
	}
	store := r.memoryStore(a.Scope)
	switch strings.ToLower(a.Action) {
	case "add", "remember":
		if strings.TrimSpace(a.Content) == "" {
			return "", fmt.Errorf("memory: content is required for add")
		}
		if err := store.Append(a.Content); err != nil {
			return "", err
		}
		return fmt.Sprintf("remembered in %s: %s", store.Path(), strings.TrimSpace(a.Content)), nil
	case "list", "":
		items := store.Load()
		if len(items) == 0 {
			return fmt.Sprintf("no memories in %s", store.Path()), nil
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s:\n", store.Path())
		for i, it := range items {
			fmt.Fprintf(&sb, "%d. %s\n", i+1, it)
		}
		return strings.TrimRight(sb.String(), "\n"), nil
	case "forget", "remove":
		key := a.Keyword
		if key == "" {
			key = a.Content
		}
		if strings.TrimSpace(key) == "" {
			return "", fmt.Errorf("memory: keyword is required for forget")
		}
		removed, err := store.RemoveMatching(key)
		if err != nil {
			return "", err
		}
		if len(removed) == 0 {
			return fmt.Sprintf("no memory matched %q", key), nil
		}
		return fmt.Sprintf("removed %d entr(y/ies):\n%s", len(removed), strings.Join(removed, "\n")), nil
	default:
		return "", fmt.Errorf("memory: unknown action %q (use add, list or forget)", a.Action)
	}
}

// --- repo_architecture ------------------------------------------------------

func (r *Runtime) registerArchitectureTool() {
	r.Register(llm.ToolDefinition{
		Name: "repo_architecture",
		Description: "Summarize the repository layout: language mix, manifests, likely entry points and a directory tree. " +
			"Use it once at the start of an unfamiliar codebase instead of listing many directories.",
		Parameters: objParam(map[string]any{
			"depth":     intParam("Directory depth to show (default 2)"),
			"path":      strParam("Subdirectory to summarize (default: project root)"),
			"max_files": intParam("Max files to scan (default 4000)"),
		}),
	}, r.repoArchitecture)
}

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "target": true, "dist": true,
	"build": true, ".venv": true, "venv": true, "__pycache__": true, ".idea": true,
	".next": true, "bin": true, ".opentmd": true,
}

var manifestNames = []string{
	"go.mod", "package.json", "Cargo.toml", "pyproject.toml", "setup.py", "pom.xml",
	"build.gradle", "Gemfile", "composer.json", "Makefile", "Dockerfile", "CMakeLists.txt",
}

var entryPatterns = []string{
	"main.go", "cmd", "src/main.rs", "src/main.ts", "src/index.js", "index.js", "main.py", "__main__.py",
}

type archArgs struct {
	Depth    int    `json:"depth"`
	Path     string `json:"path"`
	MaxFiles int    `json:"max_files"`
}

func (r *Runtime) repoArchitecture(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[archArgs](args, "repo_architecture")
	if err != nil {
		return "", err
	}
	root := r.WorkDir()
	if a.Path != "" {
		if root, err = r.resolve(a.Path); err != nil {
			return "", err
		}
	}
	depth := a.Depth
	if depth <= 0 {
		depth = 2
	}
	maxFiles := a.MaxFiles
	if maxFiles <= 0 {
		maxFiles = 4000
	}

	extCount := map[string]int{}
	var manifests []string
	var entries []string
	var tree []string
	files := 0
	dirs := 0

	var walk func(dir string, level int)
	walk = func(dir string, level int) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		names := make([]string, 0, len(ents))
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			if strings.HasPrefix(name, ".") && name != ".github" {
				continue
			}
			p := filepath.Join(dir, name)
			info, err := os.Stat(p)
			if err != nil {
				continue
			}
			rel, _ := filepath.Rel(root, p)
			if info.IsDir() {
				if skipDirs[name] {
					continue
				}
				dirs++
				if level < depth {
					tree = append(tree, strings.Repeat("  ", level)+name+"/")
					walk(p, level+1)
				}
				continue
			}
			files++
			if files > maxFiles {
				return
			}
			if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
				extCount[ext]++
			}
			for _, m := range manifestNames {
				if name == m {
					manifests = append(manifests, rel)
				}
			}
			for _, e := range entryPatterns {
				if rel == e || name == filepath.Base(e) && (strings.HasPrefix(rel, "cmd/") || !strings.Contains(rel, "/")) {
					entries = append(entries, rel)
					break
				}
			}
		}
	}
	walk(root, 0)

	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\n", filepath.Base(root))
	fmt.Fprintf(&sb, "%d files, %d directories (depth %d)\n\n", files, dirs, depth)

	type extPair struct {
		Ext string
		N   int
	}
	var pairs []extPair
	for ext, n := range extCount {
		pairs = append(pairs, extPair{ext, n})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].N == pairs[j].N {
			return pairs[i].Ext < pairs[j].Ext
		}
		return pairs[i].N > pairs[j].N
	})
	if len(pairs) > 0 {
		sb.WriteString("## Languages\n")
		for i, p := range pairs {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&sb, "- %s: %d\n", p.Ext, p.N)
		}
		sb.WriteString("\n")
	}
	if len(manifests) > 0 {
		sb.WriteString("## Manifests\n")
		for _, m := range manifests {
			sb.WriteString("- " + m + "\n")
		}
		sb.WriteString("\n")
	}
	if len(entries) > 0 {
		sb.WriteString("## Entry points\n")
		for i, e := range entries {
			if i >= 15 {
				break
			}
			sb.WriteString("- " + e + "\n")
		}
		sb.WriteString("\n")
	}
	if len(tree) > 0 {
		sb.WriteString("## Layout\n```\n")
		sb.WriteString(strings.Join(tree, "\n"))
		sb.WriteString("\n```\n")
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// RepoArchitecture renders a repository overview for display in the TUI.
func (r *Runtime) RepoArchitecture(depth int) string {
	payload, err := json.Marshal(archArgs{Depth: depth})
	if err != nil {
		return "✗ " + err.Error()
	}
	out, err := r.repoArchitecture(context.Background(), payload)
	if err != nil {
		return "✗ " + err.Error()
	}
	return out
}

// --- todo_sources -----------------------------------------------------------

func (r *Runtime) registerTodoSourcesTool() {
	r.Register(llm.ToolDefinition{
		Name: "todo_sources",
		Description: "List TODO / FIXME / HACK / XXX markers in the codebase (file, line, text). " +
			"Use it to pick up outstanding work or to confirm a marker was removed.",
		Parameters: objParam(map[string]any{
			"pattern":     strParam("Extra regexp to narrow markers, e.g. TODO\\(alice\\)"),
			"path":        strParam("Directory to scan (default: project root)"),
			"max_results": intParam("Max markers (default 100)"),
		}),
	}, r.todoSources)
}

func (r *Runtime) todoSources(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		MaxResults int    `json:"max_results"`
	}](args, "todo_sources")
	if err != nil {
		return "", err
	}
	root := r.WorkDir()
	if a.Path != "" {
		if root, err = r.resolve(a.Path); err != nil {
			return "", err
		}
	}
	pattern := `\b(TODO|FIXME|HACK|XXX)\b`
	if strings.TrimSpace(a.Pattern) != "" {
		pattern = a.Pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("todo_sources: invalid pattern: %w", err)
	}
	limit := a.MaxResults
	if limit <= 0 {
		limit = 100
	}

	var sb strings.Builder
	found := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || found >= limit {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		for i, line := range strings.Split(string(data), "\n") {
			if !re.MatchString(line) {
				continue
			}
			fmt.Fprintf(&sb, "%s:%d: %s\n", rel, i+1, strings.TrimSpace(line))
			found++
			if found >= limit {
				break
			}
		}
		return nil
	})
	if found == 0 {
		return "no TODO/FIXME markers found", nil
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// --- parallel_edit_files ----------------------------------------------------

type parallelEdit struct {
	Path       string `json:"path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
}

type parallelEditArgs struct {
	Edits []parallelEdit `json:"edits"`
}

func (r *Runtime) registerParallelEditTool() {
	r.Register(llm.ToolDefinition{
		Name: "parallel_edit_files",
		Description: "Apply several string replacements across one or more files in a single all-or-nothing call. " +
			"Every edit is validated first; if any old_string is missing nothing is written.",
		Parameters: objParam(map[string]any{
			"edits": map[string]any{
				"type":        "array",
				"description": "List of edits",
				"items": objParam(map[string]any{
					"path":        strParam("File path"),
					"old_string":  strParam("Exact text to find"),
					"new_string":  strParam("Replacement text"),
					"replace_all": map[string]any{"type": "boolean", "description": "Replace every occurrence (default: first only)"},
				}, "path", "old_string", "new_string"),
			},
		}, "edits"),
	}, r.parallelEditFiles)
}

func (r *Runtime) parallelEditFiles(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[parallelEditArgs](args, "parallel_edit_files")
	if err != nil {
		return "", err
	}
	if len(a.Edits) == 0 {
		return "", fmt.Errorf("parallel_edit_files: edits is empty")
	}
	// Validate and stage everything before touching the filesystem.
	type staged struct {
		rel     string
		content string
	}
	order := []string{}
	pending := map[string]*staged{}
	for i, e := range a.Edits {
		if strings.TrimSpace(e.Path) == "" {
			return "", fmt.Errorf("parallel_edit_files: edit %d has no path", i+1)
		}
		path, err := r.resolve(e.Path)
		if err != nil {
			return "", fmt.Errorf("parallel_edit_files: edit %d: %w", i+1, err)
		}
		rel, _ := filepath.Rel(r.WorkDir(), path)
		st, ok := pending[path]
		if !ok {
			data, err := os.ReadFile(path)
			if err != nil {
				return "", fmt.Errorf("parallel_edit_files: %s: %w", rel, err)
			}
			st = &staged{rel: rel, content: string(data)}
			pending[path] = st
			order = append(order, path)
		}
		if e.OldString == "" {
			return "", fmt.Errorf("parallel_edit_files: edit %d (%s): old_string is required", i+1, rel)
		}
		count := strings.Count(st.content, e.OldString)
		if count == 0 {
			return "", fmt.Errorf("parallel_edit_files: edit %d (%s): old_string not found", i+1, rel)
		}
		if count > 1 && !e.ReplaceAll {
			return "", fmt.Errorf("parallel_edit_files: edit %d (%s): old_string matches %d times; add more context or set replace_all", i+1, rel, count)
		}
		replacements := 1
		if e.ReplaceAll {
			replacements = -1
		}
		st.content = strings.Replace(st.content, e.OldString, e.NewString, replacements)
	}
	for _, path := range order {
		if r.beforeWrite != nil {
			if err := r.beforeWrite(path); err != nil {
				return "", fmt.Errorf("backup: %w", err)
			}
		}
	}
	var sb strings.Builder
	for _, path := range order {
		st := pending[path]
		if err := fileio.Write(path, st.content); err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "edited %s\n", st.rel)
	}
	if r.graph != nil {
		r.graph.MarkDirty()
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// --- import_patch -----------------------------------------------------------

func (r *Runtime) registerImportPatchTool() {
	r.Register(llm.ToolDefinition{
		Name: "import_patch",
		Description: "Apply a unified diff stored in a file (for example one produced by another agent or `git format-patch`). " +
			"Validated before applying, so a bad patch changes nothing.",
		Parameters: objParam(map[string]any{
			"path":       strParam("Patch file path"),
			"check_only": map[string]any{"type": "boolean", "description": "Only validate, do not modify files"},
		}, "path"),
	}, r.importPatch)
}

func (r *Runtime) importPatch(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		Path      string `json:"path"`
		CheckOnly bool   `json:"check_only"`
	}](args, "import_patch")
	if err != nil {
		return "", err
	}
	path, err := r.resolve(a.Path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("import_patch: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return "", fmt.Errorf("import_patch: %s is empty", a.Path)
	}
	payload, err := json.Marshal(applyPatchArgs{Patch: string(data), CheckOnly: a.CheckOnly})
	if err != nil {
		return "", err
	}
	return r.applyPatch(ctx, payload)
}

// --- report_finding ---------------------------------------------------------

func (r *Runtime) registerReportFindingTool() {
	r.Register(llm.ToolDefinition{
		Name: "report_finding",
		Description: "Record a review finding (bug, security issue, smell) so it can be listed and ranked later. " +
			"Use during code review; recorded findings are summarised at the end of the turn.",
		Parameters: objParam(map[string]any{
			"title":    strParam("One-line summary"),
			"severity": strParam("critical, high, medium or low (default: medium)"),
			"file":     strParam("File path (optional)"),
			"line":     intParam("Line number (optional)"),
			"detail":   strParam("Explanation and suggested fix (optional)"),
		}, "title"),
	}, r.reportFinding)
}

func (r *Runtime) reportFinding(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		Title    string `json:"title"`
		Severity string `json:"severity"`
		File     string `json:"file"`
		Line     int    `json:"line"`
		Detail   string `json:"detail"`
	}](args, "report_finding")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Title) == "" {
		return "", fmt.Errorf("report_finding: title is required")
	}
	sev := strings.ToLower(strings.TrimSpace(a.Severity))
	switch sev {
	case "":
		sev = "medium"
	case "critical", "high", "medium", "low":
	default:
		return "", fmt.Errorf("report_finding: severity must be critical, high, medium or low")
	}
	r.findings.mu.Lock()
	f := Finding{
		ID:       len(r.findings.items) + 1,
		Severity: sev,
		File:     a.File,
		Line:     a.Line,
		Title:    a.Title,
		Detail:   a.Detail,
		At:       time.Now(),
	}
	r.findings.items = append(r.findings.items, f)
	total := len(r.findings.items)
	r.findings.mu.Unlock()
	return fmt.Sprintf("finding #%d recorded (%s). %d finding(s) so far.", f.ID, sev, total), nil
}

// --- ask_user ---------------------------------------------------------------

func (r *Runtime) registerAskUserTool() {
	r.Register(llm.ToolDefinition{
		Name: "ask_user",
		Description: "Ask the user a question and wait for the answer. Use when a decision cannot be derived from the repository " +
			"or when two reasonable approaches exist. Provide options when the choice is enumerable.",
		Parameters: objParam(map[string]any{
			"question": strParam("Question to show the user"),
			"options": map[string]any{
				"type":        "array",
				"description": "Selectable answers (optional)",
				"items":       map[string]any{"type": "string"},
			},
			"default": strParam("Answer used when the user dismisses the prompt (optional)"),
		}, "question"),
	}, r.askUser)
}

func (r *Runtime) askUser(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[AskRequest](args, "ask_user")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Question) == "" {
		return "", fmt.Errorf("ask_user: question is required")
	}
	if r.opts.OnAsk == nil {
		if a.Default != "" {
			return fmt.Sprintf("no interactive user available; using default answer: %s", a.Default), nil
		}
		return "", fmt.Errorf("ask_user: no interactive user available in this front-end; proceed with your best judgment")
	}
	answer, err := r.opts.OnAsk(ctx, a)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(answer) == "" {
		if a.Default != "" {
			return fmt.Sprintf("user dismissed the question; using default: %s", a.Default), nil
		}
		return "user dismissed the question without answering; proceed with your best judgment", nil
	}
	return "user answered: " + answer, nil
}

// --- schedule_* -------------------------------------------------------------

func (r *Runtime) registerScheduleTools() {
	r.Register(llm.ToolDefinition{
		Name:        "schedule_create",
		Description: "Schedule a prompt to run repeatedly (for example '30m'). The TUI submits it as a normal turn when due.",
		Parameters: objParam(map[string]any{
			"prompt": strParam("Prompt to submit"),
			"every":  strParam("Interval such as 30s, 10m, 2h, 1d"),
		}, "prompt", "every"),
	}, r.scheduleCreate)
	r.Register(llm.ToolDefinition{
		Name:        "schedule_list",
		Description: "List scheduled prompts with their next run time.",
		Parameters:  objParam(map[string]any{}),
	}, r.scheduleList)
	r.Register(llm.ToolDefinition{
		Name:        "schedule_update",
		Description: "Enable, disable or re-time a scheduled prompt.",
		Parameters: objParam(map[string]any{
			"id":      strParam("Task id or 1-based index"),
			"every":   strParam("New interval (optional)"),
			"enabled": map[string]any{"type": "boolean", "description": "Enable or disable (optional)"},
			"prompt":  strParam("New prompt text (optional)"),
		}, "id"),
	}, r.scheduleUpdate)
	r.Register(llm.ToolDefinition{
		Name:        "schedule_delete",
		Description: "Delete a scheduled prompt by id or 1-based index.",
		Parameters: objParam(map[string]any{
			"id": strParam("Task id or 1-based index"),
		}, "id"),
	}, r.scheduleDelete)
}

func (r *Runtime) scheduleCreate(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		Prompt string `json:"prompt"`
		Every  string `json:"every"`
	}](args, "schedule_create")
	if err != nil {
		return "", err
	}
	store, err := schedule.Load()
	if err != nil {
		return "", err
	}
	task, err := store.Add(a.Prompt, a.Every, time.Now())
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scheduled %s every %s (next %s)", task.ID, task.Every, task.Next.Format("2006-01-02 15:04")), nil
}

func (r *Runtime) scheduleList(_ context.Context, _ json.RawMessage) (string, error) {
	store, err := schedule.Load()
	if err != nil {
		return "", err
	}
	return store.Summary(), nil
}

func (r *Runtime) scheduleUpdate(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		ID      string `json:"id"`
		Every   string `json:"every"`
		Prompt  string `json:"prompt"`
		Enabled *bool  `json:"enabled"`
	}](args, "schedule_update")
	if err != nil {
		return "", err
	}
	store, err := schedule.Load()
	if err != nil {
		return "", err
	}
	idx := -1
	for i, t := range store.Tasks {
		if t.ID == a.ID || fmt.Sprint(i+1) == a.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("schedule_update: no task %q", a.ID)
	}
	t := &store.Tasks[idx]
	if a.Prompt != "" {
		t.Prompt = a.Prompt
	}
	if a.Every != "" {
		d, err := schedule.ParseInterval(a.Every)
		if err != nil {
			return "", err
		}
		t.Every = a.Every
		t.Next = time.Now().Add(d)
	}
	if a.Enabled != nil {
		t.Enabled = *a.Enabled
		if *a.Enabled && t.Next.Before(time.Now()) {
			if d, err := t.Duration(); err == nil {
				t.Next = time.Now().Add(d)
			}
		}
	}
	if err := store.Save(); err != nil {
		return "", err
	}
	state := "off"
	if t.Enabled {
		state = "on"
	}
	return fmt.Sprintf("updated %s: every %s, next %s, %s", t.ID, t.Every, t.Next.Format("2006-01-02 15:04"), state), nil
}

func (r *Runtime) scheduleDelete(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		ID string `json:"id"`
	}](args, "schedule_delete")
	if err != nil {
		return "", err
	}
	store, err := schedule.Load()
	if err != nil {
		return "", err
	}
	if err := store.Remove(a.ID); err != nil {
		return "", fmt.Errorf("schedule_delete: %w", err)
	}
	return "deleted schedule " + a.ID, nil
}
