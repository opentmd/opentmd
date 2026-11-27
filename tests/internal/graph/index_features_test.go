package graph

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeGoFile(t *testing.T, root, rel, src string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindReferencesResolvesNearestDefinition(t *testing.T) {
	root := t.TempDir()
	writeGoFile(t, root, "a/foo.go", "package a\nfunc Foo() {}\n")
	writeGoFile(t, root, "b/foo.go", "package b\nfunc Foo() {}\n")
	writeGoFile(t, root, "a/bar.go", "package a\nfunc Bar() { Foo() }\n")
	writeGoFile(t, root, "c/call.go", "package c\nfunc Caller() { Foo() }\n")

	idx := NewIndex(root)
	if err := idx.Build(); err != nil {
		t.Fatal(err)
	}
	out := idx.FindReferences("Foo")
	if !strings.Contains(out, "Definitions (2)") {
		t.Fatalf("expected two definitions:\n%s", out)
	}
	for _, marker := range []string{"in Bar", "in Caller"} {
		found := false
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, marker) && strings.Contains(line, "-> a/foo.go:") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s should resolve to a/foo.go:\n%s", marker, out)
		}
	}
}

func TestIndexLimitsReturnModelFacingError(t *testing.T) {
	oldFiles, oldBytes := maxIndexFiles, maxIndexBytes
	maxIndexFiles, maxIndexBytes = 1, 1<<30
	defer func() { maxIndexFiles, maxIndexBytes = oldFiles, oldBytes }()

	root := t.TempDir()
	writeGoFile(t, root, "a.go", "package p\nfunc A() {}\n")
	writeGoFile(t, root, "b.go", "package p\nfunc B() {}\n")

	idx := NewIndex(root)
	err := idx.Build()
	if err == nil || !strings.Contains(err.Error(), "exceeds limits") {
		t.Fatalf("expected limit error, got %v", err)
	}
	idx.setBuildErr(err)
	out := idx.FindReferences("A")
	if !strings.Contains(out, "code graph unavailable") || !strings.Contains(out, "grep") {
		t.Fatalf("expected unavailable hint, got %q", out)
	}
}

func TestExternalEditTriggersFingerprintRebuild(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "p.go")
	if err := os.WriteFile(file, []byte("package p\nfunc Old() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(root)
	if err := idx.Build(); err != nil {
		t.Fatal(err)
	}
	if out := idx.FindReferences("New"); !strings.Contains(out, "no references") {
		t.Fatalf("unexpected pre-edit result: %s", out)
	}

	if err := os.WriteFile(file, []byte("package p\nfunc Old() {}\nfunc New() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	idx.mu.Lock()
	idx.checkedAt = time.Time{}
	idx.mu.Unlock()

	out := idx.FindReferences("New")
	if !strings.Contains(out, "New") || strings.Contains(out, "no references") {
		t.Fatalf("external edit not picked up:\n%s", out)
	}
}
