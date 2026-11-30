// Package migrate discovers agent assets (instructions, skills, sub-agents,
// rules and MCP servers) created for other AI coding tools and imports them
// into the OpenTMD layout.
//
// Sources understood:
//
//	instructions: CLAUDE.md, AGENTS.md, GEMINI.md, .cursorrules,
//	              .github/copilot-instructions.md
//	skills:       {.claude,.cursor,.codex,.atomcode,.opentmd}/skills/*
//	agents:       {.claude,.atomcode}/agents/*.md
//	rules:        {.claude,.cursor}/rules/*.md
//	commands:     .claude/commands/*.md
//	mcp:          .mcp.json, .claude/mcp.json, .cursor/mcp.json
package migrate

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Kind string

const (
	KindInstructions Kind = "instructions"
	KindSkill        Kind = "skill"
	KindAgent        Kind = "agent"
	KindRule         Kind = "rule"
	KindCommand      Kind = "command"
	KindMCP          Kind = "mcp"
)

// Asset is one importable item.
type Asset struct {
	Kind   Kind   `json:"kind"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Origin string `json:"origin"`
	// Dest is filled in by Scan; empty when the asset needs no copy (mcp merge).
	Dest string `json:"dest,omitempty"`
}

func (a Asset) String() string {
	return fmt.Sprintf("%s %s (%s)", a.Kind, a.Name, a.Origin)
}

var instructionFiles = []struct{ file, origin string }{
	{"CLAUDE.md", "claude"},
	{"AGENTS.md", "agents"},
	{"GEMINI.md", "gemini"},
	{".cursorrules", "cursor"},
	{filepath.Join(".github", "copilot-instructions.md"), "copilot"},
}

var skillRoots = []struct{ dir, origin string }{
	{".claude/skills", "claude"},
	{".cursor/skills", "cursor"},
	{".codex/skills", "codex"},
	{".atomcode/skills", "atomcode"},
	{".opentmd/skills", "opentmd"},
}

var agentRoots = []struct{ dir, origin string }{
	{".claude/agents", "claude"},
	{".atomcode/agents", "atomcode"},
}

var ruleRoots = []struct{ dir, origin string }{
	{".claude/rules", "claude"},
	{".cursor/rules", "cursor"},
}

var commandRoots = []struct{ dir, origin string }{
	{".claude/commands", "claude"},
}

var mcpFiles = []struct{ file, origin string }{
	{".mcp.json", "mcp"},
	{filepath.Join(".claude", "mcp.json"), "claude"},
	{filepath.Join(".cursor", "mcp.json"), "cursor"},
}

// Scan lists the assets found under workDir.
func Scan(workDir string) []Asset {
	var assets []Asset
	seen := map[string]bool{}
	add := func(a Asset) {
		key := string(a.Kind) + ":" + a.Name
		if seen[key] {
			return
		}
		seen[key] = true
		assets = append(assets, a)
	}

	for _, f := range instructionFiles {
		src := filepath.Join(workDir, f.file)
		if info, err := os.Stat(src); err == nil && !info.IsDir() {
			name := strings.TrimSuffix(filepath.Base(f.file), filepath.Ext(f.file))
			add(Asset{Kind: KindInstructions, Name: name, Source: src, Origin: f.origin,
				Dest: filepath.Join(workDir, "OPENTMD.md")})
		}
	}
	for _, root := range skillRoots {
		dir := filepath.Join(workDir, root.dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err != nil {
				continue
			}
			add(Asset{Kind: KindSkill, Name: e.Name(), Source: path, Origin: root.origin,
				Dest: filepath.Join(workDir, ".opentmd", "skills", e.Name())})
		}
	}
	for _, root := range agentRoots {
		for _, path := range markdownFiles(filepath.Join(workDir, root.dir)) {
			name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			add(Asset{Kind: KindAgent, Name: name, Source: path, Origin: root.origin,
				Dest: filepath.Join(workDir, ".opentmd", "agents", name+".md")})
		}
	}
	for _, root := range ruleRoots {
		for _, path := range markdownFiles(filepath.Join(workDir, root.dir)) {
			name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			add(Asset{Kind: KindRule, Name: name, Source: path, Origin: root.origin,
				Dest: filepath.Join(workDir, ".opentmd", "rules", name+".md")})
		}
	}
	for _, root := range commandRoots {
		for _, path := range markdownFiles(filepath.Join(workDir, root.dir)) {
			name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			add(Asset{Kind: KindCommand, Name: name, Source: path, Origin: root.origin,
				Dest: filepath.Join(workDir, ".opentmd", "commands", name+".md")})
		}
	}
	for _, f := range mcpFiles {
		src := filepath.Join(workDir, f.file)
		if info, err := os.Stat(src); err == nil && !info.IsDir() {
			add(Asset{Kind: KindMCP, Name: f.file, Source: src, Origin: f.origin})
		}
	}
	sort.Slice(assets, func(i, j int) bool {
		if assets[i].Kind != assets[j].Kind {
			return assets[i].Kind < assets[j].Kind
		}
		return assets[i].Name < assets[j].Name
	})
	return assets
}

func markdownFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".md", ".mdc":
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// Import copies the given assets into workDir. Existing destinations are left
// untouched and reported as errors; the returned slice holds what was written.
func Import(workDir string, assets []Asset) ([]Asset, error) {
	if strings.TrimSpace(workDir) == "" {
		return nil, fmt.Errorf("import requires a working directory")
	}
	var written []Asset
	var problems []string
	for _, a := range assets {
		if err := importOne(workDir, a); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", a.String(), err))
			continue
		}
		written = append(written, a)
	}
	if len(problems) > 0 {
		return written, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return written, nil
}

func importOne(workDir string, a Asset) error {
	switch a.Kind {
	case KindInstructions:
		dest := filepath.Join(workDir, "OPENTMD.md")
		if _, err := os.Stat(dest); err == nil {
			return fmt.Errorf("OPENTMD.md already exists")
		}
		return copyFile(a.Source, dest)
	case KindSkill:
		dest := filepath.Join(workDir, ".opentmd", "skills", a.Name)
		if _, err := os.Stat(dest); err == nil {
			return fmt.Errorf("skill %q already exists", a.Name)
		}
		return copyTree(a.Source, dest)
	case KindAgent:
		return copyFile(a.Source, filepath.Join(workDir, ".opentmd", "agents", a.Name+".md"))
	case KindRule:
		return copyFile(a.Source, filepath.Join(workDir, ".opentmd", "rules", a.Name+".md"))
	case KindCommand:
		dest := filepath.Join(workDir, ".opentmd", "commands", a.Name+".md")
		if _, err := os.Stat(dest); err == nil {
			return fmt.Errorf("command %q already exists", a.Name)
		}
		return copyFile(a.Source, dest)
	case KindMCP:
		return mergeMCP(workDir, a.Source)
	default:
		return fmt.Errorf("unknown asset kind %q", a.Kind)
	}
}

type mcpFile struct {
	MCPServers map[string]json.RawMessage `json:"mcpServers"`
	Servers    map[string]json.RawMessage `json:"servers"`
}

// mergeMCP merges the servers of src into <workDir>/.opentmd/mcp.json, keeping
// existing entries (the local project config wins).
func mergeMCP(workDir, src string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	var incoming mcpFile
	if err := json.Unmarshal(data, &incoming); err != nil {
		return fmt.Errorf("parse %s: %w", src, err)
	}
	servers := incoming.MCPServers
	if len(servers) == 0 {
		servers = incoming.Servers
	}
	if len(servers) == 0 {
		return fmt.Errorf("no MCP servers found in %s", src)
	}
	dest := filepath.Join(workDir, ".opentmd", "mcp.json")
	current := mcpFile{}
	if data, err := os.ReadFile(dest); err == nil {
		_ = json.Unmarshal(data, &current)
	}
	merged := map[string]json.RawMessage{}
	for k, v := range servers {
		merged[k] = v
	}
	for k, v := range current.MCPServers {
		merged[k] = v
	}
	for k, v := range current.Servers {
		merged[k] = v
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	out, err := json.MarshalIndent(mcpFile{MCPServers: merged}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(dest, append(out, '\n'), 0o644)
}

func copyFile(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

func copyTree(src, dest string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target)
	})
}

// Summary renders a human readable asset list.
func Summary(assets []Asset) string {
	if len(assets) == 0 {
		return "No importable assets found."
	}
	var sb strings.Builder
	for _, a := range assets {
		fmt.Fprintf(&sb, "- %s\n", a.String())
	}
	return strings.TrimRight(sb.String(), "\n")
}
