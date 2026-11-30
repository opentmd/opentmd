package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSlashQueryAndVisibility(t *testing.T) {
	m := newTestModel(t)

	m.input.SetValue("/he extra\nsecond line")
	if got := m.slashFirstLine(); got != "/he extra" {
		t.Fatalf("slashFirstLine = %q", got)
	}
	if got := m.slashQuery(); got != "/he" {
		t.Fatalf("slashQuery = %q", got)
	}
	if !m.slashMenuVisible() {
		t.Fatal("menu should be visible for a slash line")
	}

	m.input.SetValue("hello /help")
	if m.slashQuery() != "" || m.slashMenuVisible() {
		t.Fatal("non-slash input must not open the menu")
	}

	m.input.SetValue("/")
	m.modalKind = modalProviderMenu
	if m.slashMenuVisible() {
		t.Fatal("menu must stay hidden while a modal is open")
	}
}

func TestSlashMenuLineCount(t *testing.T) {
	m := newTestModel(t)
	cases := []struct {
		input string
		want  int
	}{
		{"/", slashMenuMaxVisible + 2}, // rows + hint + "more" indicator
		{"/he", 2},                     // one row + hint
		{"/zzzz", 2},                   // "no match" line + hint
		{"plain text", 0},
	}
	for _, c := range cases {
		m.input.SetValue(c.input)
		if got := m.slashMenuLineCount(); got != c.want {
			t.Errorf("slashMenuLineCount(%q) = %d, want %d", c.input, got, c.want)
		}
	}
}

func TestMoveSlashSelectionWrapsAndScrolls(t *testing.T) {
	m := newTestModel(t)
	m.input.SetValue("/")
	n := len(slashCommands)

	m.moveSlashSelection(tea.KeyUp)
	if m.slashSelected != n-1 || m.slashScroll != n-slashMenuMaxVisible {
		t.Fatalf("up from top: selected=%d scroll=%d", m.slashSelected, m.slashScroll)
	}
	m.moveSlashSelection(tea.KeyCtrlN)
	if m.slashSelected != 0 || m.slashScroll != 0 {
		t.Fatalf("down from bottom: selected=%d scroll=%d", m.slashSelected, m.slashScroll)
	}
}

func TestSyncSlashMenuResetsOnQueryChange(t *testing.T) {
	m := newTestModel(t)
	m.input.SetValue("/")
	m.syncSlashMenu()
	m.slashSelected = 3
	m.syncSlashMenu()
	if m.slashSelected != 3 {
		t.Fatalf("same query should keep selection, got %d", m.slashSelected)
	}

	m.input.SetValue("/he")
	m.syncSlashMenu()
	if m.slashSelected != 0 || m.slashLastQuery != "/he" {
		t.Fatalf("query change should reset: selected=%d last=%q", m.slashSelected, m.slashLastQuery)
	}

	m.input.SetValue("plain")
	m.syncSlashMenu()
	if m.slashLastQuery != "" {
		t.Fatalf("hidden menu should clear last query, got %q", m.slashLastQuery)
	}
}

func TestApplySlashCompletion(t *testing.T) {
	m := newTestModel(t)

	m.input.SetValue("/goa")
	m.applySlashCompletion()
	if got := m.input.Value(); got != "/goal " {
		t.Fatalf("command with args should get trailing space, got %q", got)
	}

	m.input.SetValue("/he\nbody")
	m.applySlashCompletion()
	if got := m.input.Value(); got != "/help\nbody" {
		t.Fatalf("completion should keep later lines, got %q", got)
	}
}

func TestRenderSlashMenu(t *testing.T) {
	m := newTestModel(t)

	m.input.SetValue("plain")
	if got := m.renderSlashMenu(); got != "" {
		t.Fatalf("hidden menu should render nothing, got %q", got)
	}

	m.input.SetValue("/")
	out := m.renderSlashMenu()
	if !strings.Contains(out, "/help") || !strings.Contains(out, "more below") || !strings.Contains(out, "Tab 补全") {
		t.Fatalf("unexpected menu: %q", out)
	}

	m.slashSelected = len(slashCommands) - 1
	out = m.renderSlashMenu()
	if !strings.Contains(out, slashCommands[len(slashCommands)-1].Name) || !strings.Contains(out, "more above") {
		t.Fatalf("menu should scroll to the selection: %q", out)
	}

	m.input.SetValue("/zzzz")
	if out := m.renderSlashMenu(); !strings.Contains(out, "无匹配命令") {
		t.Fatalf("expected no-match hint, got %q", out)
	}
}

func TestHandleSlashMenuKey(t *testing.T) {
	enter := tea.KeyMsg{Type: tea.KeyEnter}

	t.Run("enter picks highlighted command for a prefix", func(t *testing.T) {
		m := newTestModel(t)
		m.input.SetValue("/he")
		handled, _, _ := m.handleSlashMenuKey(enter)
		if !handled {
			t.Fatal("enter not handled")
		}
		if m.input.Value() != "" {
			t.Fatalf("input should be cleared, got %q", m.input.Value())
		}
		if !strings.Contains(lastSystem(m), "可用命令:") {
			t.Fatalf("expected /help output, got %q", lastSystem(m))
		}
	})

	t.Run("enter keeps typed arguments", func(t *testing.T) {
		m := newTestModel(t)
		m.input.SetValue("/followup set ping")
		if handled, _, _ := m.handleSlashMenuKey(enter); !handled {
			t.Fatal("enter not handled")
		}
		if m.followup != "ping" {
			t.Fatalf("followup = %q", m.followup)
		}
	})

	t.Run("tab completes and arrows move", func(t *testing.T) {
		m := newTestModel(t)
		m.input.SetValue("/he")
		if handled, _, _ := m.handleSlashMenuKey(tea.KeyMsg{Type: tea.KeyTab}); !handled || m.input.Value() != "/help" {
			t.Fatalf("tab: handled=%v value=%q", handled, m.input.Value())
		}
		m.input.SetValue("/")
		if handled, _, _ := m.handleSlashMenuKey(tea.KeyMsg{Type: tea.KeyDown}); !handled || m.slashSelected != 1 {
			t.Fatalf("down: handled=%v selected=%d", handled, m.slashSelected)
		}
	})

	t.Run("ignored keys", func(t *testing.T) {
		m := newTestModel(t)
		m.input.SetValue("plain")
		if handled, _, _ := m.handleSlashMenuKey(enter); handled {
			t.Fatal("menu hidden: must not handle")
		}
		m.input.SetValue("/he")
		if handled, _, _ := m.handleSlashMenuKey(tea.KeyMsg{Type: tea.KeyEnter, Alt: true}); handled {
			t.Fatal("alt+enter must fall through (newline)")
		}
		m.input.SetValue("/zzzz")
		if handled, _, _ := m.handleSlashMenuKey(enter); handled {
			t.Fatal("no matches: must not handle")
		}
	})
}

// TestHandleSlashAgentFreeCommands covers commands whose handlers do not need
// an agent, including alias resolution through slashAliases.
func TestHandleSlashAgentFreeCommands(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"/help", "可用命令:"},
		{"/keys", "Ctrl+J / Alt+Enter"},
		{"/stop", "当前没有运行中的 /goal 或 /loop"},
		{"/nope", "未知命令: /nope"},
		{"/cd", "用法: /cd <目录|书签>"},
		{"/quality status", "还没有运行过 /quality"},
		{"/guide", "OpenTMD 使用指南"},
		{"/errors show", "工具详情: 显示"},
		{"/errors bogus", "用法: /errors"},
		{"/auto-run on", "Auto-run: 开启"},
		{"/auto-run bogus", "用法: /auto-run"},
		{"/auto status", "Auto-run: 关闭"},
		{"/autonomy off", "Auto-run: 关闭"},
		{"/bg list", "无后台 session"},
		{"/background help", "后台会话:"},
		{"/bg drop", "用法: /bg drop <N>"},
		{"/bg drop 3", "无效序号"},
		{"/mouse bogus", "用法: /mouse"},
		{"/goal", "当前没有 /goal 或 /loop"},
		{"/goal clear", "当前没有 /goal"},
		{"/loop", "当前没有 /goal 或 /loop"},
		{"/loop stop", "当前没有 /loop"},
		{"/loop 5s x", "间隔范围"},
		{"/followup", "没有待发送的 followup"},
		{"/followup set", "用法: /followup set"},
		{"/cancel-all", "已取消"},
		{"/copy bogus", "用法: /copy"},
		{"/copy code", "没有可复制的 AI 回复"},
		{"/cd unpin", "用法: /cd unpin <name>"},
		{"/schedule bogus", "用法: /schedule"},
		{"/schedule add 30m", "用法: /schedule add"},
		{"/schedule remove", "用法: /schedule remove"},
	}
	for _, c := range cases {
		t.Run(c.input, func(t *testing.T) {
			m := newTestModel(t)
			m.handleSlash(c.input) // returned commands are never executed
			if got := lastSystem(m); !strings.Contains(got, c.want) {
				t.Fatalf("%s: want %q in %q", c.input, c.want, got)
			}
		})
	}
}

func TestHandleSlashQuitAliases(t *testing.T) {
	for _, in := range []string{"/quit", "/exit", "/q"} {
		m := newTestModel(t)
		_, cmd := m.handleSlash(in)
		if cmd == nil {
			t.Fatalf("%s: expected quit command", in)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatalf("%s: expected tea.QuitMsg", in)
		}
	}
}

func TestHandleSlashBusyGuards(t *testing.T) {
	cases := []struct{ input, want string }{
		{"/review", "当前有任务在运行，请稍后再试"},
		{"/rewind 1", "当前有任务在运行；先 Esc"},
		{"/goal ship", "请稍后再设置目标"},
		{"/loop 5m check", "请稍后再启动循环"},
	}
	for _, c := range cases {
		m := newTestModel(t)
		m.busy = true
		m.handleSlash(c.input)
		if got := lastSystem(m); !strings.Contains(got, c.want) {
			t.Errorf("%s: want %q in %q", c.input, c.want, got)
		}
	}
}

func TestHandleSlashMouseToggle(t *testing.T) {
	m := newTestModel(t)
	if _, cmd := m.handleSlash("/mouse on"); cmd == nil || !m.mouseCapture {
		t.Fatal("/mouse on should enable capture")
	}
	if _, cmd := m.handleSlash("/select off"); cmd == nil || m.mouseCapture {
		t.Fatal("/select off should disable capture")
	}
	m.handleSlash("/mouse")
	if !m.mouseCapture {
		t.Fatal("/mouse without args should toggle")
	}
}

func TestHandleSlashSaveWritesTranscript(t *testing.T) {
	m := newTestModel(t)
	m.messages = append(m.messages,
		displayMsg{kind: "assistant", text: "reply"},
		displayMsg{kind: "tool", text: "ls"},
	)
	path := filepath.Join(t.TempDir(), "out.txt")
	m.handleSlash("/save " + path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("export not written: %v", err)
	}
	want := "You: seed\nAssistant: reply\n[tool] ls\n"
	if string(data) != want {
		t.Fatalf("export = %q, want %q", data, want)
	}
	if !strings.Contains(lastSystem(m), "已导出到") {
		t.Fatalf("missing confirmation: %q", lastSystem(m))
	}

	bad := filepath.Join(t.TempDir(), "missing-dir", "x.txt")
	m.handleSlash("/transcript " + bad)
	if !strings.Contains(lastSystem(m), "导出失败") {
		t.Fatalf("expected failure message, got %q", lastSystem(m))
	}
}
