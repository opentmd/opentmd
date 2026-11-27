// Package spec manages pinned specification documents.
//
// A spec is a markdown file under a specs directory:
//
//	~/.opentmd/specs/*.md            (user)
//	<dir>/.opentmd/specs/**/*.md     (project, searched root → workdir)
//
// Pinned specs are injected into the system prompt so the agent always has the
// design/API contract in view. /spec pins the current working copy; /spec list
// shows them and /spec unpin removes one.
package spec

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/frontmatter"
)

const (
	maxSpecBytes   = 1 << 20
	maxPromptBytes = 128 << 10
)

type Spec struct {
	// Name is the path relative to its specs directory without ".md".
	Name    string
	Path    string
	Content string
}

// Dirs lists the specs directories searched, lowest priority first.
func Dirs(workDir string) []string {
	var dirs []string
	if home, err := config.Dir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "specs"))
	}
	if workDir != "" {
		for _, dir := range frontmatter.DirChain(workDir) {
			dirs = append(dirs, filepath.Join(dir, ".opentmd", "specs"))
		}
	}
	return dirs
}

// List returns all specs visible from workDir, sorted by name.
func List(workDir string) []Spec {
	byName := map[string]Spec{}
	for _, dir := range Dirs(workDir) {
		scan(dir, byName)
	}
	out := make([]Spec, 0, len(byName))
	for _, s := range byName {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns the spec named name (with or without the .md suffix).
func Get(workDir, name string) (Spec, bool) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".md")
	for _, s := range List(workDir) {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	return Spec{}, false
}

func scan(root string, into map[string]Spec) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if len(data) > maxSpecBytes {
			data = data[:maxSpecBytes]
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		name := filepath.ToSlash(strings.TrimSuffix(rel, filepath.Ext(rel)))
		into[name] = Spec{Name: name, Path: path, Content: string(data)}
		return nil
	})
}

// Pin copies the file at path into the project specs directory. name defaults
// to the source file's base name; it must not contain path separators.
func Pin(workDir, path, name string) (Spec, error) {
	if strings.TrimSpace(workDir) == "" {
		return Spec{}, fmt.Errorf("pinning requires a working directory")
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return Spec{}, fmt.Errorf("spec source path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Spec{}, fmt.Errorf("read spec: %w", err)
	}
	if len(data) > maxSpecBytes {
		return Spec{}, fmt.Errorf("spec is larger than %d bytes", maxSpecBytes)
	}
	if strings.TrimSpace(name) == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	name = strings.TrimSuffix(strings.TrimSpace(name), ".md")
	if err := validateName(name); err != nil {
		return Spec{}, err
	}
	destDir := filepath.Join(workDir, ".opentmd", "specs")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return Spec{}, fmt.Errorf("create specs dir: %w", err)
	}
	dest := filepath.Join(destDir, name+".md")
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return Spec{}, fmt.Errorf("write spec: %w", err)
	}
	return Spec{Name: name, Path: dest, Content: string(data)}, nil
}

// Unpin removes the spec named name. Project specs are removed first, then a
// user spec of the same name.
func Unpin(workDir, name string) error {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".md")
	if err := validateName(name); err != nil {
		return err
	}
	dirs := Dirs(workDir)
	// Highest priority first: project dirs are after the user dir.
	for i := len(dirs) - 1; i >= 0; i-- {
		candidate := filepath.Join(dirs[i], name+".md")
		if _, err := os.Stat(candidate); err == nil {
			return os.Remove(candidate)
		}
	}
	return fmt.Errorf("spec %q not found", name)
}

func validateName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("invalid spec name %q", name)
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return fmt.Errorf("invalid spec name %q (path separators are not allowed)", name)
	}
	return nil
}

// PromptSection renders pinned specs for the system prompt.
func PromptSection(workDir string) string {
	specs := List(workDir)
	if len(specs) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Pinned Specs\nThese specifications are pinned; follow them.\n")
	for _, s := range specs {
		var part strings.Builder
		part.WriteString("\n### ")
		part.WriteString(s.Name)
		part.WriteByte('\n')
		part.WriteString(s.Content)
		part.WriteByte('\n')
		if sb.Len()+part.Len() > maxPromptBytes {
			sb.WriteString("\n(remaining specs omitted: size limit reached)\n")
			break
		}
		sb.WriteString(part.String())
	}
	return strings.TrimRight(sb.String(), "\n")
}
