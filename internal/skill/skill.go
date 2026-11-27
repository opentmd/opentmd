package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/plugin"
)

// promptBudget caps the "Available Skills" section in the system prompt.
const promptBudget = 8000

type Skill struct {
	Name        string
	Description string
	Content     string
	Dir         string
	UserInvoke  bool
	LLMInvoke   bool
	// Priority orders sources: project .opentmd > user > .atomcode > .claude > plugin.
	Priority int
}

type Registry struct {
	skills map[string]Skill
}

type skillDir struct {
	path     string
	priority int
}

func Load(workDir string) (*Registry, error) {
	r := &Registry{skills: map[string]Skill{}}
	var dirs []skillDir
	if home, err := config.Dir(); err == nil {
		dirs = append(dirs, skillDir{filepath.Join(home, "skills"), 3})
	}
	dirs = append(dirs, projectSkillDirs(workDir)...)
	for _, p := range plugin.AssetDirs(workDir, "skills") {
		dirs = append(dirs, skillDir{p, 0})
	}
	// Scan low priority first so higher-priority sources override duplicates.
	sort.SliceStable(dirs, func(i, j int) bool { return dirs[i].priority < dirs[j].priority })
	for _, dir := range dirs {
		_ = scanSkills(dir.path, dir.priority, r)
	}
	return r, nil
}

func projectSkillDirs(workDir string) []skillDir {
	var chain []string
	for dir := workDir; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		chain = append(chain, dir)
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	var dirs []skillDir
	for _, dir := range chain {
		dirs = append(dirs,
			skillDir{filepath.Join(dir, ".claude", "skills"), 1},
			skillDir{filepath.Join(dir, ".agents", "skills"), 1},
			skillDir{filepath.Join(dir, ".atomcode", "skills"), 2},
			skillDir{filepath.Join(dir, ".opentmd", "skills"), 4},
		)
	}
	return dirs
}

func scanSkills(root string, priority int, r *Registry) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() != "SKILL.md" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		s := parseSkill(string(data), filepath.Dir(path))
		if s.Name == "" {
			return nil
		}
		s.Priority = priority
		if existing, ok := r.skills[s.Name]; !ok || priority >= existing.Priority {
			r.skills[s.Name] = s
		}
		return nil
	})
}

// validSkillName enforces the 1-64 byte / safe-charset rule from the docs.
func validSkillName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

func parseSkill(raw, dir string) Skill {
	body := raw
	name := filepath.Base(dir)
	desc := ""
	userInvoke := true
	if strings.HasPrefix(raw, "---") {
		parts := strings.SplitN(raw, "---", 3)
		if len(parts) >= 3 {
			for _, line := range strings.Split(parts[1], "\n") {
				line = strings.TrimSpace(line)
				switch {
				case strings.HasPrefix(line, "name:"):
					name = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "name:")), `"'`)
				case strings.HasPrefix(line, "description:"):
					desc = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "description:")), `"'`)
				case strings.HasPrefix(line, "user-invocable:"):
					v := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "user-invocable:")))
					userInvoke = v != "false" && v != "0" && v != "no"
				}
			}
			body = strings.TrimSpace(parts[2])
		}
	}
	if !validSkillName(name) {
		name = filepath.Base(dir)
	}
	if !validSkillName(name) {
		return Skill{}
	}
	return Skill{
		Name: name, Description: desc, Content: strings.TrimSpace(body),
		Dir: dir, UserInvoke: userInvoke, LLMInvoke: true,
	}
}

func (r *Registry) Get(name string) (Skill, bool) {
	s, ok := r.skills[name]
	return s, ok
}

// List returns skills ordered by source priority, then name.
func (r *Registry) List() []Skill {
	out := make([]Skill, 0, len(r.skills))
	for _, s := range r.skills {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority > out[j].Priority
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (r *Registry) Expand(name, args string) (string, error) {
	s, ok := r.Get(name)
	if !ok {
		return "", fmt.Errorf("skill %q not found", name)
	}
	out := s.Content
	out = strings.ReplaceAll(out, "$ARGUMENTS", args)
	if s.Dir != "" {
		out = fmt.Sprintf(
			"<system-reminder>This skill is installed at %s; resolve scripts/ and references/ paths relative to that directory.</system-reminder>\n\n%s",
			s.Dir, out,
		)
	}
	return out, nil
}

// PromptSection renders the skills catalog within promptBudget bytes. Names are
// guaranteed first; remaining space goes to descriptions in priority order.
func (r *Registry) PromptSection() string {
	list := r.List()
	if len(list) == 0 {
		return ""
	}
	const header = "Available Skills (use use_skill tool or /skills <name>):\n"
	const hintReserve = 80

	var chosen []Skill
	used := len(header)
	skipped := 0
	for i, s := range list {
		line := "- " + s.Name
		if used+len(line)+1 > promptBudget-hintReserve {
			skipped = len(list) - i
			break
		}
		chosen = append(chosen, s)
		used += len(line) + 1
	}

	var sb strings.Builder
	sb.WriteString(header)
	descBudget := promptBudget - used
	for _, s := range chosen {
		line := "- " + s.Name
		if descBudget > 8 && s.Description != "" {
			maxDesc := descBudget - len(": \n")
			if maxDesc > 120 {
				maxDesc = 120
			}
			if desc := truncateBytes(strings.TrimSpace(s.Description), maxDesc); desc != "" {
				line += ": " + desc
				descBudget -= len(desc) + 2
			}
		}
		sb.WriteString(line + "\n")
	}
	if skipped > 0 {
		fmt.Fprintf(&sb, "… and %d more (run /skills)\n", skipped)
	}
	return sb.String()
}

func truncateBytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	if max < 4 {
		cut := max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return s[:cut]
	}
	cut := max - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
