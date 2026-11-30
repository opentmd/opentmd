package grep

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSearchSmartCase(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.go", "func Hello() {}\nfunc hello() {}\n")
	out, err := Search(Options{Pattern: "hello", Root: root, Context: 0})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a.go:1:") || !strings.Contains(out, "a.go:2:") {
		t.Fatalf("lowercase pattern should be case-insensitive: %q", out)
	}
	out, err = Search(Options{Pattern: "Hello", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a.go:1:") || strings.Contains(out, "a.go:2:") {
		t.Fatalf("uppercase pattern should be case-sensitive: %q", out)
	}
}

func TestSearchInvalidRegexFallsBackToLiteral(t *testing.T) {
	root := t.TempDir()
	write(t, root, "x.txt", "call foo(bar\nother\n")
	out, err := Search(Options{Pattern: "foo(", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "x.txt:1:") {
		t.Fatalf("literal fallback failed: %q", out)
	}
}

func TestSearchSkipsVendorDirsAndTruncates(t *testing.T) {
	root := t.TempDir()
	write(t, root, "node_modules/m.js", "needle\n")
	write(t, root, ".git/config", "needle\n")
	write(t, root, "src/a.txt", strings.Repeat("needle\n", 5))
	out, err := Search(Options{Pattern: "needle", Root: root, MaxResults: 3})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "node_modules") || strings.Contains(out, ".git") {
		t.Fatalf("skip dirs searched: %q", out)
	}
	if strings.Count(out, "src/a.txt:") != 3 || !strings.Contains(out, "truncated at 3") {
		t.Fatalf("truncation: %q", out)
	}
}

func TestSearchContextIsClamped(t *testing.T) {
	root := t.TempDir()
	var lines []string
	for i := 0; i < 30; i++ {
		lines = append(lines, "line")
	}
	lines[15] = "target"
	write(t, root, "f.txt", strings.Join(lines, "\n"))
	out, err := Search(Options{Pattern: "target", Root: root, Context: 50})
	if err != nil {
		t.Fatal(err)
	}
	// context is capped at 10 lines on each side: 21 lines in the block.
	if got := strings.Count(out, "line") + 1; got != 21 {
		t.Fatalf("block lines = %d, want 21: %q", got, out)
	}
}

func TestSearchSingleFileUsesFileName(t *testing.T) {
	root := t.TempDir()
	write(t, root, "one.txt", "a\nmatch\n")
	out, err := Search(Options{Pattern: "match", Root: filepath.Join(root, "one.txt"), Context: 0})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "one.txt:2: ") {
		t.Fatalf("got %q", out)
	}
}

func TestSearchNoMatchAndMissingRoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "nothing\n")
	out, err := Search(Options{Pattern: "zzz", Root: root})
	if err != nil || out != "no matches found" {
		t.Fatalf("got %q %v", out, err)
	}
	if _, err := Search(Options{Pattern: "x", Root: filepath.Join(root, "missing")}); err == nil {
		t.Fatal("missing root should error")
	}
}
