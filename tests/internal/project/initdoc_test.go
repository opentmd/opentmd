package project_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/project"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanGoAndNode(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module x\n")
	write(t, dir, "package.json", `{"scripts":{"build":"tsc","test":"jest","unknown":"x"}}`)
	write(t, dir, "Makefile", "build:\n\tgo build\ntest:\n\tgo test\nclean:\n")
	write(t, dir, "scripts/build.sh", "#!/bin/sh\n")
	write(t, dir, "internal/a.go", "package a\n")
	write(t, dir, "node_modules/x/y.js", "")

	r := project.Scan(dir)
	if strings.Join(r.Stacks, ",") != "Go,Node.js" {
		t.Fatalf("stacks = %v", r.Stacks)
	}
	got := map[string]bool{}
	for _, c := range r.Commands {
		got[c.Cmd] = true
	}
	for _, want := range []string{"go test ./...", "npm run build", "npm run test", "make build", "make test"} {
		if !got[want] {
			t.Errorf("missing command %q in %v", want, r.Commands)
		}
	}
	if got["npm run unknown"] || got["make clean"] {
		t.Errorf("unexpected command in %v", r.Commands)
	}
	if strings.Join(r.Dirs, ",") != "internal,scripts" {
		t.Errorf("dirs = %v", r.Dirs)
	}
	if strings.Join(r.Scripts, ",") != "scripts/build.sh" {
		t.Errorf("scripts = %v", r.Scripts)
	}
}

func TestRenderEmptyAndNoHomePath(t *testing.T) {
	dir := t.TempDir()
	out := project.Render(project.Scan(dir))
	if !strings.Contains(out, "未检测到构建/测试命令") {
		t.Errorf("empty repo should note missing commands:\n%s", out)
	}
	if strings.Contains(out, dir) {
		t.Errorf("render leaked absolute path:\n%s", out)
	}
}

func TestInitRefusesExistingInstructions(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "CLAUDE.md", "keep me")

	_, err := project.Init(dir, false)
	var exist *project.ErrInstructionsExist
	if !errors.As(err, &exist) {
		t.Fatalf("err = %v, want ErrInstructionsExist", err)
	}
	if _, err := project.Init(dir, true); err == nil {
		t.Fatal("--force must not overwrite CLAUDE.md")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "CLAUDE.md")); string(data) != "keep me" {
		t.Fatalf("CLAUDE.md modified: %q", data)
	}
}

func TestInitCreatesAndForceReplacesOpentmd(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module x\n")

	path, err := project.Init(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "OPENTMD.md" {
		t.Fatalf("path = %s", path)
	}
	if _, err := project.Init(dir, false); err == nil {
		t.Fatal("second Init without force should fail")
	}
	write(t, dir, "OPENTMD.md", "old")
	if _, err := project.Init(dir, true); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "go test ./...") {
		t.Fatalf("force did not rewrite: %s", data)
	}
}
