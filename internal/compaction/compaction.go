// Package compaction compresses long session histories.
package compaction

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/session"
)

const (
	DefaultKeepRecent = 6
	MinMessages       = 8
	SummaryPrefix     = "[Previous conversation summary]\n"
)

const compressionSystemPrompt = "You are a conversation summarizer. Output ONLY the summary."

// Plan describes which messages to replace with a summary. KeepFrom is always
// the start of a complete real user turn; Pinned holds sacred-floor messages
// (the first real user message) that stay verbatim between the summary and the
// recent window.
type Plan struct {
	RemoveCount int
	KeepFrom    int
	Pinned      []session.Message
	Content     string
}

func isSummary(m session.Message) bool {
	return m.Summary || strings.HasPrefix(strings.TrimSpace(m.Content), SummaryPrefix)
}

func isRealUser(m session.Message) bool {
	return m.Role == llm.RoleUser && !isSummary(m)
}

// Outcome reports the result of applying compaction.
type Outcome struct {
	Applied         bool
	RemovedMessages int
	BeforeChars     int
	AfterChars      int
}

// PlanSession decides whether compaction is worthwhile. The returned plan
// never drops the first real user message and never starts the kept window in
// the middle of a turn.
func PlanSession(messages []session.Message, keepRecent int) (Plan, bool) {
	if keepRecent <= 0 {
		keepRecent = DefaultKeepRecent
	}
	n := len(messages)
	if n < MinMessages || n <= keepRecent+2 {
		return Plan{}, false
	}

	firstUser := -1
	for i, m := range messages {
		if isRealUser(m) {
			firstUser = i
			break
		}
	}
	if firstUser < 0 {
		return Plan{}, false
	}

	cut := n - keepRecent
	if cut < 1 {
		cut = 1
	}
	// Keep whole turns: the first kept message must be a real user message.
	for cut < n && !isRealUser(messages[cut]) {
		cut++
	}
	if cut <= 0 || cut >= n {
		return Plan{}, false
	}

	var pinned []session.Message
	skip := -1
	if firstUser < cut {
		skip = firstUser
		pinned = []session.Message{messages[firstUser]}
	}

	var sb strings.Builder
	for i, m := range messages[:cut] {
		if i == skip {
			continue
		}
		role := string(m.Role)
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		if len(content) > 2000 {
			content = content[:2000] + "..."
		}
		fmt.Fprintf(&sb, "%s: %s\n", role, content)
	}
	content := strings.TrimSpace(sb.String())
	if content == "" {
		return Plan{}, false
	}
	return Plan{RemoveCount: cut, KeepFrom: cut, Pinned: pinned, Content: content}, true
}

// BuildSummarizePrompt creates the LLM prompt for summarization.
func BuildSummarizePrompt(content, focus string) string {
	if focus = strings.TrimSpace(focus); focus != "" {
		return fmt.Sprintf(
			"Summarize this conversation history, focusing on: %s.\n"+
				"Keep: file names, what was changed, key decisions, errors encountered.\n"+
				"Drop: exact code content, tool arguments, line numbers.\n\n%s",
			focus, content,
		)
	}
	return fmt.Sprintf(
		"Summarize this conversation history in 3-5 concise sentences. "+
			"Keep: file names, what was changed, key decisions, errors encountered. "+
			"Drop: exact code content, tool arguments, line numbers.\n\n%s",
		content,
	)
}

// Summarize calls the provider to produce a compact summary.
func Summarize(ctx context.Context, prov llm.Provider, model, prompt string) (string, error) {
	req := llm.ChatRequest{
		Model: model,
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: compressionSystemPrompt},
			{Role: llm.RoleUser, Content: prompt},
		},
	}
	resp, err := prov.Complete(ctx, req)
	if err != nil {
		return "", err
	}
	summary := strings.TrimSpace(resp.Content)
	if summary == "" {
		return "", fmt.Errorf("empty summary from provider")
	}
	return summary, nil
}

// ApplyPlan replaces the planned prefix with a summary, re-inserts pinned
// sacred-floor messages, and commits only when the result is strictly smaller.
func ApplyPlan(sess *session.Store, plan Plan, summary string) Outcome {
	cur := sess.Current()
	if cur == nil || plan.KeepFrom <= 0 || plan.KeepFrom >= len(cur.Messages) {
		return Outcome{}
	}

	beforeChars := estimateChars(cur.Messages)
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return Outcome{BeforeChars: beforeChars, AfterChars: beforeChars}
	}

	kept := append([]session.Message{}, cur.Messages[plan.KeepFrom:]...)
	compactMsg := session.Message{
		Role:      llm.RoleUser,
		Content:   SummaryPrefix + summary,
		Timestamp: time.Now(),
		Summary:   true,
	}
	newMsgs := make([]session.Message, 0, 1+len(plan.Pinned)+len(kept))
	newMsgs = append(newMsgs, compactMsg)
	newMsgs = append(newMsgs, plan.Pinned...)
	newMsgs = append(newMsgs, kept...)
	afterChars := estimateChars(newMsgs)

	if afterChars >= beforeChars {
		return Outcome{BeforeChars: beforeChars, AfterChars: afterChars}
	}

	if err := sess.ReplaceMessages(newMsgs); err != nil {
		return Outcome{BeforeChars: beforeChars, AfterChars: beforeChars}
	}
	return Outcome{
		Applied:         true,
		RemovedMessages: plan.KeepFrom - len(plan.Pinned),
		BeforeChars:     beforeChars,
		AfterChars:      afterChars,
	}
}

// Apply is the legacy entry point without sacred-floor pinning.
func Apply(sess *session.Store, removeCount int, summary string) Outcome {
	return ApplyPlan(sess, Plan{RemoveCount: removeCount, KeepFrom: removeCount}, summary)
}

func estimateChars(messages []session.Message) int {
	n := 0
	for _, m := range messages {
		n += len(m.Content)
	}
	return n
}

// FormatOutcome returns a user-facing status line.
func FormatOutcome(o Outcome) string {
	if !o.Applied && o.BeforeChars == 0 && o.AfterChars == 0 {
		return "（无需压缩 — 当前对话较短）"
	}
	if !o.Applied {
		return fmt.Sprintf(
			"（压缩未生效 — 摘要未减小上下文：%s → %s）",
			fmtK(o.BeforeChars), fmtK(o.AfterChars),
		)
	}
	return fmt.Sprintf(
		"已压缩 — 合并 %d 条消息，上下文 %s → %s",
		o.RemovedMessages, fmtK(o.BeforeChars), fmtK(o.AfterChars),
	)
}

func fmtK(chars int) string {
	if chars < 1024 {
		return fmt.Sprintf("%dB", chars)
	}
	return fmt.Sprintf("%.1fK", float64(chars)/1024)
}
