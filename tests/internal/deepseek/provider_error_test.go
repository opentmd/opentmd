package deepseek

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

func collect(ch <-chan llm.StreamChunk) error {
	_, err := llm.CollectStream(ch, nil)
	return err
}

func TestStatusErrorMapsFriendlyCodes(t *testing.T) {
	pe := statusError(http.StatusUnauthorized, http.Header{}, `{"error":"invalid key"}`)
	if pe.Code != llm.CodeAuthFailed || pe.HTTPStatus != 401 {
		t.Fatalf("unexpected error: %+v", pe)
	}
	if !strings.Contains(pe.Error(), "opentmd login") {
		t.Fatalf("401 should hint at login: %s", pe.Error())
	}

	pe = statusError(http.StatusTooManyRequests, http.Header{"Retry-After": []string{"7"}}, "")
	if pe.RetryAfter != 7*time.Second || !pe.Retryable || pe.Code != llm.CodeRateLimited {
		t.Fatalf("429 mapping: %+v", pe)
	}
	if !strings.Contains(pe.Error(), "429") {
		t.Fatalf("429 message: %s", pe.Error())
	}

	pe = statusError(http.StatusNotFound, http.Header{}, "")
	if !strings.Contains(pe.Error(), "/v1") {
		t.Fatalf("404 should hint at /v1: %s", pe.Error())
	}
}

func TestNormalizeSchemaFillsStrictGatewayFields(t *testing.T) {
	in := map[string]any{
		"properties": map[string]any{
			"mode": map[string]any{"enum": []any{"a", "b"}},
		},
	}
	out := normalizeSchema(in)
	if out["type"] != "object" {
		t.Fatalf("type = %v", out["type"])
	}
	props, ok := out["properties"].(map[string]any)
	if !ok || props["mode"] == nil {
		t.Fatalf("properties not normalized: %+v", out)
	}
	mode := props["mode"].(map[string]any)
	if mode["type"] != "string" {
		t.Fatalf("enum type = %v", mode["type"])
	}
	if req, ok := out["required"].([]any); !ok || len(req) != 0 {
		t.Fatalf("required = %#v", out["required"])
	}
	if _, mutated := in["type"]; mutated {
		t.Fatal("input schema must not be mutated")
	}

	empty := normalizeSchema(nil)
	if empty["type"] != "object" || empty["properties"] == nil {
		t.Fatalf("nil schema not normalized: %+v", empty)
	}
}

func TestChatHTTPErrorIsStructured(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid api key"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()

	c := New(srv.URL, "bad")
	_, err := c.Chat(context.Background(), llm.ChatRequest{Model: "m"})
	pe, ok := llm.AsProviderError(err)
	if !ok || pe.Code != llm.CodeAuthFailed || pe.HTTPStatus != 401 {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestChatRetriesRetryableStatusBeforeStream(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			w.Header().Set("Retry-After", "0.001")
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	c := New(srv.URL, "k")
	ch, err := c.Chat(context.Background(), llm.ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if err := collect(ch); err != nil {
		t.Fatal(err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
}

func TestStreamRejectsNonEventStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>bad gateway</body></html>"))
	}))
	defer srv.Close()

	c := New(srv.URL, "k")
	ch, err := c.Chat(context.Background(), llm.ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	err = collect(ch)
	pe, ok := llm.AsProviderError(err)
	if !ok || pe.Code != llm.CodeNotEventStream {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(pe.Message, "bad gateway") {
		t.Fatalf("preview missing: %s", pe.Message)
	}
}

func TestStreamEndingWithoutTerminalEventIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
	}))
	defer srv.Close()

	c := New(srv.URL, "k")
	ch, err := c.Chat(context.Background(), llm.ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	err = collect(ch)
	pe, ok := llm.AsProviderError(err)
	if !ok || pe.Code != llm.CodeTransport || !pe.Retryable {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStreamFirstTokenTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	c := New(srv.URL, "k")
	c.SetTimeouts(80*time.Millisecond, time.Second)
	ch, err := c.Chat(context.Background(), llm.ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	err = collect(ch)
	pe, ok := llm.AsProviderError(err)
	if !ok || pe.Code != llm.CodeFirstTokenTimeout || !pe.Retryable {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStreamIdleTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	c := New(srv.URL, "k")
	c.SetTimeouts(time.Second, 80*time.Millisecond)
	ch, err := c.Chat(context.Background(), llm.ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	err = collect(ch)
	pe, ok := llm.AsProviderError(err)
	if !ok || pe.Code != llm.CodeStreamIdleTimeout {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCompleteRetriesRetryableErrors(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			http.Error(w, "busy", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "k")
	resp, err := c.CompleteWithRetry(context.Background(), llm.ChatRequest{Model: "m"}, RetryPolicy{
		MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "ok" || attempts != 3 {
		t.Fatalf("content=%q attempts=%d", resp.Content, attempts)
	}

	attempts = 0
	srvAuth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	defer srvAuth.Close()
	c2 := New(srvAuth.URL, "k")
	_, err = c2.CompleteWithRetry(context.Background(), llm.ChatRequest{Model: "m"}, RetryPolicy{
		MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond,
	})
	if err == nil || attempts != 1 {
		t.Fatalf("401 must not retry: err=%v attempts=%d", err, attempts)
	}
}

func TestSessionAffinityHeaderAndWireDump(t *testing.T) {
	var gotSession string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSession = r.Header.Get("x-opentmd-session-id")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	c := New(srv.URL, "k")
	c.SetWireDumpDir(dir)
	ch, err := c.Chat(context.Background(), llm.ChatRequest{Model: "m", SessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := collect(ch); err != nil {
		t.Fatal(err)
	}
	if gotSession != "sess-1" {
		t.Fatalf("session header = %q", gotSession)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("wire dump not written: %v", err)
	}
}
