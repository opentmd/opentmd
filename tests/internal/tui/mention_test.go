package tui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShouldSkipMentionPath(t *testing.T) {
	cases := map[string]bool{
		"main.go":                false,
		"internal/tui/tui.go":    false,
		".git/config":            true,
		"node_modules/x/y.js":    true,
		"pkg/vendor/lib.go":      true,
		"web/dist/app.js":        true,
		"src/.hidden/file":       true,
		".env":                   true,
		"build":                  true,
		"docs/building-notes.md": false,
	}
	for in, want := range cases {
		if got := shouldSkipMentionPath(in); got != want {
			t.Errorf("shouldSkipMentionPath(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSplitMentionToken(t *testing.T) {
	cases := []struct{ token, scope, filter string }{
		{"", "", ""},
		{"main", "", "main"},
		{"src/", "src/", ""},
		{"src/tu", "src/", "tu"},
		{"a/b/c", "a/b/", "c"},
	}
	for _, c := range cases {
		scope, filter := splitMentionToken(c.token)
		if scope != c.scope || filter != c.filter {
			t.Errorf("splitMentionToken(%q) = %q,%q want %q,%q", c.token, scope, filter, c.scope, c.filter)
		}
	}
}

func TestDetectAtMentionRange(t *testing.T) {
	cases := []struct {
		name       string
		buf        string
		cursor     int
		start, end int
		ok         bool
	}{
		{"bare token", "@foo", 4, 0, 4, true},
		{"after space", "see @src/a", 10, 4, 10, true},
		{"cursor inside token", "@foo bar", 2, 0, 4, true},
		{"email-like is not a mention", "mail a@b", 8, 0, 0, false},
		{"space between @ and cursor", "@foo bar", 8, 0, 0, false},
		{"no @", "plain", 5, 0, 0, false},
		{"cursor out of range", "abc", 10, 0, 0, false},
		{"negative cursor", "@a", -1, 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, end, ok := detectAtMentionRange(c.buf, c.cursor)
			if ok != c.ok || (ok && (start != c.start || end != c.end)) {
				t.Fatalf("got (%d,%d,%v), want (%d,%d,%v)", start, end, ok, c.start, c.end, c.ok)
			}
		})
	}
}

// mentionTree creates:
//
//	a.go
//	src/b.go
//	src/sub/c.go
//	.git/HEAD           (skipped)
//	node_modules/x.js   (skipped)
func mentionTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, rel := range []string{"a.go", "src/b.go", "src/sub/c.go", ".git/HEAD", "node_modules/x.js"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func mentionPaths(entries []fileEntry) map[string]bool {
	out := map[string]bool{}
	for _, e := range entries {
		out[e.relPath] = true
	}
	return out
}

func TestFileIndexFilterWithQuery(t *testing.T) {
	fi := newFileIndex(mentionTree(t))

	got := mentionPaths(fi.filter("", ".go"))
	for _, want := range []string{"a.go", "src/b.go", "src/sub/c.go"} {
		if !got[want] {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	for p := range got {
		if shouldSkipMentionPath(p) {
			t.Errorf("skipped path leaked into index: %q", p)
		}
	}

	got = mentionPaths(fi.filter("src/", "C.GO"))
	if len(got) != 1 || !got["src/sub/c.go"] {
		t.Fatalf("scoped, case-insensitive filter: %v", got)
	}

	if !fi.built {
		t.Fatal("index should be cached after first use")
	}
}

// TestFileIndexBareMentionListsDirectChildren is a regression test: depth was
// computed inconsistently for files (slash count) and directories (slash
// count + 1), so a bare "@" lists files one level down instead of the
// top-level entries.
func TestFileIndexBareMentionListsDirectChildren(t *testing.T) {
	fi := newFileIndex(mentionTree(t))
	root := mentionPaths(fi.filter("", ""))
	src := mentionPaths(fi.filter("src/", ""))
	if !root["a.go"] || !root["src/"] || root["src/b.go"] || !src["src/b.go"] {
		t.Fatalf("bare @ lists %v, @src/ lists %v", root, src)
	}
}
