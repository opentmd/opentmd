package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeEnv(vals map[string]string) Env {
	return func(k string) string { return vals[k] }
}

func TestResolvePrecedence(t *testing.T) {
	base := t.TempDir()
	if s := Resolve(base, fakeEnv(nil)); s.Enabled {
		t.Fatal("telemetry must default to off")
	}
	if s := Resolve(base, fakeEnv(map[string]string{"OPENTMD_TELEMETRY": "1"})); !s.Enabled {
		t.Fatal("OPENTMD_TELEMETRY=1 should enable")
	}
	if s := Resolve(base, fakeEnv(map[string]string{
		"OPENTMD_TELEMETRY": "1", "DO_NOT_TRACK": "1",
	})); s.Enabled {
		t.Fatal("DO_NOT_TRACK must win")
	}
	if s := Resolve(base, fakeEnv(map[string]string{"OPENTMD_TELEMETRY": "0"})); s.Enabled {
		t.Fatal("explicit 0 must disable")
	}

	if err := Enable(base); err != nil {
		t.Fatal(err)
	}
	if s := Resolve(base, fakeEnv(nil)); !s.Enabled {
		t.Fatal("marker should enable telemetry")
	}
	if err := Disable(base); err != nil {
		t.Fatal(err)
	}
	if s := Resolve(base, fakeEnv(nil)); s.Enabled {
		t.Fatal("marker removal should disable telemetry")
	}
}

func TestRecorderScrubsSensitiveFields(t *testing.T) {
	dir := t.TempDir()
	r := New(Settings{Enabled: true, QueueDir: dir})
	err := r.Record("turn", map[string]any{
		"model":       "deepseek-chat",
		"duration_ms": 12,
		"api_key":     "sk-secret",
		"prompt":      "do not upload",
		"nested": map[string]any{
			"token": "t",
			"count": 3,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	files, err := QueueFiles(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("queue files = %v err=%v", files, err)
	}
	data, _ := os.ReadFile(files[0])
	var ev map[string]any
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatal(err)
	}
	if ev["event"] != "turn" || ev["model"] != "deepseek-chat" {
		t.Fatalf("event = %+v", ev)
	}
	if _, exists := ev["api_key"]; exists {
		t.Fatal("api_key leaked")
	}
	if _, exists := ev["prompt"]; exists {
		t.Fatal("prompt leaked")
	}
	nested, _ := ev["nested"].(map[string]any)
	if _, exists := nested["token"]; exists {
		t.Fatal("nested token leaked")
	}
	if nested["count"] != float64(3) {
		t.Fatalf("nested count = %v", nested["count"])
	}
}

func TestRecorderDisabledWritesNothing(t *testing.T) {
	dir := t.TempDir()
	r := New(Settings{Enabled: false, QueueDir: dir})
	if err := r.Record("x", nil); err != nil {
		t.Fatal(err)
	}
	if files, _ := QueueFiles(dir); len(files) != 0 {
		t.Fatalf("disabled recorder wrote %v", files)
	}
}

func writeQueue(t *testing.T, dir string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"event":"x"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUploadSuccessAndDrop(t *testing.T) {
	dir := t.TempDir()
	writeQueue(t, dir, "a.ndjson", "b.ndjson")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()

	res := Upload(context.Background(), dir, srv.URL, srv.Client())
	if res.Err != nil || res.Uploaded != 1 || res.Dropped != 1 || res.Retained != 0 {
		t.Fatalf("result = %+v", res)
	}
	if files, _ := QueueFiles(dir); len(files) != 0 {
		t.Fatalf("queue not cleared: %v", files)
	}
}

func TestUploadRetainsOnAuthAndServerErrors(t *testing.T) {
	dir := t.TempDir()
	writeQueue(t, dir, "a.ndjson")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	res := Upload(context.Background(), dir, srv.URL, srv.Client())
	if res.Err == nil || res.Retained != 1 || res.RetryAfter != time.Hour {
		t.Fatalf("auth result = %+v", res)
	}

	dir2 := t.TempDir()
	writeQueue(t, dir2, "b.ndjson")
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv500.Close()
	res = Upload(context.Background(), dir2, srv500.URL, srv500.Client())
	if res.Err == nil || res.Retained != 1 {
		t.Fatalf("500 result = %+v", res)
	}
}

func TestUploadWithoutEndpointRetains(t *testing.T) {
	dir := t.TempDir()
	writeQueue(t, dir, "a.ndjson")
	res := Upload(context.Background(), dir, "", nil)
	if res.Err == nil || res.Retained != 1 {
		t.Fatalf("result = %+v", res)
	}
	if PendingEvents(dir) != 1 {
		t.Fatal("event should still be pending")
	}
	if err := Clear(dir); err != nil {
		t.Fatal(err)
	}
	if PendingEvents(dir) != 0 {
		t.Fatal("clear failed")
	}
}
