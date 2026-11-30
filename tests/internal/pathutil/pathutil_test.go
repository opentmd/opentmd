package pathutil

import (
	"path/filepath"
	"testing"
)

func TestResolve(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name, in, want string
		wantErr        bool
	}{
		{"empty is root", "", root, false},
		{"dot is root", ".", root, false},
		{"relative", "a/b.go", filepath.Join(root, "a", "b.go"), false},
		{"cleaned", "a/../b.go", filepath.Join(root, "b.go"), false},
		{"absolute inside", filepath.Join(root, "x"), filepath.Join(root, "x"), false},
		{"dotdot-prefixed name stays inside", "..config", filepath.Join(root, "..config"), false},
		{"parent escape", "../etc/passwd", "", true},
		{"bare parent", "..", "", true},
		{"absolute outside", filepath.Dir(root), "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Resolve(root, tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Resolve(%q) = %q, want error", tc.in, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("Resolve(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

func TestShouldSkipDir(t *testing.T) {
	for _, d := range []string{".git", "node_modules", "vendor"} {
		if !ShouldSkipDir(d) {
			t.Errorf("%s should be skipped", d)
		}
	}
	if ShouldSkipDir("src") {
		t.Error("src should not be skipped")
	}
}
