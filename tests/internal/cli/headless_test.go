package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/agent"
)

type fakeRunner struct {
	err error
}

func (f fakeRunner) ChatTurn(_ context.Context, _ string, onChunk agent.StreamHandler, onStatus agent.StatusHandler) (agent.TurnResult, error) {
	if onStatus != nil {
		onStatus("working")
	}
	_ = onChunk("he")
	_ = onChunk("llo")
	return agent.TurnResult{Content: "hello", StopReason: agent.StopReasonComplete}, f.err
}

func decodeLines(t *testing.T, s string) []headlessEvent {
	t.Helper()
	var out []headlessEvent
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		var ev headlessEvent
		if err := json.Unmarshal([]byte(l), &ev); err != nil {
			t.Fatalf("bad json line %q: %v", l, err)
		}
		out = append(out, ev)
	}
	return out
}

func TestHeadlessJSONSingleResult(t *testing.T) {
	var buf bytes.Buffer
	if err := runHeadless(context.Background(), fakeRunner{}, func() string { return "s1" }, "hi", "json", &buf); err != nil {
		t.Fatal(err)
	}
	evs := decodeLines(t, buf.String())
	if len(evs) != 1 || evs[0].Type != "result" || evs[0].Result != "hello" || evs[0].SessionID != "s1" || evs[0].StopReason != "complete" {
		t.Fatalf("unexpected: %+v", evs)
	}
}

func TestHeadlessStreamJSONEvents(t *testing.T) {
	var buf bytes.Buffer
	if err := runHeadless(context.Background(), fakeRunner{}, nil, "hi", "stream-json", &buf); err != nil {
		t.Fatal(err)
	}
	evs := decodeLines(t, buf.String())
	if len(evs) != 4 || evs[0].Type != "status" || evs[1].Text != "he" || evs[3].Type != "result" {
		t.Fatalf("unexpected: %+v", evs)
	}
}

func TestHeadlessJSONError(t *testing.T) {
	var buf bytes.Buffer
	err := runHeadless(context.Background(), fakeRunner{err: errors.New("boom")}, nil, "hi", "json", &buf)
	if err == nil {
		t.Fatal("want error")
	}
	evs := decodeLines(t, buf.String())
	if !evs[0].IsError || evs[0].Subtype != "error" || evs[0].Error != "boom" {
		t.Fatalf("unexpected: %+v", evs[0])
	}
}

func TestHeadlessTextPlain(t *testing.T) {
	var buf bytes.Buffer
	if err := runHeadless(context.Background(), fakeRunner{}, nil, "hi", "text", &buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "hello" {
		t.Fatalf("got %q", buf.String())
	}
}
