package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/opentmd/opentmd-cli/internal/tool"
)

// askTimeout bounds how long an unanswered question blocks the turn.
const askTimeout = 10 * time.Minute

// askMsg asks the TUI to show the ask_user modal for a pending tool call.
type askMsg struct{ req tool.AskRequest }

// resolveAsk is installed on the agent so the ask_user tool can block until the
// user answers. It fails closed when no UI is attached.
func (m *Model) resolveAsk(ctx context.Context, req tool.AskRequest) (string, error) {
	if m.program == nil || m.askCh == nil {
		return "", nil
	}
	m.program.Send(askMsg{req: req})
	// A dismissed or forgotten modal must not hang the turn forever.
	timeout := time.NewTimer(askTimeout)
	defer timeout.Stop()
	select {
	case answer := <-m.askCh:
		return answer, nil
	case <-ctx.Done():
		return "", ctx.Err()
	case <-timeout.C:
		return "", fmt.Errorf("ask_user timed out after %s", askTimeout)
	}
}

func (m *Model) openAsk(req tool.AskRequest) {
	m.askReq = req
	m.modalKind = modalAsk
	m.modalSelected = 0
	m.modalTextBuf = ""
	m.modalItems = nil
	for _, opt := range req.Options {
		m.modalItems = append(m.modalItems, pickerItem{Label: opt, Value: opt})
	}
	if req.Default != "" && len(m.modalItems) == 0 {
		m.modalTextBuf = req.Default
	}
}

func (m *Model) answerAsk(answer string) {
	m.closeModal()
	m.askReq = tool.AskRequest{}
	if m.askCh == nil {
		return
	}
	// The channel is buffered and the tool goroutine is already waiting, so a
	// non-blocking send keeps the UI loop responsive.
	select {
	case m.askCh <- answer:
	default:
	}
}

func (m *Model) handleAskKey(msg tea.KeyMsg) bool {
	if len(m.modalItems) == 0 {
		switch msg.Type {
		case tea.KeyEsc:
			m.answerAsk("")
			return true
		case tea.KeyEnter:
			m.answerAsk(strings.TrimSpace(m.modalTextBuf))
			return true
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(m.modalTextBuf) > 0 {
				m.modalTextBuf = m.modalTextBuf[:len(m.modalTextBuf)-1]
			}
			return true
		case tea.KeySpace:
			m.modalTextBuf += " "
			return true
		case tea.KeyRunes:
			m.modalTextBuf += string(msg.Runes)
			return true
		}
		return false
	}
	switch msg.Type {
	case tea.KeyEsc:
		m.answerAsk("")
	case tea.KeyUp, tea.KeyCtrlP:
		m.modalSelected = cycleSlashSelection(m.modalSelected, len(m.modalItems), true)
	case tea.KeyDown, tea.KeyCtrlN:
		m.modalSelected = cycleSlashSelection(m.modalSelected, len(m.modalItems), false)
	case tea.KeyEnter:
		if m.modalSelected < len(m.modalItems) {
			m.answerAsk(m.modalItems[m.modalSelected].Value)
		}
	case tea.KeyRunes:
		// Number keys pick an option directly, matching approval prompts.
		if len(msg.Runes) == 1 && msg.Runes[0] >= '1' && msg.Runes[0] <= '9' {
			idx := int(msg.Runes[0] - '1')
			if idx < len(m.modalItems) {
				m.modalSelected = idx
				m.answerAsk(m.modalItems[idx].Value)
			}
		}
	}
	return true
}

func (m *Model) renderAskModal() string {
	title := "Agent 提问"
	question := m.askReq.Question
	if question == "" {
		question = "请回答"
	}
	body := question + "\n\n"
	if len(m.modalItems) == 0 {
		body += m.modalTextBuf + "▌"
		if m.askReq.Default != "" {
			body += "\n" + m.styles.hint.Render("默认: "+m.askReq.Default)
		}
		body += "\n" + m.styles.inputBar.Render("输入回答 · Enter 确认 · Esc 跳过")
		return m.renderModalBox(title, body)
	}
	for i, item := range m.modalItems {
		prefix := "  "
		if i == m.modalSelected {
			prefix = sym.Arrow
		}
		body += prefix + item.Label + "\n"
	}
	body += "\n" + m.styles.inputBar.Render(sym.Up+sym.Down+" 循环 · Enter 确认 · Esc 跳过")
	return m.renderModalBox(title, body)
}
