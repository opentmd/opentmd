package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/llm"
)

// isolate keeps tests away from the real ~/.opentmd and any ambient proxy.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("OPENTMD_WIRE_DUMP", "")
	return home
}

type seenRequest struct {
	path string
	auth string
}

func completionServer(t *testing.T) (*httptest.Server, func() []seenRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		seen = append(seen, seenRequest{path: r.URL.Path, auth: r.Header.Get("Authorization")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, func() []seenRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]seenRequest(nil), seen...)
	}
}

func cfgWith(name string, pc config.ProviderConfig) *config.Config {
	cfg := &config.Config{Providers: map[string]config.ProviderConfig{name: pc}}
	cfg.Default.Provider = name
	return cfg
}

func complete(t *testing.T, p llm.Provider) *llm.ChatResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := p.Complete(ctx, llm.ChatRequest{Model: "m", Messages: []llm.Message{{Role: llm.RoleUser, Content: "ping"}}})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	return resp
}

func TestNewErrors(t *testing.T) {
	isolate(t)

	cfg := &config.Config{Providers: map[string]config.ProviderConfig{}}
	cfg.Default.Provider = "nope"
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("unconfigured provider err = %v", err)
	}

	_, err := New(cfgWith("deepseek", config.ProviderConfig{BaseURL: "http://127.0.0.1:1"}))
	if err == nil || !strings.Contains(err.Error(), "API key") || !strings.Contains(err.Error(), "login") {
		t.Fatalf("missing key err = %v", err)
	}
}

func TestNewUsesConfiguredKeyAndBaseURL(t *testing.T) {
	isolate(t)
	srv, seen := completionServer(t)

	p, err := New(cfgWith("deepseek", config.ProviderConfig{BaseURL: srv.URL + "/v1/", APIKey: "sk-test"}))
	if err != nil {
		t.Fatal(err)
	}
	if resp := complete(t, p); resp.Content != "pong" {
		t.Fatalf("content = %q", resp.Content)
	}
	got := seen()
	if len(got) != 1 || got[0].path != "/v1/chat/completions" || got[0].auth != "Bearer sk-test" {
		t.Fatalf("requests = %+v", got)
	}
}

func TestNewOllamaDefaultsKeyAndAppendsV1(t *testing.T) {
	isolate(t)
	srv, seen := completionServer(t)

	p, err := New(cfgWith("ollama", config.ProviderConfig{BaseURL: srv.URL + "/"}))
	if err != nil {
		t.Fatalf("ollama without key should be allowed: %v", err)
	}
	complete(t, p)
	got := seen()
	if len(got) != 1 || got[0].path != "/v1/chat/completions" || got[0].auth != "Bearer ollama" {
		t.Fatalf("requests = %+v", got)
	}
}

func TestNewWireDumpWritesUnderConfigDir(t *testing.T) {
	home := isolate(t)
	srv, _ := completionServer(t)
	dumpDir := filepath.Join(home, ".opentmd", "wire-dump")

	// Disabled: no dump directory created.
	p, err := New(cfgWith("deepseek", config.ProviderConfig{BaseURL: srv.URL, APIKey: "k"}))
	if err != nil {
		t.Fatal(err)
	}
	complete(t, p)
	if _, err := os.Stat(dumpDir); !os.IsNotExist(err) {
		t.Fatalf("wire dump should be off by default, stat err = %v", err)
	}

	t.Setenv("OPENTMD_WIRE_DUMP", " Yes ")
	p, err = New(cfgWith("deepseek", config.ProviderConfig{BaseURL: srv.URL, APIKey: "k"}))
	if err != nil {
		t.Fatal(err)
	}
	complete(t, p)
	entries, err := os.ReadDir(dumpDir)
	if err != nil {
		t.Fatalf("read dump dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one wire dump file")
	}
	data, err := os.ReadFile(filepath.Join(dumpDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"ping"`) {
		t.Fatalf("dump should contain request body, got %s", data)
	}
}

func TestWireDumpEnabled(t *testing.T) {
	cases := map[string]bool{
		"": false, "0": false, "false": false, "off": false, "nope": false,
		"1": true, "true": true, "TRUE": true, " on ": true, "yes": true,
	}
	for v, want := range cases {
		t.Setenv("OPENTMD_WIRE_DUMP", v)
		if got := wireDumpEnabled(); got != want {
			t.Errorf("wireDumpEnabled(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestProbeResultOK(t *testing.T) {
	ok := map[ProbeStatus]bool{
		ProbeReachable: true, ProbeRateLimited: true,
		ProbeKeyRejected: false, ProbePaymentRequired: false, ProbeModelMissing: false,
		ProbeWrongPath: false, ProbeUnreachable: false, ProbeError: false,
	}
	for s, want := range ok {
		if got := (ProbeResult{Status: s}).OK(); got != want {
			t.Errorf("OK(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestProbeOnceStatusMapping(t *testing.T) {
	isolate(t)
	long := strings.Repeat("z", 500)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body.Model {
		case "forbidden":
			http.Error(w, "nope", http.StatusForbidden)
		case "pay":
			http.Error(w, "insufficient balance", http.StatusPaymentRequired)
		case "unprocessable":
			http.Error(w, "Unknown model: foo", http.StatusUnprocessableEntity)
		case "bad-other":
			http.Error(w, "messages must not be empty", http.StatusBadRequest)
		case "model-ok-word":
			// mentions "model" but not as missing -> generic error
			http.Error(w, "model parameter too long", http.StatusBadRequest)
		case "server":
			http.Error(w, long, http.StatusInternalServerError)
		case "limited-noheader":
			http.Error(w, "slow", http.StatusTooManyRequests)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	cases := []struct {
		model      string
		status     ProbeStatus
		httpStatus int
	}{
		{"ok", ProbeReachable, 200},
		{"forbidden", ProbeKeyRejected, 403},
		{"pay", ProbePaymentRequired, 402},
		{"unprocessable", ProbeModelMissing, 422},
		{"bad-other", ProbeError, 400},
		{"model-ok-word", ProbeError, 400},
		{"server", ProbeError, 500},
		{"limited-noheader", ProbeRateLimited, 429},
	}
	for _, c := range cases {
		t.Run(c.model, func(t *testing.T) {
			res := probeOnce(context.Background(), srv.URL, "", c.model)
			if res.Status != c.status || res.HTTPStatus != c.httpStatus {
				t.Fatalf("got %s/%d, want %s/%d (%s)", res.Status, res.HTTPStatus, c.status, c.httpStatus, res.Message)
			}
			if c.model == "server" {
				if !strings.HasSuffix(res.Message, "…") || len(res.Message) != 300+len("…") {
					t.Fatalf("long message should be truncated to 300 bytes + ellipsis, len=%d", len(res.Message))
				}
			}
			if c.model == "ok" && res.Message != "ok" {
				t.Fatalf("message = %q", res.Message)
			}
			if c.model == "limited-noheader" && res.RetryAfter != 0 {
				t.Fatalf("retry after = %v", res.RetryAfter)
			}
		})
	}
}

func TestProbeOnceOmitsAuthWithoutKey(t *testing.T) {
	isolate(t)
	var auth []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	probeOnce(context.Background(), srv.URL, "", "m")
	probeOnce(context.Background(), srv.URL, "k1", "m")
	mu.Lock()
	defer mu.Unlock()
	if len(auth) != 2 || auth[0] != "" || auth[1] != "Bearer k1" {
		t.Fatalf("auth headers = %q", auth)
	}
}

func TestProbeOnceBadURL(t *testing.T) {
	res := probeOnce(context.Background(), "://bad", "k", "m")
	if res.Status != ProbeError {
		t.Fatalf("status = %s", res.Status)
	}
}

func TestProbeEmptyBaseURL(t *testing.T) {
	res := Probe(context.Background(), config.ProviderConfig{BaseURL: "  /  "}, "m")
	if res.Status != ProbeUnreachable || !strings.Contains(res.Message, "empty") {
		t.Fatalf("res = %+v", res)
	}
}

func TestProbeFallsBackToV1AndReportsWorkingBase(t *testing.T) {
	isolate(t)
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	res := Probe(context.Background(), config.ProviderConfig{BaseURL: " " + srv.URL + "/ "}, "m")
	if res.Status != ProbeReachable || res.BaseURL != srv.URL+"/v1" {
		t.Fatalf("res = %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(paths, ",") != "/chat/completions,/v1/chat/completions" {
		t.Fatalf("paths = %v", paths)
	}
}

func TestProbeWrongPathReportsOriginalBase(t *testing.T) {
	isolate(t)
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer srv.Close()

	// Already ends in /v1: only one candidate is tried.
	res := Probe(context.Background(), config.ProviderConfig{BaseURL: srv.URL + "/v1"}, "m")
	if res.Status != ProbeWrongPath || res.BaseURL != srv.URL+"/v1" || res.HTTPStatus != 404 {
		t.Fatalf("res = %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestParseProbeRetryAfter(t *testing.T) {
	future := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
	past := time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)
	cases := []struct {
		name     string
		value    string
		min, max time.Duration
	}{
		{"missing", "", 0, 0},
		{"seconds", " 7 ", 7 * time.Second, 7 * time.Second},
		{"zero", "0", 0, 0},
		{"negative", "-3", 0, 0},
		{"garbage", "soon", 0, 0},
		{"http date future", future, 60 * time.Second, 91 * time.Second},
		{"http date past", past, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := http.Header{}
			if c.value != "" {
				h.Set("Retry-After", c.value)
			}
			got := parseProbeRetryAfter(h)
			if got < c.min || got > c.max {
				t.Fatalf("parse(%q) = %v, want in [%v, %v]", c.value, got, c.min, c.max)
			}
		})
	}
}
