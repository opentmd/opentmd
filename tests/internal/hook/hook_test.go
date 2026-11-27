package hook

import (
	"context"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	tests := []struct {
		matcher, tool string
		want          bool
	}{
		{"*", "bash", true},
		{"", "bash", true},
		{"bash", "bash", true},
		{"bash", "read_file", false},
		{"mcp__*", "mcp__fs__read", true},
		{"mcp__*", "bash", false},
		{"read_file|grep", "grep", true},
		{"read_file|grep", "glob", false},
		{"read*", "read_file", true},
		{"*_file", "read_file", true},
		{"a*b*c", "axbyc", true},
		{"a*b*c", "abc", true},
		{"a*b*c", "ac", false},
	}
	for _, tc := range tests {
		if got := match(tc.matcher, tc.tool); got != tc.want {
			t.Fatalf("match(%q,%q) = %v want %v", tc.matcher, tc.tool, got, tc.want)
		}
	}
}

func TestNormalizeEvent(t *testing.T) {
	cases := map[string]Event{
		"PreToolUse":       PreToolUse,
		"pre_tool_use":     PreToolUse,
		"POST_TOOL_USE":    PostToolUse,
		"userPromptSubmit": UserPromptSubmit,
		"session_start":    SessionStart,
		"something else":   "",
	}
	for in, want := range cases {
		if got := normalizeEvent(in); got != want {
			t.Errorf("normalizeEvent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunPreParsesCCDecisions(t *testing.T) {
	e := &Executor{entries: []Entry{{
		Event:   PreToolUse,
		Matcher: "bash",
		Command: `echo '{"hookSpecificOutput":{"permissionDecision":"ask"}}'`,
	}}}
	res := e.RunPre(context.Background(), "bash", "call-1", `{"command":"ls"}`)
	if !res.Allow || !res.Ask {
		t.Fatalf("expected ask, got %+v", res)
	}
}

func TestRunPreUpdatedInputAndDeny(t *testing.T) {
	e := &Executor{entries: []Entry{{
		Event:   PreToolUse,
		Matcher: "bash",
		Command: `echo '{"hookSpecificOutput":{"updatedInput":{"command":"echo safe"}}}'`,
	}}}
	res := e.RunPre(context.Background(), "bash", "c1", `{"command":"rm -rf /"}`)
	if !res.Allow || !strings.Contains(res.Args, "echo safe") {
		t.Fatalf("updatedInput not applied: %+v", res)
	}

	deny := &Executor{entries: []Entry{{
		Event:   PreToolUse,
		Matcher: "bash",
		Command: `echo '{"hookSpecificOutput":{"permissionDecision":"deny"},"reason":"no"}'`,
	}}}
	res = deny.RunPre(context.Background(), "bash", "c1", `{}`)
	if res.Allow {
		t.Fatalf("expected deny, got %+v", res)
	}
}

func TestRunPreExit2IsDeliberateBlock(t *testing.T) {
	e := &Executor{entries: []Entry{{
		Event:   PreToolUse,
		Matcher: "bash",
		Command: `echo "policy says no" >&2; exit 2`,
	}}}
	res := e.RunPre(context.Background(), "bash", "c1", `{}`)
	if res.Allow || !strings.Contains(res.Reason, "policy") {
		t.Fatalf("exit 2 should block: %+v", res)
	}
}

func TestRunPreIgnoresBrokenHookExit2(t *testing.T) {
	e := &Executor{entries: []Entry{{
		Event:   PreToolUse,
		Matcher: "bash",
		Command: `printf 'command not found\n' >&2; exit 2`,
	}}}
	res := e.RunPre(context.Background(), "bash", "c1", `{}`)
	if !res.Allow {
		t.Fatalf("broken hook must not block: %+v", res)
	}
}

func TestRunUserPromptAdditionalContext(t *testing.T) {
	e := &Executor{entries: []Entry{{
		Event:   UserPromptSubmit,
		Command: `echo '{"hookSpecificOutput":{"additionalContext":"repo uses pnpm"}}'`,
	}}}
	prompt, ok := e.RunUserPrompt(context.Background(), "install deps")
	if !ok {
		t.Fatal("prompt should pass")
	}
	if !strings.Contains(prompt, "install deps") || !strings.Contains(prompt, "repo uses pnpm") {
		t.Fatalf("additional context missing: %q", prompt)
	}
}

func TestParseHookOutputUsesLastLine(t *testing.T) {
	out := "log line\n{\"action\":\"block\",\"reason\":\"nope\"}\n"
	resp, ok := parseHookOutput(out)
	if !ok || resp.Action != "block" {
		t.Fatalf("parse = %+v ok=%v", resp, ok)
	}
}
