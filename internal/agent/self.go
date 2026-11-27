package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

// registerSelfTool exposes the current assembly to the model, so it can check
// what exists (tools/skills/MCP/memory/session) instead of guessing.
func (a *Agent) registerSelfTool() {
	a.tools.Register(llm.ToolDefinition{
		Name: "describe_self",
		Description: "Describe the current agent assembly: model and mode, working directory, visible tools, " +
			"skills, MCP tools, rules, agents, memory counts and session storage. Read-only; use it when you need " +
			"to know what capabilities are available or where state lives.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
			"required":   []string{},
		},
	}, a.describeSelf)
	a.tools.SetParallelSafe("describe_self", true)
}

func (a *Agent) describeSelf(_ context.Context, _ json.RawMessage) (string, error) {
	workDir := a.tools.WorkDir()
	var sb strings.Builder
	sb.WriteString("# OpenTMD self-description\n\n")
	if a.cfg != nil {
		fmt.Fprintf(&sb, "- Model: %s (provider: %s)\n", a.cfg.Default.Model, a.cfg.Default.Provider)
	}
	fmt.Fprintf(&sb, "- Mode: %s\n", a.ModeSummary())
	fmt.Fprintf(&sb, "- Working directory: %s\n", workDir)
	if a.session != nil {
		if cur := a.session.Current(); cur != nil {
			fmt.Fprintf(&sb, "- Session: %s (%d messages, %d turns)\n", cur.ID, len(cur.Messages), a.session.TurnCount())
			if p := a.session.EventsPath(); p != "" {
				fmt.Fprintf(&sb, "- Session log: %s\n", p)
			}
		}
	}

	defs := a.tools.Definitions()
	toolNames := make([]string, 0, len(defs))
	var mcpNames []string
	for _, d := range defs {
		toolNames = append(toolNames, d.Name)
		if strings.HasPrefix(d.Name, "mcp__") {
			mcpNames = append(mcpNames, d.Name)
		}
	}
	sort.Strings(toolNames)
	sort.Strings(mcpNames)
	fmt.Fprintf(&sb, "\n## Tools (%d visible in this mode)\n%s\n", len(toolNames), joinLimited(toolNames, 60))
	if a.tools.PlanMode() {
		sb.WriteString("(plan/ask mode hides write, shell and non-read-only MCP tools; switch with /mode edits)\n")
	}

	skills := a.tools.ListSkills()
	skillNames := make([]string, 0, len(skills))
	for _, s := range skills {
		name := s.Name
		if !s.UserInvoke {
			name += " (hidden from /skills)"
		}
		skillNames = append(skillNames, name)
	}
	sort.Strings(skillNames)
	fmt.Fprintf(&sb, "\n## Skills (%d)\n%s\n", len(skillNames), joinLimited(skillNames, 40))
	fmt.Fprintf(&sb, "\n## MCP tools (%d)\n%s\n", len(mcpNames), joinLimited(mcpNames, 30))

	rules := a.ListRules()
	ruleNames := make([]string, 0, len(rules))
	for _, r := range rules {
		ruleNames = append(ruleNames, r.Name)
	}
	sort.Strings(ruleNames)
	fmt.Fprintf(&sb, "\n## Rules (%d)\n%s\n", len(ruleNames), joinLimited(ruleNames, 40))

	agents := a.ListAgents()
	agentNames := make([]string, 0, len(agents))
	for _, ag := range agents {
		agentNames = append(agentNames, ag.Name)
	}
	sort.Strings(agentNames)
	fmt.Fprintf(&sb, "\n## Custom agents (%d)\n%s\n", len(agentNames), joinLimited(agentNames, 30))

	local, project, global := 0, 0, 0
	if a.memoryLocal != nil {
		local = len(a.memoryLocal.Load())
	}
	if a.memoryProject != nil {
		project = len(a.memoryProject.Load())
	}
	if a.memoryGlobal != nil {
		global = len(a.memoryGlobal.Load())
	}
	fmt.Fprintf(&sb, "\n## Memory\n- local: %d entries\n- project: %d entries\n- global: %d entries\n", local, project, global)

	sb.WriteString("\n## How to change state\n")
	sb.WriteString("- `/mode plan|ask|edits|auto` — switch work mode\n")
	sb.WriteString("- `/compact [focus]` — summarize old turns\n")
	sb.WriteString("- `/rewind [n]` — roll back conversation and file changes\n")
	sb.WriteString("- `/mcp reload` — reconnect MCP servers\n")
	sb.WriteString("- `/skills`, `/rules`, `/tools`, `/memory` — inspect catalogs\n")
	sb.WriteString("- `/remember [local|project] <text>` — persist a fact\n")
	return sb.String(), nil
}

// recordTelemetry stores one content-free turn fact when telemetry is enabled.
func (a *Agent) recordTelemetry(res TurnResult) {
	if a.telemetry == nil {
		return
	}
	fields := map[string]any{
		"mode":        a.Mode(),
		"stop_reason": string(res.StopReason),
	}
	if a.cfg != nil {
		fields["model"] = a.cfg.Default.Model
		fields["provider"] = a.cfg.Default.Provider
	}
	_ = a.telemetry.Record("turn_complete", fields)
}

func joinLimited(items []string, max int) string {
	if len(items) == 0 {
		return "(none)"
	}
	if len(items) > max {
		return strings.Join(items[:max], ", ") + fmt.Sprintf(" … +%d more", len(items)-max)
	}
	return strings.Join(items, ", ")
}
