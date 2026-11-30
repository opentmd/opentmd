package tool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/shell"
)

func TestDescribeSelf(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".opentmd", "skills", "demo"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	skill := "---\nname: demo\ndescription: Demo skill\n---\nDo the demo.\n"
	if err := os.WriteFile(filepath.Join(dir, ".opentmd", "skills", "demo", "SKILL.md"), []byte(skill), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	rt, err := NewRuntime(dir, Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	out, err := rt.describeSelf(context.Background(), nil)
	if err != nil {
		t.Fatalf("describe_self: %v", err)
	}
	for _, want := range []string{"OpenTMD agent", "working directory", "Tools (", "ast_grep", "demo"} {
		if !strings.Contains(out, want) {
			t.Fatalf("describe_self missing %q in %q", want, out)
		}
	}
}

func TestListSkills(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".opentmd", "skills", "alpha"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".opentmd", "skills", "alpha", "SKILL.md"),
		[]byte("---\nname: alpha\ndescription: Alpha skill\n---\nbody\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rt, err := NewRuntime(dir, Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	out, err := rt.listSkills(context.Background(), nil)
	if err != nil {
		t.Fatalf("list_skills: %v", err)
	}
	if !strings.Contains(out, "alpha") || !strings.Contains(out, "Alpha skill") {
		t.Fatalf("unexpected list_skills output: %q", out)
	}
}

func TestPwshRequiresCommand(t *testing.T) {
	rt, err := NewRuntime(t.TempDir(), Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	payload, _ := json.Marshal(map[string]any{})
	if _, err := rt.pwsh(context.Background(), payload); err == nil {
		t.Fatalf("expected error for empty command")
	}
}

func TestOpenFileRequiresTarget(t *testing.T) {
	rt, err := NewRuntime(t.TempDir(), Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	payload, _ := json.Marshal(map[string]any{})
	if _, err := rt.openFile(context.Background(), payload); err == nil {
		t.Fatalf("expected error for missing target")
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("Get-Date"); got != "'Get-Date'" {
		t.Fatalf("got %q", got)
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("got %q", got)
	}
}

func TestSystemToolsRegistered(t *testing.T) {
	rt, err := NewRuntime(t.TempDir(), Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	have := map[string]bool{}
	for _, d := range rt.Definitions() {
		have[d.Name] = true
	}
	for _, name := range []string{"describe_self", "list_skills", "pwsh", "open_file", "ast_grep"} {
		if !have[name] {
			t.Fatalf("tool %q not registered", name)
		}
	}
}

func TestBashTimeoutBounds(t *testing.T) {
	if got := bashTimeout(0); got != shell.DefaultTimeout {
		t.Fatalf("default = %v", got)
	}
	if got := bashTimeout(100000); got != shell.MaxTimeout {
		t.Fatalf("cap = %v", got)
	}
	if got := bashTimeout(5); got != 5*time.Second {
		t.Fatalf("explicit = %v", got)
	}
}

func TestEditFileReplaceAllViaTool(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry(dir)
	if _, err := r.editFile(context.Background(), json.RawMessage(`{"path":"a.txt","old_string":"x","new_string":"y"}`)); err == nil {
		t.Fatal("ambiguous edit should fail")
	}
	out, err := r.editFile(context.Background(), json.RawMessage(`{"path":"a.txt","old_string":"x","new_string":"y","replace_all":true}`))
	if err != nil || !strings.Contains(out, "2 replacements") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}
