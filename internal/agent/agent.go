package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/hook"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/lsp"
	"github.com/opentmd/opentmd-cli/internal/mcp"
	"github.com/opentmd/opentmd-cli/internal/memory"
	"github.com/opentmd/opentmd-cli/internal/mention"
	"github.com/opentmd/opentmd-cli/internal/pathutil"
	"github.com/opentmd/opentmd-cli/internal/permission"
	"github.com/opentmd/opentmd-cli/internal/project"
	"github.com/opentmd/opentmd-cli/internal/provider"
	"github.com/opentmd/opentmd-cli/internal/rules"
	"github.com/opentmd/opentmd-cli/internal/session"
	"github.com/opentmd/opentmd-cli/internal/telemetry"
	"github.com/opentmd/opentmd-cli/internal/tool"
)

type Options struct {
	WorkDir     string
	Verbose     bool
	AutoApprove bool
	OnApproval  permission.Handler
	// OnAsk answers ask_user tool calls. When nil the tool tells the model no
	// interactive user is available.
	OnAsk tool.AskHandler
}

type Agent struct {
	autoCompactSkipMsgs int

	cfg     *config.Config
	prov    llm.Provider
	session *session.Store
	tools   *tool.Runtime

	effort     atomic.Value // string
	outMu      sync.Mutex
	lastOutput string
	hooks      *hook.Executor
	opts       Options
	usage      *UsageStats
	usageMu    sync.Mutex // guards usage; team sub-agents report concurrently

	steerMu     sync.Mutex
	steerCh     chan string
	steerActive bool

	memoryGlobal  *memory.Store
	memoryProject *memory.Store
	memoryLocal   *memory.Store

	mode atomic.Value // string: ModePlan | ModeAsk | ModeEdits | ModeAuto

	promptMu        sync.Mutex
	promptFragments []PromptFragment

	telemetry *telemetry.Recorder

	toolEvents atomic.Pointer[ToolEventHandler]
}

func New(cfg *config.Config, sess *session.Store, opts Options) (*Agent, error) {
	prov, err := provider.New(cfg)
	if err != nil {
		return nil, err
	}
	workDir := opts.WorkDir
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	rt, err := tool.NewRuntime(workDir, tool.Options{
		AutoApprove: opts.AutoApprove,
		OnApproval:  opts.OnApproval,
		OnAsk:       opts.OnAsk,
		Sessions:    sess,
		Config:      cfg,
	})
	if err != nil {
		return nil, err
	}
	hooks, _ := hook.Load(workDir)
	ag := &Agent{
		cfg:     cfg,
		prov:    prov,
		session: sess,
		tools:   rt,
		hooks:   hooks,
		opts:    opts,
		usage:   &UsageStats{},

		memoryGlobal:  memory.Global(),
		memoryProject: memory.Project(workDir),
		memoryLocal:   memory.Local(workDir),
	}
	if dataDir, err := config.Dir(); err == nil {
		ag.telemetry = telemetry.New(telemetry.Resolve(dataDir, os.Getenv))
	}
	ag.ensureFileHistory()
	ag.registerSubAgent()
	ag.registerSelfTool()
	if opts.AutoApprove {
		ag.mode.Store(ModeAuto)
	} else {
		ag.mode.Store(ModeEdits)
	}
	return ag, nil
}

// SetAskHandler installs the handler used by the ask_user tool.
func (a *Agent) SetAskHandler(h tool.AskHandler) {
	a.opts.OnAsk = h
	a.tools.SetAskHandler(h)
}

// Findings returns the findings reported through report_finding.
func (a *Agent) Findings() []tool.Finding { return a.tools.Findings() }

// FindingsSummary renders the reported findings for display.
func (a *Agent) FindingsSummary() string { return a.tools.FindingsSummary() }

// RepoArchitecture renders a repository overview (languages, manifests, layout).
func (a *Agent) RepoArchitecture(depth int) string { return a.tools.RepoArchitecture(depth) }

func (a *Agent) SetApprovalHandler(h permission.Handler) {
	a.opts.OnApproval = h
	a.tools.SetApprovalHandler(h)
}

// AutoApprove reports whether all tool calls are approved without user prompts.
func (a *Agent) AutoApprove() bool {
	return a.opts.AutoApprove
}

type StreamHandler func(chunk string) error
type StatusHandler func(status string)

// ToolEvent is a structured tool lifecycle notification for IDE front-ends.
// Phase is "start" or "result"; Output/IsError are set on "result" only.
type ToolEvent struct {
	Phase     string
	ID        string
	Name      string
	Arguments string
	Output    string
	IsError   bool
}

type ToolEventHandler func(ToolEvent)

// SetToolEventHandler installs (or, with nil, removes) the structured tool
// event sink. Events are emitted from the turn goroutine in call order.
func (a *Agent) SetToolEventHandler(h ToolEventHandler) {
	if h == nil {
		a.toolEvents.Store(nil)
		return
	}
	a.toolEvents.Store(&h)
}

func (a *Agent) emitToolEvent(ev ToolEvent) {
	if h := a.toolEvents.Load(); h != nil {
		(*h)(ev)
	}
}

func (a *Agent) Chat(ctx context.Context, userInput string, onChunk StreamHandler) (string, error) {
	return a.ChatWithStatus(ctx, userInput, onChunk, nil)
}

func (a *Agent) ChatWithStatus(ctx context.Context, userInput string, onChunk StreamHandler, onStatus StatusHandler) (string, error) {
	res, err := a.ChatTurn(ctx, userInput, onChunk, onStatus)
	return res.Content, err
}

// ChatTurn runs one user turn and reports an explicit StopReason. Callers that
// need the terminal state (headless, daemon, TUI) should use this instead of
// ChatWithStatus.
func (a *Agent) ChatTurn(ctx context.Context, userInput string, onChunk StreamHandler, onStatus StatusHandler) (TurnResult, error) {
	userInput = strings.TrimSpace(userInput)
	if userInput == "" {
		return TurnResult{StopReason: StopReasonComplete}, nil
	}

	if a.hooks != nil {
		var ok bool
		userInput, ok = a.hooks.RunUserPrompt(ctx, userInput)
		if !ok {
			err := fmt.Errorf("prompt blocked by hook")
			return TurnResult{StopReason: StopReasonBlocked, Err: err}, err
		}
	}

	a.maybeAutoCompact(ctx, onStatus)

	history := a.session.ProviderMessages()
	messages := append([]llm.Message{}, history...)
	modelInput := userInput
	if ex := mention.Expand(a.WorkDir(), userInput); len(ex.Included) > 0 || len(ex.Skipped) > 0 {
		modelInput = ex.Text
		if onStatus != nil {
			if len(ex.Included) > 0 {
				onStatus("▸ 已引用: " + strings.Join(ex.Included, ", "))
			}
			if len(ex.Skipped) > 0 {
				onStatus("▸ 未引用: " + strings.Join(ex.Skipped, "; "))
			}
		}
	}
	messages = append(messages, llm.Message{Role: llm.RoleUser, Content: modelInput})

	a.beginSteer()
	defer a.endSteer()
	a.tools.BeginTurn(a.session.TurnCount())
	res := a.runLoop(ctx, messages, onChunk, onStatus)
	a.recordTelemetry(res)
	if res.Err != nil {
		return res, res.Err
	}

	if err := a.session.AddMessage(llm.RoleUser, userInput); err != nil {
		err = fmt.Errorf("save user message: %w", err)
		res.StopReason = StopReasonSessionError
		res.Err = err
		return res, err
	}
	for _, steer := range res.Steered {
		if err := a.session.AddMessage(llm.RoleUser, steer); err != nil {
			err = fmt.Errorf("save steered message: %w", err)
			res.StopReason = StopReasonSessionError
			res.Err = err
			return res, err
		}
	}
	if err := a.session.AddMessage(llm.RoleAssistant, res.Content); err != nil {
		err = fmt.Errorf("save assistant message: %w", err)
		res.StopReason = StopReasonSessionError
		res.Err = err
		return res, err
	}
	return res, nil
}

func (a *Agent) runLoop(ctx context.Context, messages []llm.Message, onChunk StreamHandler, onStatus StatusHandler) TurnResult {
	memoryPrompt := a.memoryPrompt()
	workDir := a.tools.WorkDir()
	system := buildSystemPrompt(a.promptInputs(workDir, memoryPrompt), a.promptFragmentSnapshot())
	full := append([]llm.Message{{Role: llm.RoleSystem, Content: system}}, messages...)
	budget := newStepBudget(a.cfg.Agent.MaxIterations)

	guard := newLoopGuardN(a.cfg.Agent.RepeatStopRounds)
	var steered []string
	stopActive := false

	for i := 0; !budget.exhausted(i); i++ {
		if err := ctx.Err(); err != nil {
			return TurnResult{StopReason: StopReasonCanceled, Err: err, Steered: steered}
		}

		// Fold any messages the user sent while the turn was running into the
		// conversation at the round boundary (steer).
		for _, msg := range a.takeSteer() {
			full = append(full, llm.Message{Role: llm.RoleUser, Content: msg})
			steered = append(steered, msg)
		}

		resp, err := a.completeTurn(ctx, full, onChunk)
		if err != nil {
			reason := StopReasonProviderError
			if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				reason = StopReasonCanceled
			}
			return TurnResult{StopReason: reason, Err: err, Steered: steered}
		}
		a.addUsage(resp.Usage)

		if len(resp.ToolCalls) > 0 {
			full = append(full, llm.Message{
				Role:      llm.RoleAssistant,
				Content:   resp.Content,
				ToolCalls: resp.ToolCalls,
			})
			full = a.executeToolCalls(ctx, full, resp.ToolCalls, guard, budget, onStatus)
			continue
		}

		if reason, block := a.hooks.RunStop(ctx, hook.Stop, resp.Content, stopActive); block {
			stopActive = true
			full = append(full,
				llm.Message{Role: llm.RoleAssistant, Content: resp.Content},
				llm.Message{Role: llm.RoleUser, Content: "[Stop hook] " + reason},
			)
			continue
		}
		return TurnResult{Content: resp.Content, StopReason: StopReasonComplete, Steered: steered}
	}
	err := fmt.Errorf("agent exceeded max iterations (%d)；可在 config.toml 的 [agent] max_iterations 调大（0 = 不限），或设置 OPENTMD_TURN_MAX_ROUNDS", budget.limit())
	return TurnResult{StopReason: StopReasonMaxIterations, Err: err, Steered: steered}
}

func (a *Agent) completeTurn(ctx context.Context, messages []llm.Message, onChunk StreamHandler) (*llm.ChatResponse, error) {
	sessionID := ""
	if a.session != nil {
		if cur := a.session.Current(); cur != nil {
			sessionID = cur.ID
		}
	}
	req := llm.ChatRequest{
		Model:     a.cfg.Default.Model,
		Messages:  messages,
		Tools:     a.tools.Definitions(),
		SessionID: sessionID,

		ReasoningEffort: a.Effort(),
	}
	if onChunk != nil && a.cfg.TUI.Stream {
		ch, err := a.prov.Chat(ctx, req)
		if err != nil {
			return nil, err
		}
		return llm.CollectStream(ch, func(chunk string) error {
			return onChunk(chunk)
		})
	}
	return a.prov.Complete(ctx, req)
}

func (a *Agent) ChatToWriter(ctx context.Context, userInput string, w io.Writer) (string, error) {
	return a.Chat(ctx, userInput, func(chunk string) error {
		_, err := io.WriteString(w, chunk)
		return err
	})
}

func (a *Agent) Reload(cfg *config.Config) error {
	prov, err := provider.New(cfg)
	if err != nil {
		return err
	}
	a.cfg = cfg
	a.prov = prov
	a.tools.ReloadLSP(cfg)
	return nil
}

func (a *Agent) SetLSPEventHandler(h lsp.EventHandler) {
	a.tools.SetLSPEventHandler(h)
}

func (a *Agent) Shutdown() {
	if a.tools != nil {
		a.tools.Close()
	}
}

func (a *Agent) ReloadMCP(ctx context.Context) error {
	return a.tools.ReloadMCP(ctx)
}

func (a *Agent) ReloadLSP() {
	a.tools.ReloadLSP(a.cfg)
}

func (a *Agent) LSPStatus() string {
	return a.tools.LSPStatus()
}

func (a *Agent) LSPStatusStruct() lsp.Status {
	return a.tools.LSPStatusStruct()
}

func (a *Agent) MCPStatus(ctx context.Context) mcp.StatusReport {
	return a.tools.MCPStatus(ctx)
}

func (a *Agent) ExpandSkill(name, args string) (string, error) {
	return a.tools.ExpandSkill(name, args)
}

// ListRules returns the rules injected into the system prompt.
func (a *Agent) ListRules() []rules.Rule {
	return rules.Load(a.tools.WorkDir())
}

func (a *Agent) ListSkills() []string {
	var names []string
	for _, s := range a.tools.ListSkills() {
		if s.UserInvoke {
			names = append(names, s.Name)
		}
	}
	return names
}

// ToolSummaries lists "name - first line of description" for every registered tool.
func (a *Agent) ToolSummaries() []string {
	var out []string
	for _, d := range a.tools.Definitions() {
		desc := strings.SplitN(d.Description, "\n", 2)[0]
		if len(desc) > 80 {
			desc = desc[:80] + "…"
		}
		out = append(out, d.Name+" - "+desc)
	}
	sort.Strings(out)
	return out
}

// Effort returns the session reasoning effort ("" = provider default).
func (a *Agent) Effort() string {
	s, _ := a.effort.Load().(string)
	return s
}

// SetEffort accepts low, medium, high, or off/default/"" to clear.
func (a *Agent) SetEffort(level string) error {
	level = strings.ToLower(strings.TrimSpace(level))
	switch level {
	case "off", "default", "none":
		level = ""
	case "", "low", "medium", "high":
	default:
		return fmt.Errorf("unknown effort %q (low|medium|high|off)", level)
	}
	a.effort.Store(level)
	return nil
}

func (a *Agent) recordToolOutput(status, result string) {
	a.outMu.Lock()
	a.lastOutput = strings.TrimSpace(status) + "\n" + result
	a.outMu.Unlock()
}

// LastToolOutput returns the most recent tool call (e.g. a shell command) and its full output.
func (a *Agent) LastToolOutput() string {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	return a.lastOutput
}

func (a *Agent) RenameSession(title string) error { return a.session.Rename(title) }

func (a *Agent) ForkSession() error {
	if err := a.session.Fork(); err != nil {
		return err
	}
	// The fork has a new session id and a fresh file-history namespace.
	a.ensureFileHistory()
	return nil
}

func (a *Agent) HookSummary() []string { return a.hooks.Summary() }

func (a *Agent) TodoSummary() string { return a.tools.TodoSummary() }

func (a *Agent) SetWorkDir(dir string) error {
	abs, err := pathutil.Resolve(a.tools.WorkDir(), dir)
	if err != nil {
		return fmt.Errorf("resolve work dir: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("work dir: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory: %s", abs)
	}
	if err := project.InitWorkspace(abs, a.cfg); err != nil {
		return err
	}
	a.tools.SetWorkDir(abs)
	a.memoryProject = memory.Project(abs)
	a.memoryLocal = memory.Local(abs)
	a.hooks, _ = hook.Load(abs)
	return os.Chdir(abs)
}

func (a *Agent) WorkDir() string         { return a.tools.WorkDir() }
func (a *Agent) Config() *config.Config  { return a.cfg }
func (a *Agent) Session() *session.Store { return a.session }
func (a *Agent) SetPlanMode(enabled bool) {
	a.tools.SetPlanMode(enabled)
	if enabled {
		a.mode.Store(ModePlan)
	} else {
		a.mode.Store(ModeEdits)
	}
}
func (a *Agent) PlanMode() bool {
	return a.tools.PlanMode()
}
func (a *Agent) ClearSession() error {
	a.ResetUsage()
	if err := a.session.Clear(); err != nil {
		return err
	}
	a.ensureFileHistory()
	return nil
}

func (a *Agent) LoadSession(id string) error {
	if err := a.session.Load(id); err != nil {
		return err
	}
	a.ensureFileHistory()
	return nil
}
func (a *Agent) ListSessions() ([]session.Session, error) { return a.session.List() }
func (a *Agent) UndoLastTurn() ([]string, error) {
	return a.tools.UndoLastTurn()
}

// TurnCount returns the number of completed real user turns in the session.
func (a *Agent) TurnCount() int { return a.session.TurnCount() }

// RewindTurns rolls back the last n conversation turns together with the file
// changes made during them. Files are restored first; if that fails the
// conversation is left untouched.
func (a *Agent) RewindTurns(n int) (files []string, removed []session.Message, err error) {
	total := a.session.TurnCount()
	if n < 1 {
		return nil, nil, fmt.Errorf("rewind count must be at least 1")
	}
	if n > total {
		return nil, nil, fmt.Errorf("rewind %d turn(s): only %d available", n, total)
	}
	cut := total - n
	restored, err := a.tools.UndoTurnsFrom(cut)
	if err != nil {
		return restored, nil, fmt.Errorf("restore files: %w", err)
	}
	removed, err = a.session.RewindToTurn(cut)
	if err != nil {
		return restored, nil, fmt.Errorf("rewind conversation: %w", err)
	}
	return restored, removed, nil
}

func (a *Agent) ensureFileHistory() {
	if s := a.session.Current(); s != nil {
		_ = a.tools.InitFileHistory(s.ID)
	}
}

func (a *Agent) NewSession() error {
	if err := a.session.New(); err != nil {
		return err
	}
	a.ensureFileHistory()
	return nil
}

// memoryPrompt returns merged memory entries as a system-prompt block.
func (a *Agent) memoryPrompt() string {
	return memory.MergedForPromptWithLocal(a.memoryGlobal, a.memoryProject, a.memoryLocal, a.projectName())
}

// Remember appends an entry to the appropriate memory store.
func (a *Agent) Remember(scope, content string) error {
	content = strings.TrimSpace(content)
	if content == "" {
		return fmt.Errorf("memory content is empty")
	}
	switch scope {
	case "global":
		return a.memoryGlobal.Append(content)
	case "project":
		return a.memoryProject.Append(content)
	case "local":
		return a.memoryLocal.Append(content)
	default:
		// Default to global
		return a.memoryGlobal.Append(content)
	}
}

// Forget removes entries matching the keyword from the given scope.
func (a *Agent) Forget(scope, keyword string) ([]string, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("keyword is empty")
	}
	switch scope {
	case "project":
		return a.memoryProject.RemoveMatching(keyword)
	case "local":
		return a.memoryLocal.RemoveMatching(keyword)
	default:
		return a.memoryGlobal.RemoveMatching(keyword)
	}
}

// MemoryList returns all memory entries for the given scope.
func (a *Agent) MemoryList(scope string) []string {
	switch scope {
	case "project":
		return a.memoryProject.Load()
	case "local":
		return a.memoryLocal.Load()
	case "all":
		global := a.memoryGlobal.Load()
		project := a.memoryProject.Load()
		local := a.memoryLocal.Load()
		all := make([]string, 0, len(global)+len(project)+len(local)+3)
		if len(local) > 0 {
			all = append(all, "── Local ──")
			all = append(all, local...)
		}
		if len(project) > 0 {
			all = append(all, "── Project ──")
			all = append(all, project...)
		}
		if len(global) > 0 {
			all = append(all, "── Global ──")
			all = append(all, global...)
		}
		return all
	default:
		return a.memoryGlobal.Load()
	}
}

func (a *Agent) projectName() string {
	wd := a.WorkDir()
	return filepath.Base(wd)
}
