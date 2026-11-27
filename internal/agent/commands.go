package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/opentmd/opentmd-cli/internal/agentdef"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/pathutil"
	"github.com/opentmd/opentmd-cli/internal/rules"
	"github.com/opentmd/opentmd-cli/internal/spec"
)

// Session modes. plan and ask are read-only; edits is the default with
// per-tool approvals; auto bypasses approvals entirely.
const (
	ModePlan  = "plan"
	ModeAsk   = "ask"
	ModeEdits = "edits"
	ModeAuto  = "auto"
)

var sessionModes = []string{ModePlan, ModeAsk, ModeEdits, ModeAuto}

// Mode returns the current session mode.
func (a *Agent) Mode() string {
	if v, ok := a.mode.Load().(string); ok && v != "" {
		return v
	}
	return ModeEdits
}

// SetMode switches the session mode and keeps plan mode / auto approval in
// sync with it.
func (a *Agent) SetMode(mode string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case ModePlan, ModeAsk:
		a.tools.SetPlanMode(true)
		a.tools.SetAutoApprove(false)
	case ModeEdits:
		a.tools.SetPlanMode(false)
		a.tools.SetAutoApprove(false)
	case ModeAuto:
		a.tools.SetPlanMode(false)
		a.tools.SetAutoApprove(true)
	default:
		return fmt.Errorf("unknown mode %q (use %s)", mode, strings.Join(sessionModes, ", "))
	}
	a.mode.Store(mode)
	return nil
}

// ModeSummary describes the current mode for the status line.
func (a *Agent) ModeSummary() string {
	switch a.Mode() {
	case ModePlan:
		return "plan — read-only, produces an implementation plan"
	case ModeAsk:
		return "ask — read-only Q&A, changes only suggested"
	case ModeAuto:
		return "auto — tool approvals bypassed"
	default:
		return "edits — normal editing with approvals"
	}
}

// promptInputs gathers the dynamic sections for workDir.
func (a *Agent) promptInputs(workDir, memoryPrompt string) promptInputs {
	return promptInputs{
		WorkDir:  workDir,
		Skills:   a.tools.SkillsPrompt(),
		Agents:   agentdef.PromptSection(agentdef.Load(workDir)),
		Rules:    rules.PromptSection(rules.Load(workDir)),
		Specs:    spec.PromptSection(workDir),
		Memory:   memoryPrompt,
		Mode:     a.Mode(),
		Language: a.Language(),
	}
}

// SystemPromptPreview renders the exact system prompt the next turn will use.
func (a *Agent) SystemPromptPreview() string {
	workDir := a.tools.WorkDir()
	return buildSystemPrompt(a.promptInputs(workDir, a.memoryPrompt()), a.promptFragmentSnapshot())
}

// Language returns the configured reply language hint.
func (a *Agent) Language() string {
	if a.cfg == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(a.cfg.TUI.Language))
}

// SetLanguage stores the reply language hint ("zh", "en", or "auto").
func (a *Agent) SetLanguage(lang string) error {
	lang = strings.ToLower(strings.TrimSpace(lang))
	switch lang {
	case "zh", "en":
	case "auto", "":
		lang = ""
	default:
		return fmt.Errorf("unknown language %q (use zh, en, or auto)", lang)
	}
	a.cfg.TUI.Language = lang
	if err := config.Save(a.cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}

// SetToolEnabled hides or restores tools matching pattern (wildcards allowed).
func (a *Agent) SetToolEnabled(pattern string, enabled bool) (int, error) {
	matched := a.tools.SetToolEnabled(pattern, enabled)
	if matched == 0 {
		return 0, fmt.Errorf("no tools match %q", pattern)
	}
	return matched, nil
}

// ToolboxSummary lists the tools available and the ones switched off.
func (a *Agent) ToolboxSummary() string {
	var names []string
	for _, def := range a.tools.Definitions() {
		names = append(names, def.Name)
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString("Tools (" + fmt.Sprint(len(names)) + " enabled):\n")
	sb.WriteString(strings.Join(names, ", "))
	if off := a.tools.DisabledTools(); len(off) > 0 {
		sb.WriteString("\n\nDisabled: " + strings.Join(off, ", "))
	}
	sb.WriteString("\n\nUsage: /toolbox off <pattern> · /toolbox on <pattern> · /toolbox all")
	return sb.String()
}

// FilePatch returns the git diff of one file (working tree plus index), or a
// hint when the file has no uncommitted changes.
func (a *Agent) FilePatch(ctx context.Context, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("path is required")
	}
	abs, err := pathutil.Resolve(a.WorkDir(), rel)
	if err != nil {
		return "", err
	}
	display, err := filepath.Rel(a.WorkDir(), abs)
	if err != nil {
		display = rel
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	out, err := a.git(ctx, "diff", "--no-color", "--", display)
	if err != nil {
		return "", fmt.Errorf("git diff: %s", strings.TrimSpace(out))
	}
	if strings.TrimSpace(out) == "" {
		if staged, err := a.git(ctx, "diff", "--cached", "--no-color", "--", display); err == nil && strings.TrimSpace(staged) != "" {
			out = staged
		}
	}
	if strings.TrimSpace(out) == "" {
		return fmt.Sprintf("no uncommitted changes for %s", display), nil
	}
	return out, nil
}

func (a *Agent) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = a.WorkDir()
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return strings.TrimRight(buf.String(), "\n"), err
}

// Identity summarises who the session is authenticated as.
func (a *Agent) Identity() string {
	provider := a.cfg.Default.Provider
	pc := a.cfg.Providers[provider]
	key := "not set"
	switch {
	case pc.APIKey != "":
		key = maskKey(pc.APIKey)
	case pc.BaseURL != "":
		key = "not set (using " + pc.BaseURL + ")"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Provider: %s\nModel: %s\nAPI key: %s\n", provider, a.cfg.Default.Model, key)
	if pc.BaseURL != "" {
		fmt.Fprintf(&sb, "Base URL: %s\n", pc.BaseURL)
	}
	fmt.Fprintf(&sb, "Working directory: %s\nMode: %s\n", a.WorkDir(), a.Mode())
	if cfgPath, err := config.Path(); err == nil {
		fmt.Fprintf(&sb, "Config: %s\n", cfgPath)
	}
	if a.session != nil {
		if cur := a.session.Current(); cur != nil {
			fmt.Fprintf(&sb, "Session: %s (%d messages)\n", cur.ID, len(cur.Messages))
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

func maskKey(key string) string {
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "…" + key[len(key)-4:]
}

// Logout removes the stored API key for the active provider.
func (a *Agent) Logout() (string, error) {
	name := a.cfg.Default.Provider
	pc, ok := a.cfg.Providers[name]
	if !ok || pc.APIKey == "" {
		return fmt.Sprintf("No stored API key for provider %q.", name), nil
	}
	pc.APIKey = ""
	a.cfg.Providers[name] = pc
	if err := config.Save(a.cfg); err != nil {
		return "", fmt.Errorf("save config: %w", err)
	}
	return fmt.Sprintf("Removed the stored API key for %q. Run `opentmd login` to sign in again.", name), nil
}

// TeamReport is one sub-agent's contribution to a /team run.
type TeamReport struct {
	Agent  string
	Report string
	Err    error
}

// RunTeam asks several custom agents (all of them when names is empty) to work
// on the same prompt in parallel and returns their combined reports.
func (a *Agent) RunTeam(ctx context.Context, prompt string, names []string, onStatus StatusHandler) (string, []TeamReport, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", nil, fmt.Errorf("team: prompt is required")
	}
	available := agentdef.Load(a.WorkDir())
	byName := map[string]agentdef.Agent{}
	for _, ag := range available {
		byName[strings.ToLower(ag.Name)] = ag
	}
	var chosen []agentdef.Agent
	if len(names) == 0 {
		chosen = available
	} else {
		for _, name := range names {
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" {
				continue
			}
			ag, ok := byName[name]
			if !ok {
				var have []string
				for _, x := range available {
					have = append(have, x.Name)
				}
				return "", nil, fmt.Errorf("team: unknown agent %q (available: %s)", name, strings.Join(have, ", "))
			}
			chosen = append(chosen, ag)
		}
	}
	if len(chosen) == 0 {
		return "", nil, fmt.Errorf("team: no custom agents defined (add <dir>/.opentmd/agents/<name>.md)")
	}
	if onStatus != nil {
		onStatus(fmt.Sprintf("team: %d agents working", len(chosen)))
	}

	reports := make([]TeamReport, len(chosen))
	var wg sync.WaitGroup
	for i, ag := range chosen {
		wg.Add(1)
		go func(i int, ag agentdef.Agent) {
			defer wg.Done()
			system := ag.Prompt + customAgentSuffix
			model := a.cfg.Default.Model
			if m := strings.TrimSpace(ag.Model); m != "" && !strings.EqualFold(m, "inherit") {
				model = m
			}
			def := ag
			out, err := a.runIsolated(ctx, prompt, system, model, &def)
			reports[i] = TeamReport{Agent: ag.Name, Report: out, Err: err}
		}(i, ag)
	}
	wg.Wait()

	var sb strings.Builder
	var failures []string
	for _, r := range reports {
		fmt.Fprintf(&sb, "## %s\n", r.Agent)
		if r.Err != nil {
			fmt.Fprintf(&sb, "failed: %v\n\n", r.Err)
			failures = append(failures, r.Agent)
			continue
		}
		body := strings.TrimSpace(r.Report)
		if body == "" {
			body = "(no report)"
		}
		sb.WriteString(body)
		sb.WriteString("\n\n")
	}
	if len(failures) > 0 {
		return strings.TrimRight(sb.String(), "\n"), reports, fmt.Errorf("team: %d agent(s) failed: %s", len(failures), strings.Join(failures, ", "))
	}
	return strings.TrimRight(sb.String(), "\n"), reports, nil
}

// SpecSummary lists the pinned specs.
func (a *Agent) SpecSummary() string {
	specs := spec.List(a.WorkDir())
	if len(specs) == 0 {
		return "No pinned specs. Pin one with /spec pin <path> [name]."
	}
	var sb strings.Builder
	for _, s := range specs {
		fmt.Fprintf(&sb, "- %s (%s, %d bytes)\n", s.Name, s.Path, len(s.Content))
	}
	return strings.TrimRight(sb.String(), "\n")
}

// PinSpec pins a spec document into the project.
func (a *Agent) PinSpec(path, name string) (string, error) {
	s, err := spec.Pin(a.WorkDir(), path, name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pinned spec %q → %s", s.Name, s.Path), nil
}

// UnpinSpec removes a pinned spec.
func (a *Agent) UnpinSpec(name string) error {
	return spec.Unpin(a.WorkDir(), name)
}

// ToolCallPreview renders the JSON arguments of a tool call for debugging.
func ToolCallPreview(args string) string {
	if strings.TrimSpace(args) == "" {
		return "(no arguments)"
	}
	var v any
	if err := json.Unmarshal([]byte(args), &v); err != nil {
		return args
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return args
	}
	return string(out)
}
