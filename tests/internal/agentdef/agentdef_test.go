package agentdef

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadOverridesAndCompat(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	work := filepath.Join(root, "proj")
	write(t, filepath.Join(root, ".opentmd", "agents", "reviewer.md"), "---\ndescription: parent\n---\nparent prompt")
	write(t, filepath.Join(work, ".opentmd", "agents", "reviewer.md"), "---\ndescription: child\ntools: read_file, grep\nmodel: m1\n---\nchild prompt")
	write(t, filepath.Join(work, ".claude", "agents", "explorer.md"), "---\nname: explorer\n---\nexplore")
	write(t, filepath.Join(work, ".opentmd", "agents", "empty.md"), "---\nname: empty\n---\n")

	agents := Load(work)
	if len(agents) != 2 {
		t.Fatalf("agents = %+v", agents)
	}
	a, ok := Find(work, "REVIEWER")
	if !ok || a.Prompt != "child prompt" || a.Model != "m1" || strings.Join(a.Tools, ",") != "read_file,grep" {
		t.Fatalf("reviewer = %+v", a)
	}
	if !strings.Contains(PromptSection(agents), "- explorer") {
		t.Fatal("prompt section missing explorer")
	}
}
