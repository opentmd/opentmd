package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/opentmd/opentmd-cli/internal/agent"
	"github.com/opentmd/opentmd-cli/internal/cliname"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/i18n"
	"github.com/opentmd/opentmd-cli/internal/project"
	"github.com/opentmd/opentmd-cli/internal/provider"
	"github.com/opentmd/opentmd-cli/internal/session"
	"github.com/opentmd/opentmd-cli/internal/setup"
	"github.com/opentmd/opentmd-cli/internal/trust"
	"github.com/opentmd/opentmd-cli/internal/tui"
	"github.com/opentmd/opentmd-cli/internal/version"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var (
	promptFlag          string
	promptFileFlag      string
	outputFormatFlag    string
	dirFlag             string
	continueFlag        bool
	verboseFlag         bool
	modelFlag           string
	providerFlag        string
	loginProvider       string
	loginOAuth          bool
	trustFlag           bool
	skipPermissionsFlag bool
)

// Version aliases internal/version for cobra and upgrade commands.
// Prefer version.Version / version.String() in new code.
var Version = version.Version

// Execute runs the root command and returns the process exit code.
func Execute() int {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

var rootCmd = &cobra.Command{
	Use:     cliname.Current(),
	Short:   "OpenTMD - AI coding assistant for the terminal",
	Long:    "opentmd-cli is an open-source AI coding agent that runs in your terminal.",
	Version: version.Version,
	RunE:    runDefault,
}

func init() {
	// Keep cobra --version in sync if ldflags mutate version.Version after var init.
	rootCmd.Version = version.String()
	rootCmd.SetVersionTemplate("{{.Version}}\n")
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		return config.Ensure()
	}
	rootCmd.Flags().StringVarP(&promptFlag, "prompt", "p", "", "Run in prompt mode (non-interactive)")
	rootCmd.Flags().StringVar(&promptFileFlag, "prompt-file", "", "Read prompt from file")
	rootCmd.Flags().StringVar(&outputFormatFlag, "output-format", "text", "Headless output format: text | json | stream-json")
	rootCmd.Flags().StringVarP(&dirFlag, "dir", "C", "", "Working directory")
	rootCmd.Flags().BoolVarP(&continueFlag, "continue", "c", false, "Continue the most recent session")
	rootCmd.Flags().BoolVarP(&verboseFlag, "verbose", "v", false, "Verbose output (tool calls to stderr)")
	rootCmd.Flags().StringVar(&modelFlag, "model", "", "Override model for this run")
	rootCmd.Flags().StringVar(&providerFlag, "provider", "", "Override provider for this run")
	rootCmd.Flags().BoolVar(&trustFlag, "trust", false, "Trust this workspace without prompting")
	rootCmd.Flags().BoolVarP(&skipPermissionsFlag, "dangerously-skip-permissions", "y", false,
		"Auto-approve every tool call (bash, file edits, MCP, etc.) without prompting. "+
			"The TUI shows a red \u26a0 BYPASS badge while active. "+
			"For use in CI/CD, eval harnesses, or when you trust the agent's built-in safety constraints.")
	rootCmd.AddCommand(loginCmd)
	rootCmd.AddCommand(configCmd)
	configCmd.AddCommand(configTestCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(daemonCmd)

	loginCmd.Flags().StringVar(&loginProvider, "provider", "", "Provider name")
	loginCmd.Flags().BoolVar(&loginOAuth, "oauth", false, "Login via OpenTMD OAuth")
}

func runDefault(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	applyOverrides(cfg)

	workDir, err := project.ResolveWorkDir(dirFlag)
	if err != nil {
		return err
	}
	if err := project.InitWorkspace(workDir, cfg); err != nil {
		return fmt.Errorf("init workspace: %w", err)
	}

	trustOpts := trustOptions()

	prompt := promptFlag
	if promptFileFlag != "" {
		data, err := os.ReadFile(promptFileFlag)
		if err != nil {
			return fmt.Errorf("read prompt file: %w", err)
		}
		prompt = string(data)
	}

	if prompt == "" && cfg.NeedsWizard() {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return fmt.Errorf("provider not configured; run: %s login", cliname.Current())
		}
		if err := setup.RunWizard(cfg); err != nil {
			return err
		}
	}

	sess, err := session.NewStoreWithOptions(cfg, session.Options{ContinueLast: continueFlag})
	if err != nil {
		return fmt.Errorf("init session: %w", err)
	}

	opts := agent.Options{WorkDir: workDir, Verbose: verboseFlag, AutoApprove: skipPermissionsFlag}

	if prompt != "" {
		return runPromptMode(cfg, sess, prompt, opts, trustOpts)
	}

	ag, err := agent.New(cfg, sess, opts)
	if err != nil {
		return err
	}

	return tui.Run(ag, trustOpts)
}

func trustOptions() trust.Options {
	return trust.Options{
		Skip:      os.Getenv("OPENTMD_SKIP_TRUST") == "1",
		AutoTrust: trustFlag || skipPermissionsFlag,
	}
}

func applyOverrides(cfg *config.Config) {
	if providerFlag != "" {
		if p, ok := config.PresetByName(providerFlag); ok {
			cfg.ApplyPreset(p)
		} else {
			cfg.Default.Provider = providerFlag
		}
	}
	if modelFlag != "" {
		cfg.Default.Model = modelFlag
	}
}

func runPromptMode(cfg *config.Config, sess *session.Store, prompt string, opts agent.Options, trustOpts trust.Options) error {
	if !validOutputFormat(outputFormatFlag) {
		return fmt.Errorf("invalid --output-format %q (want text, json or stream-json)", outputFormatFlag)
	}
	if cfg.NeedsWizard() {
		return fmt.Errorf("provider not configured; run: %s login", cliname.Current())
	}
	if err := trust.EnsureTerminal(opts.WorkDir, trustOpts); err != nil {
		return err
	}

	ag, err := agent.New(cfg, sess, opts)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if opts.Verbose {
		printPromptBanner(cfg, opts.WorkDir, os.Stderr)
	}

	if outputFormatFlag != outputText {
		return runHeadless(ctx, ag, func() string {
			if cur := ag.Session().Current(); cur != nil {
				return cur.ID
			}
			return ""
		}, prompt, outputFormatFlag, os.Stdout)
	}
	_, err = ag.ChatToWriter(ctx, prompt, os.Stdout)
	if err != nil && err != context.Canceled {
		return err
	}
	if isTTYStdout() {
		fmt.Println()
	}
	return nil
}

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Configure API key for a provider",
	RunE: func(cmd *cobra.Command, args []string) error {
		if loginOAuth {
			return setup.RunOAuth()
		}
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		return setup.RunLogin(cfg, loginProvider)
	},
}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Show current configuration",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}

		path, _ := config.Path()
		if isTTYStdout() {
			printConfigHeader(path)
			printConfigRow("provider", cfg.Default.Provider)
			printConfigRow("model", cfg.Default.Model)
			printConfigRow("theme", cfg.TUI.Theme)
			printConfigRow("stream", fmt.Sprintf("%v", cfg.TUI.Stream))
			printConfigRow("persist", fmt.Sprintf("%v", cfg.Session.Persist))
			printConfigRow("workdir", cfg.DefaultWorkdir)
			printConfigRow("setup", fmt.Sprintf("completed=%v", cfg.Setup.Completed))
			printConfigRow("lsp", fmt.Sprintf("enabled=%v auto_detect=%v settle_ms=%d",
				cfg.LSP.Enabled, cfg.LSP.AutoDetect, cfg.LSP.DiagnosticsSettleDelayMs))
		} else {
			fmt.Printf("Config file: %s\n\n", path)
			fmt.Printf("  provider: %s\n", cfg.Default.Provider)
			fmt.Printf("  model:    %s\n", cfg.Default.Model)
			fmt.Printf("  theme:    %s\n", cfg.TUI.Theme)
			fmt.Printf("  stream:   %v\n", cfg.TUI.Stream)
			fmt.Printf("  persist:  %v\n", cfg.Session.Persist)
			fmt.Printf("  workdir:  %s\n", cfg.DefaultWorkdir)
			fmt.Printf("  setup:    completed=%v\n", cfg.Setup.Completed)
			fmt.Printf("  lsp:      enabled=%v auto_detect=%v settle_ms=%d\n",
				cfg.LSP.Enabled, cfg.LSP.AutoDetect, cfg.LSP.DiagnosticsSettleDelayMs)
		}

		name, pc, err := cfg.ActiveProvider()
		if err != nil {
			return err
		}
		keyStatus := "not set"
		if pc.APIKey != "" && pc.APIKey != "ollama" {
			keyStatus = "set (" + maskKey(pc.APIKey) + ")"
		} else if name == "ollama" {
			keyStatus = "not required (local)"
		}
		if isTTYStdout() {
			fmt.Println()
			fmt.Println(valueStyle().Bold(true).Render("[" + name + "] active"))
			printConfigRow("base_url", pc.BaseURL)
			printConfigRow("api_key", keyStatus)
			fmt.Println()
			fmt.Println(labelStyle().Render("Available providers:"))
		} else {
			fmt.Printf("\n  [%s] (active)\n", name)
			fmt.Printf("    base_url: %s\n", pc.BaseURL)
			fmt.Printf("    api_key:  %s\n", keyStatus)
			fmt.Println("\n  Available providers:")
		}

		for _, p := range config.ProviderPresets {
			pc := cfg.Providers[p.Name]
			status := "not configured"
			if p.Name == name {
				status = "active"
			} else if pc.APIKey != "" || !p.NeedAPIKey {
				status = "configured"
			}
			if isTTYStdout() {
				line := fmt.Sprintf("  %-10s %s [%s]", p.Name, p.Label, status)
				fmt.Println(valueStyle().Render(line))
			} else {
				fmt.Printf("    %-10s %s [%s]\n", p.Name, p.Label, status)
			}
		}
		return nil
	},
}

var configTestCmd = &cobra.Command{
	Use:   "test",
	Short: "Probe the active provider endpoint and API key",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		name, pc, err := cfg.ActiveProvider()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res := provider.Probe(ctx, pc, cfg.Default.Model)
		fmt.Printf("provider: %s\n", name)
		fmt.Printf("model:    %s\n", cfg.Default.Model)
		fmt.Printf("base_url: %s\n", res.BaseURL)
		fmt.Printf("status:   %s\n", res.Status)
		if res.HTTPStatus > 0 {
			fmt.Printf("http:     %d\n", res.HTTPStatus)
		}
		if res.RetryAfter > 0 {
			fmt.Printf("retry:    %s\n", res.RetryAfter)
		}
		if res.Message != "" && res.Message != "ok" {
			fmt.Printf("detail:   %s\n", res.Message)
		}
		loc := i18n.Resolve(os.Getenv)
		fmt.Printf("%s: %s\n", i18n.T(loc, i18n.MsgProbeMeaning), i18n.T(loc, probeMsgID(res.Status)))
		if !res.OK() {
			return fmt.Errorf("%s: %s (%s)", name, i18n.T(loc, i18n.MsgProviderNotReady), res.Status)
		}
		return nil
	},
}

func probeMsgID(s provider.ProbeStatus) i18n.MsgID {
	switch s {
	case provider.ProbeReachable:
		return i18n.MsgReachable
	case provider.ProbeKeyRejected:
		return i18n.MsgKeyRejected
	case provider.ProbePaymentRequired:
		return i18n.MsgPaymentRequired
	case provider.ProbeModelMissing:
		return i18n.MsgModelMissing
	case provider.ProbeWrongPath:
		return i18n.MsgWrongPath
	case provider.ProbeRateLimited:
		return i18n.MsgRateLimited
	case provider.ProbeUnreachable:
		return i18n.MsgUnreachable
	default:
		return i18n.MsgProbeError
	}
}

func maskKey(key string) string {
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "..." + key[len(key)-4:]
}
