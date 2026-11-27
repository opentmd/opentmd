package tui

import (
	"fmt"
	"strings"
	"unicode"
)

func (m *Model) agentsSummary() string {
	agents := m.agent.ListAgents()
	if len(agents) == 0 {
		return "未找到自定义 Agents（在 .opentmd/agents/<name>.md 或 ~/.opentmd/agents/ 中定义）"
	}
	var sb strings.Builder
	sb.WriteString("Agents（让模型用 task 工具 agent=<name> 委派）:")
	for _, a := range agents {
		sb.WriteString("\n  • " + a.Name)
		if a.Description != "" {
			sb.WriteString(" — " + a.Description)
		}
		tools := "只读默认"
		if len(a.Tools) > 0 {
			tools = strings.Join(a.Tools, ", ")
		}
		sb.WriteString(fmt.Sprintf("\n      tools: %s", tools))
		if a.Model != "" {
			sb.WriteString("  model: " + a.Model)
		}
		sb.WriteString("\n      " + collapseHome(a.Path))
	}
	return sb.String()
}

func (m *Model) rulesSummary(args []string) string {
	rules := m.agent.ListRules()
	if len(args) > 0 {
		for _, r := range rules {
			if strings.EqualFold(r.Name, args[0]) {
				return fmt.Sprintf("Rule %s (%s):\n%s", r.Name, collapseHome(r.Path), r.Content)
			}
		}
		return "未找到 Rule: " + args[0]
	}
	if len(rules) == 0 {
		return "未找到 Rules（在 .opentmd/rules/*.md 或 ~/.opentmd/rules/ 中定义）"
	}
	var sb strings.Builder
	sb.WriteString("Rules（每轮注入系统提示；/rules <name> 查看全文）:")
	for _, r := range rules {
		sb.WriteString("\n  • " + r.Name)
		if r.Description != "" {
			sb.WriteString(" — " + r.Description)
		}
		if len(r.Paths) > 0 {
			sb.WriteString("  [" + strings.Join(r.Paths, ", ") + "]")
		}
	}
	return sb.String()
}

// cutField splits s into its first whitespace-delimited field and the
// remaining text (trimmed), preserving inner whitespace and newlines.
func cutField(s string) (string, string) {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}
