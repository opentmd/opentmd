package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/llm"
)

func TestSetModeKeepsRuntimeInSync(t *testing.T) {
	a, _ := newLoopAgent(t, &turnProvider{})
	if a.Mode() != ModeEdits || !strings.HasPrefix(a.ModeSummary(), "edits") {
		t.Fatalf("default mode = %q (%s)", a.Mode(), a.ModeSummary())
	}
	tests := []struct {
		in       string
		mode     string
		plan     bool
		auto     bool
		summary  string
		hasWrite bool
	}{
		{" PLAN ", ModePlan, true, false, "plan", false},
		{"ask", ModeAsk, true, false, "ask", false},
		{"auto", ModeAuto, false, true, "auto", true},
		{"edits", ModeEdits, false, false, "edits", true},
	}
	for _, tc := range tests {
		t.Run(tc.mode, func(t *testing.T) {
			if err := a.SetMode(tc.in); err != nil {
				t.Fatal(err)
			}
			if a.Mode() != tc.mode || a.PlanMode() != tc.plan || a.tools.AutoApprove() != tc.auto {
				t.Fatalf("mode=%q plan=%v auto=%v", a.Mode(), a.PlanMode(), a.tools.AutoApprove())
			}
			if !strings.HasPrefix(a.ModeSummary(), tc.summary) {
				t.Fatalf("summary = %q", a.ModeSummary())
			}
			hasWrite := false
			for _, s := range a.ToolSummaries() {
				if strings.HasPrefix(s, "write_file - ") {
					hasWrite = true
				}
			}
			if hasWrite != tc.hasWrite {
				t.Fatalf("write_file offered = %v in mode %s", hasWrite, tc.mode)
			}
		})
	}
	if err := a.SetMode("yolo"); err == nil || !strings.Contains(err.Error(), "plan, ask, edits, auto") {
		t.Fatalf("invalid mode err = %v", err)
	}
	if a.Mode() != ModeEdits {
		t.Fatal("invalid mode must not change the current mode")
	}

	a.SetPlanMode(true)
	if a.Mode() != ModePlan || !a.PlanMode() {
		t.Fatal("SetPlanMode(true) should switch to plan")
	}
	a.SetPlanMode(false)
	if a.Mode() != ModeEdits || a.PlanMode() {
		t.Fatal("SetPlanMode(false) should switch to edits")
	}
	if (&Agent{}).Mode() != ModeEdits {
		t.Fatal("zero agent should report edits")
	}
}

func TestToolboxAndSummaries(t *testing.T) {
	a, _ := newLoopAgent(t, &turnProvider{})
	sums := a.ToolSummaries()
	if !sort.StringsAreSorted(sums) || len(sums) == 0 {
		t.Fatalf("summaries not sorted: %v", sums)
	}
	for _, s := range sums {
		name, desc, ok := strings.Cut(s, " - ")
		if !ok || name == "" || strings.Contains(desc, "\n") || len(desc) > 80+len("…") {
			t.Fatalf("bad summary %q", s)
		}
	}

	n, err := a.SetToolEnabled("web_*", false)
	if err != nil || n < 2 {
		t.Fatalf("disable web_*: n=%d err=%v", n, err)
	}
	box := a.ToolboxSummary()
	if !strings.Contains(box, "Disabled: ") || !strings.Contains(box, "web_search") || !strings.Contains(box, "Usage: /toolbox") {
		t.Fatalf("toolbox = %q", box)
	}
	enabledLine := strings.SplitN(box, "\n", 3)[1]
	if strings.Contains(enabledLine, "web_search") {
		t.Fatalf("disabled tool still listed as enabled: %q", enabledLine)
	}
	if _, err := a.SetToolEnabled("zz_no_such_tool*", true); err == nil || !strings.Contains(err.Error(), "no tools match") {
		t.Fatalf("no match err = %v", err)
	}
	if _, err := a.SetToolEnabled("web_*", true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(a.ToolboxSummary(), "Disabled:") {
		t.Fatal("re-enabled tools should clear the disabled list")
	}
}

func TestSetLanguagePersistsAndShapesPrompt(t *testing.T) {
	a, _ := newLoopAgent(t, &turnProvider{})
	if err := a.SetLanguage(" ZH "); err != nil {
		t.Fatal(err)
	}
	if a.Language() != "zh" || !strings.Contains(a.SystemPromptPreview(), "用中文回复。") {
		t.Fatalf("language = %q", a.Language())
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, os.Getenv("HOME")) {
		t.Fatalf("config path %q escaped temp HOME", path)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "zh") {
		t.Fatalf("saved config = %q, %v", data, err)
	}
	if err := a.SetLanguage("en"); err != nil || !strings.Contains(a.SystemPromptPreview(), "Reply in English.") {
		t.Fatalf("en: %v", err)
	}
	if err := a.SetLanguage("auto"); err != nil || a.Language() != "" {
		t.Fatalf("auto: %v %q", err, a.Language())
	}
	if err := a.SetLanguage("fr"); err == nil {
		t.Fatal("unsupported language accepted")
	}
	if (&Agent{}).Language() != "" {
		t.Fatal("nil config should yield empty language")
	}
}

func TestIdentityAndLogout(t *testing.T) {
	a, dir := newLoopAgent(t, &turnProvider{})
	a.cfg.Default.Provider = "deepseek"
	a.cfg.Providers["deepseek"] = config.ProviderConfig{BaseURL: "https://api.example.test/v1", APIKey: "sk-abcdef123456"}

	id := a.Identity()
	cfgPath, _ := config.Path()
	for _, want := range []string{
		"Provider: deepseek",
		"Model: " + a.cfg.Default.Model,
		"API key: sk-a…3456",
		"Base URL: https://api.example.test/v1",
		"Working directory: " + dir,
		"Mode: edits",
		"Config: " + cfgPath,
		"Session: " + a.session.Current().ID + " (0 messages)",
	} {
		if !strings.Contains(id, want) {
			t.Fatalf("identity missing %q:\n%s", want, id)
		}
	}
	if strings.Contains(id, "abcdef") {
		t.Fatal("identity leaked the API key")
	}

	msg, err := a.Logout()
	if err != nil || !strings.Contains(msg, "Removed the stored API key") {
		t.Fatalf("logout: %q %v", msg, err)
	}
	if a.cfg.Providers["deepseek"].APIKey != "" {
		t.Fatal("key not cleared")
	}
	if !strings.Contains(a.Identity(), "API key: not set (using https://api.example.test/v1)") {
		t.Fatalf("identity after logout:\n%s", a.Identity())
	}
	if msg, err := a.Logout(); err != nil || !strings.Contains(msg, `No stored API key for provider "deepseek"`) {
		t.Fatalf("second logout: %q %v", msg, err)
	}

	a.cfg.Default.Provider = "ghost"
	if !strings.Contains(a.Identity(), "API key: not set\n") {
		t.Fatalf("unknown provider identity:\n%s", a.Identity())
	}
}

func TestMaskKey(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "****"},
		{"short", "****"},
		{"12345678", "****"},
		{"123456789", "1234…6789"},
		{"sk-live-abcdefg", "sk-l…defg"},
	}
	for _, tc := range cases {
		if got := maskKey(tc.in); got != tc.want {
			t.Errorf("maskKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMemoryScopes(t *testing.T) {
	a, dir := newLoopAgent(t, &turnProvider{})
	if err := a.Remember("global", "   "); err == nil {
		t.Fatal("empty memory accepted")
	}
	for _, m := range []struct{ scope, text string }{
		{"global", "likes tabs"},
		{"project", "uses go 1.22"},
		{"local", "dev box"},
		{"weird-scope", "fallback global"},
	} {
		if err := a.Remember(m.scope, m.text); err != nil {
			t.Fatalf("remember %s: %v", m.scope, err)
		}
	}
	eq := func(got []string, want ...string) bool { return strings.Join(got, "|") == strings.Join(want, "|") }
	if got := a.MemoryList("global"); !eq(got, "likes tabs", "fallback global") {
		t.Fatalf("global = %v", got)
	}
	if got := a.MemoryList(""); !eq(got, "likes tabs", "fallback global") {
		t.Fatalf("default = %v", got)
	}
	if got := a.MemoryList("project"); !eq(got, "uses go 1.22") {
		t.Fatalf("project = %v", got)
	}
	if got := a.MemoryList("local"); !eq(got, "dev box") {
		t.Fatalf("local = %v", got)
	}
	if got := a.MemoryList("all"); !eq(got, "── Local ──", "dev box", "── Project ──", "uses go 1.22", "── Global ──", "likes tabs", "fallback global") {
		t.Fatalf("all = %v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".opentmd", "local", ".gitignore")); err != nil {
		t.Fatalf("local memory should be gitignored: %v", err)
	}

	prompt := a.SystemPromptPreview()
	for _, want := range []string{"=== MEMORY ===", "[Project: " + filepath.Base(dir) + "]", "- dev box", "- likes tabs"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}

	if _, err := a.Forget("global", "  "); err == nil {
		t.Fatal("empty keyword accepted")
	}
	if got, err := a.Forget("global", "TABS"); err != nil || !eq(got, "likes tabs") {
		t.Fatalf("forget global: %v %v", got, err)
	}
	if got, err := a.Forget("project", "go"); err != nil || !eq(got, "uses go 1.22") {
		t.Fatalf("forget project: %v %v", got, err)
	}
	if got, err := a.Forget("local", "dev"); err != nil || !eq(got, "dev box") {
		t.Fatalf("forget local: %v %v", got, err)
	}
	if got := a.MemoryList("all"); !eq(got, "── Global ──", "fallback global") {
		t.Fatalf("after forget = %v", got)
	}
}

func TestBuildSystemPromptOrderingAndSkips(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	out := buildSystemPrompt(promptInputs{
		WorkDir:  dir,
		Mode:     ModeAsk,
		Language: "en",
		Rules:    "RULES_BLOCK",
		Specs:    "SPECS_BLOCK",
		Agents:   "AGENTS_BLOCK",
	}, []PromptFragment{
		{Name: "b-extra", Priority: 60, Render: func() string { return "B_EXTRA" }},
		{Name: "a-extra", Priority: 60, Render: func() string { return "A_EXTRA" }},
		{Name: "nil-render", Priority: 5},
		{Name: "blank", Priority: 1, Render: func() string { return "  \n " }},
		{Name: "tail", Priority: 1000, Render: func() string { return "\nTAIL_BLOCK\n" }},
	})
	if !strings.HasPrefix(out, "You are OpenTMD") {
		t.Fatalf("base prompt should come first:\n%.80s", out)
	}
	if !strings.HasSuffix(out, "TAIL_BLOCK") {
		t.Fatalf("highest priority fragment should be last and trimmed:\n...%s", out[len(out)-40:])
	}
	if strings.Contains(out, "\n\n\n") {
		t.Fatal("blank fragments must not leave empty sections")
	}
	order := []string{"Working directory: " + dir, "Mode: ASK", "Reply in English.", "A_EXTRA", "B_EXTRA", "RULES_BLOCK", "SPECS_BLOCK", "AGENTS_BLOCK", "TAIL_BLOCK"}
	last := -1
	for _, marker := range order {
		idx := strings.Index(out, marker)
		if idx <= last {
			t.Fatalf("%q out of order (idx %d, prev %d)", marker, idx, last)
		}
		last = idx
	}
}

func TestModeAndLanguagePrompts(t *testing.T) {
	modes := map[string]string{
		ModePlan:  "Mode: PLAN (read-only)",
		ModeAsk:   "Mode: ASK (answer only)",
		ModeAuto:  "Mode: AUTO",
		ModeEdits: "",
		"":        "",
	}
	for mode, prefix := range modes {
		got := modePrompt(mode)
		if (prefix == "" && got != "") || !strings.HasPrefix(got, prefix) {
			t.Errorf("modePrompt(%q) = %q", mode, got)
		}
	}
	langs := map[string]string{"en": "Reply in English.", "zh": "用中文回复。", "": "", "fr": ""}
	for lang, want := range langs {
		if got := languagePrompt(lang); got != want {
			t.Errorf("languagePrompt(%q) = %q", lang, got)
		}
	}
}

func TestDescribeTool(t *testing.T) {
	long := strings.Repeat("a", 100)
	cmd70 := `{"command":"` + strings.Repeat("x", 60) + `"}`
	tests := []struct {
		name, args, want string
	}{
		{"read_file", ` {"path":"a.go"} `, `▸ Reading read_file({"path":"a.go"})`},
		{"glob", `{}`, `▸ Reading glob({})`},
		{"search_replace", `{}`, `▸ Editing search_replace({})`},
		{"bash", `{"command":"go test"}`, `▸ Running {"command":"go test"}`},
		{"run_shell", cmd70, "▸ Running " + cmd70[:60] + "..."},
		{"custom_tool", "x", "▸ custom_tool(x)"},
		{"read_file", long, "▸ Reading read_file(" + long[:80] + "...)"},
	}
	for _, tc := range tests {
		if got := describeTool(tc.name, tc.args); got != tc.want {
			t.Errorf("describeTool(%s, %q) = %q, want %q", tc.name, tc.args, got, tc.want)
		}
	}
	if truncateArg("abc", 3) != "abc" || truncateArg("abcd", 3) != "abc..." {
		t.Fatal("truncateArg boundary")
	}
}

func TestContextWindowByModel(t *testing.T) {
	cases := map[string]int{
		"gemini-2.5-pro":  1_000_000,
		"Claude-Sonnet-4": 200_000,
		"gpt-4.1-mini":    1_000_000,
		"qwen-long":       1_000_000,
		"qwen-max":        128_000,
		"kimi-k2":         128_000,
		"glm-4.6":         128_000,
		"deepseek-chat":   128_000,
		"llama-3-70b":     32_000,
		"mistral-large":   32_000,
		"gpt-4o":          128_000,
	}
	for model, want := range cases {
		if got := contextWindow(model); got != want {
			t.Errorf("contextWindow(%q) = %d, want %d", model, got, want)
		}
	}
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1.0k", 1540: "1.5k", 128000: "128.0k"} {
		if got := fmtTok(n); got != want {
			t.Errorf("fmtTok(%d) = %q, want %q", n, got, want)
		}
	}
	if estimateTokens("") != 0 || estimateTokens("abc") != 1 || estimateTokens("ab你好") != 3 {
		t.Fatal("estimateTokens mixed input")
	}
}

func TestContextReport(t *testing.T) {
	a, _ := newLoopAgent(t, &turnProvider{})
	empty := a.ContextReport()
	if !strings.Contains(empty, "0 / 128.0k tokens") || !strings.Contains(empty, "消息数: 0") || strings.Contains(empty, "⚠") {
		t.Fatalf("empty report:\n%s", empty)
	}

	a.cfg.Default.Model = "llama-3-8b"
	if err := a.session.AddMessage(llm.RoleUser, strings.Repeat("a", 100_000)); err != nil {
		t.Fatal(err)
	}
	if err := a.session.AddMessage(llm.RoleAssistant, "你好"); err != nil {
		t.Fatal(err)
	}
	r := a.ContextReport()
	for _, want := range []string{
		"25.0k / 32.0k tokens（78.1%）",
		"模型 llama-3-8b",
		"[" + strings.Repeat("█", 15) + strings.Repeat("░", 5) + "]",
		"消息数: 2",
		"user: 25.0k",
		"assistant: 2",
		"⚠ 接近上限，建议 /compact",
	} {
		if !strings.Contains(r, want) {
			t.Fatalf("report missing %q:\n%s", want, r)
		}
	}
	if strings.Contains(r, "tool:") {
		t.Fatal("roles without messages should be omitted")
	}
}

func TestToolCallPreview(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "(no arguments)"},
		{"   ", "(no arguments)"},
		{"not json", "not json"},
		{`{"b":1,"a":[true]}`, "{\n  \"a\": [\n    true\n  ],\n  \"b\": 1\n}"},
	}
	for _, tc := range cases {
		if got := ToolCallPreview(tc.in); got != tc.want {
			t.Errorf("ToolCallPreview(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUsageAndSessionLifecycle(t *testing.T) {
	if (&Agent{}).Usage() != (UsageStats{}) {
		t.Fatal("nil usage should read as zero")
	}
	a, dir := newLoopAgent(t, &turnProvider{})
	a.usage.Add(llm.Usage{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3})
	a.usage.Add(llm.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2})
	if a.Usage() != (UsageStats{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5}) {
		t.Fatalf("usage = %+v", a.Usage())
	}
	snap := a.Usage()
	a.usage.Add(llm.Usage{TotalTokens: 10})
	if snap.TotalTokens != 5 {
		t.Fatal("Usage() must return a snapshot")
	}

	if a.WorkDir() != dir || a.Config() != a.cfg || a.Session() != a.session || a.AutoApprove() {
		t.Fatal("accessors mismatch")
	}

	if err := a.RenameSession("  "); err == nil {
		t.Fatal("blank title accepted")
	}
	if err := a.RenameSession("My work"); err != nil || a.session.Current().Title != "My work" {
		t.Fatalf("rename: %v", err)
	}
	if err := a.session.AddMessage(llm.RoleUser, "hello"); err != nil {
		t.Fatal(err)
	}

	before := a.session.Current().ID
	if err := a.ForkSession(); err != nil {
		t.Fatal(err)
	}
	fork := a.session.Current()
	if fork.ID == before || fork.Title != "My work (fork)" || len(fork.Messages) != 1 {
		t.Fatalf("fork = %+v", fork)
	}

	if err := a.NewSession(); err != nil || a.session.Current().ID == fork.ID || len(a.session.Current().Messages) != 0 {
		t.Fatalf("new session: %v", err)
	}

	if err := a.ClearSession(); err != nil {
		t.Fatal(err)
	}
	if a.Usage() != (UsageStats{}) {
		t.Fatal("ClearSession should reset usage")
	}
	if err := a.LoadSession("not-a-uuid"); err == nil {
		t.Fatal("invalid session id accepted")
	}
}

func TestSetWorkDirRejectsBadTargets(t *testing.T) {
	a, dir := newLoopAgent(t, &turnProvider{})
	if err := a.SetWorkDir(filepath.Join(dir, "missing")); err == nil || !strings.Contains(err.Error(), "work dir") {
		t.Fatalf("missing dir err = %v", err)
	}
	mustWrite(t, filepath.Join(dir, "file.txt"), "x")
	if err := a.SetWorkDir("file.txt"); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("file err = %v", err)
	}
	if a.WorkDir() != dir {
		t.Fatal("work dir must be unchanged after a rejected switch")
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestFilePatch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	a, dir := newLoopAgent(t, &turnProvider{})
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ctx := context.Background()

	if _, err := a.FilePatch(ctx, "  "); err == nil || !strings.Contains(err.Error(), "path is required") {
		t.Fatalf("blank path err = %v", err)
	}
	mustWrite(t, filepath.Join(dir, "tracked.txt"), "hello\n")
	if _, err := a.FilePatch(ctx, "tracked.txt"); err == nil || !strings.Contains(err.Error(), "git diff:") {
		t.Fatalf("outside repo err = %v", err)
	}

	runGit(t, dir, "init", "-q")
	out, err := a.FilePatch(ctx, "tracked.txt")
	if err != nil || out != "no uncommitted changes for tracked.txt" {
		t.Fatalf("untracked: %q %v", out, err)
	}

	runGit(t, dir, "add", "tracked.txt")
	out, err = a.FilePatch(ctx, filepath.Join(dir, "tracked.txt"))
	if err != nil || !strings.Contains(out, "+hello") || !strings.Contains(out, "tracked.txt") {
		t.Fatalf("staged diff: %q %v", out, err)
	}

	mustWrite(t, filepath.Join(dir, "tracked.txt"), "hello\nchanged\n")
	out, err = a.FilePatch(ctx, "tracked.txt")
	if err != nil || !strings.Contains(out, "+changed") || strings.Contains(out, "+hello") {
		t.Fatalf("working tree diff should win over staged: %q %v", out, err)
	}
}
