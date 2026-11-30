package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
)

// newTestModel builds a Model that is safe to drive without an agent or a
// running tea.Program. HOME is redirected so nothing touches ~/.opentmd.
//
// It is seeded with one user message: refreshViewport renders the welcome
// screen (which needs an agent) when the transcript is empty.
func newTestModel(t *testing.T) *Model {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	th := loadTheme("dark")
	ta := textarea.New()
	ta.Focus()
	ta.SetWidth(60)
	return &Model{
		theme:        th,
		styles:       th.styles(),
		input:        ta,
		viewport:     viewport.New(80, 20),
		askCh:        make(chan string, 1),
		historyIndex: -1,
		width:        100,
		height:       40,
		messages:     []displayMsg{{kind: "user", text: "seed"}},
	}
}

// lastSystem returns the newest system message text, or "".
func lastSystem(m *Model) string {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].kind == "system" {
			return m.messages[i].text
		}
	}
	return ""
}

// lastOfKind returns the newest message text of kind, or "".
func lastOfKind(m *Model, kind string) string {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].kind == kind {
			return m.messages[i].text
		}
	}
	return ""
}

// anySystemContains reports whether any system message contains sub.
func anySystemContains(m *Model, sub string) bool {
	for _, msg := range m.messages {
		if msg.kind == "system" && strings.Contains(msg.text, sub) {
			return true
		}
	}
	return false
}

// cancelChat releases the context created by sendPrompt; the returned
// streamChat command is never executed in tests.
func cancelChat(t *testing.T, m *Model) {
	t.Helper()
	t.Cleanup(func() {
		if m.chatCancel != nil {
			m.chatCancel()
		}
	})
}
