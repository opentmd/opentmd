package spec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPinListUnpin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()

	src := filepath.Join(t.TempDir(), "api-contract.md")
	writeFile(t, src, "# API\n\nGET /v1/things")

	s, err := Pin(work, src, "")
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if s.Name != "api-contract" {
		t.Fatalf("name = %q", s.Name)
	}
	list := List(work)
	if len(list) != 1 || list[0].Name != "api-contract" {
		t.Fatalf("unexpected list: %+v", list)
	}
	got, ok := Get(work, "api-contract.md")
	if !ok || !strings.Contains(got.Content, "GET /v1/things") {
		t.Fatalf("Get: %+v ok=%v", got, ok)
	}
	if section := PromptSection(work); !strings.Contains(section, "Pinned Specs") || !strings.Contains(section, "api-contract") {
		t.Fatalf("prompt section: %q", section)
	}
	if err := Unpin(work, "api-contract"); err != nil {
		t.Fatalf("Unpin: %v", err)
	}
	if len(List(work)) != 0 {
		t.Fatal("spec still present after unpin")
	}
}

func TestPinRejectsBadName(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(t.TempDir(), "x.md")
	writeFile(t, src, "x")
	if _, err := Pin(work, src, "../escape"); err == nil {
		t.Fatal("expected bad name rejection")
	}
}

func TestUserSpec(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()
	writeFile(t, filepath.Join(home, ".opentmd", "specs", "user.md"), "user spec")
	list := List(work)
	if len(list) != 1 || list[0].Name != "user" {
		t.Fatalf("unexpected: %+v", list)
	}
	if err := Unpin(work, "user"); err != nil {
		t.Fatalf("Unpin user: %v", err)
	}
}
