// Package config loads, defaults, and validates OpenTMD configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const (
	DefaultProvider = "deepseek"
	DefaultModel    = "deepseek-chat"
	DefaultTheme    = "dark"
)

type ProviderConfig struct {
	BaseURL string `toml:"base_url"`
	APIKey  string `toml:"api_key"`
}

type Config struct {
	Default struct {
		Provider string `toml:"provider"`
		Model    string `toml:"model"`
	} `toml:"default"`

	Providers map[string]ProviderConfig `toml:"providers"`

	// envKeys records keys sourced from environment variables so Save can omit
	// them instead of persisting credentials.
	envKeys map[string]string

	Session struct {
		Persist bool `toml:"persist"`
	} `toml:"session"`

	TUI struct {
		Theme  string `toml:"theme"`
		Stream bool   `toml:"stream"`
		// Language is the reply language hint injected into the system prompt
		// ("zh", "en", or empty to follow the user's language).
		Language string `toml:"language"`
	} `toml:"tui"`

	Agent struct {
		MaxIterations    int `toml:"max_iterations"`
		RepeatStopRounds int `toml:"repeat_stop_rounds"` // identical tool calls before the loop guard hard-stops (default 6)
		// AutoCompact compacts the session before a turn once its estimated size
		// reaches AutoCompactThreshold of the model's context window.
		AutoCompact          bool    `toml:"auto_compact"`
		AutoCompactThreshold float64 `toml:"auto_compact_threshold"`
	} `toml:"agent"`

	// Sandbox confines agent-initiated bash commands (bubblewrap, Linux).
	// When enabled but unavailable, commands fail closed.
	Sandbox struct {
		Enabled       bool     `toml:"enabled"`
		Mode          string   `toml:"mode"` // workspace-write | read-only
		Network       bool     `toml:"network"`
		ExtraWritable []string `toml:"extra_writable"`
	} `toml:"sandbox"`

	// Permissions holds allow/deny rules such as "bash(git status*)".
	Permissions struct {
		Allow []string `toml:"allow"`
		Deny  []string `toml:"deny"`
	} `toml:"permissions"`

	// Quality lists check commands for /quality; empty = auto-detect from project files.
	Quality struct {
		Commands []string `toml:"commands"`
	} `toml:"quality"`

	Setup struct {
		Completed bool `toml:"completed"`
	} `toml:"setup"`

	LSP LSPConfig `toml:"lsp"`

	// Network holds outbound HTTP settings used by /proxy.
	Network struct {
		Proxy string `toml:"proxy"`
	} `toml:"network"`

	DefaultWorkdir string `toml:"default_workdir"`
}

func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".opentmd"), nil
}

// LayoutDirs lists subdirectories created under ~/.opentmd on startup.
var LayoutDirs = []string{"sessions", "plugins", "skills"}

func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

func SessionsDir() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sessions"), nil
}

func PluginsDir() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "plugins"), nil
}

// Ensure creates ~/.opentmd, required subdirectories, and default config.toml.
func Ensure() error {
	root, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("create opentmd dir: %w", err)
	}
	for _, name := range LayoutDirs {
		sub := filepath.Join(root, name)
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return fmt.Errorf("create %q: %w", sub, err)
		}
	}
	cfgPath, err := Path()
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		if err := Save(DefaultConfig()); err != nil {
			return err
		}
	}
	if err := ensureMCPConfig(root); err != nil {
		return err
	}
	if err := ensureHooksConfig(root); err != nil {
		return err
	}
	if err := ensureExampleSkill(root); err != nil {
		return err
	}
	return nil
}

func ensureMCPConfig(root string) error {
	path := filepath.Join(root, "mcp.json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	example := `{
  "mcpServers": {
    "example": {
      "command": "echo",
      "args": ["MCP server placeholder — replace with real command"],
      "disabled": true
    }
  }
}
`
	return os.WriteFile(path, []byte(example), 0o600)
}

func ensureHooksConfig(root string) error {
	path := filepath.Join(root, "hooks.json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	example := `{
  "hooks": {
    "pre_bash": {
      "event": "PreToolUse",
      "matcher": "bash",
      "command": "echo '{\"action\":\"allow\"}'",
      "disabled": true,
      "timeout_ms": 5000
    }
  }
}
`
	return os.WriteFile(path, []byte(example), 0o644)
}

func ensureExampleSkill(root string) error {
	dir := filepath.Join(root, "skills", "example")
	path := filepath.Join(dir, "SKILL.md")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	example := `---
name: example
description: "示例 Skill — 展示 SKILL.md 格式"
---

# Example Skill

用户参数: $ARGUMENTS

请按上述参数完成任务。
`
	return os.WriteFile(path, []byte(example), 0o644)
}

func DefaultConfig() *Config {
	cfg := &Config{}
	cfg.Default.Provider = DefaultProvider
	cfg.Default.Model = DefaultModel
	cfg.Providers = defaultProvidersMap()
	cfg.Session.Persist = true
	cfg.TUI.Theme = DefaultTheme
	cfg.TUI.Stream = true
	cfg.Agent.MaxIterations = 0 // 0 = unbounded (aligned with AtomCode turn max_rounds)
	cfg.Agent.AutoCompact = true
	cfg.Agent.AutoCompactThreshold = 0.85
	cfg.Setup.Completed = false
	cfg.LSP = defaultLSPConfig()
	return cfg
}

// ProviderEnvKeys lists environment variables that may supply API keys. They
// are merged into the in-memory config only and are never written back by Save.
var ProviderEnvKeys = map[string][]string{
	"deepseek":   {"DEEPSEEK_API_KEY"},
	"openai":     {"OPENAI_API_KEY"},
	"claude":     {"OPENROUTER_API_KEY", "ANTHROPIC_API_KEY"},
	"glm":        {"GLM_API_KEY", "ZHIPU_API_KEY"},
	"qwen":       {"DASHSCOPE_API_KEY", "QWEN_API_KEY"},
	"openrouter": {"OPENROUTER_API_KEY"},
}

func applyEnvAPIKeys(cfg *Config) {
	if cfg == nil {
		return
	}
	for provider, envs := range ProviderEnvKeys {
		pc, ok := cfg.Providers[provider]
		if !ok || pc.APIKey != "" {
			continue
		}
		for _, name := range envs {
			if key := strings.TrimSpace(os.Getenv(name)); key != "" {
				pc.APIKey = key
				cfg.Providers[provider] = pc
				if cfg.envKeys == nil {
					cfg.envKeys = map[string]string{}
				}
				cfg.envKeys[provider] = key
				break
			}
		}
	}
}

func mergeProviders(cfg *Config) {
	defaults := defaultProvidersMap()
	if cfg.Providers == nil {
		cfg.Providers = map[string]ProviderConfig{}
	}
	for name, pc := range defaults {
		if existing, ok := cfg.Providers[name]; ok {
			if existing.BaseURL == "" {
				existing.BaseURL = pc.BaseURL
			}
			cfg.Providers[name] = existing
		} else {
			cfg.Providers[name] = pc
		}
	}
}

func Load() (*Config, error) {
	if err := Ensure(); err != nil {
		return nil, fmt.Errorf("init opentmd dir: %w", err)
	}

	path, err := Path()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	cfg := DefaultConfig()
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	mergeProviders(cfg)
	applyEnvAPIKeys(cfg)
	// max_iterations: 0 = unbounded; negative values are treated as unbounded.
	if cfg.Agent.MaxIterations < 0 {
		cfg.Agent.MaxIterations = 0
	}
	if t := cfg.Agent.AutoCompactThreshold; t <= 0 || t > 1 {
		cfg.Agent.AutoCompactThreshold = 0.85
	}
	if m := cfg.Sandbox.Mode; m != "" && m != "workspace-write" && m != "read-only" {
		cfg.Sandbox.Mode = "workspace-write"
	}
	cfg.LSP.Normalize()
	ApplyProxy(cfg)
	return cfg, nil
}

// ApplyProxy exports Network.Proxy to the standard proxy environment variables
// so the HTTP clients pick it up. Explicit environment variables win.
func ApplyProxy(cfg *Config) {
	if cfg == nil {
		return
	}
	proxy := strings.TrimSpace(cfg.Network.Proxy)
	if proxy == "" {
		return
	}
	if !strings.Contains(proxy, "://") {
		proxy = "http://" + proxy
	}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			os.Setenv(key, proxy)
		}
	}
}

func Save(cfg *Config) error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	path, err := Path()
	if err != nil {
		return err
	}

	// Never persist keys that came from the environment. If the caller replaced
	// a key explicitly, the value differs and is written normally.
	out := *cfg
	out.Providers = make(map[string]ProviderConfig, len(cfg.Providers))
	for name, pc := range cfg.Providers {
		if envKey, ok := cfg.envKeys[name]; ok && pc.APIKey == envKey {
			pc.APIKey = ""
		}
		out.Providers[name] = pc
	}
	data, err := toml.Marshal(&out)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func (c *Config) ActiveProvider() (string, ProviderConfig, error) {
	name := c.Default.Provider
	if name == "" {
		name = DefaultProvider
	}
	pc, ok := c.Providers[name]
	if !ok {
		return "", ProviderConfig{}, fmt.Errorf("provider %q not configured", name)
	}
	return name, pc, nil
}

func (c *Config) SetAPIKey(provider, key string) error {
	if _, ok := c.Providers[provider]; !ok {
		return fmt.Errorf("provider %q not found", provider)
	}
	pc := c.Providers[provider]
	pc.APIKey = key
	c.Providers[provider] = pc
	return Save(c)
}

func (c *Config) SetDefaultProvider(provider, model string) error {
	preset, ok := PresetByName(provider)
	if !ok {
		return fmt.Errorf("unknown provider %q", provider)
	}
	c.ApplyPreset(preset)
	if model != "" {
		c.Default.Model = model
	}
	return Save(c)
}

func (c *Config) MarkSetupCompleted() error {
	c.Setup.Completed = true
	return Save(c)
}

// NeedsWizard reports whether the interactive first-run wizard should run.
func (c *Config) NeedsWizard() bool {
	if c.Setup.Completed && c.HasConfiguredProvider() {
		return false
	}
	return !c.HasConfiguredProvider()
}

// HasConfiguredProvider checks if the active provider is ready to use.
func (c *Config) HasConfiguredProvider() bool {
	name, pc, err := c.ActiveProvider()
	if err != nil {
		return false
	}
	preset, ok := PresetByName(name)
	if ok && !preset.NeedAPIKey {
		return pc.BaseURL != ""
	}
	return pc.APIKey != ""
}
