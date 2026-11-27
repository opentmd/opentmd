package session_test

import (
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/session"
)

func seedTurns(t *testing.T, store *session.Store, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		if err := store.AddMessage(llm.RoleUser, "user-"+string(rune('0'+i))); err != nil {
			t.Fatal(err)
		}
		if err := store.AddMessage(llm.RoleAssistant, "assistant-"+string(rune('0'+i))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRewindTurns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	seedTurns(t, store, 3)

	if got := store.TurnCount(); got != 3 {
		t.Fatalf("turn count = %d, want 3", got)
	}

	removed, err := store.RewindTurns(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 4 {
		t.Fatalf("removed %d messages, want 4", len(removed))
	}
	if got := store.TurnCount(); got != 1 {
		t.Fatalf("turn count after rewind = %d, want 1", got)
	}
	msgs := store.Current().Messages
	if len(msgs) != 2 || msgs[0].Content != "user-1" || msgs[1].Content != "assistant-1" {
		t.Fatalf("unexpected messages after rewind: %+v", msgs)
	}

	// Rewind must persist.
	id := store.Current().ID
	reopened, err := session.NewStoreWithOptions(testConfig(t), session.Options{ContinueLast: true})
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Current().ID != id || reopened.TurnCount() != 1 {
		t.Fatalf("reopened session = %s turns=%d", reopened.Current().ID, reopened.TurnCount())
	}
}

func TestRewindTurnsRejectsOutOfRange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	seedTurns(t, store, 2)
	before := len(store.Current().Messages)

	for _, n := range []int{0, -1, 3} {
		if _, err := store.RewindTurns(n); err == nil {
			t.Fatalf("RewindTurns(%d) should fail", n)
		}
	}
	if got := len(store.Current().Messages); got != before {
		t.Fatalf("messages changed on rejected rewind: %d -> %d", before, got)
	}
}

func TestRewindPreservesCompactionSummary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	err = store.ReplaceMessages([]session.Message{
		{Role: llm.RoleUser, Content: "[Previous conversation summary]\nold context", Timestamp: now, Summary: true},
		{Role: llm.RoleUser, Content: "q1", Timestamp: now},
		{Role: llm.RoleAssistant, Content: "a1", Timestamp: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.TurnCount(); got != 1 {
		t.Fatalf("turn count should exclude summary, got %d", got)
	}

	removed, err := store.RewindTurns(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 {
		t.Fatalf("removed %d, want 2", len(removed))
	}
	msgs := store.Current().Messages
	if len(msgs) != 1 || !msgs[0].Summary {
		t.Fatalf("summary should be preserved: %+v", msgs)
	}
	if got := store.TurnCount(); got != 0 {
		t.Fatalf("turn count = %d, want 0", got)
	}
}

func TestTurnCountRecognizesLegacySummaryPrefix(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := session.NewStore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	err = store.ReplaceMessages([]session.Message{
		{Role: llm.RoleUser, Content: "[Previous conversation summary]\nlegacy", Timestamp: now},
		{Role: llm.RoleUser, Content: "q1", Timestamp: now},
		{Role: llm.RoleAssistant, Content: "a1", Timestamp: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.TurnCount(); got != 1 {
		t.Fatalf("turn count = %d, want 1", got)
	}
}
