package agent

import (
	"fmt"
	"strings"
)

// contextWindow guesses the model's context window in tokens from its name.
func contextWindow(model string) int {
	win, _ := contextWindowKnown(model)
	return win
}

// contextWindowKnown also reports whether the model name matched a known
// family; unknown models fall back to 128k and are not auto-compacted.
func contextWindowKnown(model string) (int, bool) {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "gemini"):
		return 1_000_000, true
	case strings.Contains(m, "claude"):
		return 200_000, true
	case strings.Contains(m, "gpt-4.1"):
		return 1_000_000, true
	case strings.Contains(m, "qwen") && strings.Contains(m, "long"):
		return 1_000_000, true
	case strings.Contains(m, "kimi"), strings.Contains(m, "glm"), strings.Contains(m, "deepseek"):
		return 128_000, true
	case strings.Contains(m, "llama") || strings.Contains(m, "mistral"):
		return 32_000, true
	}
	return 128_000, true
}

// estimateTokens is a rough chars/4 estimate (CJK text counts ~1 token per rune).
func estimateTokens(s string) int {
	runes, wide := 0, 0
	for _, r := range s {
		runes++
		if r > 0x2E80 {
			wide++
		}
	}
	return wide + (runes-wide+3)/4
}

// sessionTokens estimates the tokens of the persisted conversation.
func (a *Agent) sessionTokens() (total, messages int) {
	msgs := a.session.ProviderMessages()
	for _, m := range msgs {
		total += estimateTokens(m.Content)
		for _, tc := range m.ToolCalls {
			total += estimateTokens(tc.Name) + estimateTokens(tc.Arguments)
		}
	}
	return total, len(msgs)
}

// ContextReport summarizes how much of the model's context window the session uses.
func (a *Agent) ContextReport() string {
	msgs := a.session.ProviderMessages()
	byRole := map[string]int{}
	total := 0
	for _, m := range msgs {
		n := estimateTokens(m.Content)
		for _, tc := range m.ToolCalls {
			n += estimateTokens(tc.Name) + estimateTokens(tc.Arguments)
		}
		byRole[string(m.Role)] += n
		total += n
	}
	model := a.cfg.Default.Model
	win := contextWindow(model)
	pct := float64(total) / float64(win) * 100
	bar := int(pct / 5)
	if bar > 20 {
		bar = 20
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "上下文（估算）: %s / %s tokens（%.1f%%）  模型 %s\n", fmtTok(total), fmtTok(win), pct, model)
	fmt.Fprintf(&sb, "  [%s%s]\n", strings.Repeat("█", bar), strings.Repeat("░", 20-bar))
	fmt.Fprintf(&sb, "  消息数: %d", len(msgs))
	for _, role := range []string{"user", "assistant", "tool", "system"} {
		if n, ok := byRole[role]; ok {
			fmt.Fprintf(&sb, "  %s: %s", role, fmtTok(n))
		}
	}
	if pct >= 70 {
		sb.WriteString("\n  ⚠ 接近上限，建议 /compact")
	}
	return sb.String()
}

func fmtTok(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}
