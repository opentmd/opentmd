package glob

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tree(t *testing.T, files ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func lines(s string) map[string]bool {
	m := map[string]bool{}
	for _, l := range strings.Split(s, "\n") {
		m[l] = true
	}
	return m
}

func TestFindPatterns(t *testing.T) {
	root := tree(t, "main.go", "pkg/a.go", "pkg/sub/b.go", "pkg/c.txt", "src/x.ts", "node_modules/dep.go", ".git/hooks/h.go")
	cases := []struct {
		pattern string
		want    []string
		notWant []string
	}{
		{"**/*.go", []string{"main.go", "pkg/a.go", "pkg/sub/b.go"}, []string{"node_modules/dep.go", ".git/hooks/h.go", "pkg/c.txt"}},
		{"*.go", []string{"main.go", "pkg/a.go"}, []string{"pkg/c.txt"}},
		{"pkg/*.txt", []string{"pkg/c.txt"}, []string{"main.go"}},
		{"src/**/*.ts", []string{"src/x.ts"}, []string{"pkg/a.go"}},
		{"./pkg/sub/*.go", []string{"pkg/sub/b.go"}, []string{"pkg/a.go"}},
	}
	for _, tc := range cases {
		t.Run(tc.pattern, func(t *testing.T) {
			out, err := Find(Options{Pattern: tc.pattern, Root: root})
			if err != nil {
				t.Fatal(err)
			}
			got := lines(out)
			for _, w := range tc.want {
				if !got[w] {
					t.Errorf("missing %s in %q", w, out)
				}
			}
			for _, n := range tc.notWant {
				if got[n] {
					t.Errorf("unexpected %s in %q", n, out)
				}
			}
		})
	}
}

func TestFindLimitAndEmpty(t *testing.T) {
	root := tree(t, "a.go", "b.go", "c.go")
	out, err := Find(Options{Pattern: "*.go", Root: root, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "truncated at 2 files") {
		t.Fatalf("got %q", out)
	}
	out, err = Find(Options{Pattern: "*.rs", Root: root})
	if err != nil || out != "no files matched" {
		t.Fatalf("got %q %v", out, err)
	}
	if _, err := Find(Options{Pattern: "missing/*.go", Root: root}); err == nil {
		t.Fatal("missing dir should error")
	}
}

func TestSplitPattern(t *testing.T) {
	cases := []struct{ pattern, root, name string }{
		{"*.go", "r", "*.go"},
		{"a/b/*.go", filepath.Join("r", "a", "b"), "*.go"},
		{"a/**/x/*.go", filepath.Join("r", "a"), "*.go"},
		{"a/b", filepath.Join("r", "a", "b"), "b"},
	}
	for _, tc := range cases {
		root, name := splitPattern("r", tc.pattern)
		if root != tc.root || name != tc.name {
			t.Errorf("splitPattern(%q) = %q, %q; want %q, %q", tc.pattern, root, name, tc.root, tc.name)
		}
	}
}
