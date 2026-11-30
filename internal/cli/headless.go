package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/opentmd/opentmd-cli/internal/agent"
)

// Headless output formats for -p / --prompt-file.
const (
	outputText       = "text"
	outputJSON       = "json"
	outputStreamJSON = "stream-json"
)

func validOutputFormat(f string) bool {
	return f == outputText || f == outputJSON || f == outputStreamJSON
}

type turnRunner interface {
	ChatTurn(ctx context.Context, input string, onChunk agent.StreamHandler, onStatus agent.StatusHandler) (agent.TurnResult, error)
}

// headlessEvent is one NDJSON line (stream-json) or the final object (json).
type headlessEvent struct {
	Type       string `json:"type"` // text | status | result
	Text       string `json:"text,omitempty"`
	Message    string `json:"message,omitempty"`
	Subtype    string `json:"subtype,omitempty"` // success | error
	IsError    bool   `json:"is_error,omitempty"`
	Result     string `json:"result,omitempty"`
	StopReason string `json:"stop_reason,omitempty"`
	Error      string `json:"error,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
}

// runHeadless runs one turn and renders it in the requested format on w.
// Machine formats keep stdout strictly JSON; errors are also reported in the
// result object and returned so the process exits non-zero.
func runHeadless(ctx context.Context, r turnRunner, sessionID func() string, prompt, format string, w io.Writer) error {
	enc := json.NewEncoder(w)
	emit := func(ev headlessEvent) {
		_ = enc.Encode(ev)
	}
	var onChunk agent.StreamHandler
	var onStatus agent.StatusHandler
	switch format {
	case outputStreamJSON:
		onChunk = func(chunk string) error {
			emit(headlessEvent{Type: "text", Text: chunk})
			return nil
		}
		onStatus = func(s string) { emit(headlessEvent{Type: "status", Message: s}) }
	case outputJSON:
		onChunk = func(string) error { return nil }
	default:
		onChunk = func(chunk string) error {
			_, err := io.WriteString(w, chunk)
			return err
		}
	}

	res, err := r.ChatTurn(ctx, prompt, onChunk, onStatus)
	if format == outputText {
		if err != nil && err != context.Canceled {
			return err
		}
		return nil
	}

	ev := headlessEvent{Type: "result", Subtype: "success", Result: res.Content, StopReason: string(res.StopReason)}
	if sessionID != nil {
		ev.SessionID = sessionID()
	}
	if err != nil {
		ev.Subtype, ev.IsError, ev.Error = "error", true, err.Error()
	}
	emit(ev)
	if err != nil {
		return fmt.Errorf("%s", ev.Error)
	}
	return nil
}
