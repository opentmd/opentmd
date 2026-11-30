package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/shell"
)

const pwshDefaultTimeoutSec = 120

// registerSystemTools adds the self-description, skill listing, PowerShell and
// desktop-open tools that round out the atomcode tool surface.
func (r *Runtime) registerSystemTools() {
	r.Register(llm.ToolDefinition{
		Name: "describe_self",
		Description: "Describe this agent: working directory, model, enabled tools, loaded skills and rules, " +
			"permission mode and platform. Use it when the user asks what you can do or how you are configured.",
		Parameters: objParam(map[string]any{}),
	}, r.describeSelf)

	r.Register(llm.ToolDefinition{
		Name:        "list_skills",
		Description: "List available skills (name, description, source directory) without expanding them.",
		Parameters:  objParam(map[string]any{}),
	}, r.listSkills)

	r.Register(llm.ToolDefinition{
		Name: "pwsh",
		Description: "Run a PowerShell command explicitly (pwsh on Unix, powershell on Windows). " +
			"Use it only when the command relies on PowerShell syntax; prefer bash otherwise.",
		Parameters: objParam(map[string]any{
			"command":     strParam("PowerShell command to run"),
			"timeout_sec": intRange("Timeout in seconds (default 120, max 600)", 1, int(shell.MaxTimeout/time.Second)),
		}, "command"),
	}, r.pwsh)

	r.Register(llm.ToolDefinition{
		Name: "open_file",
		Description: "Open a file, directory or URL on the user's desktop with the platform handler " +
			"(xdg-open / open / start). Requires approval because it launches an external program.",
		Parameters: objParam(map[string]any{
			"target": strParam("File path, directory or URL to open"),
		}, "target"),
	}, r.openFile)
}

func (r *Runtime) describeSelf(_ context.Context, args json.RawMessage) (string, error) {
	if _, err := parseArgs[struct{}](args, "describe_self"); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("# OpenTMD agent\n\n")
	fmt.Fprintf(&sb, "- working directory: %s\n", r.WorkDir())
	fmt.Fprintf(&sb, "- platform: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if r.cfg != nil {
		model := r.cfg.Default.Model
		if model != "" {
			fmt.Fprintf(&sb, "- model: %s\n", model)
		}
		fmt.Fprintf(&sb, "- provider: %s\n", r.cfg.Default.Provider)
		fmt.Fprintf(&sb, "- max iterations: %d\n", r.cfg.Agent.MaxIterations)
	}
	fmt.Fprintf(&sb, "- permission mode: %s\n", permissionModeLabel(r))
	fmt.Fprintf(&sb, "- plan mode: %t\n", r.planMode)
	fmt.Fprintf(&sb, "- bash sandbox: %s\n", r.sandboxLabel())
	fmt.Fprintf(&sb, "- hooks: %t, mcp: %t, code graph: %t\n", r.hooks != nil, r.mcp != nil, r.graph != nil)

	var names []string
	for _, d := range r.Definitions() {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	fmt.Fprintf(&sb, "\n## Tools (%d)\n\n%s\n", len(names), strings.Join(names, ", "))

	if r.skills != nil {
		skills := r.skills.List()
		if len(skills) > 0 {
			sb.WriteString("\n## Skills\n\n")
			for _, s := range skills {
				fmt.Fprintf(&sb, "- %s: %s\n", s.Name, oneLine(s.Description))
			}
		}
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

func permissionModeLabel(r *Runtime) string {
	if r.opts.AutoApprove {
		return "auto-approve (all tools)"
	}
	return "ask before writes/shell"
}

func (r *Runtime) listSkills(_ context.Context, args json.RawMessage) (string, error) {
	if _, err := parseArgs[struct{}](args, "list_skills"); err != nil {
		return "", err
	}
	if r.skills == nil {
		return "no skills available", nil
	}
	skills := r.skills.List()
	if len(skills) == 0 {
		return "no skills available", nil
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	var sb strings.Builder
	for _, s := range skills {
		fmt.Fprintf(&sb, "%s\t%s\t%s\n", s.Name, oneLine(s.Description), s.Dir)
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

func (r *Runtime) pwsh(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		Command    string `json:"command"`
		TimeoutSec int    `json:"timeout_sec"`
	}](args, "pwsh")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Command) == "" {
		return "", fmt.Errorf("pwsh: command is required")
	}
	timeout := a.TimeoutSec
	if timeout <= 0 {
		timeout = pwshDefaultTimeoutSec
	}
	binary := "pwsh"
	if runtime.GOOS == "windows" {
		binary = "powershell"
	}
	if _, err := exec.LookPath(binary); err != nil {
		alt := "powershell"
		if binary == "powershell" {
			alt = "pwsh"
		}
		if _, err2 := exec.LookPath(alt); err2 == nil {
			binary = alt
		} else {
			return "", fmt.Errorf("pwsh: neither pwsh nor powershell found in PATH")
		}
	}
	payload, err := json.Marshal(bashArgs{
		Command:    binary + " -NoLogo -NoProfile -NonInteractive -Command " + shellQuote(a.Command),
		TimeoutSec: timeout,
	})
	if err != nil {
		return "", err
	}
	return r.bash(ctx, payload)
}

// shellQuote wraps s in single quotes for POSIX-ish shells; PowerShell accepts
// single-quoted literals too, so the same quoting works for the command string.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (r *Runtime) openFile(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[struct {
		Target string `json:"target"`
	}](args, "open_file")
	if err != nil {
		return "", err
	}
	target := strings.TrimSpace(a.Target)
	if target == "" {
		return "", fmt.Errorf("open_file: target is required")
	}
	isURL := strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:")
	if !isURL {
		if target, err = r.resolve(target); err != nil {
			return "", err
		}
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("open_file: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return fmt.Sprintf("opened %s", target), nil
}

func (r *Runtime) sandboxLabel() string {
	switch {
	case r.sandboxErr != nil:
		return "enabled but unavailable (bash fails closed)"
	case r.sandbox != nil:
		return r.sandbox.Describe()
	}
	return "off"
}
