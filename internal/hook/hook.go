package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"os/exec"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/shell"
)

type Event string

const (
	PreToolUse       Event = "PreToolUse"
	PostToolUse      Event = "PostToolUse"
	UserPromptSubmit Event = "UserPromptSubmit"
	SessionStart     Event = "SessionStart"
	Stop             Event = "Stop"
	SubagentStop     Event = "SubagentStop"
	PreCompact       Event = "PreCompact"
	Notification     Event = "Notification"
)

type Entry struct {
	Event     Event  `json:"event"`
	Matcher   string `json:"matcher"`
	Command   string `json:"command"`
	TimeoutMS int    `json:"timeout_ms"`
	Disabled  bool   `json:"disabled"`
}

type Config struct {
	Hooks map[string]Entry `json:"hooks"`
}

type PreResult struct {
	Allow  bool
	Reason string
	Args   string
	// Ask routes the call to the interactive approval UI even when the
	// built-in classifier would auto-approve it.
	Ask bool
}

type Executor struct {
	entries []Entry
	workDir string
}

// Summary lists loaded hooks one per line for display.
func (e *Executor) Summary() []string {
	if e == nil {
		return nil
	}
	var out []string
	for _, h := range e.entries {
		state := ""
		if h.Disabled {
			state = " [disabled]"
		}
		m := h.Matcher
		if m == "" {
			m = "*"
		}
		out = append(out, fmt.Sprintf("%s  %s  → %s%s", h.Event, m, h.Command, state))
	}
	return out
}

func Load(workDir string) (*Executor, error) {
	var all []Entry
	if cfgDir, err := config.Dir(); err == nil {
		if e, err := loadFile(filepath.Join(cfgDir, "hooks.json")); err == nil {
			all = append(all, e...)
		}
	}
	for _, name := range []string{".hooks.json", filepath.Join(".opentmd", "hooks.json")} {
		if e, err := loadFile(filepath.Join(workDir, name)); err == nil {
			all = append(all, e...)
		}
	}
	return &Executor{entries: all, workDir: workDir}, nil
}

func loadFile(path string) ([]Entry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range cfg.Hooks {
		if e.Disabled || e.Command == "" {
			continue
		}
		e.Event = normalizeEvent(string(e.Event))
		if e.Event == "" {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// normalizeEvent accepts both CC names (PreToolUse) and lower_snake variants.
func normalizeEvent(s string) Event {
	key := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "_", ""))
	switch key {
	case "pretooluse", "pretool":
		return PreToolUse
	case "posttooluse", "posttool":
		return PostToolUse
	case "userpromptsubmit", "userprompt":
		return UserPromptSubmit
	case "sessionstart", "session":
		return SessionStart
	case "stop":
		return Stop
	case "subagentstop":
		return SubagentStop
	case "precompact":
		return PreCompact
	case "notification":
		return Notification
	}
	return ""
}

// ccPayload is the Claude Code-compatible stdin document.
type ccPayload struct {
	HookEventName string         `json:"hook_event_name"`
	ToolName      string         `json:"tool_name,omitempty"`
	CallID        string         `json:"call_id,omitempty"`
	ToolInput     map[string]any `json:"tool_input,omitempty"`
	ToolResponse  any            `json:"tool_response,omitempty"`
	Prompt        string         `json:"prompt,omitempty"`
	Cwd           string         `json:"cwd,omitempty"`

	StopHookActive    bool   `json:"stop_hook_active,omitempty"`
	LastMessage       string `json:"last_assistant_message,omitempty"`
	Trigger           string `json:"trigger,omitempty"`
	CustomInstruction string `json:"custom_instructions,omitempty"`
	Message           string `json:"message,omitempty"`
	NotificationType  string `json:"notification_type,omitempty"`
}

type ccOutput struct {
	Action             string `json:"action"`
	Decision           string `json:"decision"`
	Reason             string `json:"reason"`
	Args               string `json:"args"`
	Prompt             string `json:"prompt"`
	HookSpecificOutput struct {
		PermissionDecision string         `json:"permissionDecision"`
		UpdatedInput       map[string]any `json:"updatedInput"`
		AdditionalContext  string         `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

func (e *Executor) RunPre(ctx context.Context, tool, callID, args string) PreResult {
	result := PreResult{Allow: true, Args: args}
	for _, h := range e.entries {
		if h.Event != PreToolUse || !match(h.Matcher, tool) {
			continue
		}
		payload := ccPayload{
			HookEventName: string(PreToolUse),
			ToolName:      tool,
			CallID:        callID,
			Cwd:           e.workDir,
		}
		if json.Unmarshal([]byte(args), &payload.ToolInput) != nil {
			payload.ToolInput = nil
		}
		stdin, _ := json.Marshal(payload)
		out, err := e.run(ctx, h, map[string]string{
			"OPENTMD_HOOK_EVENT":   string(PreToolUse),
			"OPENTMD_TOOL_NAME":    tool,
			"OPENTMD_HOOK_CONTEXT": args,
		}, string(stdin))
		if err != nil {
			if code, output, ok := exitStatus(err); ok && code == 2 && deliberateExit2(output) {
				return PreResult{Allow: false, Reason: firstLine(output)}
			}
			continue
		}
		resp, ok := parseHookOutput(out)
		if !ok {
			continue
		}
		switch strings.ToLower(resp.Action) {
		case "block", "deny":
			return PreResult{Allow: false, Reason: resp.Reason}
		case "modify":
			if resp.Args != "" {
				result.Args = resp.Args
			}
		}
		switch strings.ToLower(resp.HookSpecificOutput.PermissionDecision) {
		case "deny", "block":
			return PreResult{Allow: false, Reason: resp.Reason}
		case "ask":
			result.Ask = true
			if resp.Reason != "" {
				result.Reason = resp.Reason
			}
		}
		if resp.HookSpecificOutput.UpdatedInput != nil {
			if b, err := json.Marshal(resp.HookSpecificOutput.UpdatedInput); err == nil {
				result.Args = string(b)
			}
		}
	}
	return result
}

func (e *Executor) RunPost(ctx context.Context, tool, callID, args, result string) {
	for _, h := range e.entries {
		if h.Event != PostToolUse || !match(h.Matcher, tool) {
			continue
		}
		payload := ccPayload{
			HookEventName: string(PostToolUse),
			ToolName:      tool,
			CallID:        callID,
			ToolResponse:  result,
			Cwd:           e.workDir,
		}
		if json.Unmarshal([]byte(args), &payload.ToolInput) != nil {
			payload.ToolInput = nil
		}
		stdin, _ := json.Marshal(payload)
		_, _ = e.run(ctx, h, map[string]string{
			"OPENTMD_HOOK_EVENT": string(PostToolUse),
			"OPENTMD_TOOL_NAME":  tool,
		}, string(stdin))
	}
}

func (e *Executor) RunUserPrompt(ctx context.Context, prompt string) (string, bool) {
	for _, h := range e.entries {
		if h.Event != UserPromptSubmit {
			continue
		}
		payload, _ := json.Marshal(ccPayload{
			HookEventName: string(UserPromptSubmit),
			Prompt:        prompt,
			Cwd:           e.workDir,
		})
		out, err := e.run(ctx, h, map[string]string{
			"OPENTMD_HOOK_EVENT": string(UserPromptSubmit),
		}, string(payload))
		if err != nil {
			if code, output, ok := exitStatus(err); ok && code == 2 && deliberateExit2(output) {
				return firstLine(output), false
			}
			continue
		}
		resp, ok := parseHookOutput(out)
		if !ok {
			continue
		}
		if strings.ToLower(resp.Action) == "block" ||
			strings.EqualFold(resp.HookSpecificOutput.PermissionDecision, "deny") {
			return resp.Reason, false
		}
		if resp.Prompt != "" {
			prompt = resp.Prompt
		}
		if extra := strings.TrimSpace(resp.HookSpecificOutput.AdditionalContext); extra != "" {
			prompt += "\n\n" + extra
		}
	}
	return prompt, true
}

// RunStop runs Stop / SubagentStop hooks after the agent finished a turn. It
// reports block=true with a reason when a hook wants the agent to keep going.
// When active is true (a previous block already continued this turn) blocks are
// ignored so a hook cannot loop the agent forever.
func (e *Executor) RunStop(ctx context.Context, ev Event, lastMessage string, active bool) (reason string, block bool) {
	if e == nil {
		return "", false
	}
	for _, h := range e.entries {
		if h.Event != ev {
			continue
		}
		stdin, _ := json.Marshal(ccPayload{
			HookEventName:  string(ev),
			Cwd:            e.workDir,
			StopHookActive: active,
			LastMessage:    lastMessage,
		})
		out, err := e.run(ctx, h, map[string]string{"OPENTMD_HOOK_EVENT": string(ev)}, string(stdin))
		if err != nil {
			if code, output, ok := exitStatus(err); ok && code == 2 && deliberateExit2(output) && !active {
				return firstLine(output), true
			}
			continue
		}
		resp, ok := parseHookOutput(out)
		if !ok || active {
			continue
		}
		if strings.EqualFold(resp.Decision, "block") || strings.EqualFold(resp.Action, "block") {
			if resp.Reason == "" {
				resp.Reason = "blocked by hook"
			}
			return resp.Reason, true
		}
	}
	return "", false
}

// RunPreCompact runs PreCompact hooks and returns any additionalContext they
// emit, to be used as extra focus for the summary.
func (e *Executor) RunPreCompact(ctx context.Context, trigger, focus string) string {
	if e == nil {
		return ""
	}
	var extras []string
	for _, h := range e.entries {
		if h.Event != PreCompact {
			continue
		}
		stdin, _ := json.Marshal(ccPayload{
			HookEventName:     string(PreCompact),
			Cwd:               e.workDir,
			Trigger:           trigger,
			CustomInstruction: focus,
		})
		out, err := e.run(ctx, h, map[string]string{"OPENTMD_HOOK_EVENT": string(PreCompact)}, string(stdin))
		if err != nil {
			continue
		}
		if resp, ok := parseHookOutput(out); ok {
			if extra := strings.TrimSpace(resp.HookSpecificOutput.AdditionalContext); extra != "" {
				extras = append(extras, extra)
			}
		}
	}
	return strings.Join(extras, "\n")
}

// RunNotification runs Notification hooks. They are informational only.
func (e *Executor) RunNotification(ctx context.Context, kind, message string) {
	if e == nil {
		return
	}
	for _, h := range e.entries {
		if h.Event != Notification || !match(h.Matcher, kind) {
			continue
		}
		stdin, _ := json.Marshal(ccPayload{
			HookEventName:    string(Notification),
			Cwd:              e.workDir,
			Message:          message,
			NotificationType: kind,
		})
		_, _ = e.run(ctx, h, map[string]string{"OPENTMD_HOOK_EVENT": string(Notification)}, string(stdin))
	}
}

func parseHookOutput(out string) (ccOutput, bool) {
	line := lastLine(out)
	if line == "" {
		return ccOutput{}, false
	}
	var resp ccOutput
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return ccOutput{}, false
	}
	return resp, true
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return "blocked by hook"
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func match(matcher, tool string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	for _, alt := range strings.Split(matcher, "|") {
		if globMatch(strings.TrimSpace(alt), tool) {
			return true
		}
	}
	return false
}

// globMatch is a linear glob supporting only '*'.
func globMatch(pattern, s string) bool {
	if pattern == "" {
		return s == ""
	}
	if pattern == "*" {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return pattern == s
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for i := 1; i < len(parts); i++ {
		if parts[i] == "" {
			continue
		}
		if i == len(parts)-1 {
			return strings.HasSuffix(s, parts[i])
		}
		idx := strings.Index(s, parts[i])
		if idx < 0 {
			return false
		}
		s = s[idx+len(parts[i]):]
	}
	return true
}

type exitError struct {
	code   int
	output string
}

func (e *exitError) Error() string {
	return fmt.Sprintf("hook exited %d: %s", e.code, e.output)
}

func exitStatus(err error) (int, string, bool) {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if he, ok := err.(*exitError); ok {
			return he.code, he.output, true
		}
		return ee.ExitCode(), "", true
	}
	if he, ok := err.(*exitError); ok {
		return he.code, he.output, true
	}
	return 0, "", false
}

// deliberateExit2 ignores exit 2 caused by a broken hook script, where the
// shell itself failed before producing a decision.
func deliberateExit2(output string) bool {
	out := strings.TrimSpace(output)
	if out == "" {
		return false
	}
	low := strings.ToLower(out)
	if strings.Contains(low, "can't open file") || strings.Contains(low, "command not found") {
		return false
	}
	return true
}

func (e *Executor) run(ctx context.Context, h Entry, env map[string]string, stdin string) (string, error) {
	timeout := time.Duration(h.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := shell.CommandContext(ctx, h.Command)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := strings.TrimSpace(buf.String())
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return out, &exitError{code: ee.ExitCode(), output: out}
		}
		return out, err
	}
	return out, nil
}
