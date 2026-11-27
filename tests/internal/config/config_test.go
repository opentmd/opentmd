package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/config"
)

func TestEnsureCreatesLayout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	if err := config.Ensure(); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	root := filepath.Join(dir, ".opentmd")
	for _, name := range []string{"config.toml", "sessions", "plugins", "skills", "mcp.json", "hooks.json"} {
		path := filepath.Join(root, name)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected %s to exist: %v", path, err)
		}
	}
}

func TestLoadAppliesEnvAPIKeyWithoutPersisting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("DEEPSEEK_API_KEY", "sk-from-env")

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Providers["deepseek"].APIKey; got != "sk-from-env" {
		t.Fatalf("env key not applied: %q", got)
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".opentmd", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if containsStr(string(data), "sk-from-env") {
		t.Fatal("environment API key must not be written to config.toml")
	}

	// An explicitly replaced key is persisted normally.
	cfg.Providers["deepseek"] = config.ProviderConfig{APIKey: "sk-user-set"}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, ".opentmd", "config.toml"))
	if !containsStr(string(data), "sk-user-set") {
		t.Fatal("explicitly set key should be persisted")
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestLoadPreservesDefaultProviders(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	opentmdDir := filepath.Join(dir, ".opentmd")
	if err := os.MkdirAll(opentmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(opentmdDir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(`
[default]
provider = "deepseek"
model = "deepseek-chat"

[providers]
[session]
persist = true
[tui]
theme = "dark"
stream = true
`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	for _, name := range []string{"deepseek", "openai", "glm", "qwen", "ollama"} {
		if _, ok := cfg.Providers[name]; !ok {
			t.Fatalf("expected provider %q", name)
		}
	}
}

func TestNeedsWizard(t *testing.T) {
	cfg := config.DefaultConfig()
	if !cfg.NeedsWizard() {
		t.Fatal("fresh config should need wizard")
	}
	cfg.Providers["deepseek"] = config.ProviderConfig{
		BaseURL: "https://api.deepseek.com",
		APIKey:  "sk-test",
	}
	cfg.Setup.Completed = true
	if cfg.NeedsWizard() {
		t.Fatal("configured config should not need wizard")
	}
}

func TestLSPDefaults(t *testing.T) {
	cfg := config.DefaultConfig()
	if !cfg.LSP.Enabled {
		t.Fatal("LSP should be enabled by default")
	}
	if !cfg.LSP.AutoDetect {
		t.Fatal("LSP auto_detect should be true by default")
	}
	if cfg.LSP.DiagnosticsSettleDelayMs != 300 {
		t.Fatalf("settle delay: got %d", cfg.LSP.DiagnosticsSettleDelayMs)
	}
	if cfg.LSP.WarmupFileLimit != 40 {
		t.Fatalf("warmup limit: got %d", cfg.LSP.WarmupFileLimit)
	}
}

func TestMaxIterationsZeroMeansUnbounded(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	opentmdDir := filepath.Join(dir, ".opentmd")
	if err := os.MkdirAll(opentmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(opentmdDir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(`
[default]
provider = "deepseek"
model = "deepseek-chat"
[agent]
max_iterations = 0
`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Agent.MaxIterations != 0 {
		t.Fatalf("max_iterations = %d, want 0 (unbounded)", cfg.Agent.MaxIterations)
	}
}

func TestDefaultMaxIterationsUnbounded(t *testing.T) {
	if got := config.DefaultConfig().Agent.MaxIterations; got != 0 {
		t.Fatalf("default max_iterations = %d, want 0", got)
	}
}
