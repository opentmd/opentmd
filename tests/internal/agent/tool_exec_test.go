package agent

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

type fakeRunner struct {
	mu        sync.Mutex
	active    int
	maxActive int
	executed  []string
	sleeps    map[string]time.Duration
	fail      map[string]bool
	safe      func(llm.ToolCall) bool
}

func (f *fakeRunner) Execute(ctx context.Context, call llm.ToolCall) (string, error) {
	f.mu.Lock()
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	f.executed = append(f.executed, call.Name)
	f.mu.Unlock()

	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()

	if d := f.sleeps[call.Name]; d > 0 {
		time.Sleep(d)
	}
	if f.fail[call.Name] {
		return "", fmt.Errorf("%s failed", call.Name)
	}
	return "out:" + call.Name, nil
}

func (f *fakeRunner) SafeToRunConcurrently(call llm.ToolCall) bool {
	if f.safe == nil {
		return false
	}
	return f.safe(call)
}

func TestExecuteParallelRunsReadsConcurrentlyAndKeepsOrder(t *testing.T) {
	f := &fakeRunner{
		sleeps: map[string]time.Duration{
			"read_file": 80 * time.Millisecond,
			"grep":      80 * time.Millisecond,
		},
		safe: func(llm.ToolCall) bool { return true },
	}
	calls := []llm.ToolCall{
		{ID: "1", Name: "read_file", Arguments: `{}`},
		{ID: "2", Name: "grep", Arguments: `{}`},
	}

	start := time.Now()
	out := executeParallel(context.Background(), f, calls, newLoopGuard())
	elapsed := time.Since(start)

	if len(out) != 2 {
		t.Fatalf("outcomes = %d, want 2", len(out))
	}
	if out[0].result != "out:read_file" || out[1].result != "out:grep" {
		t.Fatalf("results not in call order: %+v", out)
	}
	if f.maxActive < 2 {
		t.Fatalf("max concurrent calls = %d, want 2", f.maxActive)
	}
	if elapsed > 150*time.Millisecond {
		t.Fatalf("parallel batch took %v; expected closer to one 80ms sleep", elapsed)
	}
}

func TestExecuteParallelKeepsPerCallErrors(t *testing.T) {
	f := &fakeRunner{
		fail: map[string]bool{"grep": true},
		safe: func(llm.ToolCall) bool { return true },
	}
	calls := []llm.ToolCall{
		{Name: "read_file", Arguments: `{}`},
		{Name: "grep", Arguments: `{}`},
	}
	out := executeParallel(context.Background(), f, calls, newLoopGuard())
	if out[0].err != nil {
		t.Fatalf("read_file err = %v", out[0].err)
	}
	if out[1].err == nil {
		t.Fatal("grep should have failed")
	}
}

func TestParallelBatchRejectsOneUnsafeCall(t *testing.T) {
	f := &fakeRunner{safe: func(call llm.ToolCall) bool { return call.Name != "write_file" }}
	if !parallelBatch(f, []llm.ToolCall{{Name: "read_file"}, {Name: "grep"}}) {
		t.Fatal("two safe reads should form a parallel batch")
	}
	if parallelBatch(f, []llm.ToolCall{{Name: "read_file"}, {Name: "write_file"}}) {
		t.Fatal("batch with a write must stay sequential")
	}
	if parallelBatch(f, []llm.ToolCall{{Name: "read_file"}}) {
		t.Fatal("a single call is not a parallel batch")
	}
}

func TestExecuteParallelHonorsLoopGuard(t *testing.T) {
	guard := newLoopGuard()
	call := llm.ToolCall{Name: "read_file", Arguments: `{"path":"a.go"}`}
	for i := 0; i < guard.hard-1; i++ {
		guard.record(call.Name, call.Arguments, "same", true)
	}

	f := &fakeRunner{safe: func(llm.ToolCall) bool { return true }}
	out := executeParallel(context.Background(), f, []llm.ToolCall{call, call}, guard)
	if len(out) != 2 || !out[0].blocked || !out[1].blocked {
		t.Fatalf("expected both calls blocked, got %+v", out)
	}
	if len(f.executed) != 0 {
		t.Fatalf("blocked calls must not execute, ran %v", f.executed)
	}
}

func TestChatTurnEmptyInputIsComplete(t *testing.T) {
	a := &Agent{}
	res, err := a.ChatTurn(context.Background(), "   ", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != StopReasonComplete || res.Content != "" {
		t.Fatalf("unexpected result: %+v", res)
	}
}
