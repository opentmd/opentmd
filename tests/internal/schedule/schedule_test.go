package schedule

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseInterval(t *testing.T) {
	cases := map[string]time.Duration{
		"30s": 30 * time.Second,
		"10m": 10 * time.Minute,
		"2h":  2 * time.Hour,
		"15":  15 * time.Minute,
	}
	for in, want := range cases {
		got, err := ParseInterval(in)
		if err != nil || got != want {
			t.Fatalf("ParseInterval(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "-5m", "abc"} {
		if _, err := ParseInterval(bad); err == nil {
			t.Fatalf("ParseInterval(%q) should fail", bad)
		}
	}
}

func TestAddDueRemove(t *testing.T) {
	store, err := LoadFile(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	task, err := store.Add("run the tests", "30m", now)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if !task.Next.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("next = %v", task.Next)
	}
	if due := store.Due(now.Add(time.Minute)); len(due) != 0 {
		t.Fatalf("premature due: %+v", due)
	}
	due := store.Due(now.Add(31 * time.Minute))
	if len(due) != 1 || due[0].Prompt != "run the tests" {
		t.Fatalf("due = %+v", due)
	}

	// Reload from disk to prove persistence and the advanced next run.
	reloaded, err := LoadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Tasks) != 1 {
		t.Fatalf("reloaded %d tasks", len(reloaded.Tasks))
	}
	if !reloaded.Tasks[0].Next.Equal(now.Add(61 * time.Minute)) {
		t.Fatalf("next after run = %v", reloaded.Tasks[0].Next)
	}
	if due := reloaded.Due(now.Add(31 * time.Minute)); len(due) != 0 {
		t.Fatalf("task re-fired: %+v", due)
	}
	if err := reloaded.Remove(task.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if len(reloaded.Tasks) != 0 {
		t.Fatal("task not removed")
	}
	if err := reloaded.Remove("nope"); err == nil {
		t.Fatal("expected error removing unknown task")
	}
}

func TestSummary(t *testing.T) {
	store := &Store{Path: filepath.Join(t.TempDir(), "s.json")}
	if got := store.Summary(); got == "" {
		t.Fatal("empty summary")
	}
	if _, err := store.Add("p", "1h", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := store.Summary(); got == "" || got[0] != '1' {
		t.Fatalf("summary = %q", got)
	}
}
