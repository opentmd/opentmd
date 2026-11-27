package tui

import (
	"os"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// useAltScreen decides whether bubbletea uses the alternate screen buffer.
// SSH sessions without a display cannot use X11/wl-clipboard and often block
// OSC52; disabling alt screen keeps terminal scrollback so users can select
// output with the mouse. Legacy Windows CMD also keeps scrollback without alt screen.
func useAltScreen() bool {
	switch os.Getenv("OPENTMD_NO_ALT_SCREEN") {
	case "1", "true", "yes":
		return false
	case "0", "false", "no":
		return true
	}
	if os.Getenv("OPENTMD_ALT_SCREEN") == "1" {
		return true
	}
	if os.Getenv("SSH_CONNECTION") != "" &&
		os.Getenv("DISPLAY") == "" &&
		os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	if runtime.GOOS == "windows" &&
		os.Getenv("WT_SESSION") == "" &&
		os.Getenv("ConEmuANSI") != "ON" {
		return false
	}
	return true
}

// mouseCaptureDefault reports whether the TUI starts with mouse capture
// (wheel scrolling). Default is selection mode so terminal right-click /
// drag copy-paste works out of the box. OPENTMD_MOUSE=1 enables capture;
// OPENTMD_NO_MOUSE=1 keeps selection mode (explicit no-op with the new default).
func mouseCaptureDefault() bool {
	switch os.Getenv("OPENTMD_MOUSE") {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}
	switch os.Getenv("OPENTMD_NO_MOUSE") {
	case "1", "true", "yes":
		return false
	case "0", "false", "no":
		return true
	}
	return false
}

func (m *Model) setMouseCapture(on bool) tea.Cmd {
	m.mouseCapture = on
	if on {
		m.appendSystem("✓ 滚轮模式：鼠标滚轮滚动对话（F2 或 /mouse off 切到选择模式以复制文字）")
		return tea.EnableMouseCellMotion
	}
	m.appendSystem("✓ 选择模式：可直接用鼠标拖拽选中并复制（Ctrl+Shift+C / 右键）；用 PgUp/PgDn 滚动，F2 或 /mouse on 恢复滚轮")
	return tea.DisableMouse
}

func (m *Model) toggleMouseCapture() tea.Cmd {
	return m.setMouseCapture(!m.mouseCapture)
}

func (m *Model) handleMouseCommand(args []string) tea.Cmd {
	if len(args) == 0 {
		return m.toggleMouseCapture()
	}
	switch strings.ToLower(args[0]) {
	case "on", "scroll":
		return m.setMouseCapture(true)
	case "off", "select":
		return m.setMouseCapture(false)
	default:
		m.appendSystem("用法: /mouse [on|off]  （无参数切换；off=选择模式，on=滚轮模式）")
		return nil
	}
}
