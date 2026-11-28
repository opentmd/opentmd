package quality

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	if Detect(dir) != nil {
		t.Fatal("empty dir should detect nothing")
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if d := Detect(dir); len(d) != 2 || d[0] != "go build ./..." {
		t.Fatalf("go: %v", d)
	}
}

func TestRunStopsAtFirstFailure(t *testing.T) {
	rs := Run(context.Background(), t.TempDir(), []string{"echo ok", "echo boom >&2; exit 3", "echo never"})
	if len(rs) != 2 || !rs[0].OK || rs[1].OK {
		t.Fatalf("results: %+v", rs)
	}
	out := Format(rs)
	if !strings.Contains(out, "boom") || !strings.Contains(out, "未通过") {
		t.Fatalf("format: %s", out)
	}
}
