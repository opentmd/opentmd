package agent

import (
	"context"
	"fmt"

	"github.com/opentmd/opentmd-cli/internal/compaction"
)

// Compact summarizes older session messages to reduce context size.
// Optional focus narrows the summary (e.g. "auth refactor").
func (a *Agent) Compact(ctx context.Context, focus string) (string, error) {
	out := a.compact(ctx, focus, "manual")
	return compaction.FormatOutcome(out), nil
}

func (a *Agent) compact(ctx context.Context, focus, trigger string) compaction.Outcome {
	cur := a.session.Current()
	if cur == nil || len(cur.Messages) == 0 {
		return compaction.Outcome{}
	}

	plan, ok := compaction.PlanSession(cur.Messages, compaction.DefaultKeepRecent)
	if !ok {
		return compaction.Outcome{}
	}

	if extra := a.hooks.RunPreCompact(ctx, trigger, focus); extra != "" {
		if focus != "" {
			focus += "; "
		}
		focus += extra
	}
	prompt := compaction.BuildSummarizePrompt(plan.Content, focus)
	summary, err := compaction.Summarize(ctx, a.prov, a.cfg.Default.Model, prompt)
	if err != nil {
		// Fall back to mechanical summary when LLM fails.
		summary = plan.Content
	}

	out := compaction.ApplyPlan(a.session, plan, summary)
	if out.Applied {
		// Turn numbering restarts after compaction, so old file-history records
		// can no longer be mapped to the surviving conversation turns.
		_ = a.tools.ResetFileHistory()
	}
	return out
}

// maybeAutoCompact compacts the session before a turn when its estimated size
// crosses the configured share of the context window. It never fails the turn:
// a failed or ineffective attempt leaves the session untouched and is not
// retried until the history has grown.
func (a *Agent) maybeAutoCompact(ctx context.Context, onStatus StatusHandler) {
	if !a.cfg.Agent.AutoCompact || a.session == nil {
		return
	}
	win, known := contextWindowKnown(a.cfg.Default.Model)
	if !known {
		return
	}
	tokens, msgs := a.sessionTokens()
	if float64(tokens) < float64(win)*a.cfg.Agent.AutoCompactThreshold {
		return
	}
	if a.autoCompactSkipMsgs > 0 && msgs < a.autoCompactSkipMsgs+autoCompactRetryGrowth {
		return
	}
	if onStatus != nil {
		onStatus(fmt.Sprintf("▸ 上下文已用约 %.0f%%，自动压缩…", float64(tokens)/float64(win)*100))
	}
	out := a.compact(ctx, "", "auto")
	if !out.Applied {
		a.autoCompactSkipMsgs = msgs
		return
	}
	a.autoCompactSkipMsgs = 0
	if onStatus != nil {
		onStatus("▸ " + compaction.FormatOutcome(out))
	}
}

// autoCompactRetryGrowth is how many new messages must accumulate before a
// failed auto-compaction is attempted again.
const autoCompactRetryGrowth = 6

// CompactWithStatus runs compaction and reports progress via onStatus.
func (a *Agent) CompactWithStatus(ctx context.Context, focus string, onStatus StatusHandler) (string, error) {
	if onStatus != nil {
		onStatus("▸ Compacting conversation history...")
	}
	result, err := a.Compact(ctx, focus)
	if err != nil {
		return "", fmt.Errorf("compact: %w", err)
	}
	return result, nil
}
