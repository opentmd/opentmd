package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/opentmd/opentmd-cli/internal/tool"
)

func newAskModel() *Model {
	return &Model{askCh: make(chan string, 1)}
}

func TestAskModalOptionSelection(t *testing.T) {
	m := newAskModel()
	m.openAsk(tool.AskRequest{Question: "which?", Options: []string{"a", "b", "c"}})
	if m.modalKind != modalAsk {
		t.Fatal("modal should be modalAsk")
	}
	if !m.modalActive() {
		t.Fatal("modal should be active")
	}
	// Number key picks the matching option.
	if !m.handleAskKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}}) {
		t.Fatal("key not handled")
	}
	select {
	case got := <-m.askCh:
		if got != "b" {
			t.Fatalf("want b, got %q", got)
		}
	default:
		t.Fatal("no answer sent")
	}
	if m.modalActive() {
		t.Fatal("modal should close after answering")
	}

	// Enter confirms the highlighted option.
	m.openAsk(tool.AskRequest{Question: "which?", Options: []string{"a", "b"}})
	m.handleAskKey(tea.KeyMsg{Type: tea.KeyDown})
	m.handleAskKey(tea.KeyMsg{Type: tea.KeyEnter})
	if got := <-m.askCh; got != "b" {
		t.Fatalf("want b, got %q", got)
	}
}

func TestAskModalFreeText(t *testing.T) {
	m := newAskModel()
	m.openAsk(tool.AskRequest{Question: "name?", Default: "x"})
	if len(m.modalItems) != 0 {
		t.Fatal("free-text ask should have no options")
	}
	if m.modalTextBuf != "x" {
		t.Fatalf("default not pre-filled: %q", m.modalTextBuf)
	}
	m.handleAskKey(tea.KeyMsg{Type: tea.KeyBackspace})
	m.handleAskKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y z")})
	m.handleAskKey(tea.KeyMsg{Type: tea.KeyEnter})
	if got := <-m.askCh; got != "y z" {
		t.Fatalf("want %q, got %q", "y z", got)
	}
}

func TestAskModalEscDismisses(t *testing.T) {
	m := newAskModel()
	m.openAsk(tool.AskRequest{Question: "which?", Options: []string{"a"}})
	m.handleAskKey(tea.KeyMsg{Type: tea.KeyEsc})
	select {
	case got := <-m.askCh:
		if got != "" {
			t.Fatalf("esc should send empty answer, got %q", got)
		}
	default:
		t.Fatal("esc did not answer")
	}
	if m.modalActive() {
		t.Fatal("modal should close")
	}
}

func TestAskModalRender(t *testing.T) {
	m := newAskModel()
	m.width, m.height = 100, 40
	m.openAsk(tool.AskRequest{Question: "pick a target", Options: []string{"api", "web"}})
	out := m.renderModal()
	if !strings.Contains(out, "pick a target") || !strings.Contains(out, "api") {
		t.Fatalf("unexpected render: %s", out)
	}
	m.openAsk(tool.AskRequest{Question: "free text"})
	out = m.renderModal()
	if !strings.Contains(out, "free text") || !strings.Contains(out, "Enter") {
		t.Fatalf("unexpected render: %s", out)
	}
}

func TestResolveAskWithoutProgram(t *testing.T) {
	m := newAskModel()
	answer, err := m.resolveAsk(context.Background(), tool.AskRequest{Question: "q"})
	if err != nil || answer != "" {
		t.Fatalf("want empty answer, got %q / %v", answer, err)
	}
}
