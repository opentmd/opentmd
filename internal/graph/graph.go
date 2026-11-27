package graph

import (
	"encoding/gob"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/opentmd/opentmd-cli/internal/pathutil"
	"github.com/opentmd/opentmd-cli/internal/project"
)

// cacheVersion invalidates caches written by older index layouts.
const cacheVersion = 2

// Index size limits keep a pathological repository from exhausting memory.
var (
	maxIndexFiles             = 20000
	maxIndexBytes       int64 = 64 << 20
	fingerprintInterval       = 2 * time.Second
)

type fileStamp struct {
	Size    int64
	ModTime int64
}

type Symbol struct {
	Name string
	File string
	Line int
	Kind string // func | method | type
	Recv string
}

type Edge struct {
	From     string
	FromFile string
	To       string
	Kind     string
	Line     int
}

type Graph struct {
	Version int
	Symbols []Symbol
	Edges   []Edge
	Imports map[string][]string // file -> import paths
}

type Index struct {
	mu          sync.RWMutex
	rebuildMu   sync.Mutex
	dirty       atomic.Bool
	graph       Graph
	workDir     string
	fingerprint map[string]fileStamp
	checkedAt   time.Time
	buildErr    error
}

// MarkDirty flags the index stale; the next query rebuilds it once, however
// many edits happened in between.
func (idx *Index) MarkDirty() { idx.dirty.Store(true) }

func (idx *Index) refresh() {
	if !idx.dirty.Load() {
		if !idx.externalChanged() {
			return
		}
		idx.dirty.Store(true)
	}
	idx.rebuildMu.Lock()
	defer idx.rebuildMu.Unlock()
	if idx.dirty.Swap(false) {
		idx.setBuildErr(idx.Build())
	}
}

func (idx *Index) setBuildErr(err error) {
	idx.mu.Lock()
	idx.buildErr = err
	idx.mu.Unlock()
}

// unavailable returns a model-facing error when the index could not be built.
func (idx *Index) unavailable() string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if idx.buildErr != nil {
		return fmt.Sprintf("code graph unavailable: %v (use grep/glob instead)", idx.buildErr)
	}
	return ""
}

// externalChanged detects edits made outside the agent (IDE saves) using
// (path, mtime, size) fingerprints, checked at most every fingerprintInterval.
func (idx *Index) externalChanged() bool {
	idx.mu.RLock()
	prev := idx.fingerprint
	checked := idx.checkedAt
	idx.mu.RUnlock()
	if time.Since(checked) < fingerprintInterval {
		return false
	}
	if prev == nil {
		idx.mu.Lock()
		idx.checkedAt = time.Now()
		idx.mu.Unlock()
		return true
	}

	current := map[string]fileStamp{}
	_ = filepath.WalkDir(idx.workDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && path != idx.workDir && pathutil.ShouldSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(idx.workDir, path)
		current[rel] = fileStamp{Size: info.Size(), ModTime: info.ModTime().UnixNano()}
		return nil
	})

	changed := len(current) != len(prev)
	if !changed {
		for name, stamp := range current {
			if prev[name] != stamp {
				changed = true
				break
			}
		}
	}
	idx.mu.Lock()
	idx.checkedAt = time.Now()
	idx.mu.Unlock()
	return changed
}

func NewIndex(workDir string) *Index {
	return &Index{workDir: workDir}
}

func (idx *Index) LoadOrBuild() error {
	path := project.GraphCachePath(idx.workDir)
	if f, err := os.Open(path); err == nil {
		var g Graph
		err := gob.NewDecoder(f).Decode(&g)
		_ = f.Close()
		if err == nil && g.Version == cacheVersion && len(g.Symbols) > 0 {
			idx.mu.Lock()
			idx.graph = g
			idx.fingerprint = nil
			idx.checkedAt = time.Time{}
			idx.buildErr = nil
			idx.mu.Unlock()
			return nil
		}
	}
	err := idx.Build()
	idx.setBuildErr(err)
	return err
}

func (idx *Index) Build() error {
	fset := token.NewFileSet()
	g := Graph{Version: cacheVersion, Imports: map[string][]string{}}
	stamps := map[string]fileStamp{}
	files := 0
	var totalBytes int64
	var limitErr error

	_ = filepath.WalkDir(idx.workDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && path != idx.workDir && pathutil.ShouldSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		info, statErr := d.Info()
		if statErr == nil {
			files++
			totalBytes += info.Size()
			if files > maxIndexFiles || totalBytes > maxIndexBytes {
				limitErr = fmt.Errorf("index exceeds limits (%d files, %d bytes); use grep/glob",
					maxIndexFiles, maxIndexBytes)
				return filepath.SkipAll
			}
		}
		rel, _ := filepath.Rel(idx.workDir, path)
		if statErr == nil {
			stamps[rel] = fileStamp{Size: info.Size(), ModTime: info.ModTime().UnixNano()}
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil
		}
		for _, imp := range f.Imports {
			g.Imports[rel] = append(g.Imports[rel], strings.Trim(imp.Path.Value, `"`))
		}
		for _, decl := range f.Decls {
			switch x := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range x.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						g.Symbols = append(g.Symbols, Symbol{Name: ts.Name.Name, File: rel, Line: fset.Position(ts.Pos()).Line, Kind: "type"})
					}
				}
			case *ast.FuncDecl:
				sym := Symbol{Name: x.Name.Name, File: rel, Line: fset.Position(x.Pos()).Line, Kind: "func"}
				if x.Recv != nil && len(x.Recv.List) > 0 {
					sym.Kind = "method"
					sym.Recv = recvName(x.Recv.List[0].Type)
				}
				g.Symbols = append(g.Symbols, sym)
				if x.Body == nil {
					continue
				}
				ast.Inspect(x.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if to := calleeName(call.Fun); to != "" {
						g.Edges = append(g.Edges, Edge{
							From: x.Name.Name, FromFile: rel, To: to, Kind: "call",
							Line: fset.Position(call.Pos()).Line,
						})
					}
					return true
				})
			}
		}
		return nil
	})

	if limitErr != nil {
		return limitErr
	}

	idx.mu.Lock()
	idx.graph = g
	idx.fingerprint = stamps
	idx.checkedAt = time.Now()
	idx.buildErr = nil
	idx.mu.Unlock()

	_ = os.MkdirAll(project.Dir(idx.workDir), 0o755)
	return saveGob(project.GraphCachePath(idx.workDir), g)
}

func recvName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvName(t.X)
	}
	return ""
}

// calleeName renders `Foo`, `x.Foo`, or (for deeper selectors) just `Foo`.
func calleeName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok {
			return id.Name + "." + f.Sel.Name
		}
		return f.Sel.Name
	case *ast.IndexExpr:
		return calleeName(f.X)
	}
	return ""
}

func saveGob(path string, g Graph) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return gob.NewEncoder(f).Encode(g)
}

// base returns the last dotted segment: "pkg.Foo" -> "Foo".
func base(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i+1:]
	}
	return name
}

// matches reports whether callee expression `to` refers to `symbol`
// ("Foo", "pkg.Foo" or "Recv.Method").
func matches(to, symbol string) bool {
	if to == symbol {
		return true
	}
	if !strings.Contains(symbol, ".") {
		return base(to) == symbol
	}
	return strings.HasSuffix(to, "."+symbol) || strings.HasSuffix(symbol, "."+to) ||
		(base(to) == base(symbol) && !strings.Contains(to, "."))
}

func topDir(p string) string {
	p = filepath.ToSlash(p)
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return "."
}

// distanceScore ranks definitions for a call site: same file > same package
// directory > same top-level tree > unrelated.
func distanceScore(defFile, fromFile string) int {
	switch {
	case defFile == fromFile:
		return 4
	case filepath.Dir(defFile) == filepath.Dir(fromFile):
		return 2
	case topDir(defFile) == topDir(fromFile):
		return 1
	default:
		return 0
	}
}

func countDefs(symbols []Symbol, name string) int {
	n := 0
	for _, s := range symbols {
		if s.Name == name {
			n++
		}
	}
	return n
}

// resolveSymbol picks the definition of target closest to fromFile, with a
// deterministic (file, line) tie-break. Callers hold idx.mu.
func resolveSymbol(symbols []Symbol, target, fromFile string) (Symbol, int) {
	name := base(target)
	recv := ""
	if i := strings.LastIndex(target, "."); i >= 0 {
		recv = target[:i]
	}
	best := Symbol{}
	bestScore := -1
	for _, s := range symbols {
		if s.Name != name {
			continue
		}
		score := distanceScore(s.File, fromFile)
		if recv != "" && s.Recv == recv {
			score++
		}
		if score > bestScore || (score == bestScore && betterDef(s, best)) {
			best, bestScore = s, score
		}
	}
	return best, bestScore
}

func betterDef(a, b Symbol) bool {
	if a.File != b.File {
		return a.File < b.File
	}
	return a.Line < b.Line
}

const maxResults = 200

func (idx *Index) TraceCallers(symbol string) string {
	idx.refresh()
	if msg := idx.unavailable(); msg != "" {
		return msg
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	multi := countDefs(idx.graph.Symbols, base(symbol)) > 1
	var out []string
	for _, e := range idx.graph.Edges {
		if matches(e.To, symbol) {
			line := fmt.Sprintf("%s (%s:%d) -> %s", e.From, e.FromFile, e.Line, e.To)
			if multi {
				if def, _ := resolveSymbol(idx.graph.Symbols, e.To, e.FromFile); def.Name != "" {
					line += fmt.Sprintf(" [-> %s:%d]", def.File, def.Line)
				}
			}
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return "no callers found for " + symbol
	}
	return limitLines(out)
}

func limitLines(lines []string) string {
	if len(lines) > maxResults {
		extra := len(lines) - maxResults
		lines = append(lines[:maxResults], fmt.Sprintf("… %d more", extra))
	}
	return strings.Join(lines, "\n")
}

func clampDepth(depth, def, max int) int {
	if depth <= 0 {
		depth = def
	}
	if depth > max {
		depth = max
	}
	return depth
}

func (idx *Index) defined(symbol string) bool {
	for _, s := range idx.graph.Symbols {
		if s.Name == base(symbol) {
			return true
		}
	}
	return false
}

func (idx *Index) TraceCallees(symbol string, depth int) string {
	idx.refresh()
	if msg := idx.unavailable(); msg != "" {
		return msg
	}
	depth = clampDepth(depth, 3, 5)

	idx.mu.RLock()
	defer idx.mu.RUnlock()

	root := base(symbol)
	hasEdges := false
	for _, e := range idx.graph.Edges {
		if e.From == root {
			hasEdges = true
			break
		}
	}
	if !idx.defined(symbol) && !hasEdges {
		return "symbol not found in code graph: " + symbol
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Callees of %s:\n", root)
	type node struct {
		name  string
		depth int
	}
	visited := map[string]bool{root: true}
	queue := []node{{root, 0}}
	found := false
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth >= depth {
			continue
		}
		for _, e := range idx.graph.Edges {
			if e.From != cur.name {
				continue
			}
			next := base(e.To)
			if visited[next] {
				continue
			}
			visited[next] = true
			found = true
			fmt.Fprintf(&sb, "%s[depth %d] %s\n", strings.Repeat("  ", cur.depth+1), cur.depth+1, e.To)
			queue = append(queue, node{next, cur.depth + 1})
		}
	}
	if !found {
		sb.WriteString("  (no callees found)\n")
	}
	return strings.TrimSpace(sb.String())
}

// FindReferences lists definitions and call sites of symbol.
func (idx *Index) FindReferences(symbol string) string {
	idx.refresh()
	if msg := idx.unavailable(); msg != "" {
		return msg
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	multi := countDefs(idx.graph.Symbols, base(symbol)) > 1
	var defs, refs []string
	for _, s := range idx.graph.Symbols {
		if s.Name == base(symbol) {
			name := s.Name
			if s.Recv != "" {
				name = s.Recv + "." + s.Name
			}
			defs = append(defs, fmt.Sprintf("  %s %s @ %s:%d", s.Kind, name, s.File, s.Line))
		}
	}
	sort.Strings(defs)
	for _, e := range idx.graph.Edges {
		if matches(e.To, symbol) {
			line := fmt.Sprintf("  %s:%d in %s", e.FromFile, e.Line, e.From)
			if multi {
				if def, _ := resolveSymbol(idx.graph.Symbols, e.To, e.FromFile); def.Name != "" {
					line += fmt.Sprintf(" -> %s:%d", def.File, def.Line)
				}
			}
			refs = append(refs, line)
		}
	}
	if len(defs) == 0 && len(refs) == 0 {
		return "no references found for " + symbol
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Definitions (%d):\n%s\n", len(defs), strings.Join(defs, "\n"))
	fmt.Fprintf(&sb, "References (%d):\n%s", len(refs), limitLines(refs))
	return strings.TrimSpace(sb.String())
}

// TraceChain finds the shortest call path from one symbol to another.
func (idx *Index) TraceChain(from, to string) string {
	idx.refresh()
	if msg := idx.unavailable(); msg != "" {
		return msg
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	start, goal := base(from), base(to)
	if start == goal {
		return start
	}
	prev := map[string]string{start: ""}
	queue := []string{start}
	const maxDepth = 12
	depth := map[string]int{start: 0}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if depth[cur] >= maxDepth {
			continue
		}
		for _, e := range idx.graph.Edges {
			if e.From != cur {
				continue
			}
			next := base(e.To)
			if _, seen := prev[next]; seen {
				continue
			}
			prev[next] = cur
			depth[next] = depth[cur] + 1
			if next == goal {
				var path []string
				for n := goal; n != ""; n = prev[n] {
					path = append([]string{n}, path...)
				}
				return strings.Join(path, " -> ")
			}
			queue = append(queue, next)
		}
	}
	return fmt.Sprintf("no call path from %s to %s (within %d hops)", from, to, maxDepth)
}

// BlastRadius lists transitive callers of symbol and the files they live in.
func (idx *Index) BlastRadius(symbol string, depth int) string {
	idx.refresh()
	if msg := idx.unavailable(); msg != "" {
		return msg
	}
	depth = clampDepth(depth, 3, 6)
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	root := base(symbol)
	visited := map[string]bool{root: true}
	frontier := []string{root}
	files := map[string]bool{}
	var lines []string
	for d := 1; d <= depth && len(frontier) > 0; d++ {
		var next []string
		for _, target := range frontier {
			for _, e := range idx.graph.Edges {
				if base(e.To) != target || visited[e.From] {
					continue
				}
				visited[e.From] = true
				files[e.FromFile] = true
				lines = append(lines, fmt.Sprintf("[depth %d] %s (%s:%d)", d, e.From, e.FromFile, e.Line))
				next = append(next, e.From)
			}
		}
		frontier = next
	}
	if len(lines) == 0 {
		return "no dependents found for " + symbol
	}
	var fl []string
	for f := range files {
		fl = append(fl, f)
	}
	sort.Strings(fl)
	return fmt.Sprintf("Affected functions (%d), files (%d):\n%s\nFiles:\n  %s",
		len(lines), len(fl), limitLines(lines), strings.Join(fl, "\n  "))
}

// FileDependencies lists a file's symbols, its imports, and files importing its package.
func (idx *Index) FileDependencies(file string) string {
	idx.refresh()
	if msg := idx.unavailable(); msg != "" {
		return msg
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	var syms []string
	matched := ""
	for _, s := range idx.graph.Symbols {
		if s.File == file || strings.HasSuffix(s.File, file) {
			matched = s.File
			name := s.Name
			if s.Recv != "" {
				name = s.Recv + "." + s.Name
			}
			syms = append(syms, fmt.Sprintf("%s %s @ %s:%d", s.Kind, name, s.File, s.Line))
		}
	}
	if len(syms) == 0 {
		return "no symbols in " + file
	}
	var sb strings.Builder
	sb.WriteString("Symbols:\n  " + strings.Join(syms, "\n  "))
	if imps := idx.graph.Imports[matched]; len(imps) > 0 {
		sb.WriteString("\nImports:\n  " + strings.Join(imps, "\n  "))
	}
	pkgDir := filepath.ToSlash(filepath.Dir(matched))
	var users []string
	for f, imps := range idx.graph.Imports {
		if filepath.ToSlash(filepath.Dir(f)) == pkgDir {
			continue
		}
		for _, imp := range imps {
			if pkgDir != "." && (strings.HasSuffix(imp, "/"+pkgDir)) {
				users = append(users, f)
				break
			}
		}
	}
	sort.Strings(users)
	if len(users) > 0 {
		sb.WriteString("\nImported by (package " + pkgDir + "):\n  " + limitLines(users))
	}
	return sb.String()
}
