package agent

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

// concurrentToolRunner is the subset of tool.Runtime the parallel executor
// needs. It is an interface so tests can run without a full runtime.
type concurrentToolRunner interface {
	Execute(ctx context.Context, call llm.ToolCall) (string, error)
	SafeToRunConcurrently(call llm.ToolCall) bool
}

type toolExecOutcome struct {
	result  string
	err     error
	blocked bool
}

// parallelBatch reports whether every call can run concurrently. A single
// write, approval-gated or otherwise stateful call forces the whole batch to
// stay sequential so ordering and approve-what-runs are preserved.
func parallelBatch(runner concurrentToolRunner, calls []llm.ToolCall) bool {
	if len(calls) < 2 {
		return false
	}
	for _, tc := range calls {
		if !runner.SafeToRunConcurrently(tc) {
			return false
		}
	}
	return true
}

// executeParallel checks the loop guard up front, runs every unblocked call in
// its own goroutine, and returns results in the original call order. Guard
// bookkeeping is left to the caller so it happens deterministically in order.
func executeParallel(ctx context.Context, runner concurrentToolRunner, calls []llm.ToolCall, guard *loopGuard) []toolExecOutcome {
	out := make([]toolExecOutcome, len(calls))
	blocked := make([]bool, len(calls))
	for i, tc := range calls {
		if b, msg := guard.check(tc.Name, tc.Arguments); b {
			out[i] = toolExecOutcome{result: msg, blocked: true}
			blocked[i] = true
		}
	}

	var wg sync.WaitGroup
	for i := range calls {
		if blocked[i] {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			result, err := runner.Execute(ctx, calls[i])
			out[i] = toolExecOutcome{result: result, err: err}
		}(i)
	}
	wg.Wait()
	return out
}

// executeToolCalls runs one assistant message's tool calls and returns the
// updated message list with tool results appended in call order.
func (a *Agent) executeToolCalls(ctx context.Context, full []llm.Message, calls []llm.ToolCall, guard *loopGuard, budget *stepBudget, onStatus StatusHandler) []llm.Message {
	if parallelBatch(a.tools, calls) {
		statuses := make([]string, len(calls))
		for i, tc := range calls {
			statuses[i] = a.reportToolStatus(tc, onStatus)
			a.emitToolEvent(ToolEvent{Phase: "start", ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
		}
		outcomes := executeParallel(ctx, a.tools, calls, guard)
		for i, tc := range calls {
			result := outcomes[i].result
			if !outcomes[i].blocked {
				if outcomes[i].err != nil {
					result = "error: " + outcomes[i].err.Error()
				}
				success := outcomes[i].err == nil && !strings.HasPrefix(result, "error:")
				guard.record(tc.Name, tc.Arguments, result, success)
				if success {
					budget.noteEdit(tc.Name, tc.Arguments)
				}
			}
			a.recordToolOutput(statuses[i], result)
			a.emitToolEvent(ToolEvent{Phase: "result", ID: tc.ID, Name: tc.Name, Output: result, IsError: strings.HasPrefix(result, "error:")})
			full = append(full, llm.Message{
				Role:       llm.RoleTool,
				Content:    result,
				ToolCallID: tc.ID,
			})
		}
		return full
	}

	for _, tc := range calls {
		status := a.reportToolStatus(tc, onStatus)
		a.emitToolEvent(ToolEvent{Phase: "start", ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
		var result string
		if blocked, msg := guard.check(tc.Name, tc.Arguments); blocked {
			result = msg
		} else {
			res, execErr := a.tools.Execute(ctx, tc)
			result = res
			if execErr != nil {
				result = "error: " + execErr.Error()
			}
			success := execErr == nil && !strings.HasPrefix(result, "error:")
			guard.record(tc.Name, tc.Arguments, result, success)
			if success {
				budget.noteEdit(tc.Name, tc.Arguments)
			}
		}
		a.recordToolOutput(status, result)
		a.emitToolEvent(ToolEvent{Phase: "result", ID: tc.ID, Name: tc.Name, Output: result, IsError: strings.HasPrefix(result, "error:")})
		full = append(full, llm.Message{
			Role:       llm.RoleTool,
			Content:    result,
			ToolCallID: tc.ID,
		})
	}
	return full
}

func (a *Agent) reportToolStatus(tc llm.ToolCall, onStatus StatusHandler) string {
	status := describeTool(tc.Name, tc.Arguments)
	if onStatus != nil {
		onStatus(status)
	}
	if a.opts.Verbose {
		fmt.Fprintln(os.Stderr, status)
	}
	return status
}
