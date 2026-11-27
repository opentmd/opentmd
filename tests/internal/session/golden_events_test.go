package session_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/session"
)

// TestSessionEventsGolden pins the append-only event-log wire format.
func TestSessionEventsGolden(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage(llm.RoleUser, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage(llm.RoleAssistant, "hi"); err != nil {
		t.Fatal(err)
	}
	if err := store.Rename("golden"); err != nil {
		t.Fatal(err)
	}
	err = store.ReplaceMessages([]session.Message{
		{Role: llm.RoleUser, Content: "[Previous conversation summary]\nold", Summary: true, Timestamp: time.Now()},
		{Role: llm.RoleUser, Content: "second", Timestamp: time.Now()},
		{Role: llm.RoleAssistant, Content: "world", Timestamp: time.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RewindTurns(1); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(store.EventsPath())
	if err != nil {
		t.Fatal(err)
	}
	normalized := normalizeEventLog(t, string(data))
	golden := filepath.Join("testdata", "session_events.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(normalized), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("missing golden file %s (run UPDATE_GOLDEN=1 go test ./internal/session): %v", golden, err)
	}
	if normalized != string(want) {
		t.Fatalf("session event format changed.\n--- got ---\n%s\n--- want ---\n%s", normalized, want)
	}

	indexPath := strings.TrimSuffix(store.EventsPath(), ".events") + ".index"
	indexData, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var index map[string]any
	if err := json.Unmarshal(indexData, &index); err != nil {
		t.Fatal(err)
	}
	index["id"] = "<id>"
	normalizeTimes(index)
	indexJSON, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	indexJSON = append(indexJSON, '\n')
	indexGolden := filepath.Join("testdata", "session_index.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(indexGolden, indexJSON, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wantIndex, err := os.ReadFile(indexGolden)
	if err != nil {
		t.Fatalf("missing golden file %s (run UPDATE_GOLDEN=1 go test ./internal/session): %v", indexGolden, err)
	}
	if string(indexJSON) != string(wantIndex) {
		t.Fatalf("session index format changed.\n--- got ---\n%s\n--- want ---\n%s", indexJSON, wantIndex)
	}
}

func normalizeEventLog(t *testing.T, raw string) string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("bad event line %q: %v", line, err)
		}
		if h, ok := v["header"].(map[string]any); ok {
			h["id"] = "<id>"
		}
		normalizeTimes(v)
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "\n") + "\n"
}

func normalizeTimes(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			switch k {
			case "at", "timestamp", "created_at", "updated_at":
				x[k] = "<time>"
			default:
				normalizeTimes(val)
			}
		}
	case []any:
		for _, item := range x {
			normalizeTimes(item)
		}
	}
}
