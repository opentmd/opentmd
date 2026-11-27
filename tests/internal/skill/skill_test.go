package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSkillFrontmatter(t *testing.T) {
	raw := `---
name: my-skill
description: "Do something"
---

Body with $ARGUMENTS here`
	s := parseSkill(raw, "/tmp/my-skill")
	if s.Name != "my-skill" {
		t.Fatalf("name = %q", s.Name)
	}
	if s.Description != "Do something" {
		t.Fatalf("desc = %q", s.Description)
	}
	if !contains(s.Content, "$ARGUMENTS") {
		t.Fatal("body missing placeholder")
	}
}

func TestExpandSkill(t *testing.T) {
	r := &Registry{skills: map[string]Skill{
		"test": {Name: "test", Content: "Hello $ARGUMENTS"},
	}}
	out, err := r.Expand("test", "world")
	if err != nil || out != "Hello world" {
		t.Fatalf("expand = %q err=%v", out, err)
	}
}

func TestPromptSectionBudgetAndPriority(t *testing.T) {
	r := &Registry{skills: map[string]Skill{}}
	for i := 0; i < 30; i++ {
		name := "skill-" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		r.skills[name] = Skill{
			Name: name, Description: strings.Repeat("描述", 200), Priority: 1,
		}
	}
	r.skills["important"] = Skill{
		Name: "important", Description: "critical instructions", Priority: 4,
	}
	out := r.PromptSection()
	if len(out) > promptBudget {
		t.Fatalf("prompt section is %d bytes, budget %d", len(out), promptBudget)
	}
	if !strings.Contains(out, "important") || !strings.Contains(out, "critical instructions") {
		t.Fatalf("high-priority skill lost:\n%s", out)
	}
	if strings.Index(out, "important") > strings.Index(out, "skill-") {
		t.Fatal("skills must be ordered by priority")
	}
}

func TestPromptSectionKeepsAllNames(t *testing.T) {
	r := &Registry{skills: map[string]Skill{}}
	for i := 0; i < 50; i++ {
		name := "s" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		r.skills[name] = Skill{Name: name, Description: strings.Repeat("x", 500), Priority: 1}
	}
	out := r.PromptSection()
	for name := range r.skills {
		if !strings.Contains(out, name) {
			t.Fatalf("name %q missing from budgeted section", name)
		}
	}
}

func TestParseSkillRejectsInvalidNameAndParsesUserInvocable(t *testing.T) {
	raw := "---\nname: bad name\nuser-invocable: false\n---\nbody"
	s := parseSkill(raw, filepath.Join(t.TempDir(), "valid-dir"))
	if s.Name != "valid-dir" {
		t.Fatalf("invalid name should fall back to directory: %q", s.Name)
	}
	if s.UserInvoke {
		t.Fatal("user-invocable: false not honored")
	}

	if s := parseSkill("body", filepath.Join(t.TempDir(), "bad dir")); s.Name != "" {
		t.Fatalf("invalid dir name should be rejected, got %q", s.Name)
	}
}

func TestExpandIncludesSkillDirectoryReminder(t *testing.T) {
	r := &Registry{skills: map[string]Skill{
		"demo": {Name: "demo", Content: "run $ARGUMENTS", Dir: "/opt/skills/demo"},
	}}
	out, err := r.Expand("demo", "script.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "/opt/skills/demo") || !strings.Contains(out, "system-reminder") {
		t.Fatalf("missing directory reminder:\n%s", out)
	}
	if !strings.Contains(out, "run script.sh") {
		t.Fatalf("placeholder not expanded:\n%s", out)
	}
}

func TestScanSkillsHigherPriorityOverrides(t *testing.T) {
	low := t.TempDir()
	high := t.TempDir()
	writeSkill := func(root, sub, body string) {
		dir := filepath.Join(root, sub)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: dup\n---\n"+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill(low, "a", "low body")
	writeSkill(high, "b", "high body")

	r := &Registry{skills: map[string]Skill{}}
	_ = scanSkills(low, 1, r)
	_ = scanSkills(high, 4, r)
	if got := r.skills["dup"]; got.Content != "high body" || got.Priority != 4 {
		t.Fatalf("override failed: %+v", got)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestLoadIncludesPluginSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()
	dir := filepath.Join(home, ".opentmd", "plugins", "demo", "skills", "from-plugin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"demo","description":"demo plugin"}`
	if err := os.WriteFile(filepath.Join(home, ".opentmd", "plugins", "demo", "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: from-plugin\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load(work)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.skills["from-plugin"]; !ok {
		t.Fatalf("plugin skill not loaded: %v", r.skills)
	}
}
