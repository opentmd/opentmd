// Package plugin discovers, installs and removes OpenTMD plugins.
//
// A plugin is a directory containing an optional plugin.json manifest:
//
//	{
//	  "name": "review-kit",
//	  "description": "Extra review skills",
//	  "version": "1.0.0",
//	  "skills": "skills",
//	  "agents": "agents",
//	  "rules": "rules"
//	}
//
// The skills/agents/rules fields are paths relative to the plugin directory
// (defaults are used when omitted). Plugins are searched in ~/.opentmd/plugins
// and, from the filesystem root down to the workdir, <dir>/.opentmd/plugins and
// <dir>/.atomcode/plugins. Later roots override earlier ones on the same name.
package plugin

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/frontmatter"
)

const ManifestName = "plugin.json"

// Plugin is one discovered plugin.
type Plugin struct {
	Name        string
	Description string
	Version     string
	Path        string
	SkillsDir   string
	AgentsDir   string
	RulesDir    string
}

type manifest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Skills      string `json:"skills"`
	Agents      string `json:"agents"`
	Rules       string `json:"rules"`
}

// Roots lists plugin directories, lowest priority first.
func Roots(workDir string) []string {
	var roots []string
	if home, err := config.Dir(); err == nil {
		roots = append(roots, filepath.Join(home, "plugins"))
	}
	if workDir != "" {
		for _, dir := range frontmatter.DirChain(workDir) {
			roots = append(roots,
				filepath.Join(dir, ".atomcode", "plugins"),
				filepath.Join(dir, ".opentmd", "plugins"),
			)
		}
	}
	return roots
}

// Load returns all plugins visible from workDir, sorted by name.
func Load(workDir string) []Plugin {
	byName := map[string]Plugin{}
	for _, root := range Roots(workDir) {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p, ok := loadOne(filepath.Join(root, e.Name()), e.Name())
			if !ok {
				continue
			}
			byName[strings.ToLower(p.Name)] = p
		}
	}
	out := make([]Plugin, 0, len(byName))
	for _, p := range byName {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Find returns the plugin named name visible from workDir.
func Find(workDir, name string) (Plugin, bool) {
	for _, p := range Load(workDir) {
		if strings.EqualFold(p.Name, name) {
			return p, true
		}
	}
	return Plugin{}, false
}

func loadOne(dir, fallbackName string) (Plugin, bool) {
	data, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		// A directory with a SKILL.md is accepted as a bare skill plugin.
		if _, statErr := os.Stat(filepath.Join(dir, "SKILL.md")); statErr == nil {
			return Plugin{Name: fallbackName, Description: "skill plugin", Path: dir, SkillsDir: dir}, true
		}
		return Plugin{}, false
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Plugin{}, false
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = fallbackName
	}
	p := Plugin{Name: name, Description: m.Description, Version: m.Version, Path: dir}
	p.SkillsDir = subdir(dir, m.Skills, "skills")
	p.AgentsDir = subdir(dir, m.Agents, "agents")
	p.RulesDir = subdir(dir, m.Rules, "rules")
	return p, true
}

func subdir(base, configured, fallback string) string {
	name := strings.TrimSpace(configured)
	if name == "" {
		name = fallback
	}
	dir := filepath.Join(base, name)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return dir
	}
	return ""
}

// AssetDirs returns the plugin directories of a kind ("skills", "agents" or
// "rules") for every plugin visible from workDir.
func AssetDirs(workDir, kind string) []string {
	var dirs []string
	for _, p := range Load(workDir) {
		switch kind {
		case "skills":
			if p.SkillsDir != "" {
				dirs = append(dirs, p.SkillsDir)
			}
		case "agents":
			if p.AgentsDir != "" {
				dirs = append(dirs, p.AgentsDir)
			}
		case "rules":
			if p.RulesDir != "" {
				dirs = append(dirs, p.RulesDir)
			}
		}
	}
	return dirs
}

// Install copies the plugin directory src into the chosen scope. scope is
// "user" (default) or "project". It refuses to overwrite an existing plugin.
func Install(workDir, src, scope string) (Plugin, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return Plugin{}, fmt.Errorf("plugin source path is required")
	}
	info, err := os.Stat(src)
	if err != nil {
		return Plugin{}, fmt.Errorf("plugin source: %w", err)
	}
	if !info.IsDir() {
		return Plugin{}, fmt.Errorf("plugin source must be a directory: %s", src)
	}
	name := filepath.Base(filepath.Clean(src))
	if m, err := readManifest(src); err == nil && strings.TrimSpace(m.Name) != "" {
		name = strings.TrimSpace(m.Name)
	}
	if err := validateName(name); err != nil {
		return Plugin{}, err
	}
	destRoot, err := scopeRoot(workDir, scope)
	if err != nil {
		return Plugin{}, err
	}
	dest := filepath.Join(destRoot, name)
	if _, err := os.Stat(dest); err == nil {
		return Plugin{}, fmt.Errorf("plugin %q already installed at %s", name, dest)
	}
	if err := os.MkdirAll(destRoot, 0o755); err != nil {
		return Plugin{}, fmt.Errorf("create plugins dir: %w", err)
	}
	if err := copyTree(src, dest); err != nil {
		_ = os.RemoveAll(dest)
		return Plugin{}, fmt.Errorf("copy plugin: %w", err)
	}
	p, ok := loadOne(dest, name)
	if !ok {
		_ = os.RemoveAll(dest)
		return Plugin{}, fmt.Errorf("installed plugin is missing %s", ManifestName)
	}
	return p, nil
}

// Remove deletes the plugin named name from the visible roots. It refuses to
// delete paths outside a plugins root.
func Remove(workDir, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("plugin name is required")
	}
	for _, root := range Roots(workDir) {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p, ok := loadOne(filepath.Join(root, e.Name()), e.Name())
			if !ok || !strings.EqualFold(p.Name, name) {
				continue
			}
			if !underRoot(p.Path, root) {
				return fmt.Errorf("refusing to remove %s: not under a plugins root", p.Path)
			}
			return os.RemoveAll(p.Path)
		}
	}
	return fmt.Errorf("plugin %q not found", name)
}

func scopeRoot(workDir, scope string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", "user", "global":
		home, err := config.Dir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "plugins"), nil
	case "project", "local":
		if strings.TrimSpace(workDir) == "" {
			return "", fmt.Errorf("project scope requires a working directory")
		}
		return filepath.Join(workDir, ".opentmd", "plugins"), nil
	default:
		return "", fmt.Errorf("unknown scope %q (use user or project)", scope)
	}
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	data, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	return m, nil
}

func validateName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("invalid plugin name %q", name)
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return fmt.Errorf("invalid plugin name %q (path separators are not allowed)", name)
	}
	return nil
}

func underRoot(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
