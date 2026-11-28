package tool

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyPatchAndStatus(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{Registry: *NewRegistry(dir)}

	patch := "--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,2 @@\n one\n-two\n+three\n"
	ctx := context.Background()
	if _, err := r.applyPatch(ctx, []byte(`{"patch":`+jsonStr(patch)+`,"check_only":true}`)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\ntwo\n" {
		t.Fatal("check_only modified the file")
	}
	if _, err := r.applyPatch(ctx, []byte(`{"patch":`+jsonStr(patch)+`}`)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\nthree\n" {
		t.Fatalf("not applied: %q", b)
	}
	bad := "--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,2 @@\n nope\n-two\n+x\n"
	if _, err := r.applyPatch(ctx, []byte(`{"patch":`+jsonStr(bad)+`}`)); err == nil {
		t.Fatal("bad patch accepted")
	}
	out, err := r.gitStatus(ctx, nil)
	if err != nil || !strings.Contains(out, "a.txt") {
		t.Fatalf("status: %v %q", err, out)
	}
}

func jsonStr(s string) string {
	return `"` + strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n").Replace(s) + `"`
}
