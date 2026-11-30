// Package command loads user-defined slash commands from markdown files.
//
// A command is any *.md file (subdirectories allowed) under a commands
// directory, with optional frontmatter:
//
//	---
//	description: Review the staged diff
//	argument-hint: [focus]
//	---
//	Review the staged changes. Focus: $ARGUMENTS
//
// "/review src/" expands the body, substituting $ARGUMENTS (all arguments) and
// $1..$9 (positional). Nested paths become "dir:name" (Claude Code style).
//
// Load order (later overrides earlier on the same name): ~/.opentmd/commands,
// then for every directory from the filesystem root down to the workdir:
// <dir>/.claude/commands and <dir>/.opentmd/commands.
package command

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/frontmatter"
)

const maxCommandBytes = 64 << 10

type Command struct {
	Name         string // without the leading slash
	Description  string
	ArgumentHint string
	Body         string
	Path         string
}

// Dirs lists the directories searched for command files, lowest priority first.
func Dirs(workDir string) []string {
	var dirs []string
	if home, err := config.Dir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "commands"))
	}
	if workDir == "" {
		return dirs
	}
	for _, dir := range frontmatter.DirChain(workDir) {
		dirs = append(dirs,
			filepath.Join(dir, ".claude", "commands"),
			filepath.Join(dir, ".opentmd", "commands"),
		)
	}
	return dirs
}

// Load returns all commands visible from workDir, sorted by name.
func Load(workDir string) []Command {
	byName := map[string]Command{}
	for _, dir := range Dirs(workDir) {
		scan(dir, byName)
	}
	out := make([]Command, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Find returns the command called name (with or without a leading slash).
func Find(cmds []Command, name string) (Command, bool) {
	name = strings.TrimPrefix(name, "/")
	for _, c := range cmds {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}

func scan(root string, into map[string]Command) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if len(data) > maxCommandBytes {
			data = data[:maxCommandBytes]
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		name := strings.ReplaceAll(filepath.ToSlash(strings.TrimSuffix(rel, filepath.Ext(rel))), "/", ":")
		meta, body := frontmatter.Parse(string(data))
		if body == "" || meta.Bool("disabled") {
			delete(into, name)
			return nil
		}
		hint := meta.String("argument-hint")
		if hint == "" {
			hint = meta.String("argument_hint")
		}
		into[name] = Command{
			Name:         name,
			Description:  meta.String("description"),
			ArgumentHint: hint,
			Body:         body,
			Path:         path,
		}
		return nil
	})
}

var positional = regexp.MustCompile(`\$([1-9])`)

// Expand substitutes $ARGUMENTS and $1..$9 in the command body. When the body
// uses no placeholder and args is non-empty, args are appended on a new line so
// they are never silently dropped.
func (c Command) Expand(args string) string {
	args = strings.TrimSpace(args)
	fields := strings.Fields(args)
	used := strings.Contains(c.Body, "$ARGUMENTS") || positional.MatchString(c.Body)
	out := strings.ReplaceAll(c.Body, "$ARGUMENTS", args)
	out = positional.ReplaceAllStringFunc(out, func(m string) string {
		i := int(m[1] - '1')
		if i < len(fields) {
			return fields[i]
		}
		return ""
	})
	if !used && args != "" {
		out += "\n\n" + args
	}
	return out
}
