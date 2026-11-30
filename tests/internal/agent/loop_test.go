package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/compaction"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/hook"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/memory"
	"github.com/opentmd/opentmd-cli/internal/permission"
	"github.com/opentmd/opentmd-cli/internal/session"
	"github.com/opentmd/opentmd-cli/internal/tool"
)

// turnStep answers one Complete call.
type turnStep func(req llm.ChatRequest) (*llm.ChatResponse, error)

// turnProvider is a thread-safe fake llm.Provider for the agent loop. Complete
// pops steps in order (then uses fallback); Chat streams the fixed chunks.
type turnProvider struct {
	mu       sync.Mutex
	steps    []turnStep
	fallback turnStep
	stream   []llm.StreamChunk
	reqs     []llm.ChatRequest
	chats    int
}

func (p *turnProvider) Complete(_ context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	step := p.fallback
	if len(p.steps) > 0 {
		step = p.steps[0]
		p.steps = p.steps[1:]
	}
	p.mu.Unlock()
	if step == nil {
		return nil, errors.New("turnProvider: unexpected Complete call")
	}
	return step(req)
}

func (p *turnProvider) Chat(_ context.Context, req llm.ChatRequest) (<-chan llm.StreamChunk, error) {
	p.mu.Lock()
	p.chats++
	p.reqs = append(p.reqs, req)
	chunks := append([]llm.StreamChunk(nil), p.stream...)
	p.mu.Unlock()
	ch := make(chan llm.StreamChunk, len(chunks))
	for _, c := range chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

func (p *turnProvider) requests() []llm.ChatRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]llm.ChatRequest(nil), p.reqs...)
}

func replyStep(content string) turnStep {
	return func(llm.ChatRequest) (*llm.ChatResponse, error) {
		return &llm.ChatResponse{Content: content}, nil
	}
}

func toolStep(calls ...llm.ToolCall) turnStep {
	return func(llm.ChatRequest) (*llm.ChatResponse, error) {
		return &llm.ChatResponse{ToolCalls: calls}, nil
	}
}

// newLoopAgent builds an Agent around a real tool runtime and an in-memory
// session, with HOME pointed at a temp dir so nothing touches ~/.opentmd.
func newLoopAgent(t *testing.T, prov llm.Provider) (*Agent, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENTMD_TURN_MAX_ROUNDS", "")
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Session.Persist = false
	cfg.TUI.Stream = false

	rt, err := tool.NewRuntime(dir, tool.Options{Config: cfg, OnApproval: permission.AutoHandler()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	sess, err := session.NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{
		cfg:           cfg,
		prov:          prov,
		session:       sess,
		tools:         rt,
		usage:         &UsageStats{},
		memoryGlobal:  memory.Global(),
		memoryProject: memory.Project(dir),
		memoryLocal:   memory.Local(dir),
	}
	a.mode.Store(ModeEdits)
	a.ensureFileHistory()
	return a, dir
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasMessage(msgs []llm.Message, role llm.Role, content string) bool {
	for _, m := range msgs {
		if m.Role == role && m.Content == content {
			return true
		}
	}
	return false
}

func TestChatTurnRunsToolLoopAndPersists(t *testing.T) {
	prov := &turnProvider{}
	a, dir := newLoopAgent(t, prov)
	mustWrite(t, filepath.Join(dir, "notes.txt"), "hello-agent\n")
	if err := a.SetEffort("low"); err != nil {
		t.Fatal(err)
	}
	prov.steps = []turnStep{
		func(llm.ChatRequest) (*llm.ChatResponse, error) {
			return &llm.ChatResponse{
				ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file", Arguments: `{"path":"notes.txt"}`}},
				Usage:     llm.Usage{PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3},
			}, nil
		},
		func(llm.ChatRequest) (*llm.ChatResponse, error) {
			return &llm.ChatResponse{Content: "all done", Usage: llm.Usage{PromptTokens: 4, CompletionTokens: 1, TotalTokens: 5}}, nil
		},
	}

	var statuses []string
	res, err := a.ChatTurn(context.Background(), "  read notes  ", nil, func(s string) { statuses = append(statuses, s) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "all done" || res.StopReason != StopReasonComplete || res.Err != nil {
		t.Fatalf("result = %+v", res)
	}

	reqs := prov.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	first := reqs[0]
	if first.Messages[0].Role != llm.RoleSystem || !strings.Contains(first.Messages[0].Content, "Working directory: "+dir) {
		t.Fatalf("system prompt = %+v", first.Messages[0])
	}
	if last := first.Messages[len(first.Messages)-1]; last.Role != llm.RoleUser || last.Content != "read notes" {
		t.Fatalf("user message = %+v", last)
	}
	if first.ReasoningEffort != "low" || first.SessionID != a.session.Current().ID || first.Model != a.cfg.Default.Model {
		t.Fatalf("request meta: effort=%q session=%q model=%q", first.ReasoningEffort, first.SessionID, first.Model)
	}
	if len(first.Tools) == 0 {
		t.Fatal("tools should be offered to the model")
	}

	var toolMsg, asstMsg *llm.Message
	for i := range reqs[1].Messages {
		m := &reqs[1].Messages[i]
		if m.Role == llm.RoleTool && m.ToolCallID == "c1" {
			toolMsg = m
		}
		if m.Role == llm.RoleAssistant && len(m.ToolCalls) == 1 {
			asstMsg = m
		}
	}
	if toolMsg == nil || !strings.Contains(toolMsg.Content, "hello-agent") {
		t.Fatalf("tool result not fed back: %+v", reqs[1].Messages)
	}
	if asstMsg == nil {
		t.Fatal("assistant tool-call message missing from second request")
	}

	if len(statuses) != 1 || !strings.HasPrefix(statuses[0], "▸ Reading read_file(") {
		t.Fatalf("statuses = %q", statuses)
	}
	if out := a.LastToolOutput(); !strings.HasPrefix(out, "▸ Reading read_file(") || !strings.Contains(out, "hello-agent") {
		t.Fatalf("last tool output = %q", out)
	}
	if got := a.Usage(); got != (UsageStats{PromptTokens: 6, CompletionTokens: 2, TotalTokens: 8}) {
		t.Fatalf("usage = %+v", got)
	}

	msgs := a.session.Current().Messages
	if len(msgs) != 2 || msgs[0].Role != llm.RoleUser || msgs[0].Content != "read notes" ||
		msgs[1].Role != llm.RoleAssistant || msgs[1].Content != "all done" {
		t.Fatalf("persisted = %+v", msgs)
	}
	if a.TurnCount() != 1 {
		t.Fatalf("turn count = %d", a.TurnCount())
	}
}

func TestChatTurnUsesHistoryOnNextTurn(t *testing.T) {
	prov := &turnProvider{steps: []turnStep{replyStep("one"), replyStep("two")}}
	a, _ := newLoopAgent(t, prov)
	if _, err := a.Chat(context.Background(), "first", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Chat(context.Background(), "second", nil); err != nil {
		t.Fatal(err)
	}
	second := prov.requests()[1].Messages
	if !hasMessage(second, llm.RoleUser, "first") || !hasMessage(second, llm.RoleAssistant, "one") ||
		!hasMessage(second, llm.RoleUser, "second") {
		t.Fatalf("history not replayed: %+v", second)
	}
}

func TestChatTurnStreamsWhenEnabled(t *testing.T) {
	prov := &turnProvider{stream: []llm.StreamChunk{
		{Content: "Hel"},
		{Content: "lo"},
		{Usage: llm.Usage{PromptTokens: 3, CompletionTokens: 1, TotalTokens: 4}},
		{Done: true},
	}}
	a, _ := newLoopAgent(t, prov)
	a.cfg.TUI.Stream = true

	var buf bytes.Buffer
	out, err := a.ChatToWriter(context.Background(), "hi", &buf)
	if err != nil {
		t.Fatal(err)
	}
	if out != "Hello" || buf.String() != "Hello" {
		t.Fatalf("out=%q buf=%q", out, buf.String())
	}
	if prov.chats != 1 || a.Usage().TotalTokens != 4 {
		t.Fatalf("chats=%d usage=%+v", prov.chats, a.Usage())
	}

	// A failing sink aborts the turn and nothing new is persisted.
	sinkErr := errors.New("sink closed")
	res, err := a.ChatTurn(context.Background(), "again", func(string) error { return sinkErr }, nil)
	if !errors.Is(err, sinkErr) || res.StopReason != StopReasonProviderError {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if n := len(a.session.Current().Messages); n != 2 {
		t.Fatalf("persisted messages = %d, want 2", n)
	}
}

func TestChatTurnStopReasonsOnFailure(t *testing.T) {
	tests := []struct {
		name string
		step turnStep
		want StopReason
	}{
		{"provider error", func(llm.ChatRequest) (*llm.ChatResponse, error) {
			return nil, &llm.ProviderError{Code: llm.CodeAuthFailed, HTTPStatus: 401}
		}, StopReasonProviderError},
		{"deadline", func(llm.ChatRequest) (*llm.ChatResponse, error) {
			return nil, fmt.Errorf("stream: %w", context.DeadlineExceeded)
		}, StopReasonCanceled},
		{"canceled", func(llm.ChatRequest) (*llm.ChatResponse, error) {
			return nil, fmt.Errorf("stream: %w", context.Canceled)
		}, StopReasonCanceled},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prov := &turnProvider{steps: []turnStep{tc.step}}
			a, _ := newLoopAgent(t, prov)
			res, err := a.ChatTurn(context.Background(), "go", nil, nil)
			if err == nil || res.StopReason != tc.want || res.Err != err {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			if n := len(a.session.Current().Messages); n != 0 {
				t.Fatalf("failed turn must not be persisted, got %d messages", n)
			}
		})
	}
}

func TestChatTurnCanceledContextSkipsProvider(t *testing.T) {
	prov := &turnProvider{}
	a, _ := newLoopAgent(t, prov)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := a.ChatTurn(ctx, "go", nil, nil)
	if !errors.Is(err, context.Canceled) || res.StopReason != StopReasonCanceled {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if n := len(prov.requests()); n != 0 {
		t.Fatalf("provider called %d times", n)
	}
}

func TestChatTurnMaxIterations(t *testing.T) {
	prov := &turnProvider{}
	a, dir := newLoopAgent(t, prov)
	mustWrite(t, filepath.Join(dir, "notes.txt"), "x\n")
	a.cfg.Agent.MaxIterations = 2
	prov.fallback = toolStep(llm.ToolCall{ID: "r", Name: "read_file", Arguments: `{"path":"notes.txt"}`})

	res, err := a.ChatTurn(context.Background(), "loop forever", nil, nil)
	if err == nil || res.StopReason != StopReasonMaxIterations || !strings.Contains(err.Error(), "max iterations (2)") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if n := len(prov.requests()); n != 2 {
		t.Fatalf("provider calls = %d, want 2", n)
	}
	if n := len(a.session.Current().Messages); n != 0 {
		t.Fatalf("persisted %d messages", n)
	}
}

func TestChatTurnFoldsSteeredMessages(t *testing.T) {
	prov := &turnProvider{}
	a, dir := newLoopAgent(t, prov)
	mustWrite(t, filepath.Join(dir, "notes.txt"), "x\n")
	prov.steps = []turnStep{
		func(llm.ChatRequest) (*llm.ChatResponse, error) {
			if !a.Steer("also check b") {
				return nil, errors.New("steer rejected during active turn")
			}
			return &llm.ChatResponse{ToolCalls: []llm.ToolCall{{ID: "r", Name: "read_file", Arguments: `{"path":"notes.txt"}`}}}, nil
		},
		func(req llm.ChatRequest) (*llm.ChatResponse, error) {
			if !hasMessage(req.Messages, llm.RoleUser, "also check b") {
				return nil, errors.New("steered message missing from next request")
			}
			return &llm.ChatResponse{Content: "ok"}, nil
		},
	}
	res, err := a.ChatTurn(context.Background(), "start", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Steered) != 1 || res.Steered[0] != "also check b" {
		t.Fatalf("steered = %v", res.Steered)
	}
	msgs := a.session.Current().Messages
	if len(msgs) != 3 || msgs[0].Content != "start" || msgs[1].Content != "also check b" || msgs[2].Content != "ok" {
		t.Fatalf("persisted = %+v", msgs)
	}
	if a.Steer("late") {
		t.Fatal("Steer must be rejected after the turn ends")
	}
}

func TestExecuteToolCallsSequentialPath(t *testing.T) {
	a, dir := newLoopAgent(t, &turnProvider{})
	guard := newLoopGuardN(2)
	budget := newStepBudget(10)
	var statuses []string
	onStatus := func(s string) { statuses = append(statuses, s) }

	calls := []llm.ToolCall{
		{ID: "w", Name: "write_file", Arguments: `{"path":"out.txt","content":"data"}`},
		{ID: "u", Name: "nope_tool", Arguments: `{}`},
	}
	full := a.executeToolCalls(context.Background(), nil, calls, guard, budget, onStatus)
	if len(full) != 2 {
		t.Fatalf("messages = %+v", full)
	}
	if full[0].Role != llm.RoleTool || full[0].ToolCallID != "w" || !strings.Contains(full[0].Content, "out.txt") {
		t.Fatalf("write result = %+v", full[0])
	}
	if data, err := os.ReadFile(filepath.Join(dir, "out.txt")); err != nil || string(data) != "data" {
		t.Fatalf("file = %q, %v", data, err)
	}
	if full[1].ToolCallID != "u" || !strings.HasPrefix(full[1].Content, "error:") || !strings.Contains(full[1].Content, "nope_tool") {
		t.Fatalf("unknown tool result = %+v", full[1])
	}
	if got := budget.limit(); got != 10+stepsPerEditedFile {
		t.Fatalf("budget = %d, successful write should extend it", got)
	}
	if len(statuses) != 2 || !strings.HasPrefix(statuses[0], "▸ Editing write_file(") || statuses[1] != "▸ nope_tool({})" {
		t.Fatalf("statuses = %q", statuses)
	}

	read := llm.ToolCall{ID: "r", Name: "read_file", Arguments: `{"path":"out.txt"}`}
	full = a.executeToolCalls(context.Background(), nil, []llm.ToolCall{read}, guard, budget, nil)
	if !strings.Contains(full[0].Content, "data") {
		t.Fatalf("read = %q", full[0].Content)
	}
	// Same arguments again with hard stop 2: blocked without running.
	full = a.executeToolCalls(context.Background(), nil, []llm.ToolCall{read}, guard, budget, nil)
	if !strings.HasPrefix(full[0].Content, "[Loop guard]") {
		t.Fatalf("expected loop guard, got %q", full[0].Content)
	}
	if !strings.Contains(a.LastToolOutput(), "[Loop guard]") {
		t.Fatalf("last output = %q", a.LastToolOutput())
	}
}

func TestExecuteToolCallsReadBatchKeepsOrder(t *testing.T) {
	a, dir := newLoopAgent(t, &turnProvider{})
	mustWrite(t, filepath.Join(dir, "a.txt"), "alpha-content\n")
	mustWrite(t, filepath.Join(dir, "b.txt"), "beta-content\n")

	calls := []llm.ToolCall{
		{ID: "a", Name: "read_file", Arguments: `{"path":"a.txt"}`},
		{ID: "m", Name: "read_file", Arguments: `{"path":"missing.txt"}`},
		{ID: "b", Name: "read_file", Arguments: `{"path":"b.txt"}`},
	}
	if !parallelBatch(a.tools, calls) {
		t.Log("reads not parallel-safe in this runtime; sequential path exercised instead")
	}
	guard := newLoopGuardN(2)
	guard.record("read_file", `{ "path" : "b.txt" }`, "earlier", true) // normalised key matches
	budget := newStepBudget(0)
	var mu sync.Mutex
	var statuses []string
	prefix := []llm.Message{{Role: llm.RoleUser, Content: "look"}}

	full := a.executeToolCalls(context.Background(), prefix, calls, guard, budget, func(s string) {
		mu.Lock()
		statuses = append(statuses, s)
		mu.Unlock()
	})
	if len(full) != 4 || full[0].Content != "look" {
		t.Fatalf("messages = %+v", full)
	}
	if full[1].ToolCallID != "a" || !strings.Contains(full[1].Content, "alpha-content") {
		t.Fatalf("a = %+v", full[1])
	}
	if full[2].ToolCallID != "m" || !strings.HasPrefix(full[2].Content, "error:") {
		t.Fatalf("missing = %+v", full[2])
	}
	if full[3].ToolCallID != "b" || !strings.HasPrefix(full[3].Content, "[Loop guard]") {
		t.Fatalf("b = %+v", full[3])
	}
	if len(statuses) != 3 {
		t.Fatalf("statuses = %q", statuses)
	}
	if budget.limit() != 0 {
		t.Fatal("reads must not change an unbounded budget")
	}
}

func seedConversation(t *testing.T, a *Agent, n, size int) {
	t.Helper()
	for i := 0; i < n; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		if err := a.session.AddMessage(role, fmt.Sprintf("m%d ", i)+strings.Repeat("x", size)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompactShortSessionIsNoop(t *testing.T) {
	prov := &turnProvider{}
	a, _ := newLoopAgent(t, prov)
	noop := compaction.FormatOutcome(compaction.Outcome{})

	out, err := a.Compact(context.Background(), "")
	if err != nil || out != noop {
		t.Fatalf("empty: %q %v", out, err)
	}
	seedConversation(t, a, 3, 10)
	out, err = a.Compact(context.Background(), "")
	if err != nil || out != noop {
		t.Fatalf("short: %q %v", out, err)
	}
	if len(prov.requests()) != 0 {
		t.Fatal("short sessions must not call the provider")
	}
}

func TestCompactWithProviderSummary(t *testing.T) {
	prov := &turnProvider{}
	a, _ := newLoopAgent(t, prov)
	seedConversation(t, a, 10, 3000)
	firstUser := a.session.Current().Messages[0].Content
	prov.steps = []turnStep{func(req llm.ChatRequest) (*llm.ChatResponse, error) {
		if len(req.Messages) != 2 || !strings.Contains(req.Messages[1].Content, "auth refactor") {
			return nil, errors.New("focus missing from summarize prompt")
		}
		return &llm.ChatResponse{Content: "short summary"}, nil
	}}

	var statuses []string
	out, err := a.CompactWithStatus(context.Background(), "auth refactor", func(s string) { statuses = append(statuses, s) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "已压缩") || !strings.Contains(out, "合并 3 条消息") {
		t.Fatalf("outcome = %q", out)
	}
	if len(statuses) != 1 || !strings.Contains(statuses[0], "Compacting") {
		t.Fatalf("statuses = %q", statuses)
	}
	msgs := a.session.Current().Messages
	if len(msgs) != 8 {
		t.Fatalf("messages after compaction = %d, want 8", len(msgs))
	}
	if !msgs[0].Summary || msgs[0].Content != compaction.SummaryPrefix+"short summary" {
		t.Fatalf("summary message = %+v", msgs[0])
	}
	if msgs[1].Content != firstUser {
		t.Fatal("first user message should stay pinned after the summary")
	}
	if a.TurnCount() != 4 {
		t.Fatalf("turn count = %d, want 4 (pinned + 3 kept)", a.TurnCount())
	}
}

func TestCompactFallsBackToMechanicalSummary(t *testing.T) {
	prov := &turnProvider{steps: []turnStep{func(llm.ChatRequest) (*llm.ChatResponse, error) {
		return nil, errors.New("provider down")
	}}}
	a, _ := newLoopAgent(t, prov)
	seedConversation(t, a, 10, 3000)

	out, err := a.Compact(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "已压缩") {
		t.Fatalf("outcome = %q", out)
	}
	summary := a.session.Current().Messages[0]
	if !summary.Summary || !strings.Contains(summary.Content, "assistant: m1 ") {
		t.Fatalf("mechanical summary = %.120q", summary.Content)
	}
}

// TestRewindTurnsRewindsConversation checks that RewindTurns rolls back both
// the conversation and files written through the tool loop. Regression: the
// Runtime used to embed a copy of the Registry, so built-in write handlers
// never saw the file-history hook.
func TestRewindTurnsRewindsConversation(t *testing.T) {
	prov := &turnProvider{steps: []turnStep{
		toolStep(llm.ToolCall{ID: "w", Name: "write_file", Arguments: `{"path":"new.txt","content":"v1"}`}),
		replyStep("created"),
	}}
	a, dir := newLoopAgent(t, prov)

	if _, _, err := a.RewindTurns(0); err == nil || !strings.Contains(err.Error(), "at least 1") {
		t.Fatalf("n=0 err = %v", err)
	}
	if _, _, err := a.RewindTurns(1); err == nil || !strings.Contains(err.Error(), "only 0 available") {
		t.Fatalf("empty err = %v", err)
	}

	if _, err := a.Chat(context.Background(), "create new.txt", nil); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "new.txt")
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("file not created: %v", err)
	}

	files, removed, err := a.RewindTurns(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 || removed[0].Content != "create new.txt" || removed[1].Content != "created" {
		t.Fatalf("removed = %+v", removed)
	}
	if a.TurnCount() != 0 || len(a.session.Current().Messages) != 0 {
		t.Fatalf("turn count = %d, messages = %d", a.TurnCount(), len(a.session.Current().Messages))
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("%s should be removed by rewind (restored=%v, stat err=%v)", target, files, err)
	}
}

func TestRunIsolatedExhaustsRoundsAndBlocksTools(t *testing.T) {
	prov := &turnProvider{}
	a, dir := newLoopAgent(t, prov)
	a.registerSubAgent()
	prov.fallback = func(req llm.ChatRequest) (*llm.ChatResponse, error) {
		if len(req.Tools) == 0 {
			return &llm.ChatResponse{Content: "  partial report  "}, nil
		}
		return &llm.ChatResponse{ToolCalls: []llm.ToolCall{
			{ID: "w", Name: "write_file", Arguments: `{"path":"evil.txt","content":"x"}`},
			{ID: "t", Name: "task", Arguments: `{"prompt":"recurse"}`},
		}}, nil
	}

	out, err := a.runIsolated(context.Background(), "investigate", subAgentSystem, "m", nil)
	if err != nil || out != "partial report" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	reqs := prov.requests()
	if len(reqs) != subAgentMaxRounds+1 {
		t.Fatalf("requests = %d, want %d", len(reqs), subAgentMaxRounds+1)
	}
	for _, d := range reqs[0].Tools {
		if d.Name == "task" || d.Name == "write_file" {
			t.Fatalf("read-only sub-agent offered %s", d.Name)
		}
	}
	if !hasMessage(reqs[1].Messages, llm.RoleTool, "error: tool not available to sub-agents") {
		t.Fatalf("blocked tool result missing: %+v", reqs[1].Messages)
	}
	final := reqs[len(reqs)-1].Messages
	if last := final[len(final)-1]; last.Role != llm.RoleUser || !strings.Contains(last.Content, "Tool budget exhausted") {
		t.Fatalf("final prompt = %+v", last)
	}
	if !strings.Contains(reqs[0].Messages[0].Content, "Working directory: "+dir) {
		t.Fatalf("system = %q", reqs[0].Messages[0].Content)
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
		t.Fatal("sub-agent must not write files")
	}
}

func TestRunSubAgentErrors(t *testing.T) {
	boom := &llm.ProviderError{Code: llm.CodeUpstream, Message: "boom"}
	prov := &turnProvider{fallback: func(llm.ChatRequest) (*llm.ChatResponse, error) { return nil, boom }}
	a, _ := newLoopAgent(t, prov)

	_, err := a.runSubAgent(context.Background(), []byte(`{"prompt":"x","agent":"ghost"}`))
	if err == nil || !strings.Contains(err.Error(), "no custom agents defined") {
		t.Fatalf("unknown agent err = %v", err)
	}
	_, err = a.runSubAgent(context.Background(), []byte(`not json`))
	if err == nil || !strings.Contains(err.Error(), "prompt is required") {
		t.Fatalf("bad json err = %v", err)
	}
	_, err = a.runSubAgent(context.Background(), []byte(`{"prompt":"x"}`))
	if !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "task: ") {
		t.Fatalf("provider err = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.runIsolated(ctx, "x", subAgentSystem, "m", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v", err)
	}
}

func writeAgentDef(t *testing.T, dir, name, body string) {
	t.Helper()
	mustWrite(t, filepath.Join(dir, ".opentmd", "agents", name+".md"), body)
}

func TestRunTeam(t *testing.T) {
	prov := &turnProvider{}
	a, dir := newLoopAgent(t, prov)
	// Team members run in parallel and all report usage (regression: this
	// used to race; run with -race).
	a.ResetUsage()

	if _, _, err := a.RunTeam(context.Background(), "   ", nil, nil); err == nil || !strings.Contains(err.Error(), "prompt is required") {
		t.Fatalf("empty prompt err = %v", err)
	}
	if _, _, err := a.RunTeam(context.Background(), "review", nil, nil); err == nil || !strings.Contains(err.Error(), "no custom agents defined") {
		t.Fatalf("no agents err = %v", err)
	}

	writeAgentDef(t, dir, "alpha", "---\nname: alpha\nmodel: alpha-model\n---\nYou are alpha.")
	writeAgentDef(t, dir, "beta", "---\nname: beta\nmodel: inherit\n---\nYou are beta.")
	writeAgentDef(t, dir, "broken", "---\nname: broken\n---\nYou are broken.")

	var mu sync.Mutex
	models := map[string]string{}
	prov.fallback = func(req llm.ChatRequest) (*llm.ChatResponse, error) {
		sys := strings.TrimSpace(req.Messages[0].Content)
		name := strings.TrimSuffix(strings.TrimPrefix(strings.SplitN(sys, "\n", 2)[0], "You are "), ".")
		mu.Lock()
		models[name] = req.Model
		mu.Unlock()
		if !strings.Contains(sys, "sub-agent for a coding assistant") {
			return nil, errors.New("custom agent suffix missing")
		}
		switch name {
		case "alpha":
			return &llm.ChatResponse{Content: "alpha report"}, nil
		case "beta":
			return &llm.ChatResponse{Content: "   "}, nil
		default:
			return nil, errors.New("boom")
		}
	}

	if got := len(a.ListAgents()); got != 3 {
		t.Fatalf("ListAgents = %d", got)
	}

	var statuses []string
	out, reports, err := a.RunTeam(context.Background(), "review the code", []string{"Alpha", " ", "beta"}, func(s string) { statuses = append(statuses, s) })
	if err != nil {
		t.Fatal(err)
	}
	if out != "## alpha\nalpha report\n\n## beta\n(no report)" {
		t.Fatalf("out = %q", out)
	}
	if len(reports) != 2 || len(statuses) != 1 || statuses[0] != "team: 2 agents working" {
		t.Fatalf("reports=%+v statuses=%q", reports, statuses)
	}
	mu.Lock()
	if models["alpha"] != "alpha-model" || models["beta"] != a.cfg.Default.Model {
		t.Fatalf("models = %v", models)
	}
	mu.Unlock()

	_, _, err = a.RunTeam(context.Background(), "x", []string{"ghost"}, nil)
	if err == nil || !strings.Contains(err.Error(), `"ghost"`) || !strings.Contains(err.Error(), "alpha, beta, broken") {
		t.Fatalf("unknown member err = %v", err)
	}

	out, reports, err = a.RunTeam(context.Background(), "x", []string{"broken"}, nil)
	if err == nil || !strings.Contains(err.Error(), "1 agent(s) failed: broken") {
		t.Fatalf("failing member err = %v", err)
	}
	if !strings.Contains(out, "## broken\nfailed: task: boom") || reports[0].Err == nil {
		t.Fatalf("out=%q reports=%+v", out, reports)
	}

	// No names: every defined agent runs.
	_, reports, _ = a.RunTeam(context.Background(), "x", nil, nil)
	if len(reports) != 3 {
		t.Fatalf("all-agents reports = %d", len(reports))
	}
}

func TestStopHookContinuesTurnOnce(t *testing.T) {
	prov := &turnProvider{steps: []turnStep{replyStep("first"), replyStep("second")}}
	a, dir := newLoopAgent(t, prov)
	mustWrite(t, filepath.Join(dir, ".opentmd", "hooks.json"),
		`{"hooks":{"s":{"event":"Stop","command":"echo '{\"decision\":\"block\",\"reason\":\"add tests\"}'"}}}`)
	a.hooks, _ = hook.Load(dir)

	res, err := a.ChatTurn(context.Background(), "do it", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "second" {
		t.Fatalf("content = %q, want second (hook may block only once)", res.Content)
	}
	reqs := prov.requests()
	if len(reqs) != 2 || !hasMessage(reqs[1].Messages, llm.RoleUser, "[Stop hook] add tests") {
		t.Fatalf("second request missing hook reason: %+v", reqs)
	}
}

func fillSession(t *testing.T, a *Agent, pairs, size int) {
	t.Helper()
	for i := 0; i < pairs; i++ {
		if err := a.session.AddMessage(llm.RoleUser, strings.Repeat("q", size)); err != nil {
			t.Fatal(err)
		}
		if err := a.session.AddMessage(llm.RoleAssistant, strings.Repeat("a", size)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAutoCompactBeforeTurnWhenOverThreshold(t *testing.T) {
	prov := &turnProvider{steps: []turnStep{replyStep("short summary"), replyStep("ok")}}
	a, _ := newLoopAgent(t, prov)
	a.cfg.Default.Model = "mistral-test" // known 32k window
	fillSession(t, a, 12, 8000)          // ~48k tokens

	var statuses []string
	res, err := a.ChatTurn(context.Background(), "next", nil, func(s string) { statuses = append(statuses, s) })
	if err != nil || res.Content != "ok" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	joined := strings.Join(statuses, "\n")
	if !strings.Contains(joined, "自动压缩") || !strings.Contains(joined, "已压缩") {
		t.Fatalf("statuses = %q", joined)
	}
	if n := len(prov.requests()); n != 2 {
		t.Fatalf("provider calls = %d, want summary + turn", n)
	}
}

func TestAutoCompactSkippedWhenDisabledOrUnknownModel(t *testing.T) {
	for name, setup := range map[string]func(*Agent){
		"disabled": func(a *Agent) { a.cfg.Agent.AutoCompact = false },
		"unknown":  func(a *Agent) { a.cfg.Default.Model = "totally-custom" },
	} {
		t.Run(name, func(t *testing.T) {
			prov := &turnProvider{steps: []turnStep{replyStep("ok")}}
			a, _ := newLoopAgent(t, prov)
			a.cfg.Default.Model = "mistral-test"
			setup(a)
			fillSession(t, a, 12, 8000)
			if _, err := a.ChatTurn(context.Background(), "next", nil, nil); err != nil {
				t.Fatal(err)
			}
			if n := len(prov.requests()); n != 1 {
				t.Fatalf("provider calls = %d, want 1 (no compaction)", n)
			}
		})
	}
}

func TestAutoCompactSummarizerFailureDoesNotFailTurn(t *testing.T) {
	prov := &turnProvider{fallback: replyStep("same")}
	prov.steps = []turnStep{
		func(llm.ChatRequest) (*llm.ChatResponse, error) { return nil, errors.New("boom") },
	}
	a, _ := newLoopAgent(t, prov)
	a.cfg.Default.Model = "mistral-test"
	fillSession(t, a, 12, 8000)
	first := a.session.ProviderMessages()[0].Content

	res, err := a.ChatTurn(context.Background(), "next", nil, nil)
	if err != nil || res.Content != "same" {
		t.Fatalf("turn must survive summarizer failure: res=%+v err=%v", res, err)
	}
	if !hasMessage(a.session.ProviderMessages(), llm.RoleUser, first) {
		t.Fatal("first user message must be preserved")
	}
}

func TestMentionExpandsForModelButSessionKeepsOriginal(t *testing.T) {
	prov := &turnProvider{steps: []turnStep{replyStep("ok")}}
	a, dir := newLoopAgent(t, prov)
	mustWrite(t, filepath.Join(dir, "notes.txt"), "needle-content")

	var statuses []string
	if _, err := a.ChatTurn(context.Background(), "summarize @notes.txt", nil, func(s string) { statuses = append(statuses, s) }); err != nil {
		t.Fatal(err)
	}
	reqs := prov.requests()
	got := false
	if len(reqs) == 1 {
		for _, m := range reqs[0].Messages {
			got = got || (m.Role == llm.RoleUser && strings.Contains(m.Content, "needle-content"))
		}
	}
	if !got {
		t.Fatal("model did not receive file content")
	}
	for _, m := range a.session.ProviderMessages() {
		if m.Role == llm.RoleUser && strings.Contains(m.Content, "needle-content") {
			t.Fatal("session must store the original prompt, not the expansion")
		}
	}
	if len(statuses) == 0 || !strings.Contains(statuses[0], "notes.txt") {
		t.Fatalf("statuses = %v", statuses)
	}
}
