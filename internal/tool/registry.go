package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/opentmd/opentmd-cli/internal/fileio"
	"github.com/opentmd/opentmd-cli/internal/glob"
	"github.com/opentmd/opentmd-cli/internal/grep"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/pathutil"
	"github.com/opentmd/opentmd-cli/internal/shell"
)

type Handler func(ctx context.Context, args json.RawMessage) (string, error)

type Registry struct {
	mu          sync.RWMutex
	workDir     string
	tools       map[string]toolEntry
	parallel    map[string]bool
	disabled    map[string]bool
	offPatterns []string
	beforeWrite func(path string) error
}

// defaultParallelSafe lists tools that only read state and can run
// concurrently within one assistant message. Unknown tools (including MCP)
// default to sequential.
var defaultParallelSafe = map[string]bool{
	"read_file":         true,
	"grep":              true,
	"glob":              true,
	"list_directory":    true,
	"git_status":        true,
	"fetch_output":      true,
	"web_search":        true,
	"web_fetch":         true,
	"list_symbols":      true,
	"read_symbol":       true,
	"diagnostics":       true,
	"use_skill":         true,
	"trace_callers":     true,
	"trace_callees":     true,
	"find_references":   true,
	"trace_chain":       true,
	"blast_radius":      true,
	"file_dependencies": true,
}

// SetParallelSafe lets a registered tool override its concurrency metadata.
func (r *Registry) SetParallelSafe(name string, safe bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.parallel == nil {
		r.parallel = map[string]bool{}
	}
	r.parallel[name] = safe
}

// ParallelSafe reports whether calls to name may run concurrently with other
// parallel-safe calls. Unknown tools are conservative: not safe.
func (r *Registry) ParallelSafe(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if safe, ok := r.parallel[name]; ok {
		return safe
	}
	return defaultParallelSafe[name]
}

func (r *Registry) SetBeforeWrite(fn func(path string) error) {
	r.beforeWrite = fn
}

type toolEntry struct {
	def    llm.ToolDefinition
	handle Handler
}

func NewRegistry(workDir string) *Registry {
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	r := &Registry{
		workDir:  workDir,
		tools:    map[string]toolEntry{},
		parallel: map[string]bool{},
		disabled: map[string]bool{},
	}
	r.registerDefaults()
	return r
}

func (r *Registry) WorkDir() string {
	return r.workDir
}

func (r *Registry) SetWorkDir(dir string) {
	r.workDir = dir
}

func (r *Registry) registerDefaults() {
	r.Register(llm.ToolDefinition{
		Name:        "read_file",
		Description: "Read a local file. Large files are truncated. Use grep to search content, glob to find files.",
		Parameters: objParam(map[string]any{
			"path": strParam("File path relative to project root"),
		}, "path"),
	}, r.readFile)

	r.Register(llm.ToolDefinition{
		Name:        "write_file",
		Description: "Create or overwrite a file with the given content.",
		Parameters: objParam(map[string]any{
			"path":    strParam("File path"),
			"content": strParam("Full file content"),
		}, "path", "content"),
	}, r.writeFile)

	r.Register(llm.ToolDefinition{
		Name:        "edit_file",
		Description: "Replace the first occurrence of old_string with new_string in a single file.",
		Parameters: objParam(map[string]any{
			"path":       strParam("File path"),
			"old_string": strParam("Exact text to find"),
			"new_string": strParam("Replacement text"),
		}, "path", "old_string", "new_string"),
	}, r.editFile)

	r.Register(llm.ToolDefinition{
		Name:        "grep",
		Description: "Search file contents by regex pattern. Returns matching lines with context.",
		Parameters: objParam(map[string]any{
			"pattern":     strParam("Regex pattern (case-insensitive unless uppercase used)"),
			"path":        strParam("File or directory (default: project root)"),
			"max_results": intParam("Max results (default 50)"),
		}, "pattern"),
	}, r.grepTool)

	r.Register(llm.ToolDefinition{
		Name:        "glob",
		Description: "Find files by name pattern, e.g. **/*.go, src/**/*.ts",
		Parameters: objParam(map[string]any{
			"pattern": strParam("Glob pattern"),
			"path":    strParam("Base directory (default: project root)"),
		}, "pattern"),
	}, r.globTool)

	r.Register(llm.ToolDefinition{
		Name:        "list_directory",
		Description: "List files and directories in a path.",
		Parameters: objParam(map[string]any{
			"path": strParam("Directory path (default: project root)"),
		}),
	}, r.listDir)

	r.Register(llm.ToolDefinition{
		Name:        "bash",
		Description: "Run a shell command in the project directory. Use for tests, builds, git, etc.",
		Parameters: objParam(map[string]any{
			"command": strParam("Shell command"),
		}, "command"),
	}, r.bash)

	r.Register(llm.ToolDefinition{
		Name:        "search_replace",
		Description: "Replace all occurrences of search with replace across matching files.",
		Parameters: objParam(map[string]any{
			"search":  strParam("Text to find"),
			"replace": strParam("Replacement"),
			"glob":    strParam("File pattern e.g. *.go (optional)"),
			"path":    strParam("Directory (default: project root)"),
		}, "search", "replace"),
	}, r.searchReplace)

	// backward compat aliases (execute only, not in Definitions)
	r.tools["run_shell"] = r.tools["bash"]
	r.tools["list_dir"] = r.tools["list_directory"]
}

func objParam(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func strParam(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func intParam(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func (r *Registry) Register(def llm.ToolDefinition, handle Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[def.Name] = toolEntry{def: def, handle: handle}
}

// Unregister removes a tool. It reports whether the tool existed.
func (r *Registry) Unregister(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.tools[name]; !ok {
		return false
	}
	delete(r.tools, name)
	return true
}

// Has reports whether a tool with this name is registered.
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.tools[name]
	return ok
}

// Definition returns the registered definition for name.
func (r *Registry) Definition(name string) (llm.ToolDefinition, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.tools[name]
	return entry.def, ok
}

// Definitions returns the model-visible tool catalog in stable name order.
func (r *Registry) Definitions() []llm.ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []llm.ToolDefinition
	for name, t := range r.tools {
		if name == "run_shell" || name == "list_dir" || r.disabled[name] {
			continue
		}
		out = append(out, t.def)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) Execute(ctx context.Context, call llm.ToolCall) (string, error) {
	r.mu.RLock()
	entry, ok := r.tools[call.Name]
	off := r.disabled[call.Name]
	r.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("unknown tool %q", call.Name)
	}
	if off {
		return "", fmt.Errorf("tool %q is disabled (re-enable it with /toolbox on %s)", call.Name, call.Name)
	}
	return entry.handle(ctx, json.RawMessage(call.Arguments))
}

// matchToolName reports whether pattern selects name. Patterns support the
// shell-style wildcards understood by path.Match, plus a bare "*" for all.
func matchToolName(pattern, name string) bool {
	if pattern == "*" {
		return true
	}
	if ok, err := path.Match(pattern, name); err == nil && ok {
		return true
	}
	return pattern == name
}

// SetToolEnabled enables or disables every tool matching pattern (wildcards
// allowed). It returns the number of tools affected.
func (r *Registry) SetToolEnabled(pattern string, enabled bool) int {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	matched := 0
	for name := range r.tools {
		if name == "run_shell" || name == "list_dir" {
			continue
		}
		if !matchToolName(pattern, name) {
			continue
		}
		matched++
		if enabled {
			delete(r.disabled, name)
		} else {
			r.disabled[name] = true
		}
	}
	if matched > 0 {
		if enabled {
			r.offPatterns = removeString(r.offPatterns, pattern)
		} else if !containsString(r.offPatterns, pattern) {
			r.offPatterns = append(r.offPatterns, pattern)
		}
	}
	return matched
}

// DisabledTools lists the tools currently hidden from the model.
func (r *Registry) DisabledTools() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []string
	for name, off := range r.disabled {
		if off {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// DisabledPatterns lists the patterns passed to SetToolEnabled(false).
func (r *Registry) DisabledPatterns() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.offPatterns...)
}

func containsString(list []string, item string) bool {
	for _, s := range list {
		if s == item {
			return true
		}
	}
	return false
}

func removeString(list []string, item string) []string {
	out := list[:0]
	for _, s := range list {
		if s != item {
			out = append(out, s)
		}
	}
	return out
}

func (r *Registry) resolve(p string) (string, error) {
	return pathutil.Resolve(r.workDir, p)
}

func parseArgs[T any](args json.RawMessage, tool string) (T, error) {
	var v T
	// Models frequently omit the arguments object for tools whose parameters
	// are all optional; treat an empty payload as an empty object.
	if len(strings.TrimSpace(string(args))) == 0 {
		args = json.RawMessage("{}")
	}
	if err := json.Unmarshal(args, &v); err != nil {
		var zero T
		return zero, fmt.Errorf("%s: invalid arguments: %w (check required fields)", tool, err)
	}
	return v, nil
}

type pathArg struct {
	Path string `json:"path"`
}

func (r *Registry) readFile(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[pathArg](args, "read_file")
	if err != nil {
		return "", err
	}
	path, err := r.resolve(a.Path)
	if err != nil {
		return "", err
	}
	return fileio.Read(path, fileio.DefaultMaxBytes)
}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (r *Registry) writeFile(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[writeArgs](args, "write_file")
	if err != nil {
		return "", err
	}
	path, err := r.resolve(a.Path)
	if err != nil {
		return "", err
	}
	if r.beforeWrite != nil {
		if err := r.beforeWrite(path); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
	}
	if err := fileio.Write(path, a.Content); err != nil {
		return "", err
	}
	rel, _ := filepath.Rel(r.workDir, path)
	return fmt.Sprintf("wrote %s (%d bytes)", rel, len(a.Content)), nil
}

type editArgs struct {
	Path      string `json:"path"`
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func (r *Registry) editFile(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[editArgs](args, "edit_file")
	if err != nil {
		return "", err
	}
	path, err := r.resolve(a.Path)
	if err != nil {
		return "", err
	}
	if r.beforeWrite != nil {
		if err := r.beforeWrite(path); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
	}
	preview, err := fileio.Edit(path, a.OldString, a.NewString)
	if err != nil {
		return "", err
	}
	rel, _ := filepath.Rel(r.workDir, path)
	return fmt.Sprintf("edited %s\n%s", rel, preview), nil
}

type grepArgs struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path"`
	MaxResults int    `json:"max_results"`
}

func (r *Registry) grepTool(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[grepArgs](args, "grep")
	if err != nil {
		return "", err
	}
	root := r.workDir
	if a.Path != "" {
		root, err = r.resolve(a.Path)
		if err != nil {
			return "", err
		}
	}
	return grep.Search(grep.Options{Pattern: a.Pattern, Root: root, MaxResults: a.MaxResults})
}

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func (r *Registry) globTool(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[globArgs](args, "glob")
	if err != nil {
		return "", err
	}
	root := r.workDir
	if a.Path != "" {
		root, err = r.resolve(a.Path)
		if err != nil {
			return "", err
		}
	}
	return glob.Find(glob.Options{Pattern: a.Pattern, Root: root})
}

type listDirArgs struct {
	Path string `json:"path"`
}

func (r *Registry) listDir(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[listDirArgs](args, "list_directory")
	if err != nil {
		return "", err
	}
	dir := r.workDir
	if a.Path != "" {
		dir, err = r.resolve(a.Path)
		if err != nil {
			return "", err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("list dir: %w", err)
	}
	var sb strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			sb.WriteString("[dir]  ")
		} else {
			sb.WriteString("[file] ")
		}
		sb.WriteString(e.Name())
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

type bashArgs struct {
	Command string `json:"command"`
}

func (r *Registry) bash(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[bashArgs](args, "bash")
	if err != nil {
		return "", err
	}
	res, err := shell.Run(ctx, a.Command, r.workDir, shell.DefaultTimeout, shell.DefaultMaxOutput)
	if err != nil {
		return "", err
	}
	return shell.FormatResult(res), nil
}

func (r *Registry) searchReplace(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[searchReplaceArgs](args, "search_replace")
	if err != nil {
		return "", err
	}
	root := r.workDir
	if a.Path != "" {
		root, err = r.resolve(a.Path)
		if err != nil {
			return "", err
		}
	}
	pattern := a.Glob
	if pattern == "" {
		pattern = "**/*"
	}
	listing, err := glob.Find(glob.Options{Pattern: pattern, Root: root, Limit: 500})
	if err != nil {
		return "", err
	}
	if listing == "no files matched" {
		return "no files matched", nil
	}
	var changed []string
	for _, rel := range strings.Split(listing, "\n") {
		if rel == "" || strings.HasPrefix(rel, "(") {
			continue
		}
		path, err := r.resolve(rel)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		content := string(data)
		if !strings.Contains(content, a.Search) {
			continue
		}
		updated := strings.ReplaceAll(content, a.Search, a.Replace)
		if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
			return "", err
		}
		changed = append(changed, rel)
	}
	if len(changed) == 0 {
		return "no occurrences found", nil
	}
	return fmt.Sprintf("updated %d file(s):\n%s", len(changed), strings.Join(changed, "\n")), nil
}

type searchReplaceArgs struct {
	Search  string `json:"search"`
	Replace string `json:"replace"`
	Glob    string `json:"glob"`
	Path    string `json:"path"`
}
