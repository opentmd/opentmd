// Package bookmark stores named working directories so /cd can jump between
// them without retyping paths.
package bookmark

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileName is the bookmarks file inside ~/.opentmd.
const FileName = "bookmarks.json"

// Store is the on-disk bookmark set.
type Store struct {
	Path  string            `json:"-"`
	Dirs  []string          `json:"dirs"`
	Named map[string]string `json:"named,omitempty"`
}

// Path resolves the bookmarks file path under the opentmd config dir.
func Path(configDir string) string { return filepath.Join(configDir, FileName) }

// Load reads bookmarks from path; a missing file yields an empty store.
func Load(path string) (*Store, error) {
	st := &Store{Path: path, Named: map[string]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return nil, fmt.Errorf("read bookmarks: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(data, st); err != nil {
		return nil, fmt.Errorf("parse bookmarks: %w", err)
	}
	st.Path = path
	if st.Named == nil {
		st.Named = map[string]string{}
	}
	return st, nil
}

// Save writes the store atomically.
func (s *Store) Save() error {
	if s.Path == "" {
		return fmt.Errorf("bookmark: empty path")
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode bookmarks: %w", err)
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write bookmarks: %w", err)
	}
	if err := os.Rename(tmp, s.Path); err != nil {
		return fmt.Errorf("replace bookmarks: %w", err)
	}
	return nil
}

// Pin records dir (absolute) under name, or under dir's base name when name is
// empty. Pinning an existing name overwrites it.
func (s *Store) Pin(dir, name string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", fmt.Errorf("bookmark: empty dir")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = filepath.Base(dir)
	}
	if s.Named == nil {
		s.Named = map[string]string{}
	}
	s.Named[name] = dir
	if !contains(s.Dirs, dir) {
		s.Dirs = append(s.Dirs, dir)
	}
	return name, s.Save()
}

// Unpin removes a bookmark by name or by path.
func (s *Store) Unpin(nameOrDir string) error {
	nameOrDir = strings.TrimSpace(nameOrDir)
	if nameOrDir == "" {
		return fmt.Errorf("bookmark: empty name")
	}
	found := false
	if _, ok := s.Named[nameOrDir]; ok {
		delete(s.Named, nameOrDir)
		found = true
	}
	for name, dir := range s.Named {
		if dir == nameOrDir {
			delete(s.Named, name)
			found = true
		}
	}
	for i, dir := range s.Dirs {
		if dir == nameOrDir {
			s.Dirs = append(s.Dirs[:i], s.Dirs[i+1:]...)
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("bookmark %q not found", nameOrDir)
	}
	return s.Save()
}

// Resolve returns the directory for a bookmark name.
func (s *Store) Resolve(name string) (string, bool) {
	dir, ok := s.Named[name]
	return dir, ok
}

// Names lists bookmark names in sorted order.
func (s *Store) Names() []string {
	out := make([]string, 0, len(s.Named))
	for name := range s.Named {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Summary renders the bookmark list for the TUI.
func (s *Store) Summary() string {
	names := s.Names()
	if len(names) == 0 && len(s.Dirs) == 0 {
		return "没有书签。用法: /cd pin [name]（固定当前目录），/cd <name> 跳转"
	}
	var sb strings.Builder
	if len(names) > 0 {
		sb.WriteString("书签:\n")
		for _, name := range names {
			sb.WriteString(fmt.Sprintf("  %-16s %s\n", name, s.Named[name]))
		}
	}
	if len(s.Dirs) > 0 {
		sb.WriteString("最近目录:\n")
		for i := len(s.Dirs) - 1; i >= 0; i-- {
			sb.WriteString("  " + s.Dirs[i] + "\n")
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

// Remember appends dir to the recent list (deduplicated, newest last).
func (s *Store) Remember(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	out := s.Dirs[:0]
	for _, d := range s.Dirs {
		if d != dir {
			out = append(out, d)
		}
	}
	s.Dirs = append(out, dir)
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}
