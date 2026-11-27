package session_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/session"
)

func sessionsDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return filepath.Join(home, ".opentmd", "sessions")
}

func TestEventLogPersistsAndReplays(t *testing.T) {
	dir := sessionsDir(t)
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage(llm.RoleUser, "hello world"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage(llm.RoleAssistant, "hi"); err != nil {
		t.Fatal(err)
	}
	id := store.Current().ID

	events := filepath.Join(dir, id+".events")
	data, err := os.ReadFile(events)
	if err != nil {
		t.Fatalf("events log missing: %v", err)
	}
	if !strings.Contains(string(data), `"header"`) || !strings.Contains(string(data), `"message"`) {
		t.Fatalf("unexpected events log:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".index")); err != nil {
		t.Fatalf("index missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); !os.IsNotExist(err) {
		t.Fatalf("new sessions must not write legacy JSON (stat err=%v)", err)
	}

	reopened, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatal(err)
	}
	cur := reopened.Current()
	if cur.ID != id || len(cur.Messages) != 2 {
		t.Fatalf("replayed session = %s with %d messages", cur.ID, len(cur.Messages))
	}
	if cur.Title != "hello world" {
		t.Fatalf("auto title not replayed: %q", cur.Title)
	}
	if cur.Messages[0].Content != "hello world" || cur.Messages[1].Content != "hi" {
		t.Fatalf("messages not replayed: %+v", cur.Messages)
	}
}

func TestEventLogIgnoresAndRepairsTornTail(t *testing.T) {
	dir := sessionsDir(t)
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage(llm.RoleUser, "first"); err != nil {
		t.Fatal(err)
	}
	id := store.Current().ID

	events := filepath.Join(dir, id+".events")
	f, err := os.OpenFile(events, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"seq":99,"at":"`); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	reopened, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.Current().Messages); got != 1 {
		t.Fatalf("torn tail should be ignored, got %d messages", got)
	}
	if err := reopened.AddMessage(llm.RoleAssistant, "second"); err != nil {
		t.Fatalf("append after torn tail: %v", err)
	}

	again, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatalf("reload after repair: %v", err)
	}
	if got := len(again.Current().Messages); got != 2 {
		t.Fatalf("expected 2 messages after repair, got %d", got)
	}
}

func TestLegacyJSONMigratesToEventLog(t *testing.T) {
	dir := sessionsDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := uuid.New().String()
	now := time.Now()
	legacy := session.Session{
		ID:        id,
		Title:     "legacy",
		CreatedAt: now.Add(-time.Hour),
		UpdatedAt: now,
		Messages: []session.Message{
			{Role: llm.RoleUser, Content: "old question", Timestamp: now.Add(-time.Hour)},
			{Role: llm.RoleAssistant, Content: "old answer", Timestamp: now},
		},
	}
	data, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, id+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatal(err)
	}
	if store.Current().ID != id || len(store.Current().Messages) != 2 {
		t.Fatalf("legacy load failed: %+v", store.Current())
	}
	if _, err := os.Stat(filepath.Join(dir, id+".events")); err != nil {
		t.Fatalf("events log not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json.migrated")); err != nil {
		t.Fatalf("legacy json should be renamed: %v", err)
	}
	if err := store.AddMessage(llm.RoleUser, "new question"); err != nil {
		t.Fatal(err)
	}

	again, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(again.Current().Messages); got != 3 {
		t.Fatalf("expected 3 messages after migration append, got %d", got)
	}
}

func TestEventLogRejectsNewerFormat(t *testing.T) {
	dir := sessionsDir(t)
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New().String()
	line := `{"header":{"version":99,"id":"` + id + `","title":"future","created_at":"2026-01-01T00:00:00Z"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, id+".events"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Load(id); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("expected forward-version error, got %v", err)
	}
}

func TestEventLogReplayAfterRewindAndReplace(t *testing.T) {
	sessionsDir(t)
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := store.AddMessage(llm.RoleUser, "q"); err != nil {
			t.Fatal(err)
		}
		if err := store.AddMessage(llm.RoleAssistant, "a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.RewindTurns(1); err != nil {
		t.Fatal(err)
	}
	reopened, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.TurnCount(); got != 2 {
		t.Fatalf("turn count after replay = %d, want 2", got)
	}

	err = reopened.ReplaceMessages([]session.Message{
		{Role: llm.RoleUser, Content: "[Previous conversation summary]\nold", Summary: true, Timestamp: time.Now()},
		{Role: llm.RoleUser, Content: "kept", Timestamp: time.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}
	again, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatal(err)
	}
	msgs := again.Current().Messages
	if len(msgs) != 2 || !msgs[0].Summary || msgs[1].Content != "kept" {
		t.Fatalf("replace event not replayed: %+v", msgs)
	}
}
