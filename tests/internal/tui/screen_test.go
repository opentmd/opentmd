package tui

import "testing"

func TestUseAltScreenExplicitOverride(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "1.2.3.4 12345 5.6.7.8 22")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")

	t.Setenv("OPENTMD_ALT_SCREEN", "1")
	if !useAltScreen() {
		t.Fatal("OPENTMD_ALT_SCREEN=1 should force alt screen on")
	}

	t.Setenv("OPENTMD_ALT_SCREEN", "")
	t.Setenv("OPENTMD_NO_ALT_SCREEN", "1")
	if useAltScreen() {
		t.Fatal("OPENTMD_NO_ALT_SCREEN=1 should force alt screen off")
	}
}

func TestMouseCaptureDefault(t *testing.T) {
	t.Setenv("OPENTMD_MOUSE", "")
	t.Setenv("OPENTMD_NO_MOUSE", "")
	if mouseCaptureDefault() {
		t.Fatal("selection mode (no capture) should be the default")
	}
	t.Setenv("OPENTMD_MOUSE", "1")
	if !mouseCaptureDefault() {
		t.Fatal("OPENTMD_MOUSE=1 should enable wheel capture")
	}
	t.Setenv("OPENTMD_MOUSE", "")
	t.Setenv("OPENTMD_NO_MOUSE", "1")
	if mouseCaptureDefault() {
		t.Fatal("OPENTMD_NO_MOUSE=1 should stay in selection mode")
	}
	t.Setenv("OPENTMD_NO_MOUSE", "0")
	if !mouseCaptureDefault() {
		t.Fatal("OPENTMD_NO_MOUSE=0 should enable wheel capture")
	}
}

func TestHandleMouseCommand(t *testing.T) {
	m := &Model{mouseCapture: true}
	if cmd := m.handleMouseCommand(nil); cmd == nil || m.mouseCapture {
		t.Fatal("/mouse should toggle into selection mode")
	}
	if cmd := m.handleMouseCommand([]string{"on"}); cmd == nil || !m.mouseCapture {
		t.Fatal("/mouse on should enable capture")
	}
	if cmd := m.handleMouseCommand([]string{"off"}); cmd == nil || m.mouseCapture {
		t.Fatal("/mouse off should disable capture")
	}
	if cmd := m.handleMouseCommand([]string{"bogus"}); cmd != nil || m.mouseCapture {
		t.Fatal("invalid arg should not change mode")
	}
}
