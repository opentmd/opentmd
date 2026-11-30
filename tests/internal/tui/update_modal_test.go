package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/opentmd/opentmd-cli/internal/agent"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/lsp"
	"github.com/opentmd/opentmd-cli/internal/permission"
	"github.com/opentmd/opentmd-cli/internal/trust"
)

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestUpdateWindowSize(t *testing.T) {
	m := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !m.ready || m.width != 100 || m.height != 30 {
		t.Fatalf("size not applied: ready=%v %dx%d", m.ready, m.width, m.height)
	}
	if m.viewport.Height != 26 || m.viewport.Width != 100 {
		t.Fatalf("viewport = %dx%d, want 100x26", m.viewport.Width, m.viewport.Height)
	}

	// An open slash menu reserves room above the input.
	m.input.SetValue("/")
	m.adjustLayout()
	if m.viewport.Height != 30-4-m.slashMenuLineCount() {
		t.Fatalf("viewport height with menu = %d", m.viewport.Height)
	}

	// Tiny terminals keep a minimum viewport.
	m.input.SetValue("")
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 5})
	if m.viewport.Height != 8 {
		t.Fatalf("min viewport height = %d, want 8", m.viewport.Height)
	}
}

func TestUpdateTick(t *testing.T) {
	m := newTestModel(t)
	if _, cmd := m.Update(tickMsg{}); cmd == nil {
		t.Fatal("tick must reschedule itself")
	}
	if m.spinnerFrame != 0 || m.tickCount != 1 {
		t.Fatalf("idle tick: frame=%d count=%d", m.spinnerFrame, m.tickCount)
	}
	m.busy = true
	m.Update(tickMsg{})
	if m.spinnerFrame != 1 {
		t.Fatalf("busy tick should advance spinner, got %d", m.spinnerFrame)
	}
}

func TestUpdateStreamMessages(t *testing.T) {
	m := newTestModel(t)
	m.appendMsg("assistant", "")

	m.Update(noticeMsg{text: "note"})
	if lastSystem(m) != "note" {
		t.Fatalf("notice: %q", lastSystem(m))
	}

	m.Update(statusMsg{text: "▸ read a"})
	m.Update(statusMsg{text: "▸ read b"})
	if got := m.messages[len(m.messages)-1]; got.kind != "tool" || got.text != "▸ read a\n▸ read b" {
		t.Fatalf("consecutive status lines should merge: %+v", got)
	}

	m.Update(chunkMsg{content: "hel"})
	m.Update(chunkMsg{content: "lo"})
	if got := lastOfKind(m, "assistant"); got != "hello" {
		t.Fatalf("chunks: %q", got)
	}

	m.Update(qualityMsg{text: "build ok"})
	if m.lastQuality != "build ok" || lastSystem(m) != "build ok" {
		t.Fatal("quality result not recorded")
	}
	m.handleSlash("/quality status")
	if lastSystem(m) != "build ok" {
		t.Fatalf("/quality status should replay last result, got %q", lastSystem(m))
	}
}

func TestUpdateApprovalMsgAndKeys(t *testing.T) {
	m := newTestModel(t)
	m.approvalCh = make(chan approvalResponse, 1)
	m.Update(approvalMsg{req: permission.Request{ID: "r", Tool: "bash", Args: "rm x"}})
	if m.approvalPending == nil || m.approvalShowMsg == "" {
		t.Fatal("approval not shown")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if resp := <-m.approvalCh; resp.decision != permission.AllowSession {
		t.Fatalf("decision = %v", resp.decision)
	}
	if m.input.Value() != "" {
		t.Fatal("approval key must not leak into the input")
	}
}

func TestUpdateDoneMsg(t *testing.T) {
	cases := []struct {
		name string
		msg  doneMsg
		want string // expected last system message, "" for none
	}{
		{"error", doneMsg{err: errors.New("boom")}, "✗ 错误: boom"},
		{"max iterations", doneMsg{err: errors.New("cap"), stop: agent.StopReasonMaxIterations}, "✗ 已达回合上限: cap"},
		{"canceled is silent", doneMsg{err: context.Canceled}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newTestModel(t)
			m.busy = true
			m.chatCancel = func() {}
			m.Update(c.msg)
			if m.busy || m.chatCancel != nil {
				t.Fatal("done must clear busy state")
			}
			if got := lastSystem(m); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}

	m := newTestModel(t)
	m.appendMsg("assistant", "")
	m.busy = true
	m.Update(doneMsg{content: "final"})
	if lastOfKind(m, "assistant") != "final" {
		t.Fatalf("content should fill the empty reply, got %q", lastOfKind(m, "assistant"))
	}
}

func TestUpdateCompactAndLSPMessages(t *testing.T) {
	m := newTestModel(t)
	m.busy = true
	m.Update(compactDoneMsg{err: errors.New("too short")})
	if m.busy || lastSystem(m) != "✗ 压缩失败: too short" {
		t.Fatalf("compact error: busy=%v last=%q", m.busy, lastSystem(m))
	}

	m.Update(lspConnectMsg{ev: lsp.ConnectEvent{Started: true, Command: "gopls", Ext: "go"}})
	if lastSystem(m) != "✓ LSP gopls started (.go)" {
		t.Fatalf("lsp start: %q", lastSystem(m))
	}
	m.Update(lspConnectMsg{ev: lsp.ConnectEvent{Command: "pyright", Ext: "py", Error: "not found"}})
	if lastSystem(m) != "× LSP pyright failed (.py): not found" {
		t.Fatalf("lsp failure: %q", lastSystem(m))
	}
	n := len(m.messages)
	m.Update(lspConnectMsg{ev: lsp.ConnectEvent{Command: "x"}})
	if len(m.messages) != n {
		t.Fatal("neutral LSP event should not add a message")
	}
}

func TestUpdateKeyShortcuts(t *testing.T) {
	m := newTestModel(t)

	m.Update(runes("hi"))
	if m.input.Value() != "hi" {
		t.Fatalf("typed runes: %q", m.input.Value())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
	if m.input.Value() != "hi\n" {
		t.Fatalf("ctrl+j should insert newline: %q", m.input.Value())
	}
	m.input.SetValue("")

	m.input.SetValue(`line one \`)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.input.Value() != "line one\n" {
		t.Fatalf("backslash continuation: %q", m.input.Value())
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.input.Value() != "" {
		t.Fatalf("esc should clear input: %q", m.input.Value())
	}

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	if !m.verbose {
		t.Fatal("ctrl+o should toggle verbose")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyF2})
	if !m.mouseCapture {
		t.Fatal("f2 should toggle mouse capture")
	}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	if cmd == nil {
		t.Fatal("ctrl+d on empty input should quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("expected tea.QuitMsg")
	}
}

// TestCtrlUClearsInput is a regression test: /keys advertises "Ctrl+U 清空整行",
// but Update routes Ctrl+U to handleViewportScroll (isScrollKey) before the
// KeyCtrlU case, so the input was never cleared.
func TestCtrlUClearsInput(t *testing.T) {
	m := newTestModel(t)
	m.input.SetValue("draft")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if m.input.Value() != "" {
		t.Fatalf("input = %q", m.input.Value())
	}
}

func TestUpdateEscCancelsBusyTurn(t *testing.T) {
	m := newTestModel(t)
	canceled := false
	m.busy = true
	m.chatCancel = func() { canceled = true }
	m.input.SetValue("draft")
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !canceled || lastSystem(m) != "⏹ 已取消" {
		t.Fatalf("esc while busy: canceled=%v last=%q", canceled, lastSystem(m))
	}
	if m.input.Value() != "draft" {
		t.Fatal("cancelling output must keep the draft")
	}
}

func TestUpdateEnterRunsSlashCommand(t *testing.T) {
	m := newTestModel(t)
	m.Update(runes("/keys"))
	if !m.slashMenuVisible() || m.slashLastQuery != "/keys" {
		t.Fatalf("menu not synced: visible=%v last=%q", m.slashMenuVisible(), m.slashLastQuery)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.input.Value() != "" || !strings.Contains(lastSystem(m), "Ctrl+J / Alt+Enter") {
		t.Fatalf("enter should run /keys: input=%q last=%q", m.input.Value(), lastSystem(m))
	}
}

func TestKeyHelpers(t *testing.T) {
	if got := lastInputLine("a\nb\nc"); got != "c" {
		t.Fatalf("lastInputLine: %q", got)
	}
	if got := lastInputLine("solo"); got != "solo" {
		t.Fatalf("lastInputLine single: %q", got)
	}
	cont := map[string]bool{
		`abc\`:       true,
		"abc\\  \t":  true,
		"x\\\nabc":   false,
		"plain":      false,
		"x\nlast \\": true,
	}
	for in, want := range cont {
		if got := endsWithContinuation(in); got != want {
			t.Errorf("endsWithContinuation(%q) = %v", in, got)
		}
	}
	if got := stripContinuationLine("abc  \\  "); got != "abc" {
		t.Fatalf("stripContinuationLine: %q", got)
	}
	if got := stripContinuationLine("abc"); got != "abc" {
		t.Fatalf("stripContinuationLine no-op: %q", got)
	}

	m := newTestModel(t)
	if !m.shouldInsertNewline(tea.KeyMsg{Type: tea.KeyEnter, Alt: true}) {
		t.Fatal("alt+enter inserts newline")
	}
	if m.shouldInsertNewline(tea.KeyMsg{Type: tea.KeyEnter}) {
		t.Fatal("plain enter submits")
	}
	if !strings.Contains(keybindingsHelp(), "Ctrl+C") {
		t.Fatal("key help incomplete")
	}
}

func TestViewStates(t *testing.T) {
	m := newTestModel(t)
	if out := m.View(); !strings.Contains(out, "初始化 OpenTMD") {
		t.Fatalf("not-ready view: %q", out)
	}

	m.ready = true
	m.openProviderWizard()
	out := m.View()
	if !strings.Contains(out, "Provider 管理") || !strings.Contains(out, "配置 API Key") {
		t.Fatalf("modal view: %q", out)
	}
	m.closeModal()

	m.trustPending = true
	m.trustWorkDir = "/w/proj"
	if out := m.View(); !strings.Contains(out, "Workspace Trust Required") || !strings.Contains(out, "/w/proj") {
		t.Fatalf("trust view: %q", out)
	}
}

func TestTrustKeys(t *testing.T) {
	m := newTestModel(t)
	if m.handleTrustKey("a") {
		t.Fatal("no trust prompt: key must not be consumed")
	}

	m.trustPending = true
	m.trustWorkDir = t.TempDir()
	m.showTrustPrompt()
	if !strings.Contains(m.trustShowMsg, "> [a] Trust this workspace") {
		t.Fatalf("default selection: %q", m.trustShowMsg)
	}
	m.handleTrustKey("j")
	m.handleTrustKey("down") // clamped at 1
	if m.trustSelected != 1 || !strings.Contains(m.trustShowMsg, "> [q] Quit") {
		t.Fatalf("down: selected=%d", m.trustSelected)
	}
	m.handleTrustKey("k")
	m.handleTrustKey("up") // clamped at 0
	if m.trustSelected != 0 {
		t.Fatalf("up: selected=%d", m.trustSelected)
	}
	if m.handleTrustKey("x") {
		t.Fatal("unknown key must not be consumed")
	}

	if !m.handleTrustKey("enter") {
		t.Fatal("enter not handled")
	}
	if m.trustPending || !strings.HasPrefix(lastSystem(m), "✓ 已信任工作区") {
		t.Fatalf("trust not accepted: pending=%v last=%q", m.trustPending, lastSystem(m))
	}
	ok, err := trust.IsTrusted(m.trustWorkDir)
	if err != nil || !ok {
		t.Fatalf("workspace not persisted as trusted: %v %v", ok, err)
	}

	// requireTrustForDir is a no-op for trusted dirs and prompts otherwise.
	m.requireTrustForDir(m.trustWorkDir)
	if m.trustPending {
		t.Fatal("trusted dir should not prompt")
	}
	other := t.TempDir()
	m.requireTrustForDir(other)
	if !m.trustPending || m.trustWorkDir != other {
		t.Fatal("untrusted dir should prompt")
	}
	if !m.handleTrustKey("q") || m.trustPending {
		t.Fatal("q should dismiss the prompt")
	}
}

func TestProviderWizardNavigation(t *testing.T) {
	m := newTestModel(t)
	m.handleSlash("/provider")
	if m.modalKind != modalProviderMenu || len(m.modalItems) != 5 {
		t.Fatalf("wizard not opened: kind=%v items=%d", m.modalKind, len(m.modalItems))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.modalSelected != 4 {
		t.Fatalf("up should wrap to the last item, got %d", m.modalSelected)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	if m.modalSelected != 0 {
		t.Fatalf("ctrl+n should wrap to the first item, got %d", m.modalSelected)
	}
	if m.slashMenuVisible() || m.mentionMenuVisible() {
		t.Fatal("menus must be hidden behind a modal")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.modalActive() {
		t.Fatal("esc should close the modal")
	}

	m.openProviderPresetAdd()
	if out := m.renderModal(); !strings.Contains(out, "添加 Provider（预设）") {
		t.Fatalf("preset modal: %q", out)
	}
	m.modalItems = nil
	if out := m.renderModal(); !strings.Contains(out, "(无可用项)") {
		t.Fatalf("empty modal: %q", out)
	}
	m.handleModalKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.modalActive() {
		t.Fatal("enter on an empty list should close the modal")
	}
}

func TestProviderTextInputModal(t *testing.T) {
	m := newTestModel(t)
	m.beginProviderTextInput("apikey", "deepseek")
	if m.modalKind != modalTextInput || !m.modalTextMask || !strings.Contains(m.modalTextHint, "(deepseek)") {
		t.Fatalf("apikey input: kind=%v mask=%v hint=%q", m.modalKind, m.modalTextMask, m.modalTextHint)
	}
	for _, k := range []tea.KeyMsg{runes("sk-1"), {Type: tea.KeySpace}, runes("x"), {Type: tea.KeyBackspace}, {Type: tea.KeyBackspace}} {
		m.handleModalKey(k)
	}
	if m.modalTextBuf != "sk-1" {
		t.Fatalf("buffer = %q", m.modalTextBuf)
	}
	out := m.renderModal()
	if !strings.Contains(out, "输入 API Key") || strings.Contains(out, "sk-1") || !strings.Contains(out, "••••") {
		t.Fatalf("api key must be masked: %q", out)
	}
	m.handleModalKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.modalActive() || m.modalTextBuf != "" {
		t.Fatal("esc should reset the modal")
	}

	m.beginProviderTextInput("baseurl", "custom-llm")
	m.handleModalKey(runes("http://x"))
	out = m.renderModal()
	if m.modalTextMask || !strings.Contains(out, "输入 Base URL") || !strings.Contains(out, "http://x") {
		t.Fatalf("base url input: %q", out)
	}
}

func TestLoginWizardSteps(t *testing.T) {
	m := newTestModel(t)
	m.handleSlash("/login")
	if m.modalKind != modalLoginProvider || len(m.modalItems) != len(config.ProviderPresets) {
		t.Fatalf("login picker: kind=%v items=%d", m.modalKind, len(m.modalItems))
	}
	if out := m.renderModal(); !strings.Contains(out, "登录 — 选择 Provider") {
		t.Fatalf("picker render: %q", out)
	}

	preset := config.ProviderPresets[0]
	if !preset.NeedAPIKey {
		t.Skip("first preset no longer needs an API key")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.modalKind != modalLoginAPIKey || m.loginPreset != preset.Name {
		t.Fatalf("api key step: kind=%v preset=%q", m.modalKind, m.loginPreset)
	}

	// Empty key: Enter is swallowed and the step is kept.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.modalKind != modalLoginAPIKey {
		t.Fatal("empty key must not advance")
	}
	m.Update(runes("sk-secret"))
	if out := m.renderModal(); !strings.Contains(out, "登录 — API Key") || strings.Contains(out, "sk-secret") {
		t.Fatalf("key step render: %q", out)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.modalKind != modalLoginModel || m.loginAPIKey != "sk-secret" || m.modalTextBuf != preset.DefaultModel {
		t.Fatalf("model step: kind=%v key=%q buf=%q", m.modalKind, m.loginAPIKey, m.modalTextBuf)
	}
	if out := m.renderModal(); !strings.Contains(out, "登录 — 模型") {
		t.Fatalf("model step render: %q", out)
	}
	// Do not press Enter here: finishLogin needs a live agent.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.modalActive() || m.loginAPIKey != "" || m.loginPreset != "" {
		t.Fatal("esc should discard login state")
	}
}

// TestModalBackspaceKeepsUTF8 is a regression test: backspace in the text
// modals trims one byte, not one rune, so multibyte input becomes invalid
// UTF-8 (regression).
func TestModalBackspaceKeepsUTF8(t *testing.T) {
	m := newTestModel(t)
	m.beginProviderTextInput("baseurl", "x")
	m.handleModalKey(runes("地址"))
	m.handleModalKey(tea.KeyMsg{Type: tea.KeyBackspace})
	if !utf8.ValidString(m.modalTextBuf) || m.modalTextBuf != "地" {
		t.Fatalf("buffer = %q", m.modalTextBuf)
	}
}
