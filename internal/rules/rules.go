// Package rules loads always-on instruction fragments from markdown files.
//
// A rule is any *.md file (subdirectories allowed) under a rules directory,
// with optional frontmatter:
//
//	---
//	description: Go conventions
//	paths: ["**/*.go"]
//	---
//	Rule text...
//
// Rules without paths apply to every turn; rules with paths are injected with
// a note that they only apply when working on matching files.
//
// Load order (later overrides earlier on the same relative path):
// ~/.opentmd/rules, then for every directory from the filesystem root down to
// the workdir: <dir>/.claude/rules and <dir>/.opentmd/rules.
package rules

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/frontmatter"
	"github.com/opentmd/opentmd-cli/internal/plugin"
)

const (
	maxRuleBytes   = 64 << 10
	maxPromptBytes = 256 << 10
)

type Rule struct {
	// Name is the path relative to its rules directory without ".md".
	Name        string
	Description string
	Paths       []string
	Content     string
	Path        string
}

// Load returns all rules visible from workDir, sorted by name.
func Load(workDir string) []Rule {
	byName := map[string]Rule{}
	for _, dir := range Dirs(workDir) {
		scan(dir, byName)
	}
	out := make([]Rule, 0, len(byName))
	for _, r := range byName {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Dirs lists the directories searched for rule files, lowest priority first.
func Dirs(workDir string) []string {
	var dirs []string
	if home, err := config.Dir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "rules"))
	}
	if workDir == "" {
		return dirs
	}
	for _, dir := range frontmatter.DirChain(workDir) {
		dirs = append(dirs,
			filepath.Join(dir, ".claude", "rules"),
			filepath.Join(dir, ".opentmd", "rules"),
		)
	}
	return append(dirs, plugin.AssetDirs(workDir, "rules")...)
}

func scan(root string, into map[string]Rule) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if len(data) > maxRuleBytes {
			data = data[:maxRuleBytes]
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		name := filepath.ToSlash(strings.TrimSuffix(rel, filepath.Ext(rel)))
		meta, body := frontmatter.Parse(string(data))
		if body == "" || meta.Bool("disabled") {
			delete(into, name)
			return nil
		}
		into[name] = Rule{
			Name:        name,
			Description: meta.String("description"),
			Paths:       append(meta.List("paths"), meta.List("globs")...),
			Content:     body,
			Path:        path,
		}
		return nil
	})
}

// PromptSection renders rules for the system prompt, capped in size.
func PromptSection(rules []Rule) string {
	if len(rules) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Rules\nFollow these project/user rules.\n")
	for _, r := range rules {
		var part strings.Builder
		part.WriteString("\n### ")
		part.WriteString(r.Name)
		if r.Description != "" {
			part.WriteString(" — ")
			part.WriteString(r.Description)
		}
		part.WriteByte('\n')
		if len(r.Paths) > 0 {
			part.WriteString("(Applies only when working on files matching: ")
			part.WriteString(strings.Join(r.Paths, ", "))
			part.WriteString(")\n")
		}
		part.WriteString(r.Content)
		part.WriteByte('\n')
		if sb.Len()+part.Len() > maxPromptBytes {
			sb.WriteString("\n(remaining rules omitted: size limit reached)\n")
			break
		}
		sb.WriteString(part.String())
	}
	return strings.TrimRight(sb.String(), "\n")
}
