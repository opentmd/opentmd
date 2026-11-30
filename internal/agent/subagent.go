package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/agentdef"
	"github.com/opentmd/opentmd-cli/internal/hook"
	"github.com/opentmd/opentmd-cli/internal/llm"
)

// Sub-agents run a fresh, isolated conversation with read-only tools and return
// only their final report, keeping the parent's context small. They cannot
// spawn further sub-agents or modify files.
const subAgentMaxRounds = 15

var subAgentTools = map[string]bool{
	"read_file": true, "grep": true, "glob": true, "list_directory": true,
	"list_symbols": true, "read_symbol": true, "trace_callers": true, "trace_callees": true,
	"find_references": true, "trace_chain": true, "blast_radius": true, "file_dependencies": true,
	"web_fetch": true, "web_search": true, "git_status": true, "fetch_output": true, "diagnostics": true,
}

const customAgentSuffix = `

You are running as a sub-agent for a coding assistant. Work autonomously with the tools you have,
do not ask questions, and finish with a concise, self-contained report (file paths and line numbers where relevant).`

const subAgentSystem = `You are a read-only research sub-agent working for a coding assistant.
Investigate the task using the available read-only tools, then reply with a concise, self-contained report:
findings with file paths and line numbers, and a direct answer. Do not ask questions; do not propose to edit files yourself.
You have a limited number of tool rounds, so search efficiently and stop once you can answer.`

func (a *Agent) registerSubAgent() {
	a.tools.Register(llm.ToolDefinition{
		Name: "task",
		Description: "Delegate a self-contained task to a sub-agent with its own context; returns only its final report. " +
			"Without agent, runs a read-only investigation (e.g. \"find where X is configured and summarize\") that cannot edit files or run shell commands. " +
			"Set agent to a custom agent from the Available Agents list to use its instructions and tools.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"description": map[string]any{"type": "string", "description": "Short label (3-8 words)"},
				"prompt":      map[string]any{"type": "string", "description": "Complete task with all context needed; the sub-agent sees nothing else"},
				"agent":       map[string]any{"type": "string", "description": "Optional custom agent name (from Available Agents)"},
			},
			"required": []string{"prompt"},
		},
	}, a.runSubAgent)
}

type taskArgs struct {
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Agent       string `json:"agent"`
}

// subAgentAllowed returns the tool set for a sub-agent. A custom agent's
// "tools" list replaces the read-only default ("*" means every tool); nested
// task calls are never allowed. Writes and shell still pass through the
// runtime's permission checks and plan mode.
func subAgentAllowed(def *agentdef.Agent) map[string]bool {
	if def == nil || len(def.Tools) == 0 {
		return subAgentTools
	}
	allowed := map[string]bool{}
	for _, name := range def.Tools {
		allowed[strings.TrimSpace(name)] = true
	}
	return allowed
}

func (a *Agent) subAgentDefinitions(allowed map[string]bool) []llm.ToolDefinition {
	var defs []llm.ToolDefinition
	for _, d := range a.tools.Definitions() {
		if d.Name != "task" && (allowed["*"] || allowed[d.Name]) {
			defs = append(defs, d)
		}
	}
	return defs
}

// ListAgents returns the custom agent definitions visible from the workdir.
func (a *Agent) ListAgents() []agentdef.Agent {
	return agentdef.Load(a.tools.WorkDir())
}

func (a *Agent) runSubAgent(ctx context.Context, args json.RawMessage) (string, error) {
	var t taskArgs
	if err := json.Unmarshal(args, &t); err != nil || strings.TrimSpace(t.Prompt) == "" {
		return "", fmt.Errorf("task: prompt is required")
	}
	system := subAgentSystem
	model := a.cfg.Default.Model
	var def *agentdef.Agent
	if name := strings.TrimSpace(t.Agent); name != "" {
		found, ok := agentdef.Find(a.tools.WorkDir(), name)
		if !ok {
			var names []string
			for _, ag := range a.ListAgents() {
				names = append(names, ag.Name)
			}
			if len(names) == 0 {
				return "", fmt.Errorf("task: unknown agent %q (no custom agents defined)", name)
			}
			return "", fmt.Errorf("task: unknown agent %q (available: %s)", name, strings.Join(names, ", "))
		}
		def = &found
		system = found.Prompt + customAgentSuffix
		if m := strings.TrimSpace(found.Model); m != "" && !strings.EqualFold(m, "inherit") {
			model = m
		}
	}
	return a.runIsolated(ctx, t.Prompt, system, model, def)
}

// runIsolated runs one isolated, tool-using conversation and returns its final
// report. It is shared by the task tool and by /team.
func (a *Agent) runIsolated(ctx context.Context, prompt, system, model string, def *agentdef.Agent) (string, error) {
	allowed := subAgentAllowed(def)
	defs := a.subAgentDefinitions(allowed)
	sessionID := ""
	if a.session != nil {
		if cur := a.session.Current(); cur != nil {
			sessionID = cur.ID
		}
	}
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: system + "\nWorking directory: " + a.tools.WorkDir()},
		{Role: llm.RoleUser, Content: prompt},
	}
	stopActive := false
	for round := 0; round < subAgentMaxRounds; round++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		req := llm.ChatRequest{Model: model, Messages: msgs, Tools: defs, ReasoningEffort: a.Effort(), SessionID: sessionID}
		resp, err := a.prov.Complete(ctx, req)
		if err != nil {
			return "", fmt.Errorf("task: %w", err)
		}
		a.addUsage(resp.Usage)
		if len(resp.ToolCalls) == 0 {
			if reason, block := a.hooks.RunStop(ctx, hook.SubagentStop, resp.Content, stopActive); block {
				stopActive = true
				msgs = append(msgs,
					llm.Message{Role: llm.RoleAssistant, Content: resp.Content},
					llm.Message{Role: llm.RoleUser, Content: "[SubagentStop hook] " + reason},
				)
				continue
			}
			return strings.TrimSpace(resp.Content), nil
		}
		msgs = append(msgs, llm.Message{Role: llm.RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls})
		for _, tc := range resp.ToolCalls {
			var result string
			if tc.Name == "task" || !(allowed["*"] || allowed[tc.Name]) {
				result = "error: tool not available to sub-agents"
			} else if out, err := a.tools.Execute(ctx, tc); err != nil {
				result = "error: " + err.Error()
			} else {
				result = out
			}
			msgs = append(msgs, llm.Message{Role: llm.RoleTool, Content: result, ToolCallID: tc.ID})
		}
	}
	// Out of rounds: ask for a report from what has been gathered.
	msgs = append(msgs, llm.Message{Role: llm.RoleUser, Content: "Tool budget exhausted. Write your final report now from what you found."})
	resp, err := a.prov.Complete(ctx, llm.ChatRequest{Model: model, Messages: msgs, SessionID: sessionID})
	if err != nil {
		return "", fmt.Errorf("task: %w", err)
	}
	return strings.TrimSpace(resp.Content), nil
}
