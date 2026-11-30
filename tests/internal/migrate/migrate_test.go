package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanFindsAssets(t *testing.T) {
	work := t.TempDir()
	write(t, filepath.Join(work, "CLAUDE.md"), "# instructions")
	write(t, filepath.Join(work, ".claude", "skills", "deploy", "SKILL.md"), "---\nname: deploy\n---\nbody")
	write(t, filepath.Join(work, ".claude", "agents", "reviewer.md"), "---\nname: reviewer\n---\nbody")
	write(t, filepath.Join(work, ".cursor", "rules", "style.mdc"), "rule body")
	write(t, filepath.Join(work, ".mcp.json"), `{"mcpServers":{"fs":{"command":"mcp-fs"}}}`)

	assets := Scan(work)
	kinds := map[Kind]int{}
	for _, a := range assets {
		kinds[a.Kind]++
	}
	for _, k := range []Kind{KindInstructions, KindSkill, KindAgent, KindRule, KindMCP} {
		if kinds[k] != 1 {
			t.Fatalf("kind %s count = %d (assets: %+v)", k, kinds[k], assets)
		}
	}
}

func TestImportCopies(t *testing.T) {
	work := t.TempDir()
	write(t, filepath.Join(work, "CLAUDE.md"), "# instructions")
	write(t, filepath.Join(work, ".claude", "skills", "deploy", "SKILL.md"), "---\nname: deploy\n---\nbody")
	write(t, filepath.Join(work, ".claude", "agents", "reviewer.md"), "reviewer body")
	write(t, filepath.Join(work, ".mcp.json"), `{"mcpServers":{"fs":{"command":"mcp-fs"}}}`)

	assets := Scan(work)
	written, err := Import(work, assets)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(written) != len(assets) {
		t.Fatalf("wrote %d of %d assets", len(written), len(assets))
	}
	if data, err := os.ReadFile(filepath.Join(work, "OPENTMD.md")); err != nil || !strings.Contains(string(data), "instructions") {
		t.Fatalf("instructions not imported: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".opentmd", "skills", "deploy", "SKILL.md")); err != nil {
		t.Fatalf("skill not imported: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".opentmd", "agents", "reviewer.md")); err != nil {
		t.Fatalf("agent not imported: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(work, ".opentmd", "mcp.json")); err != nil || !strings.Contains(string(data), "mcp-fs") {
		t.Fatalf("mcp not imported: %v", err)
	}

	// A second import must not clobber the instructions file.
	if _, err := Import(work, []Asset{{Kind: KindInstructions, Name: "CLAUDE", Source: filepath.Join(work, "CLAUDE.md")}}); err == nil {
		t.Fatal("expected error for existing OPENTMD.md")
	}
}

func TestImportClaudeCommands(t *testing.T) {
	work := t.TempDir()
	write(t, filepath.Join(work, ".claude", "commands", "review.md"), "review $ARGUMENTS")
	assets := Scan(work)
	if len(assets) != 1 || assets[0].Kind != KindCommand {
		t.Fatalf("assets = %+v", assets)
	}
	if _, err := Import(work, assets); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(work, ".opentmd", "commands", "review.md")); err != nil {
		t.Fatalf("command not imported: %v", err)
	}
	if _, err := Import(work, assets); err == nil {
		t.Fatal("second import must not overwrite")
	}
}
