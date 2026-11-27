// Package agentdef loads custom sub-agent definitions from markdown files.
//
// An agent is <dir>/<name>.md with optional frontmatter:
//
//	---
//	name: reviewer
//	description: Reviews diffs for bugs
//	tools: read_file, grep, glob
//	model: deepseek-chat
//	---
//	System prompt body...
//
// Load order (later overrides earlier on the same name): ~/.opentmd/agents,
// then for every directory from the filesystem root down to the workdir:
// <dir>/.claude/agents and <dir>/.opentmd/agents.
package agentdef

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/frontmatter"
	"github.com/opentmd/opentmd-cli/internal/plugin"
)

const maxAgentBytes = 256 << 10

type Agent struct {
	Name        string
	Description string
	// Tools restricts the sub-agent's tools; empty means the default read-only set.
	Tools  []string
	Model  string
	Prompt string
	Path   string
}

// Load returns all agent definitions visible from workDir, sorted by name.
func Load(workDir string) []Agent {
	byName := map[string]Agent{}
	for _, dir := range Dirs(workDir) {
		scan(dir, byName)
	}
	out := make([]Agent, 0, len(byName))
	for _, a := range byName {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Find returns the agent named name visible from workDir.
func Find(workDir, name string) (Agent, bool) {
	name = strings.TrimSpace(name)
	for _, a := range Load(workDir) {
		if strings.EqualFold(a.Name, name) {
			return a, true
		}
	}
	return Agent{}, false
}

// Dirs lists the directories searched for agent files, lowest priority first.
func Dirs(workDir string) []string {
	var dirs []string
	if home, err := config.Dir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "agents"))
	}
	if workDir == "" {
		return dirs
	}
	for _, dir := range frontmatter.DirChain(workDir) {
		dirs = append(dirs,
			filepath.Join(dir, ".claude", "agents"),
			filepath.Join(dir, ".opentmd", "agents"),
		)
	}
	return append(dirs, plugin.AssetDirs(workDir, "agents")...)
}

func scan(dir string, into map[string]Agent) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil || len(data) > maxAgentBytes {
			continue
		}
		a := Parse(string(data), strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
		if a.Name == "" || a.Prompt == "" {
			continue
		}
		a.Path = path
		into[strings.ToLower(a.Name)] = a
	}
}

// Parse builds an Agent from file content; fallbackName is used when the
// frontmatter has no name.
func Parse(raw, fallbackName string) Agent {
	meta, body := frontmatter.Parse(raw)
	name := meta.String("name")
	if name == "" {
		name = fallbackName
	}
	return Agent{
		Name:        name,
		Description: meta.String("description"),
		Tools:       meta.List("tools"),
		Model:       meta.String("model"),
		Prompt:      body,
	}
}

// PromptSection lists agents for the main system prompt.
func PromptSection(agents []Agent) string {
	if len(agents) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Available Agents (delegate with the task tool, setting agent=<name>):\n")
	for _, a := range agents {
		sb.WriteString("- ")
		sb.WriteString(a.Name)
		if a.Description != "" {
			sb.WriteString(": ")
			sb.WriteString(a.Description)
		}
		sb.WriteByte('\n')
	}
	return strings.TrimRight(sb.String(), "\n")
}
