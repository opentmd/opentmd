package setup

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/opentmd/opentmd-cli/internal/config"
)

// withStdin replaces os.Stdin with a regular (non-terminal) file holding content.
func withStdin(t *testing.T, content string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old; _ = f.Close() })
}

// captureStdout redirects os.Stdout to a temp file; the returned func reads it.
func captureStdout(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = f
	t.Cleanup(func() { os.Stdout = old; _ = f.Close() })
	return func() string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func readSavedConfig(t *testing.T, home string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, ".opentmd", "config.toml"))
	if err != nil {
		t.Fatalf("config not saved: %v", err)
	}
	return string(b)
}

func presetIndex(t *testing.T, name string) string {
	t.Helper()
	for i, p := range config.ProviderPresets {
		if p.Name == name {
			return strconv.Itoa(i + 1)
		}
	}
	t.Fatalf("preset %q not found", name)
	return ""
}

func TestPromptLine(t *testing.T) {
	tests := []struct {
		name, input, prompt, want string
	}{
		{"trims and stops at newline", "  2 \nrest\n", "P: ", "2"},
		{"eof without newline", "abc", "", "abc"},
		{"empty input", "", "Q? ", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := captureStdout(t)
			got, err := promptLine(bufio.NewReader(strings.NewReader(tc.input)), tc.prompt)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if o := out(); o != tc.prompt {
				t.Fatalf("printed %q, want prompt %q", o, tc.prompt)
			}
		})
	}
}

func TestPromptLineReadError(t *testing.T) {
	boom := errors.New("boom")
	_, err := promptLine(bufio.NewReader(iotest.ErrReader(boom)), "")
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
}

func TestReadSecretNonTerminal(t *testing.T) {
	tests := []struct{ input, want string }{
		{"sk-1\nignored\n", "sk-1"},
		{"no-newline", "no-newline"},
		{"", ""},
	}
	for _, tc := range tests {
		withStdin(t, tc.input)
		got, err := readSecret(bufio.NewReader(strings.NewReader(tc.input)))
		if err != nil || got != tc.want {
			t.Fatalf("readSecret(%q) = %q, %v; want %q", tc.input, got, err, tc.want)
		}
	}
}

func TestRunOAuth(t *testing.T) {
	out := captureStdout(t)
	if err := RunOAuth(); err == nil || !strings.Contains(err.Error(), "oauth not available") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out(), "opentmd login") {
		t.Fatal("expected hint to use `opentmd login`")
	}
}

func TestRunLoginNamedProviderSavesKey(t *testing.T) {
	home := isolatedHome(t)
	out := captureStdout(t)
	withStdin(t, "  sk-test-123  \n")
	cfg := config.DefaultConfig()
	if err := RunLogin(cfg, "openai"); err != nil {
		t.Fatalf("RunLogin: %v", err)
	}
	if cfg.Default.Provider != "openai" || cfg.Default.Model != "gpt-4o" {
		t.Fatalf("preset not applied: %+v", cfg.Default)
	}
	if got := cfg.Providers["openai"].APIKey; got != "sk-test-123" {
		t.Fatalf("api key = %q (should be trimmed)", got)
	}
	if !cfg.Setup.Completed {
		t.Fatal("setup not marked completed")
	}
	saved := readSavedConfig(t, home)
	if !strings.Contains(saved, "sk-test-123") || !strings.Contains(saved, "completed = true") {
		t.Fatalf("saved config missing key/flag:\n%s", saved)
	}
	if !strings.Contains(out(), "API key saved") {
		t.Fatal("missing success message")
	}
}

func TestRunLoginInteractiveOllama(t *testing.T) {
	home := isolatedHome(t)
	captureStdout(t)
	withStdin(t, presetIndex(t, "ollama")+"\n")
	cfg := config.DefaultConfig()
	if err := RunLogin(cfg, ""); err != nil {
		t.Fatalf("RunLogin: %v", err)
	}
	if cfg.Default.Provider != "ollama" || cfg.Default.Model != "llama3.2" {
		t.Fatalf("unexpected default: %+v", cfg.Default)
	}
	if cfg.Providers["ollama"].APIKey != "ollama" {
		t.Fatalf("ollama placeholder key not set: %+v", cfg.Providers["ollama"])
	}
	readSavedConfig(t, home)
}

func TestRunLoginErrors(t *testing.T) {
	tests := []struct {
		name, provider, stdin, wantErr string
	}{
		{"unknown provider", "nope", "", `unknown provider "nope"`},
		{"empty key for named provider", "deepseek", "   \n", "API key cannot be empty"},
		{"non-numeric choice", "", "x\n", "invalid choice"},
		{"zero is not cancel in login", "", "0\n", "invalid choice"},
		{"out of range", "", strconv.Itoa(len(config.ProviderPresets)+1) + "\n", "invalid choice"},
		// Empty choice defaults to preset 1 (needs a key); stdin then has no key.
		{"default choice then no key", "", "\n", "API key cannot be empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolatedHome(t)
			captureStdout(t)
			withStdin(t, tc.stdin)
			cfg := config.DefaultConfig()
			err := RunLogin(cfg, tc.provider)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want %q, got %v", tc.wantErr, err)
			}
			if cfg.Setup.Completed {
				t.Fatal("setup must not be marked completed on error")
			}
		})
	}
}

func TestRunLoginSaveFailure(t *testing.T) {
	// HOME is a regular file, so ~/.opentmd cannot be created.
	home := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	captureStdout(t)
	withStdin(t, "")
	if err := RunLogin(config.DefaultConfig(), "ollama"); err == nil {
		t.Fatal("expected save error")
	}
}

func TestRunWizardOllama(t *testing.T) {
	tests := []struct {
		name, modelInput, wantModel string
	}{
		{"default model", "\n", "llama3.2"},
		{"custom model", "  qwen2.5-coder  \n", "qwen2.5-coder"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := isolatedHome(t)
			out := captureStdout(t)
			withStdin(t, presetIndex(t, "ollama")+"\n"+tc.modelInput)
			cfg := config.DefaultConfig()
			if err := RunWizard(cfg); err != nil {
				t.Fatalf("RunWizard: %v", err)
			}
			if cfg.Default.Provider != "ollama" || cfg.Default.Model != tc.wantModel {
				t.Fatalf("unexpected default: %+v", cfg.Default)
			}
			if !cfg.Setup.Completed || cfg.Providers["ollama"].APIKey != "ollama" {
				t.Fatalf("incomplete config: %+v", cfg)
			}
			saved := readSavedConfig(t, home)
			if !strings.Contains(saved, tc.wantModel) {
				t.Fatalf("saved config missing model %q:\n%s", tc.wantModel, saved)
			}
			o := out()
			for _, want := range []string{"1/3", "2/3", "3/3", "配置完成", "Model:    " + tc.wantModel} {
				if !strings.Contains(o, want) {
					t.Fatalf("output missing %q:\n%s", want, o)
				}
			}
		})
	}
}

func TestRunWizardErrors(t *testing.T) {
	tests := []struct {
		name, stdin, wantErr string
	}{
		{"cancel", "0\n", "setup cancelled"},
		{"non-numeric", "abc\n", "invalid choice: abc"},
		{"out of range", "99\n", "invalid choice: 99"},
		{"negative", "-1\n", "invalid choice: -1"},
		// EOF -> default choice 1 (needs API key) -> no key available.
		{"eof defaults to first preset", "", "API key cannot be empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolatedHome(t)
			captureStdout(t)
			withStdin(t, tc.stdin)
			cfg := config.DefaultConfig()
			err := RunWizard(cfg)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want %q, got %v", tc.wantErr, err)
			}
			if cfg.Setup.Completed {
				t.Fatal("setup must not be marked completed on error")
			}
		})
	}
}

func TestRunWizardNoHome(t *testing.T) {
	t.Setenv("HOME", "") // os.UserHomeDir fails on Unix
	captureStdout(t)
	withStdin(t, presetIndex(t, "ollama")+"\n\n")
	if err := RunWizard(config.DefaultConfig()); err == nil || !strings.Contains(err.Error(), "home dir") {
		t.Fatalf("want home dir error, got %v", err)
	}
}

// Regression: piped input used to lose the API key because readSecret opened
// a second buffered reader on stdin after promptLine had already buffered it.
func TestRunLoginPipedKey(t *testing.T) {
	isolatedHome(t)
	captureStdout(t)
	withStdin(t, "1\nsk-piped\n")
	cfg := config.DefaultConfig()
	if err := RunLogin(cfg, ""); err != nil {
		t.Fatalf("RunLogin: %v", err)
	}
	name := config.ProviderPresets[0].Name
	if got := cfg.Providers[name].APIKey; got != "sk-piped" {
		t.Fatalf("api key = %q", got)
	}
}
