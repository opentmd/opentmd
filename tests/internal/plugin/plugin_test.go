package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAndAssetDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()

	plug := filepath.Join(home, ".opentmd", "plugins", "kit")
	writeFile(t, filepath.Join(plug, ManifestName), `{"name":"kit","description":"d","version":"1.0.0"}`)
	writeFile(t, filepath.Join(plug, "skills", "s", "SKILL.md"), "---\nname: s\n---\nbody")
	writeFile(t, filepath.Join(plug, "agents", "a.md"), "---\nname: a\n---\nprompt")
	writeFile(t, filepath.Join(plug, "rules", "r.md"), "rule")

	list := Load(work)
	if len(list) != 1 || list[0].Name != "kit" {
		t.Fatalf("unexpected plugins: %+v", list)
	}
	if got := AssetDirs(work, "skills"); len(got) != 1 || got[0] != filepath.Join(plug, "skills") {
		t.Fatalf("skills dirs: %v", got)
	}
	if got := AssetDirs(work, "agents"); len(got) != 1 {
		t.Fatalf("agents dirs: %v", got)
	}
	if got := AssetDirs(work, "rules"); len(got) != 1 {
		t.Fatalf("rules dirs: %v", got)
	}
}

func TestInstallAndRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()

	src := filepath.Join(t.TempDir(), "myplug")
	writeFile(t, filepath.Join(src, ManifestName), `{"name":"myplug","description":"x"}`)
	writeFile(t, filepath.Join(src, "skills", "s", "SKILL.md"), "body")

	p, err := Install(work, src, "user")
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if p.Name != "myplug" {
		t.Fatalf("name = %q", p.Name)
	}
	if _, err := os.Stat(filepath.Join(home, ".opentmd", "plugins", "myplug", ManifestName)); err != nil {
		t.Fatalf("installed manifest missing: %v", err)
	}
	if _, ok := Find(work, "myplug"); !ok {
		t.Fatal("Find did not see installed plugin")
	}
	// Installing twice must fail.
	if _, err := Install(work, src, "user"); err == nil {
		t.Fatal("expected duplicate install error")
	}
	if err := Remove(work, "myplug"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, ok := Find(work, "myplug"); ok {
		t.Fatal("plugin still visible after remove")
	}
	if err := Remove(work, "myplug"); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestInstallProjectScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()

	src := filepath.Join(t.TempDir(), "p")
	writeFile(t, filepath.Join(src, ManifestName), `{"name":"p"}`)
	if _, err := Install(work, src, "project"); err != nil {
		t.Fatalf("Install project: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".opentmd", "plugins", "p", ManifestName)); err != nil {
		t.Fatalf("project plugin missing: %v", err)
	}
}

func TestValidateName(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "../x"} {
		if err := validateName(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
	if err := validateName("good-name"); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}
