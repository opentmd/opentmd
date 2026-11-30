package mention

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

func TestExpandFileAndDir(t *testing.T) {
	work := t.TempDir()
	write(t, filepath.Join(work, "src", "a.go"), "package a\n")
	write(t, filepath.Join(work, "src", "b.go"), "package b\n")
	res := Expand(work, "look at @src/a.go and @src/, thanks @bob")
	if len(res.Included) != 2 {
		t.Fatalf("included = %v skipped = %v", res.Included, res.Skipped)
	}
	for _, want := range []string{`<file path="src/a.go">`, "package a", `<directory path="src">`, "b.go"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("missing %q in %s", want, res.Text)
		}
	}
	if !strings.HasPrefix(res.Text, "look at @src/a.go") {
		t.Error("original prompt must stay intact")
	}
	if len(res.Skipped) != 0 {
		t.Errorf("@bob must not be reported: %v", res.Skipped)
	}
}

func TestExpandRefusesOutsideSensitiveBinaryAndSymlink(t *testing.T) {
	work := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.txt"), "top secret")
	write(t, filepath.Join(work, ".env"), "TOKEN=abc")
	write(t, filepath.Join(work, "bin.dat"), "ab\x00cd")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(work, "link.txt")); err != nil {
		t.Skip("symlink unsupported")
	}
	res := Expand(work, "@"+filepath.Join(outside, "secret.txt")+" @.env @bin.dat @link.txt @../x/y")
	if len(res.Included) != 0 {
		t.Fatalf("nothing should be included: %v", res.Included)
	}
	if strings.Contains(res.Text, "top secret") || strings.Contains(res.Text, "TOKEN=abc") {
		t.Fatal("protected content leaked")
	}
	if len(res.Skipped) < 4 {
		t.Fatalf("skipped = %v", res.Skipped)
	}
}

func TestExpandTruncatesAndPassesThroughPlainText(t *testing.T) {
	work := t.TempDir()
	write(t, filepath.Join(work, "big.txt"), strings.Repeat("x", maxFileBytes+100))
	res := Expand(work, "see @big.txt")
	if !strings.Contains(res.Text, "truncated=") {
		t.Fatal("large file should be marked truncated")
	}
	if got := Expand(work, "mail me a@b.com"); got.Text != "mail me a@b.com" {
		t.Fatalf("plain text changed: %q", got.Text)
	}
}
