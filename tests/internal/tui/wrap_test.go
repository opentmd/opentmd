package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/permission"
)

func TestWrapPlainText(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{"fits on one line", "a b c", 20, "a b c"},
		{"empty", "", 20, ""},
		{"whitespace-only paragraph", "   ", 20, ""},
		{"wraps at word boundary", "hello world", 10, "hello\nworld"},
		{"collapses whitespace", "a   b\tc", 20, "a b c"},
		{"keeps blank lines", "x\n\ny", 20, "x\n\ny"},
		{"splits long word", "abcdefghijklmnopqrstuvwxyz", 10, "abcdefghij\nklmnopqrst\nuvwxyz"},
		{"width clamped to 10", "aaaaaaaaaaaa", 3, "aaaaaaaaaa\naa"},
		{"double-width runes", "你好世界你好世界", 10, "你好世界你\n好世界"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := wrapPlainText(c.in, c.width); got != c.want {
				t.Fatalf("wrapPlainText(%q, %d) = %q, want %q", c.in, c.width, got, c.want)
			}
		})
	}
}

func TestSplitLongWordNarrowerThanRune(t *testing.T) {
	// A width smaller than one wide rune must still make progress.
	got := splitLongWord("你好", 1)
	if !reflect.DeepEqual(got, []string{"你", "好"}) {
		t.Fatalf("got %q", got)
	}
	if got := splitLongWord("", 5); len(got) != 0 {
		t.Fatalf("empty word should yield no parts, got %q", got)
	}
}

func TestTruncateAndOneLine(t *testing.T) {
	if got := truncate("  abc  ", 5); got != "abc" {
		t.Fatalf("truncate trims: got %q", got)
	}
	if got := truncate("abcdef", 3); got != "abc"+sym.Ellipsis {
		t.Fatalf("truncate cuts: got %q", got)
	}
	if got := oneLine("a\n  b   c", 10); got != "a b c" {
		t.Fatalf("oneLine collapses: got %q", got)
	}
	if got := oneLine("你好世界", 2); got != "你好…" {
		t.Fatalf("oneLine cuts by rune: got %q", got)
	}
}

func TestFormatTokenCount(t *testing.T) {
	cases := map[int]string{
		0:         "0",
		999:       "999",
		1000:      "1.0k",
		1500:      "1.5k",
		2_500_000: "2.5M",
	}
	for n, want := range cases {
		if got := formatTokenCount(n); got != want {
			t.Errorf("formatTokenCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestCollapseHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sep := string(os.PathSeparator)
	cases := []struct{ in, want string }{
		{home, "~"},
		{filepath.Join(home, "proj"), "~" + sep + "proj"},
		{home + "x", home + "x"}, // shared prefix but not a child
		{sep + "elsewhere", sep + "elsewhere"},
	}
	for _, c := range cases {
		if got := collapseHome(c.in); got != c.want {
			t.Errorf("collapseHome(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripCodeFenceLang(t *testing.T) {
	cases := []struct{ in, want string }{
		{"go\nfmt.Println()\n", "fmt.Println()\n"},
		{"\nfoo bar\nbaz", "foo bar\nbaz"}, // first line has a space: not a language tag
		{"plain", "plain"},
	}
	for _, c := range cases {
		if got := stripCodeFenceLang(c.in); got != c.want {
			t.Errorf("stripCodeFenceLang(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRenderMarkdownLiteVariants(t *testing.T) {
	s := loadTheme("dark").styles()
	if got := renderMarkdownLite("hello world", 10, s); got != "hello\nworld" {
		t.Fatalf("plain text should be wrapped verbatim, got %q", got)
	}
	out := renderMarkdownLite("intro\n```\n\n```\noutro", 40, s)
	if !strings.Contains(out, "intro") || !strings.Contains(out, "outro") || strings.Contains(out, "```") {
		t.Fatalf("empty fence should be dropped, got %q", out)
	}
	out = renderMarkdownLite("call `read_file` then\n```go\nx\n```", 40, s)
	if strings.Contains(out, "`") || !strings.Contains(out, "read_file") {
		t.Fatalf("inline/fenced markers should be stripped, got %q", out)
	}
}

func TestRenderOneMessageKinds(t *testing.T) {
	m := newTestModel(t)

	m.busy = true
	if out := m.renderOneMessage(displayMsg{kind: "assistant"}, 40, 0, 0); !strings.Contains(out, sym.Ellipsis) {
		t.Fatalf("empty assistant while busy should show spinner, got %q", out)
	}
	out := m.renderOneMessage(displayMsg{kind: "assistant", text: "partial"}, 40, 0, 0)
	if !strings.Contains(out, "partial") || !strings.Contains(out, sym.Cursor) {
		t.Fatalf("streaming assistant should show cursor, got %q", out)
	}

	m.busy = false
	out = m.renderOneMessage(displayMsg{kind: "assistant", text: "done"}, 40, 0, 0)
	if !strings.Contains(out, "done") || strings.Contains(out, sym.Cursor) {
		t.Fatalf("finished assistant should not show cursor, got %q", out)
	}
	if out := m.renderOneMessage(displayMsg{kind: "tool", text: "ls"}, 40, 0, -1); !strings.Contains(out, "ls") {
		t.Fatalf("tool message missing text: %q", out)
	}
	if out := m.renderOneMessage(displayMsg{kind: "user", text: "hi"}, 40, 0, -1); !strings.Contains(out, "hi") ||
		!strings.Contains(out, strings.TrimSpace(sym.Prompt)) {
		t.Fatalf("user echo missing chevron/text: %q", out)
	}
	for _, text := range []string{"✓ ok", "✗ bad", "⏹ stopped", "plain note"} {
		if out := m.renderOneMessage(displayMsg{kind: "system", text: text}, 40, 0, -1); !strings.Contains(out, text) {
			t.Errorf("system %q not rendered: %q", text, out)
		}
	}
}

func TestRenderMessagesGroupsTools(t *testing.T) {
	m := newTestModel(t)
	m.messages = []displayMsg{
		{kind: "user", text: "go"},
		{kind: "tool", text: "▸ read_file a"},
		{kind: "tool", text: "▸ grep b"},
		{kind: "assistant", text: "answer"},
	}
	out := m.renderMessages(60)
	if !strings.Contains(out, "2 个工具步骤") || !strings.Contains(out, "answer") {
		t.Fatalf("consecutive tool messages should collapse into one group, got %q", out)
	}
	if got := m.renderToolGroup([]string{"", "   "}, 60); got != "" {
		t.Fatalf("blank tool lines should render nothing, got %q", got)
	}
}

func TestShowApprovalSupersedesPendingRequest(t *testing.T) {
	m := newTestModel(t)
	m.approvalCh = make(chan approvalResponse, 2)

	m.showApproval(permission.Request{ID: "r1", Tool: "bash", Args: "ls -la"})
	if !strings.Contains(m.approvalShowMsg, "bash") || !strings.Contains(m.approvalShowMsg, "ls -la") {
		t.Fatalf("approval box missing tool/args: %q", m.approvalShowMsg)
	}

	m.showApproval(permission.Request{ID: "r2", Tool: "edit_file", Reason: "写文件"})
	select {
	case resp := <-m.approvalCh:
		if resp.id != "r1" || resp.decision != permission.Deny {
			t.Fatalf("superseded request should be denied, got %+v", resp)
		}
	default:
		t.Fatal("superseded request was left blocked")
	}
	if m.approvalPending == nil || m.approvalPending.ID != "r2" {
		t.Fatalf("pending should be r2, got %+v", m.approvalPending)
	}
	if !strings.Contains(m.approvalShowMsg, "写文件") {
		t.Fatalf("reason should be used as title: %q", m.approvalShowMsg)
	}
}

func TestHandleApprovalKey(t *testing.T) {
	cases := []struct {
		key  string
		want permission.Decision
		msg  string
	}{
		{"y", permission.AllowOnce, "已允许（一次）"},
		{"A", permission.AllowSession, "已允许（本会话）"},
		{"N", permission.Deny, "已拒绝"},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			m := newTestModel(t)
			m.approvalCh = make(chan approvalResponse, 1)
			m.approvalPending = &permission.Request{ID: "req"}
			m.approvalShowMsg = "box"
			if !m.handleApprovalKey(c.key) {
				t.Fatal("key not handled")
			}
			resp := <-m.approvalCh
			if resp.id != "req" || resp.decision != c.want {
				t.Fatalf("got %+v", resp)
			}
			if m.approvalPending != nil || m.approvalShowMsg != "" {
				t.Fatal("approval state not cleared")
			}
			if !strings.Contains(lastSystem(m), c.msg) {
				t.Fatalf("missing confirmation %q, got %q", c.msg, lastSystem(m))
			}
		})
	}

	m := newTestModel(t)
	m.approvalCh = make(chan approvalResponse, 1)
	if m.handleApprovalKey("y") {
		t.Fatal("no pending request: key must not be consumed")
	}
	m.approvalPending = &permission.Request{ID: "req"}
	if m.handleApprovalKey("z") || m.approvalPending == nil {
		t.Fatal("unrelated key must not resolve approval")
	}
}
