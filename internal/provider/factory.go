package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/cliname"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/deepseek"
	"github.com/opentmd/opentmd-cli/internal/llm"
)

func New(cfg *config.Config) (llm.Provider, error) {
	name, pc, err := cfg.ActiveProvider()
	if err != nil {
		return nil, err
	}
	if pc.APIKey == "" && name != "ollama" {
		return nil, fmt.Errorf("API key for provider %q is not set; run: %s login", name, cliname.Current())
	}
	if name == "ollama" && pc.APIKey == "" {
		pc.APIKey = "ollama"
	}

	baseURL := pc.BaseURL
	if name == "ollama" && !strings.Contains(baseURL, "/v1") {
		// Ollama OpenAI-compatible endpoint
		baseURL = strings.TrimRight(baseURL, "/") + "/v1"
	}

	client := deepseek.New(baseURL, pc.APIKey)
	if wireDumpEnabled() {
		if dir, err := config.Dir(); err == nil {
			client.SetWireDumpDir(filepath.Join(dir, "wire-dump"))
		}
	}
	return client, nil
}

func wireDumpEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("OPENTMD_WIRE_DUMP"))) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}
