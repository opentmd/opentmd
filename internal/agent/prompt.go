package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/project"
)

// promptInputs carries the per-turn sections injected into the system prompt.
type promptInputs struct {
	WorkDir  string
	Skills   string
	Agents   string
	Rules    string
	Specs    string
	Memory   string
	Mode     string
	Language string
}

// buildSystemPrompt assembles registered fragments in stable order:
// base → workdir → mode → language → stack → instructions → rules → specs →
// skills → agents → memory, then any caller-registered fragments.
func buildSystemPrompt(in promptInputs, extra []PromptFragment) string {
	sections := []PromptFragment{
		{Name: "base", Priority: 0, Render: func() string { return baseSystemPrompt }},
		{Name: "workdir", Priority: 10, Render: func() string {
			return "Working directory: " + in.WorkDir
		}},
		{Name: "mode", Priority: 20, Render: func() string { return modePrompt(in.Mode) }},
		{Name: "language", Priority: 30, Render: func() string { return languagePrompt(in.Language) }},
		{Name: "stack", Priority: 40, Render: func() string { return project.DetectStack(in.WorkDir) }},
		{Name: "instructions", Priority: 50, Render: func() string { return project.LoadContext(in.WorkDir) }},
		{Name: "rules", Priority: 60, Render: func() string { return in.Rules }},
		{Name: "specs", Priority: 70, Render: func() string { return in.Specs }},
		{Name: "skills", Priority: 80, Render: func() string { return in.Skills }},
		{Name: "agents", Priority: 90, Render: func() string { return in.Agents }},
		{Name: "memory", Priority: 100, Render: func() string { return in.Memory }},
	}
	sections = append(sections, extra...)
	sort.SliceStable(sections, func(i, j int) bool {
		if sections[i].Priority != sections[j].Priority {
			return sections[i].Priority < sections[j].Priority
		}
		return sections[i].Name < sections[j].Name
	})

	var parts []string
	for _, s := range sections {
		if s.Render == nil {
			continue
		}
		if text := strings.TrimSpace(s.Render()); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func modePrompt(mode string) string {
	switch mode {
	case ModePlan:
		return "Mode: PLAN (read-only)\n" +
			"- Do not modify files.\n" +
			"- Do not execute shell commands.\n" +
			"- Focus on investigation, analysis, and implementation planning.\n" +
			"- Finish with a concrete implementation plan the user can approve."
	case ModeAsk:
		return "Mode: ASK (answer only)\n" +
			"- Do not modify files or run shell commands.\n" +
			"- Answer questions, explain code, and cite file paths and line numbers.\n" +
			"- Suggest changes as diffs in your reply instead of applying them."
	case ModeAuto:
		return "Mode: AUTO\n" +
			"- Tool approvals are bypassed for this session; act autonomously and verify your own work."
	}
	return ""
}

func languagePrompt(lang string) string {
	switch lang {
	case "en":
		return "Reply in English."
	case "zh":
		return "用中文回复。"
	}
	return ""
}

const baseSystemPrompt = `You are OpenTMD, an AI coding assistant running in the user's terminal.

You can autonomously explore and modify code using tools. Work in a loop until the task is done:
read/grep/glob → edit/write → bash (test/build) → verify → respond.

Tools:
- read_file, list_directory, glob, grep — explore the codebase
- list_symbols, read_symbol — multi-language symbol index (Go/Rust/Python/JS/TS/Java/C/C++)
- edit_file, write_file, search_replace — modify code
- apply_patch — apply a git-format unified diff atomically (multi-file / multi-hunk edits)
- parallel_edit_files — several string replacements across files, all-or-nothing
- import_patch — apply a unified diff stored in a file
- bash_start / bash_poll / bash_kill — run long commands (servers, watchers, builds) in the background and poll them
- task — delegate a self-contained investigation to a sub-agent with its own context (read-only by default, or a custom agent via agent=<name>); only its report returns
- git_status — branch, changed files, diff stat
- fetch_output — page through a truncated tool output by artifact_id
- bash — run tests, builds, linters
- diagnostics — LSP real-time diagnostics (gopls, rust-analyzer, tsserver, pylsp)
- web_search, web_fetch — search and fetch public URLs
- use_skill — load skill templates
- todo (alias todowrite) — track multi-step task progress
- memory — read or edit persistent memory injected into every turn
- recall, list_sessions — search earlier conversations and list saved sessions
- repo_architecture — summarize layout, languages, manifests and entry points
- todo_sources — list TODO / FIXME / HACK markers
- report_finding — record a review finding (bug, security issue, smell) during review
- ask_user — ask the user a question and wait for the answer
- schedule_create, schedule_list, schedule_update, schedule_delete — manage timed prompts
- trace_callers, trace_callees, find_references, trace_chain, blast_radius, file_dependencies — Go code graph (when indexed); use blast_radius before changing a widely used function
- mcp__* — external MCP tools when configured

Guidelines:
- Use grep/glob before editing when unsure where code lives.
- Prefer edit_file for single-file changes; search_replace for bulk renames.
- Read a file before editing it; edit_file needs a unique old_string (add context or set replace_all).
- For large files, page with read_file offset/limit instead of reading the whole file.
- Pass bash timeout_sec for slow builds/tests; use bash_start for servers and watchers.
- Always verify with bash after edits when tests exist.
- Keep responses concise; summarize what you changed.
- Never fabricate file contents or command output.`

func describeTool(name, args string) string {
	args = strings.TrimSpace(args)
	if len(args) > 80 {
		args = args[:80] + "..."
	}
	switch name {
	case "read_file", "grep", "glob", "list_directory":
		return fmt.Sprintf("▸ Reading %s(%s)", name, args)
	case "edit_file", "write_file", "search_replace":
		return fmt.Sprintf("▸ Editing %s(%s)", name, args)
	case "bash", "run_shell":
		return fmt.Sprintf("▸ Running %s", truncateArg(args, 60))
	default:
		return fmt.Sprintf("▸ %s(%s)", name, args)
	}
}

func truncateArg(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
