package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/i18n"
	"github.com/opentmd/opentmd-cli/internal/provider"
	"github.com/opentmd/opentmd-cli/internal/version"
)

// isolateCLI points HOME at a temp dir, clears provider/telemetry env vars and
// chdirs into a temp workspace (restored on cleanup). It returns the workspace.
func isolateCLI(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, keys := range config.ProviderEnvKeys {
		for _, k := range keys {
			t.Setenv(k, "")
		}
	}
	for _, k := range []string{"DO_NOT_TRACK", "OPENTMD_TELEMETRY", "OPENTMD_TELEMETRY_ENDPOINT", "OPENTMD_SKIP_TRUST"} {
		t.Setenv(k, "")
	}
	work := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	return work
}

// resetFlags restores every flag in the tree; the global rootCmd otherwise
// keeps parsed values between Execute calls.
func resetFlags(c *cobra.Command) {
	reset := func(f *pflag.Flag) {
		if r, ok := f.Value.(interface{ Replace([]string) error }); ok {
			_ = r.Replace(nil)
		} else if !strings.HasSuffix(f.Value.Type(), "Slice") {
			_ = f.Value.Set(f.DefValue)
		}
		f.Changed = false
	}
	c.Flags().VisitAll(reset)
	c.PersistentFlags().VisitAll(reset)
	for _, sub := range c.Commands() {
		resetFlags(sub)
	}
}

type cliResult struct {
	out    string // cobra OutOrStdout (help, --version, telemetry dump)
	errOut string // cobra ErrOrStderr
	stdout string // process stdout (fmt.Print* in command bodies)
	err    error
}

// execRoot runs rootCmd with args, capturing cobra's writers and os.Stdout.
// Never call it without args: that would start the TUI.
func execRoot(t *testing.T, args ...string) cliResult {
	t.Helper()
	if len(args) == 0 {
		t.Fatal("execRoot needs arguments (no-arg run starts the TUI)")
	}
	var out, errOut bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errOut)
	rootCmd.SetArgs(args)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStdout := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()

	runErr := rootCmd.Execute()

	os.Stdout = origStdout
	_ = w.Close()
	stdout := <-done
	_ = r.Close()

	rootCmd.SetOut(nil)
	rootCmd.SetErr(nil)
	rootCmd.SetArgs(nil)
	resetFlags(rootCmd)
	mcpArgsFlag = nil
	return cliResult{out: out.String(), errOut: errOut.String(), stdout: stdout, err: runErr}
}

func findCmd(t *testing.T, path ...string) *cobra.Command {
	t.Helper()
	c, rest, err := rootCmd.Find(path)
	if err != nil || len(rest) != 0 || c == rootCmd {
		t.Fatalf("command %v not found (err=%v rest=%v)", path, err, rest)
	}
	return c
}

func saveDeepseek(t *testing.T, baseURL, key string) {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	pc := cfg.Providers["deepseek"]
	if baseURL != "" {
		pc.BaseURL = baseURL
	}
	pc.APIKey = key
	cfg.Providers["deepseek"] = pc
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestCommandTree(t *testing.T) {
	for _, path := range [][]string{
		{"login"}, {"config"}, {"config", "test"},
		{"mcp", "list"}, {"mcp", "add"}, {"mcp", "show"},
		{"daemon"}, {"upgrade"},
		{"telemetry", "status"}, {"telemetry", "enable"}, {"telemetry", "disable"},
		{"telemetry", "dump"}, {"telemetry", "clear"}, {"telemetry", "upload"},
	} {
		findCmd(t, path...)
	}
	if c := findCmd(t, "update"); c.Name() != "upgrade" {
		t.Fatalf("update should alias upgrade, got %q", c.Name())
	}
}

func TestFlagsDeclared(t *testing.T) {
	root := []struct{ name, short, def string }{
		{"prompt", "p", ""},
		{"prompt-file", "", ""},
		{"dir", "C", ""},
		{"continue", "c", "false"},
		{"verbose", "v", "false"},
		{"model", "", ""},
		{"provider", "", ""},
		{"trust", "", "false"},
		{"dangerously-skip-permissions", "y", "false"},
	}
	for _, c := range root {
		f := rootCmd.Flags().Lookup(c.name)
		if f == nil {
			t.Errorf("missing flag --%s", c.name)
			continue
		}
		if f.Shorthand != c.short || f.DefValue != c.def {
			t.Errorf("--%s: short=%q def=%q, want %q %q", c.name, f.Shorthand, f.DefValue, c.short, c.def)
		}
	}
	sub := []struct {
		path []string
		flag string
		def  string
	}{
		{[]string{"login"}, "provider", ""},
		{[]string{"login"}, "oauth", "false"},
		{[]string{"mcp", "add"}, "global", "true"},
		{[]string{"mcp", "add"}, "command", ""},
		{[]string{"mcp", "add"}, "args", "[]"},
		{[]string{"mcp", "show"}, "global", "true"},
		{[]string{"daemon"}, "dir", ""},
		{[]string{"upgrade"}, "check", "false"},
		{[]string{"upgrade"}, "channel", ""},
		{[]string{"telemetry", "upload"}, "endpoint", ""},
	}
	for _, s := range sub {
		f := findCmd(t, s.path...).Flags().Lookup(s.flag)
		if f == nil || f.DefValue != s.def {
			t.Errorf("%v --%s: got %+v, want default %q", s.path, s.flag, f, s.def)
		}
	}
}

func TestRootParsesFlags(t *testing.T) {
	t.Cleanup(func() { resetFlags(rootCmd) })
	err := rootCmd.ParseFlags([]string{"-p", "hi", "-C", "/tmp/x", "-c", "-v", "-y", "--model", "m1", "--provider", "openai", "--trust"})
	if err != nil {
		t.Fatal(err)
	}
	if promptFlag != "hi" || dirFlag != "/tmp/x" || !continueFlag || !verboseFlag ||
		!skipPermissionsFlag || modelFlag != "m1" || providerFlag != "openai" || !trustFlag {
		t.Fatal("flags not bound to their variables")
	}
	resetFlags(rootCmd)
	if promptFlag != "" || continueFlag || trustFlag {
		t.Fatal("resetFlags did not restore defaults")
	}
}

func TestVersionFlag(t *testing.T) {
	isolateCLI(t)
	res := execRoot(t, "--version")
	if res.err != nil || res.out != version.String()+"\n" {
		t.Fatalf("--version: err=%v out=%q want %q", res.err, res.out, version.String()+"\n")
	}
}

func TestHelpOutput(t *testing.T) {
	isolateCLI(t)
	res := execRoot(t, "--help")
	if res.err != nil {
		t.Fatal(res.err)
	}
	for _, want := range []string{"opentmd-cli is an open-source AI coding agent", "config", "mcp", "telemetry", "upgrade", "--prompt", "--dangerously-skip-permissions"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("root help missing %q", want)
		}
	}
	res = execRoot(t, "help", "mcp")
	for _, want := range []string{"Manage MCP server configuration", "list", "add", "show"} {
		if res.err != nil || !strings.Contains(res.out, want) {
			t.Errorf("mcp help missing %q (err=%v)", want, res.err)
		}
	}
	res = execRoot(t, "mcp", "add", "--help")
	if res.err != nil || !strings.Contains(res.out, "--command") || !strings.Contains(res.out, "--args") {
		t.Fatalf("mcp add help: err=%v out=%q", res.err, res.out)
	}
}

func TestUnknownCommand(t *testing.T) {
	isolateCLI(t)
	res := execRoot(t, "bogus")
	if res.err == nil || !strings.Contains(res.err.Error(), "unknown command") {
		t.Fatalf("expected unknown command error, got %v", res.err)
	}
	if !strings.Contains(res.errOut, "unknown command") {
		t.Fatalf("error should go to the stderr writer: %q", res.errOut)
	}
}

func TestMaskKeyAndEnabledWord(t *testing.T) {
	cases := map[string]string{
		"":                   "****",
		"12345678":           "****",
		"123456789":          "1234...6789",
		"sk-test-1234567890": "sk-t...7890",
	}
	for in, want := range cases {
		if got := maskKey(in); got != want {
			t.Errorf("maskKey(%q) = %q, want %q", in, got, want)
		}
	}
	if enabledWord(true) != "enabled" || enabledWord(false) != "disabled" {
		t.Fatal("enabledWord mapping changed")
	}
}

func TestProbeMsgID(t *testing.T) {
	cases := map[provider.ProbeStatus]i18n.MsgID{
		provider.ProbeReachable:       i18n.MsgReachable,
		provider.ProbeKeyRejected:     i18n.MsgKeyRejected,
		provider.ProbePaymentRequired: i18n.MsgPaymentRequired,
		provider.ProbeModelMissing:    i18n.MsgModelMissing,
		provider.ProbeWrongPath:       i18n.MsgWrongPath,
		provider.ProbeRateLimited:     i18n.MsgRateLimited,
		provider.ProbeUnreachable:     i18n.MsgUnreachable,
		provider.ProbeError:           i18n.MsgProbeError,
		provider.ProbeStatus("weird"): i18n.MsgProbeError,
	}
	for status, want := range cases {
		if got := probeMsgID(status); got != want {
			t.Errorf("probeMsgID(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestApplyOverrides(t *testing.T) {
	t.Cleanup(func() { providerFlag, modelFlag = "", "" })
	openai, _ := config.PresetByName("openai")
	cases := []struct {
		name, provider, model   string
		wantProvider, wantModel string
	}{
		{"no overrides", "", "", config.DefaultProvider, config.DefaultModel},
		{"preset provider", "openai", "", "openai", openai.DefaultModel},
		{"preset provider and model", "openai", "gpt-x", "openai", "gpt-x"},
		{"unknown provider keeps model", "mystery", "", "mystery", config.DefaultModel},
		{"model only", "", "m1", config.DefaultProvider, "m1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			providerFlag, modelFlag = c.provider, c.model
			cfg := config.DefaultConfig()
			applyOverrides(cfg)
			if cfg.Default.Provider != c.wantProvider || cfg.Default.Model != c.wantModel {
				t.Fatalf("got %s/%s, want %s/%s", cfg.Default.Provider, cfg.Default.Model, c.wantProvider, c.wantModel)
			}
		})
	}
}

func TestTrustOptions(t *testing.T) {
	t.Cleanup(func() { trustFlag, skipPermissionsFlag = false, false })
	cases := []struct {
		env              string
		trust, skipPerms bool
		wantSkip, wantAT bool
	}{
		{"", false, false, false, false},
		{"1", false, false, true, false},
		{"true", false, false, false, false},
		{"", true, false, false, true},
		{"", false, true, false, true},
	}
	for _, c := range cases {
		t.Setenv("OPENTMD_SKIP_TRUST", c.env)
		trustFlag, skipPermissionsFlag = c.trust, c.skipPerms
		if got := trustOptions(); got.Skip != c.wantSkip || got.AutoTrust != c.wantAT {
			t.Errorf("env=%q trust=%v y=%v: got %+v", c.env, c.trust, c.skipPerms, got)
		}
	}
}

func TestPrintPromptBanner(t *testing.T) {
	cfg := config.DefaultConfig()
	var buf bytes.Buffer
	printPromptBanner(cfg, "/w/proj", &buf)
	out := buf.String()
	if !strings.Contains(out, "OpenTMD") || !strings.Contains(out, cfg.Default.Provider+"/"+cfg.Default.Model) ||
		!strings.Contains(out, "/w/proj") || !strings.HasSuffix(out, "\n\n") {
		t.Fatalf("banner: %q", out)
	}
}

func TestPrintConfigRowNonTTY(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	tty := isTTYStdout()
	printConfigRow("model", "m1")
	os.Stdout = orig
	_ = w.Close()
	data, _ := io.ReadAll(r)
	_ = r.Close()
	if tty {
		t.Fatal("a pipe must not be detected as a TTY")
	}
	if want := "  " + fmt.Sprintf("%-12s", "model:") + " m1\n"; string(data) != want {
		t.Fatalf("row = %q, want %q", data, want)
	}
}

func TestConfigCommand(t *testing.T) {
	isolateCLI(t)
	res := execRoot(t, "config")
	if res.err != nil {
		t.Fatal(res.err)
	}
	path, _ := config.Path()
	for _, want := range []string{"Config file: " + path, "  provider: deepseek", "[deepseek] (active)", "api_key:  not set", "Available providers:"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("config output missing %q:\n%s", want, res.stdout)
		}
	}
	for _, p := range config.ProviderPresets {
		if !strings.Contains(res.stdout, p.Name) {
			t.Errorf("provider %q not listed", p.Name)
		}
	}

	saveDeepseek(t, "", "sk-test-1234567890")
	res = execRoot(t, "config")
	if res.err != nil || !strings.Contains(res.stdout, "api_key:  set (sk-t...7890)") || strings.Contains(res.stdout, "1234567890") {
		t.Fatalf("saved key should be masked: err=%v\n%s", res.err, res.stdout)
	}
}

func TestConfigTestProbe(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		wantErr  string
		wantOut  string
		requests int
	}{
		{"reachable", http.StatusOK, "", "status:   reachable", 1},
		{"key rejected", http.StatusUnauthorized, "(key_rejected)", "status:   key_rejected", 1},
		{"wrong path tries /v1", http.StatusNotFound, "(wrong_path)", "status:   wrong_path", 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			isolateCLI(t)
			paths := make(chan string, 4)
			auths := make(chan string, 4)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths <- r.URL.Path
				auths <- r.Header.Get("Authorization")
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(`{"error":"x"}`))
			}))
			t.Cleanup(srv.Close)
			saveDeepseek(t, srv.URL, "sk-probe-key")

			res := execRoot(t, "config", "test")
			if c.wantErr == "" && res.err != nil {
				t.Fatalf("unexpected error: %v", res.err)
			}
			if c.wantErr != "" && (res.err == nil || !strings.Contains(res.err.Error(), c.wantErr)) {
				t.Fatalf("error = %v, want %q", res.err, c.wantErr)
			}
			for _, want := range []string{"provider: deepseek", "model:    deepseek-chat", c.wantOut} {
				if !strings.Contains(res.stdout, want) {
					t.Errorf("output missing %q:\n%s", want, res.stdout)
				}
			}
			if len(paths) != c.requests {
				t.Fatalf("requests = %d, want %d", len(paths), c.requests)
			}
			if p := <-paths; p != "/chat/completions" {
				t.Fatalf("probe path = %q", p)
			}
			if a := <-auths; a != "Bearer sk-probe-key" {
				t.Fatalf("auth header = %q", a)
			}
		})
	}
}

func TestMCPCommands(t *testing.T) {
	work := isolateCLI(t)

	if res := execRoot(t, "mcp", "add"); res.err == nil {
		t.Fatal("mcp add without a name must fail")
	}
	if res := execRoot(t, "mcp", "add", "foo"); res.err == nil || !strings.Contains(res.err.Error(), "--command is required") {
		t.Fatalf("missing --command: %v", res.err)
	}
	res := execRoot(t, "mcp", "add", "foo", "--command", "npx", "--args", "a,b")
	if res.err != nil || !strings.Contains(res.stdout, `Saved MCP server "foo"`) {
		t.Fatalf("add: err=%v out=%q", res.err, res.stdout)
	}
	dir, _ := config.Dir()
	if !strings.Contains(res.stdout, filepath.Join(dir, "mcp.json")) {
		t.Fatalf("--global should default to true: %q", res.stdout)
	}

	res = execRoot(t, "mcp", "add", "bar", "--global=false", "--command", "node")
	if res.err != nil {
		t.Fatal(res.err)
	}
	if _, err := os.Stat(filepath.Join(work, ".mcp.json")); err != nil {
		t.Fatalf("project mcp config not written: %v", err)
	}

	res = execRoot(t, "mcp", "list")
	for _, want := range []string{"foo [enabled] command=npx a b", "bar [enabled] command=node", "example [disabled] command=echo"} {
		if res.err != nil || !strings.Contains(res.stdout, want) {
			t.Errorf("list missing %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "command=node a b") {
		t.Error("--args leaked from a previous invocation")
	}

	res = execRoot(t, "mcp", "show")
	if res.err != nil || !strings.Contains(res.stdout, `"foo"`) || !strings.Contains(res.stdout, `"npx"`) {
		t.Fatalf("show: err=%v out=%q", res.err, res.stdout)
	}
}

func TestTelemetryCommands(t *testing.T) {
	isolateCLI(t)
	status := func() string {
		res := execRoot(t, "telemetry", "status")
		if res.err != nil {
			t.Fatal(res.err)
		}
		return res.stdout
	}

	if out := status(); !strings.Contains(out, "telemetry: disabled") || !strings.Contains(out, "reason:    default off") ||
		!strings.Contains(out, "pending:   0 event(s)") {
		t.Fatalf("default status:\n%s", out)
	}
	if res := execRoot(t, "telemetry", "enable"); res.err != nil || !strings.HasPrefix(res.stdout, "telemetry: enabled") {
		t.Fatalf("enable: err=%v out=%q", res.err, res.stdout)
	}
	if out := status(); !strings.Contains(out, "telemetry: enabled") || !strings.Contains(out, "reason:    telemetry/enabled marker") {
		t.Fatalf("enabled status:\n%s", out)
	}

	if res := execRoot(t, "telemetry", "dump"); res.err != nil || !strings.Contains(res.stdout, "no queued events") {
		t.Fatalf("empty dump: err=%v out=%q", res.err, res.stdout)
	}
	queue := telemetrySettings().QueueDir
	if err := os.MkdirAll(queue, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(queue, "q.ndjson"), []byte("{\"e\":1}\n{\"e\":2}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := status(); !strings.Contains(out, "pending:   2 event(s)") {
		t.Fatalf("pending count:\n%s", out)
	}
	if res := execRoot(t, "telemetry", "dump"); res.err != nil || !strings.Contains(res.out, `{"e":2}`) {
		t.Fatalf("dump should write queued events to cmd output: err=%v out=%q", res.err, res.out)
	}
	if res := execRoot(t, "telemetry", "clear"); res.err != nil {
		t.Fatal(res.err)
	}
	if out := status(); !strings.Contains(out, "pending:   0 event(s)") {
		t.Fatalf("clear left events:\n%s", out)
	}

	if res := execRoot(t, "telemetry", "disable"); res.err != nil || !strings.Contains(res.stdout, "telemetry: disabled") {
		t.Fatalf("disable: err=%v out=%q", res.err, res.stdout)
	}
	t.Setenv("OPENTMD_TELEMETRY", "1")
	if out := status(); !strings.Contains(out, "reason:    OPENTMD_TELEMETRY=1") {
		t.Fatalf("env opt-in:\n%s", out)
	}
	t.Setenv("DO_NOT_TRACK", "1")
	if out := status(); !strings.Contains(out, "telemetry: disabled") || !strings.Contains(out, "reason:    DO_NOT_TRACK=1") {
		t.Fatalf("DO_NOT_TRACK should win:\n%s", out)
	}
}

func TestPromptModeErrors(t *testing.T) {
	work := isolateCLI(t)

	res := execRoot(t, "--prompt-file", filepath.Join(work, "missing.txt"))
	if res.err == nil || !strings.Contains(res.err.Error(), "read prompt file") {
		t.Fatalf("missing prompt file: %v", res.err)
	}

	res = execRoot(t, "-p", "hi", "-C", work)
	if res.err == nil || !strings.Contains(res.err.Error(), "provider not configured") {
		t.Fatalf("unconfigured provider: %v", res.err)
	}
	if _, err := os.Stat(filepath.Join(work, ".opentmd")); err != nil {
		t.Fatalf("workspace should be initialised before the provider check: %v", err)
	}
}
