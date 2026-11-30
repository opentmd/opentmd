package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/diagnostics"
	"github.com/opentmd/opentmd-cli/internal/filehistory"
	"github.com/opentmd/opentmd-cli/internal/graph"
	"github.com/opentmd/opentmd-cli/internal/hook"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/lsp"
	"github.com/opentmd/opentmd-cli/internal/mcp"
	"github.com/opentmd/opentmd-cli/internal/permission"
	"github.com/opentmd/opentmd-cli/internal/session"
	"github.com/opentmd/opentmd-cli/internal/shell"
	"github.com/opentmd/opentmd-cli/internal/skill"
)

type Options struct {
	AutoApprove     bool
	OnApproval      permission.Handler
	OnAsk           AskHandler
	Sessions        *session.Store
	Config          *config.Config
	LSPEventHandler lsp.EventHandler
}

type Runtime struct {
	Registry
	jobs        *shell.JobManager
	cfg         *config.Config
	perm        *permission.Store
	hooks       *hook.Executor
	skills      *skill.Registry
	mcp         *mcp.Registry
	mcpMu       sync.Mutex
	mcpTools    map[string]struct{}
	graph       *graph.Index
	todos       *todoList
	lsp         *diagnostics.Collector
	lspHandler  lsp.EventHandler
	fileHist    *filehistory.Session
	opts        Options
	planMode    bool
	findings    *findingLog
	middlewares []ToolMiddleware
}

func NewRuntime(workDir string, opts Options) (*Runtime, error) {
	if opts.OnApproval == nil && !opts.AutoApprove {
		opts.OnApproval = func(req permission.Request) permission.Decision {
			return permission.AllowOnce
		}
	}
	if opts.AutoApprove {
		opts.OnApproval = permission.AutoHandler()
	}

	hooks, _ := hook.Load(workDir)
	skills, _ := skill.Load(workDir)
	mcpReg, _ := mcp.Connect(context.Background(), workDir)
	gidx := graph.NewIndex(workDir)
	_ = gidx.LoadOrBuild()

	r := &Runtime{
		cfg:        opts.Config,
		perm:       permission.NewStore(),
		hooks:      hooks,
		skills:     skills,
		mcp:        mcpReg,
		mcpTools:   map[string]struct{}{},
		graph:      gidx,
		jobs:       shell.NewJobManager(),
		todos:      newTodoList(),
		lspHandler: opts.LSPEventHandler,
		findings:   &findingLog{},
		opts:       opts,
	}
	r.Registry.init(workDir)
	if c := opts.Config; c != nil {
		if c.Sandbox.Enabled {
			r.sandbox, r.sandboxErr = shell.NewSandbox(shell.SandboxPolicy{
				Mode: c.Sandbox.Mode, Network: c.Sandbox.Network,
				WorkDir: workDir, ExtraWritable: c.Sandbox.ExtraWritable,
			})
		}
	}
	if opts.Config != nil {
		r.perm.SetRules(permission.Rules{Allow: opts.Config.Permissions.Allow, Deny: opts.Config.Permissions.Deny})
	}
	r.middlewares = r.defaultMiddlewares()
	r.Register(fetchOutputDef(), fetchOutput)
	r.initLSP(workDir)
	r.registerExtended()
	return r, nil
}

func (r *Runtime) registerExtended() {
	r.registerTodo()
	r.registerPatchTools()
	r.registerJobTools()
	r.registerWebTools()
	r.registerSemanticTools()
	r.registerDiagnosticsTool()
	r.registerExtraTools()
	if r.skills != nil {
		r.Register(llm.ToolDefinition{
			Name:        "use_skill",
			Description: "Load a skill template by name and return expanded instructions.",
			Parameters: objParam(map[string]any{
				"name":      strParam("Skill name"),
				"arguments": strParam("Arguments for the skill template"),
			}, "name"),
		}, r.useSkill)
	}
	if r.graph != nil {
		r.Register(llm.ToolDefinition{
			Name:        "trace_callers",
			Description: "Find callers of a symbol in the Go code graph.",
			Parameters: objParam(map[string]any{
				"symbol": strParam("Function or symbol name"),
			}, "symbol"),
		}, r.traceCallers)
		r.Register(llm.ToolDefinition{
			Name:        "trace_callees",
			Description: "Trace callees of a symbol in the Go code graph (forward call chain).",
			Parameters: objParam(map[string]any{
				"symbol": strParam("Function or symbol name"),
				"depth":  intParam("Max traversal depth (default 3, max 5)"),
			}, "symbol"),
		}, r.traceCallees)
		r.Register(llm.ToolDefinition{
			Name:        "find_references",
			Description: "List definitions and call sites of a symbol in the Go code graph.",
			Parameters: objParam(map[string]any{
				"symbol": strParam("Function, method (Recv.Method) or type name"),
			}, "symbol"),
		}, r.findReferences)
		r.Register(llm.ToolDefinition{
			Name:        "trace_chain",
			Description: "Find the shortest call path from one symbol to another in the Go code graph.",
			Parameters: objParam(map[string]any{
				"from": strParam("Start symbol"),
				"to":   strParam("Target symbol"),
			}, "from", "to"),
		}, r.traceChain)
		r.Register(llm.ToolDefinition{
			Name:        "blast_radius",
			Description: "List functions and files that transitively call a symbol (impact of changing it).",
			Parameters: objParam(map[string]any{
				"symbol": strParam("Function or method name"),
				"depth":  intParam("Max caller depth (default 3, max 6)"),
			}, "symbol"),
		}, r.blastRadius)
		r.Register(llm.ToolDefinition{
			Name:        "file_dependencies",
			Description: "List symbols defined in a Go source file, its imports and the files importing its package.",
			Parameters: objParam(map[string]any{
				"path": strParam("Go file path"),
			}, "path"),
		}, r.fileDeps)
	}
	_ = r.registerMCPTools(r.mcp)
}

// registerMCPTools replaces the previously mounted MCP tool set with reg's.
// Tool names are a shared slot: a new MCP tool must not shadow a builtin (or
// another MCP tool), and removed servers must lose their tools. Callers hold
// mcpMu.
func (r *Runtime) registerMCPTools(reg *mcp.Registry) error {
	if r.mcpTools == nil {
		r.mcpTools = map[string]struct{}{}
	}
	if reg == nil {
		r.unregisterMCPTools()
		r.mcp = nil
		return nil
	}

	defs := reg.Definitions()
	var conflicts []string
	for _, def := range defs {
		if _, owned := r.mcpTools[def.Name]; owned {
			continue
		}
		if r.Registry.Has(def.Name) {
			conflicts = append(conflicts, def.Name)
		}
	}
	if len(conflicts) > 0 {
		sort.Strings(conflicts)
		return fmt.Errorf("MCP tool name conflict (slot already taken): %s", strings.Join(conflicts, ", "))
	}

	r.unregisterMCPTools()
	r.mcp = reg
	for _, def := range defs {
		name := def.Name
		r.Register(def, func(ctx context.Context, args json.RawMessage) (string, error) {
			return reg.Execute(ctx, r.WorkDir(), name, args)
		})
		r.mcpTools[name] = struct{}{}
	}
	return nil
}

func (r *Runtime) unregisterMCPTools() {
	for name := range r.mcpTools {
		r.Registry.Unregister(name)
	}
	r.mcpTools = map[string]struct{}{}
}

func (r *Runtime) InitFileHistory(sessionID string) error {
	fh, err := filehistory.NewSession(sessionID)
	if err != nil {
		return err
	}
	r.fileHist = fh
	r.Registry.SetBeforeWrite(fh.Backup)
	return nil
}

// BeginTurn starts file-history bookkeeping for the conversation turn at
// index turnIndex (number of completed user turns before this one).
func (r *Runtime) BeginTurn(turnIndex int) {
	if r.fileHist != nil {
		r.fileHist.BeginTurn(turnIndex)
	}
}

func (r *Runtime) UndoLastTurn() ([]string, error) {
	if r.fileHist == nil {
		return nil, fmt.Errorf("file history not initialized")
	}
	return r.fileHist.UndoLastTurn()
}

// UndoTurnsFrom restores file changes belonging to conversation turn cut or
// later. Used by /rewind before the conversation is truncated.
func (r *Runtime) UndoTurnsFrom(cut int) ([]string, error) {
	if r.fileHist == nil {
		return nil, fmt.Errorf("file history not initialized")
	}
	return r.fileHist.UndoTurnsFrom(cut)
}

// ResetFileHistory drops file-history turn records (after compaction, when
// conversation turn numbering no longer matches the backups).
func (r *Runtime) ResetFileHistory() error {
	if r.fileHist == nil {
		return nil
	}
	return r.fileHist.Reset()
}

func (r *Runtime) Definitions() []llm.ToolDefinition {
	defs := r.Registry.Definitions()
	if !r.planMode {
		return defs
	}
	out := make([]llm.ToolDefinition, 0, len(defs))
	for _, def := range defs {
		if r.planBlocked(def.Name) {
			continue
		}
		out = append(out, def)
	}
	return out
}

// ParallelSafe reports whether the tool is registered as read-only and safe to
// run alongside other reads in the same assistant message.
func (r *Runtime) ParallelSafe(name string) bool {
	return r.Registry.ParallelSafe(name) || r.mcpReadOnly(name)
}

// mcpReadOnly reports whether an MCP tool declared readOnlyHint and did not
// declare destructiveHint.
func (r *Runtime) mcpReadOnly(name string) bool {
	if r.mcp == nil || !strings.HasPrefix(name, "mcp__") {
		return false
	}
	info, ok := r.mcp.ToolInfo(name)
	return ok && info.ReadOnlyHint && !info.DestructiveHint
}

// planBlocked is the plan-mode gate: builtins use the static list, MCP tools
// are allowed only when the server marked them read-only and non-destructive.
func (r *Runtime) planBlocked(name string) bool {
	if strings.HasPrefix(name, "mcp__") {
		return !r.mcpReadOnly(name)
	}
	return planModeBlockedTool(name)
}

// SafeToRunConcurrently is the conservative gate used by the agent loop: the
// tool must be parallel-safe, enabled in the current mode, and must not need
// an approval prompt (concurrent prompts would race the UI).
func (r *Runtime) SafeToRunConcurrently(call llm.ToolCall) bool {
	if !r.ParallelSafe(call.Name) {
		return false
	}
	if r.planMode && r.planBlocked(call.Name) {
		return false
	}
	if r.mcpReadOnly(call.Name) {
		return true
	}
	args := RepairToolArgs(call.Name, call.Arguments)
	level, _ := r.perm.Check(call.Name, args, r.WorkDir())
	return level == permission.AutoApprove
}

func (r *Runtime) Execute(ctx context.Context, call llm.ToolCall) (string, error) {
	copy := call
	return r.runChain(ctx, &copy)
}

func (r *Runtime) SkillsPrompt() string {
	if r.skills == nil {
		return ""
	}
	return r.skills.PromptSection()
}

func (r *Runtime) ExpandSkill(name, args string) (string, error) {
	if r.skills == nil {
		return "", fmt.Errorf("skills not loaded")
	}
	return r.skills.Expand(name, args)
}

func (r *Runtime) ListSkills() []skill.Skill {
	if r.skills == nil {
		return nil
	}
	return r.skills.List()
}

func (r *Runtime) SetApprovalHandler(h permission.Handler) {
	r.opts.OnApproval = h
}

func (r *Runtime) SetLSPEventHandler(h lsp.EventHandler) {
	r.lspHandler = h
	if r.lsp != nil {
		r.lsp.SetEventHandler(h)
	}
}

func (r *Runtime) initLSP(workDir string) {
	if r.lsp != nil {
		r.lsp.Close()
	}
	r.lsp = diagnostics.NewCollector(workDir, r.cfg, r.lspHandler)
}

func (r *Runtime) ReloadLSP(cfg *config.Config) {
	r.cfg = cfg
	r.initLSP(r.WorkDir())
}

func (r *Runtime) LSPStatus() string {
	return r.LSPStatusStruct().Text
}

func (r *Runtime) LSPStatusStruct() lsp.Status {
	if r.lsp == nil {
		return lsp.Status{Text: "LSP: not initialized"}
	}
	return r.lsp.Status()
}

func (r *Runtime) MCPStatus(ctx context.Context) mcp.StatusReport {
	return mcp.ProbeStatus(ctx, r.WorkDir())
}

func (r *Runtime) Close() {
	if r.jobs != nil {
		r.jobs.KillAll()
	}
	if r.lsp != nil {
		r.lsp.Close()
		r.lsp = nil
	}
}

func (r *Runtime) SetWorkDir(dir string) {
	r.Registry.SetWorkDir(dir)
	r.initLSP(dir)
}

// SetAutoApprove switches between prompting for approvals and allowing every
// tool call for the rest of the session.
func (r *Runtime) SetAutoApprove(on bool) {
	r.opts.AutoApprove = on
	if on {
		r.opts.OnApproval = permission.AutoHandler()
	} else {
		r.opts.OnApproval = func(req permission.Request) permission.Decision {
			return permission.AllowOnce
		}
	}
}

// AutoApprove reports whether approvals are bypassed.
func (r *Runtime) AutoApprove() bool { return r.opts.AutoApprove }

func (r *Runtime) SetPlanMode(enabled bool) {
	r.planMode = enabled
}

func (r *Runtime) PlanMode() bool {
	return r.planMode
}

func planModeBlockedTool(name string) bool {
	switch {
	case strings.HasPrefix(name, "mcp__"):
		return true
	}
	switch name {
	case "write_file", "edit_file", "search_replace", "apply_patch", "parallel_edit_files",
		"import_patch", "bash", "run_shell", "bash_start",
		"schedule_create", "schedule_update", "schedule_delete":
		return true
	default:
		return false
	}
}

func (r *Runtime) ReloadMCP(ctx context.Context) error {
	reg, err := mcp.Connect(ctx, r.WorkDir())
	if err != nil {
		return err
	}
	r.mcpMu.Lock()
	defer r.mcpMu.Unlock()
	// Reversible swap: on a name conflict the old tool set stays mounted.
	return r.registerMCPTools(reg)
}

type useSkillArgs struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

func (r *Runtime) useSkill(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[useSkillArgs](args, "use_skill")
	if err != nil {
		return "", err
	}
	return r.skills.Expand(a.Name, a.Arguments)
}

type symbolArgs struct {
	Symbol string `json:"symbol"`
}

func (r *Runtime) traceCallers(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[symbolArgs](args, "trace_callers")
	if err != nil {
		return "", err
	}
	return r.graph.TraceCallers(a.Symbol), nil
}

type traceCalleesArgs struct {
	Symbol string `json:"symbol"`
	Depth  int    `json:"depth"`
}

func (r *Runtime) traceCallees(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[traceCalleesArgs](args, "trace_callees")
	if err != nil {
		return "", err
	}
	return r.graph.TraceCallees(a.Symbol, a.Depth), nil
}

type fileDepsArgs struct {
	Path string `json:"path"`
}

func (r *Runtime) fileDeps(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[fileDepsArgs](args, "file_dependencies")
	if err != nil {
		return "", err
	}
	return r.graph.FileDependencies(a.Path), nil
}

func (r *Runtime) findReferences(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[symbolArgs](args, "find_references")
	if err != nil {
		return "", err
	}
	return r.graph.FindReferences(a.Symbol), nil
}

type traceChainArgs struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (r *Runtime) traceChain(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[traceChainArgs](args, "trace_chain")
	if err != nil {
		return "", err
	}
	return r.graph.TraceChain(a.From, a.To), nil
}

func (r *Runtime) blastRadius(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[traceCalleesArgs](args, "blast_radius")
	if err != nil {
		return "", err
	}
	return r.graph.BlastRadius(a.Symbol, a.Depth), nil
}

// modifiesCode reports tools that may change source files (bash can too).
func modifiesCode(name string) bool {
	switch name {
	case "write_file", "edit_file", "search_replace", "apply_patch", "parallel_edit_files",
		"import_patch", "bash", "run_shell", "bash_start",
		"schedule_create", "schedule_update", "schedule_delete":
		return true
	}
	return false
}
