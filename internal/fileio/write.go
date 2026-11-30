package fileio

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func Write(path string, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}
	return writeAtomic(path, []byte(content))
}

// Edit replaces oldStr with newStr in path. Unless replaceAll is set, oldStr
// must occur exactly once so an ambiguous match never edits the wrong spot.
// It returns a short diff preview and the number of replacements made.
func Edit(path, oldStr, newStr string, replaceAll bool) (string, int, error) {
	if oldStr == "" {
		return "", 0, fmt.Errorf("old_string is empty; use write_file to create or overwrite a file")
	}
	if oldStr == newStr {
		return "", 0, fmt.Errorf("old_string and new_string are identical; nothing to change")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, fmt.Errorf("read file: %w", err)
	}
	content := string(data)
	count := strings.Count(content, oldStr)
	switch {
	case count == 0:
		return "", 0, fmt.Errorf("old_string not found in %s (it must match exactly, including whitespace and indentation)", path)
	case count > 1 && !replaceAll:
		return "", 0, fmt.Errorf("old_string matches %d times in %s; add surrounding context to make it unique or set replace_all", count, path)
	}
	n := 1
	if replaceAll {
		n = -1
	}
	updated := strings.Replace(content, oldStr, newStr, n)
	if err := writeAtomic(path, []byte(updated)); err != nil {
		return "", 0, err
	}
	return diffPreview(oldStr, newStr), count, nil
}

// writeAtomic writes data to a temp file in the target directory and renames
// it into place, so readers never observe a half-written file. The existing
// file mode is preserved and symlinks are written through, not replaced.
func writeAtomic(path string, data []byte) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(target); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		// Read-only or restricted directories: fall back to an in-place write.
		if werr := os.WriteFile(target, data, mode); werr != nil {
			return fmt.Errorf("write file: %w", werr)
		}
		return nil
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write file: %w", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("write file: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		cleanup()
		return fmt.Errorf("write file: %w", err)
	}
	return nil
}

func diffPreview(oldStr, newStr string) string {
	return fmt.Sprintf("applied edit:\n---\n-%s\n+%s", truncateLines(oldStr, 8), truncateLines(newStr, 8))
}

func truncateLines(s string, max int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= max {
		return s
	}
	return strings.Join(lines[:max], "\n") + "\n..."
}
