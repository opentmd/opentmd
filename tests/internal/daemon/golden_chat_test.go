package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/config"
)

// TestChatSSEGolden pins the daemon wire contract: event names and normalized
// payload keys that clients (VS Code extension, WebUI) decode.
func TestChatSSEGolden(t *testing.T) {
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
	}))
	defer providerSrv.Close()

	events := runChatForGolden(t, providerSrv)
	assertGolden(t, "chat_sse.golden", events)
}

func TestChatSSEGoldenProviderError(t *testing.T) {
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid key"}`, http.StatusUnauthorized)
	}))
	defer providerSrv.Close()

	events := runChatForGolden(t, providerSrv)
	var hasError, hasDone bool
	for _, ev := range events {
		switch ev.Event {
		case "error":
			hasError = true
		case "done":
			hasDone = ev.Data["stop_reason"] == "provider_error"
		}
	}
	if !hasError || !hasDone {
		t.Fatalf("expected error + provider_error done, got %+v", events)
	}
	assertGolden(t, "chat_sse_error.golden", events)
}

func runChatForGolden(t *testing.T, providerSrv *httptest.Server) []sseEvent {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()

	cfg := config.DefaultConfig()
	cfg.Default.Provider = "deepseek"
	cfg.Default.Model = "test-model"
	cfg.Providers["deepseek"] = config.ProviderConfig{BaseURL: providerSrv.URL, APIKey: "test-key"}
	cfg.Session.Persist = true
	cfg.TUI.Stream = true

	srv := New(cfg, 0)
	srv.SetWorkDir(work)
	defer func() { _ = srv.Shutdown(context.Background()) }()

	body, _ := json.Marshal(chatRequest{Message: "ping"})
	req := httptest.NewRequest(http.MethodPost, "/chat", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleChat(rec, req)

	events := parseSSE(t, rec.Body.String())
	for i := range events {
		if sid, ok := events[i].Data["session_id"].(string); ok && sid != "" {
			events[i].Data["session_id"] = "<session>"
		}
	}
	return events
}

func assertGolden(t *testing.T, name string, events []sseEvent) {
	t.Helper()
	got, err := json.MarshalIndent(events, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := filepath.Join("testdata", name)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("missing golden file %s (run UPDATE_GOLDEN=1 go test ./internal/daemon): %v", golden, err)
	}
	if string(got) != string(want) {
		t.Fatalf("SSE wire format changed.\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

type sseEvent struct {
	Event string         `json:"event"`
	Data  map[string]any `json:"data"`
}

func parseSSE(t *testing.T, raw string) []sseEvent {
	t.Helper()
	var events []sseEvent
	var current *sseEvent
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			if current != nil {
				events = append(events, *current)
			}
			current = &sseEvent{Event: strings.TrimPrefix(line, "event: ")}
		case strings.HasPrefix(line, "data: "):
			if current == nil {
				t.Fatalf("data line without event: %q", line)
			}
			var data map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data); err != nil {
				t.Fatalf("bad SSE data %q: %v", line, err)
			}
			current.Data = data
		}
	}
	if current != nil {
		events = append(events, *current)
	}
	return events
}

// TestChatSSEToolEvents pins the additive tool_call / tool_result events the
// VS Code extension renders as tool cards.
func TestChatSSEToolEvents(t *testing.T) {
	var calls int
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		calls++
		if calls == 1 {
			_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"list_directory","arguments":"{\"path\":\".\"}"}}]}}]}` + "\n\n"))
			_, _ = w.Write([]byte(`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n"))
			return
		}
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"done"}}]}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n"))
	}))
	defer providerSrv.Close()

	events := runChatForGolden(t, providerSrv)
	var order []string
	for _, ev := range events {
		switch ev.Event {
		case "tool_call", "tool_result":
			order = append(order, ev.Event)
			if ev.Data["id"] != "c1" || ev.Data["name"] != "list_directory" {
				t.Fatalf("bad %s payload: %+v", ev.Event, ev.Data)
			}
		}
	}
	if strings.Join(order, ",") != "tool_call,tool_result" {
		t.Fatalf("expected tool_call then tool_result, got %v in %+v", order, events)
	}
}
