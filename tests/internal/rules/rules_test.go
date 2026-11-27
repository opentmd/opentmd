package rules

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

func TestLoadRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()
	write(t, filepath.Join(home, ".opentmd", "rules", "style.md"), "global style")
	write(t, filepath.Join(home, ".opentmd", "rules", "off.md"), "global off")
	write(t, filepath.Join(work, ".opentmd", "rules", "off.md"), "---\ndisabled: true\n---\nignored")
	write(t, filepath.Join(work, ".opentmd", "rules", "go", "errors.md"), "---\ndescription: errors\npaths: [\"**/*.go\"]\n---\nwrap errors")
	write(t, filepath.Join(work, ".claude", "rules", "tests.md"), "run tests")
	write(t, filepath.Join(work, ".opentmd", "rules", "notes.txt"), "not a rule")

	got := Load(work)
	var names []string
	for _, r := range got {
		names = append(names, r.Name)
	}
	if strings.Join(names, ",") != "go/errors,style,tests" {
		t.Fatalf("names = %v", names)
	}
	section := PromptSection(got)
	for _, want := range []string{"## Rules", "### go/errors — errors", "Applies only when working on files matching: **/*.go", "wrap errors", "global style", "run tests"} {
		if !strings.Contains(section, want) {
			t.Fatalf("section missing %q:\n%s", want, section)
		}
	}
}
