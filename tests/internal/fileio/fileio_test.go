package fileio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTemp(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEditRequiresUniqueMatch(t *testing.T) {
	p := writeTemp(t, "a\nfoo\nfoo\n", 0o644)
	if _, _, err := Edit(p, "foo", "bar", false); err == nil || !strings.Contains(err.Error(), "matches 2 times") {
		t.Fatalf("want ambiguity error, got %v", err)
	}
	if _, n, err := Edit(p, "foo", "bar", true); err != nil || n != 2 {
		t.Fatalf("replace_all: n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "a\nbar\nbar\n" {
		t.Fatalf("content %q", data)
	}
}

func TestEditRejectsNoopAndEmpty(t *testing.T) {
	p := writeTemp(t, "x", 0o644)
	if _, _, err := Edit(p, "", "y", false); err == nil {
		t.Fatal("empty old_string should fail")
	}
	if _, _, err := Edit(p, "x", "x", false); err == nil {
		t.Fatal("identical strings should fail")
	}
}

func TestEditPreservesModeAndSymlink(t *testing.T) {
	p := writeTemp(t, "#!/bin/sh\necho hi\n", 0o755)
	link := filepath.Join(filepath.Dir(p), "link.sh")
	if err := os.Symlink(p, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if _, _, err := Edit(link, "hi", "bye", false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced by a regular file")
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %v, want 0755", st.Mode().Perm())
	}
}

func TestReadRejectsBinary(t *testing.T) {
	p := writeTemp(t, "ab\x00cd", 0o644)
	if _, err := Read(p, 0); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("want binary error, got %v", err)
	}
}

func TestReadLinesPaging(t *testing.T) {
	p := writeTemp(t, "one\ntwo\nthree\nfour\n", 0o644)
	out, err := ReadLines(p, 2, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "     2\ttwo\n     3\tthree") || !strings.Contains(out, "continue with offset=4") {
		t.Fatalf("unexpected output %q", out)
	}
	out, err = ReadLines(p, 4, 10, 0)
	if err != nil || out != "     4\tfour" {
		t.Fatalf("last page: %q %v", out, err)
	}
	if _, err := ReadLines(p, 9, 1, 0); err == nil {
		t.Fatal("offset past EOF should fail")
	}
}

func TestWriteCreatesParentsAndPreservesMode(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a", "b", "c.txt")
	if err := Write(p, "one"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(p, "two"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", st.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temp files left behind: %v %v", entries, err)
	}
}

func TestReadTruncatesLargeFiles(t *testing.T) {
	p := writeTemp(t, strings.Repeat("x", 100), 0o644)
	out, err := Read(p, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, strings.Repeat("x", 10)+"\n") || !strings.Contains(out, "first 10 of 100 bytes") {
		t.Fatalf("got %q", out)
	}
}

func TestReadErrors(t *testing.T) {
	if _, err := Read("  ", 0); err == nil {
		t.Fatal("empty path")
	}
	if _, err := Read(t.TempDir(), 0); err == nil {
		t.Fatal("directory")
	}
	if _, err := Read(filepath.Join(t.TempDir(), "missing"), 0); err == nil {
		t.Fatal("missing file")
	}
	if _, err := ReadLines(t.TempDir(), 1, 1, 0); err == nil {
		t.Fatal("ReadLines on directory")
	}
}

func TestReadLinesByteCapAndLongLines(t *testing.T) {
	p := writeTemp(t, strings.Repeat("y", 5000)+"\nshort\n", 0o644)
	out, err := ReadLines(p, 1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[line truncated]") || !strings.Contains(out, "     2\tshort") {
		t.Fatalf("got %q", out[len(out)-60:])
	}
	big := writeTemp(t, strings.Repeat("line\n", 100), 0o644)
	out, err = ReadLines(big, 1, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "size limit") {
		t.Fatalf("byte cap not applied: %q", out)
	}
	empty := writeTemp(t, "", 0o644)
	if out, err := ReadLines(empty, 1, 10, 0); err != nil || out != "(empty file)" {
		t.Fatalf("empty: %q %v", out, err)
	}
}

func TestExistsAndIsReadable(t *testing.T) {
	p := writeTemp(t, "x", 0o644)
	if !Exists(p) || Exists(p+".missing") {
		t.Fatal("Exists")
	}
	if err := IsReadable(p); err != nil {
		t.Fatal(err)
	}
	if err := IsReadable(filepath.Dir(p)); err == nil {
		t.Fatal("directory should not be readable as a file")
	}
}
