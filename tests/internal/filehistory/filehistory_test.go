package filehistory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/filehistory"
)

func newTestSession(t *testing.T) *filehistory.Session {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	s, err := filehistory.NewSession("test-session")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUndoLastTurnRestoresPreTurnContent(t *testing.T) {
	s := newTestSession(t)
	path := filepath.Join(t.TempDir(), "a.txt")
	writeFile(t, path, "original")

	s.BeginTurn(0)
	if err := s.Backup(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "first edit")
	if err := s.Backup(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "second edit")

	restored, err := s.UndoLastTurn()
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 1 || restored[0] != path {
		t.Fatalf("restored = %v", restored)
	}
	if got := readFile(t, path); got != "original" {
		t.Fatalf("content = %q, want original", got)
	}
}

func TestUndoLastTurnSkipsTurnsWithoutChanges(t *testing.T) {
	s := newTestSession(t)
	path := filepath.Join(t.TempDir(), "a.txt")
	writeFile(t, path, "original")

	s.BeginTurn(0)
	if err := s.Backup(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "changed")

	s.BeginTurn(1) // read-only turn
	if _, err := s.UndoLastTurn(); err != nil {
		t.Fatalf("undo should reach the last changing turn: %v", err)
	}
	if got := readFile(t, path); got != "original" {
		t.Fatalf("content = %q, want original", got)
	}
}

func TestUndoRemovesFileCreatedInTurn(t *testing.T) {
	s := newTestSession(t)
	path := filepath.Join(t.TempDir(), "new.txt")

	s.BeginTurn(0)
	if err := s.Backup(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "created")

	if _, err := s.UndoLastTurn(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("created file should be removed, stat err = %v", err)
	}
}

func TestUndoTurnsFromRewindsMultipleTurns(t *testing.T) {
	s := newTestSession(t)
	path := filepath.Join(t.TempDir(), "a.txt")
	writeFile(t, path, "v0")

	s.BeginTurn(0)
	if err := s.Backup(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "v1")

	s.BeginTurn(1)
	if err := s.Backup(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "v2")

	s.BeginTurn(2) // unaffected later turn

	restored, err := s.UndoTurnsFrom(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 1 || restored[0] != path {
		t.Fatalf("restored = %v", restored)
	}
	if got := readFile(t, path); got != "v1" {
		t.Fatalf("content = %q, want v1", got)
	}

	if _, err := s.UndoTurnsFrom(0); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "v0" {
		t.Fatalf("content = %q, want v0", got)
	}
}

func TestUndoTurnsFromNoHistoryIsNoop(t *testing.T) {
	s := newTestSession(t)
	restored, err := s.UndoTurnsFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 0 {
		t.Fatalf("restored = %v, want none", restored)
	}
}
