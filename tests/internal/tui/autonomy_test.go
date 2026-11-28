package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseLoopArgs(t *testing.T) {
	d, task, err := parseLoopArgs([]string{"5m", "/diff"})
	if err != nil || d != 5*time.Minute || task != "/diff" {
		t.Fatalf("got %v %q %v", d, task, err)
	}
	d, task, err = parseLoopArgs([]string{"check", "the", "build"})
	if err != nil || d != 0 || task != "check the build" {
		t.Fatalf("self-paced: got %v %q %v", d, task, err)
	}
	for _, bad := range [][]string{{}, {"5s", "x"}, {"25h", "x"}, {"1m"}} {
		if _, _, err := parseLoopArgs(bad); err == nil {
			t.Errorf("expected error for %v", bad)
		}
	}
}

func TestDiffArgs(t *testing.T) {
	cases := []struct {
		args []string
		stat bool
		want string
	}{
		{nil, false, "diff HEAD"},
		{[]string{"staged"}, true, "diff --stat --staged"},
		{[]string{"main"}, false, "diff main...HEAD"},
	}
	for _, c := range cases {
		if got := strings.Join(diffArgs(c.args, c.stat), " "); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}

func TestGitOutputTruncates(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git unavailable: %v %s", err, out)
		}
	}
	run("init", "-q")
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "init")
	if err := os.WriteFile(f, []byte(strings.Repeat("line\n", 200)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := gitOutput(dir, 50, diffArgs(nil, false)...)
	if err != nil || !strings.HasSuffix(out, "[已截断]") {
		t.Fatalf("expected truncated diff, got %q err=%v", out, err)
	}
}
