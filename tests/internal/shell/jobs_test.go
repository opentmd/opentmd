package shell

import (
	"strings"
	"testing"
	"time"
)

func TestJobLifecycle(t *testing.T) {
	m := NewJobManager()
	j, err := m.Start("echo hi; sleep 0.2; echo bye", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first := j.Poll(2*time.Second, false)
	if !strings.Contains(first, "hi") {
		t.Fatalf("first poll: %q", first)
	}
	last := j.Poll(5*time.Second, true)
	if !strings.Contains(last, "exited (code 0)") || !strings.Contains(last, "bye") || strings.Contains(last, "hi\n") {
		t.Fatalf("last poll: %q", last)
	}
	if _, err := m.Get("bg-99"); err == nil {
		t.Fatal("unknown job accepted")
	}
}

func TestJobKill(t *testing.T) {
	m := NewJobManager()
	j, _ := m.Start("sleep 30", t.TempDir())
	j.Kill()
	if out := j.Poll(3*time.Second, true); !strings.Contains(out, "killed") {
		t.Fatalf("not killed: %q", out)
	}
}
