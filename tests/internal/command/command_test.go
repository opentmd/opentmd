package command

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

func TestLoadPrecedenceNestingAndDisabled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	work := t.TempDir()
	write(t, filepath.Join(work, ".claude", "commands", "review.md"), "---\ndescription: from claude\n---\nclaude body")
	write(t, filepath.Join(work, ".opentmd", "commands", "review.md"), "---\ndescription: from opentmd\nargument-hint: [focus]\n---\nopentmd body")
	write(t, filepath.Join(work, ".opentmd", "commands", "git", "pr.md"), "make a PR")
	write(t, filepath.Join(work, ".opentmd", "commands", "off.md"), "---\ndisabled: true\n---\nx")

	cmds := Load(work)
	review, ok := Find(cmds, "/review")
	if !ok || review.Description != "from opentmd" || review.ArgumentHint != "focus" {
		t.Fatalf("review = %+v", review)
	}
	if _, ok := Find(cmds, "git:pr"); !ok {
		t.Fatalf("nested command missing: %+v", cmds)
	}
	if _, ok := Find(cmds, "off"); ok {
		t.Fatal("disabled command must not load")
	}
}

func TestExpand(t *testing.T) {
	c := Command{Body: "fix $1 in $2 (all: $ARGUMENTS) $3"}
	if got := c.Expand("a b"); got != "fix a in b (all: a b) " {
		t.Fatalf("got %q", got)
	}
	plain := Command{Body: "do it"}
	if got := plain.Expand("extra"); !strings.HasSuffix(got, "\n\nextra") {
		t.Fatalf("args should be appended, got %q", got)
	}
	if got := plain.Expand(""); got != "do it" {
		t.Fatalf("got %q", got)
	}
}
