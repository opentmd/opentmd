package bookmark

import (
	"path/filepath"
	"testing"
)

func TestPinResolveUnpin(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	st, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(st.Names()) != 0 {
		t.Fatalf("expected empty store, got %v", st.Names())
	}

	name, err := st.Pin("/tmp/project-a", "")
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if name != "project-a" {
		t.Fatalf("default name = %q, want project-a", name)
	}
	if _, err := st.Pin("/tmp/project-b", "b"); err != nil {
		t.Fatalf("Pin named: %v", err)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	dir, ok := reloaded.Resolve("b")
	if !ok || dir != "/tmp/project-b" {
		t.Fatalf("Resolve(b) = %q, %v", dir, ok)
	}
	if len(reloaded.Dirs) != 2 {
		t.Fatalf("Dirs = %v, want 2 entries", reloaded.Dirs)
	}

	if err := reloaded.Unpin("b"); err != nil {
		t.Fatalf("Unpin: %v", err)
	}
	if _, ok := reloaded.Resolve("b"); ok {
		t.Fatal("bookmark b still present")
	}
	if err := reloaded.Unpin("missing"); err == nil {
		t.Fatal("expected error unpinning unknown bookmark")
	}
}

func TestRememberDedupes(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	st, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	st.Remember("/a")
	st.Remember("/b")
	st.Remember("/a")
	if len(st.Dirs) != 2 {
		t.Fatalf("Dirs = %v, want 2", st.Dirs)
	}
	if st.Dirs[len(st.Dirs)-1] != "/a" {
		t.Fatalf("newest should be last, got %v", st.Dirs)
	}
	if err := st.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("reload: %v", err)
	}
}
