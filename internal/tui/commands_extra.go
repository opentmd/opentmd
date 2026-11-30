package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/opentmd/opentmd-cli/internal/bookmark"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/daemon"
	"github.com/opentmd/opentmd-cli/internal/fileio"
	"github.com/opentmd/opentmd-cli/internal/mcp"
	"github.com/opentmd/opentmd-cli/internal/migrate"
	"github.com/opentmd/opentmd-cli/internal/pathutil"
	"github.com/opentmd/opentmd-cli/internal/plugin"
	"github.com/opentmd/opentmd-cli/internal/project"
	"github.com/opentmd/opentmd-cli/internal/schedule"
	"github.com/opentmd/opentmd-cli/internal/shell"
	"github.com/opentmd/opentmd-cli/internal/spec"
	"github.com/opentmd/opentmd-cli/internal/trust"
	"github.com/opentmd/opentmd-cli/internal/upgrade"
	"github.com/opentmd/opentmd-cli/internal/version"
	"github.com/opentmd/opentmd-cli/internal/worktree"
)

// noticeMsg carries asynchronous command output back into the transcript.
type noticeMsg struct{ text string }

const (
	maxViewBytes = 200 << 10
	maxViewLines = 2000
)

// handleExtraSlash dispatches the secondary command set. It reports whether the
// command was recognised.
func (m *Model) handleExtraSlash(cmd string, args []string, raw string) (bool, tea.Model, tea.Cmd) {
	switch cmd {
	case "/init":
		force := len(args) > 0 && args[0] == "--force"
		if path, err := project.Init(m.agent.WorkDir(), force); err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem("✓ 已生成 " + path + "（草稿，请补充；下一轮对话起生效）")
		}
		m.refreshViewport()

	case "/whoami":
		m.appendSystem(m.agent.Identity())
		m.refreshViewport()

	case "/mode":
		if len(args) == 0 {
			m.appendSystem(fmt.Sprintf("当前模式: %s\n%s\n\n用法: /mode plan|ask|edits|auto", m.agent.Mode(), m.agent.ModeSummary()))
		} else if err := m.agent.SetMode(args[0]); err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem(fmt.Sprintf("✓ 模式: %s\n%s", m.agent.Mode(), m.agent.ModeSummary()))
		}
		m.refreshViewport()

	case "/theme":
		m.handleTheme(args)

	case "/transcript", "/save":
		m.handleExportCommand(args)
		m.refreshViewport()

	case "/raw":
		m.handleRaw()

	case "/read":
		m.handleRead(args)

	case "/view":
		m.handleView(args)

	case "/paste":
		return true, m, m.handlePaste(args)

	case "/showinject":
		m.appendSystem("系统提示（本轮实际注入）:\n\n" + m.agent.SystemPromptPreview())
		m.refreshViewport()

	case "/errors":
		m.handleErrors(args)

	case "/followup":
		m.handleFollowup(args)

	case "/cancel-all":
		m.handleCancelAll()

	case "/guide":
		m.appendSystem(usageGuide())
		m.refreshViewport()

	case "/welcome":
		m.appendSystem(welcomeText(m.agent.WorkDir(), m.agent.Mode()))
		m.refreshViewport()

	case "/onboarding", "/setup":
		m.appendSystem(m.onboardingReport())
		m.refreshViewport()

	case "/language":
		m.handleLanguage(args)

	case "/reasoning":
		model, cmd := m.handleSlash("/effort " + strings.Join(args, " "))
		return true, model, cmd

	case "/autonomy":
		model, cmd := m.handleSlash("/auto-run " + strings.Join(args, " "))
		return true, model, cmd

	case "/worktree":
		m.handleWorktree(args)

	case "/upgrade":
		return true, m, m.runUpgrade(args)

	case "/logout":
		msg, err := m.agent.Logout()
		if err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem("✓ " + msg)
		}
		m.refreshViewport()

	case "/toolbox":
		m.handleToolbox(args)

	case "/patch":
		m.handlePatch(args)

	case "/proxy":
		m.handleProxy(args)

	case "/openrouter":
		m.handleOpenRouter(args)

	case "/spec":
		m.handleSpec(args)

	case "/import":
		m.handleImport(args)

	case "/schedule":
		m.handleSchedule(args)

	case "/team":
		return true, m, m.handleTeam(args)

	case "/plugin":
		m.handlePlugin(args)

	case "/webui":
		m.handleWebUI(args)

	case "/browser":
		m.handleBrowser(args)

	case "/cd":
		if !m.handleCdBookmark(args) {
			return false, m, nil
		}

	case "/look":
		m.handleLook(args)

	case "/findings":
		m.appendSystem(m.agent.FindingsSummary())
		m.refreshViewport()

	case "/recall":
		return true, m, m.handleRecall(args)

	case "/architecture":
		return true, m, m.handleArchitecture(args)

	case "/context":
		if len(args) > 0 && (args[0] == "prompt" || args[0] == "persona") {
			m.appendSystem("当前系统提示全文:\n\n" + m.agent.SystemPromptPreview())
			m.refreshViewport()
			return true, m, nil
		}
		return false, m, nil

	default:
		return false, m, nil
	}
	return true, m, nil
}

// handleRecall searches earlier sessions for a keyword.
func (m *Model) handleRecall(args []string) tea.Cmd {
	query := strings.TrimSpace(strings.Join(args, " "))
	if query == "" {
		return func() tea.Msg {
			return noticeMsg{text: "用法: /recall <关键词> — 在历史会话中检索"}
		}
	}
	sessions, err := m.agent.ListSessions()
	if err != nil {
		return func() tea.Msg { return noticeMsg{text: "✗ " + err.Error()} }
	}
	q := strings.ToLower(query)
	var sb strings.Builder
	hits := 0
	for _, sess := range sessions {
		for _, msg := range sess.Messages {
			idx := strings.Index(strings.ToLower(msg.Content), q)
			if idx < 0 {
				continue
			}
			start := idx - 50
			if start < 0 {
				start = 0
			}
			end := idx + len(query) + 50
			if end > len(msg.Content) {
				end = len(msg.Content)
			}
			short := sess.ID
			if len(short) > 8 {
				short = short[:8]
			}
			fmt.Fprintf(&sb, "[%s] %s (%s): …%s…\n", short, sess.Title, msg.Role,
				strings.ReplaceAll(msg.Content[start:end], "\n", " "))
			hits++
			if hits >= 15 {
				break
			}
		}
		if hits >= 15 {
			break
		}
	}
	text := strings.TrimRight(sb.String(), "\n")
	if text == "" {
		text = fmt.Sprintf("未在 %d 个历史会话中找到 %q", len(sessions), query)
	}
	return func() tea.Msg { return noticeMsg{text: text} }
}

// handleArchitecture prints a repository overview.
func (m *Model) handleArchitecture(args []string) tea.Cmd {
	depth := 2
	if len(args) > 0 {
		if n, err := strconv.Atoi(args[0]); err == nil && n > 0 {
			depth = n
		}
	}
	return func() tea.Msg {
		return noticeMsg{text: m.agent.RepoArchitecture(depth)}
	}
}

func (m *Model) handleTheme(args []string) {
	if len(args) == 0 {
		m.appendSystem(fmt.Sprintf("当前主题: %s\n可用主题: dark, light\n用法: /theme dark|light", m.theme.Name))
		m.refreshViewport()
		return
	}
	name := strings.ToLower(args[0])
	if name != "dark" && name != "light" {
		m.appendSystem("✗ 未知主题: " + name + "（可用: dark, light）")
		m.refreshViewport()
		return
	}
	m.theme = loadTheme(name)
	m.styles = m.theme.styles()
	applyInputStyles(&m.input, m.theme)
	m.agent.Config().TUI.Theme = name
	if err := config.Save(m.agent.Config()); err != nil {
		m.appendSystem("✓ 已切换主题 " + name + "（保存配置失败: " + err.Error() + "）")
	} else {
		m.appendSystem("✓ 已切换主题 " + name + "（已写入 config.toml）")
	}
	m.refreshViewport()
}

func (m *Model) handleRaw() {
	sess := m.agent.Session().Current()
	if sess == nil || len(sess.Messages) == 0 {
		m.appendSystem("当前会话为空")
		m.refreshViewport()
		return
	}
	data, err := json.MarshalIndent(sess.Messages, "", "  ")
	if err != nil {
		m.appendSystem("✗ 序列化失败: " + err.Error())
		m.refreshViewport()
		return
	}
	const limit = 64 << 10
	text := string(data)
	if len(text) > limit {
		text = text[:limit] + "\n… (截断)"
	}
	m.appendSystem(fmt.Sprintf("原始消息（%s，%d 条）:\n%s", sess.ID, len(sess.Messages), text))
	m.refreshViewport()
}

func (m *Model) handleRead(args []string) {
	if len(args) == 0 {
		m.appendSystem("用法: /read <path>")
		m.refreshViewport()
		return
	}
	path, err := pathutil.Resolve(m.agent.WorkDir(), args[0])
	if err != nil {
		m.appendSystem("✗ " + err.Error())
		m.refreshViewport()
		return
	}
	content, err := fileio.Read(path, fileio.DefaultMaxBytes)
	if err != nil {
		m.appendSystem("✗ 读取失败: " + err.Error())
		m.refreshViewport()
		return
	}
	m.appendSystem(fmt.Sprintf("📄 %s\n\n%s", collapseHome(path), content))
	m.refreshViewport()
}

func (m *Model) handleView(args []string) {
	if len(args) == 0 {
		m.appendSystem(m.docsIndex())
		m.refreshViewport()
		return
	}
	path, err := pathutil.Resolve(m.agent.WorkDir(), args[0])
	if err != nil {
		m.appendSystem("✗ " + err.Error())
		m.refreshViewport()
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		m.appendSystem("✗ 读取失败: " + err.Error())
		m.refreshViewport()
		return
	}
	if len(data) > maxViewBytes {
		data = data[:maxViewBytes]
	}
	lines := strings.Split(string(data), "\n")
	truncated := ""
	if len(lines) > maxViewLines {
		lines = lines[:maxViewLines]
		truncated = fmt.Sprintf("\n… (超过 %d 行，已截断)", maxViewLines)
	}
	m.appendSystem(fmt.Sprintf("📖 %s\n\n%s%s", collapseHome(path), strings.Join(lines, "\n"), truncated))
	m.refreshViewport()
}

func (m *Model) docsIndex() string {
	root := m.agent.WorkDir()
	var docs []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "node_modules" || name == "vendor" || name == "dist" || name == "bin" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".md" && ext != ".mdx" && ext != ".txt" && ext != ".rst" {
			return nil
		}
		if rel, err := filepath.Rel(root, path); err == nil {
			docs = append(docs, filepath.ToSlash(rel))
		}
		if len(docs) >= 200 {
			return filepath.SkipAll
		}
		return nil
	})
	if len(docs) == 0 {
		return "没有找到文档文件；用法: /view <path>"
	}
	sort.Strings(docs)
	return fmt.Sprintf("文档（%d 个，/view <path> 查看）:\n  %s", len(docs), strings.Join(docs, "\n  "))
}

func (m *Model) handlePaste(args []string) tea.Cmd {
	if len(args) > 0 {
		path, err := pathutil.Resolve(m.agent.WorkDir(), args[0])
		if err != nil {
			m.appendSystem("✗ " + err.Error())
			m.refreshViewport()
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			m.appendSystem("✗ 读取失败: " + err.Error())
			m.refreshViewport()
			return nil
		}
		m.input.SetValue(string(data))
		m.refreshViewport()
		return nil
	}
	if clipboard.Unsupported {
		m.appendSystem("✗ 剪贴板不可用；请用 /paste <path> 从文件粘贴")
		m.refreshViewport()
		return nil
	}
	text, err := clipboard.ReadAll()
	if err != nil || strings.TrimSpace(text) == "" {
		m.appendSystem("✗ 剪贴板为空或不可读；请用 /paste <path> 从文件粘贴")
		m.refreshViewport()
		return nil
	}
	m.input.SetValue(text)
	m.refreshViewport()
	return nil
}

func (m *Model) handleErrors(args []string) {
	mode := "toggle"
	if len(args) > 0 {
		mode = strings.ToLower(args[0])
	}
	switch mode {
	case "show", "on":
		m.verbose = true
	case "hide", "off":
		m.verbose = false
	case "toggle":
		m.verbose = !m.verbose
	default:
		m.appendSystem("用法: /errors [show|hide|toggle]")
		m.refreshViewport()
		return
	}
	state := "隐藏"
	if m.verbose {
		state = "显示"
	}
	m.appendSystem("✓ 工具详情: " + state)
	m.refreshViewport()
}

func (m *Model) handleFollowup(args []string) {
	switch {
	case len(args) == 0 || args[0] == "show":
		if m.followup == "" {
			m.appendSystem("没有待发送的 followup。用法: /followup set <text>")
		} else {
			m.appendSystem("待发送 followup（本轮结束后自动发送）:\n" + m.followup)
		}
	case args[0] == "clear":
		m.followup = ""
		m.appendSystem("✓ 已清除 followup")
	case args[0] == "set":
		text := strings.TrimSpace(strings.Join(args[1:], " "))
		if text == "" {
			m.appendSystem("用法: /followup set <text>")
			break
		}
		m.followup = text
		m.appendSystem("✓ 本轮结束后将发送: " + text)
	default:
		m.followup = strings.TrimSpace(strings.Join(args, " "))
		m.appendSystem("✓ 本轮结束后将发送: " + m.followup)
	}
	m.refreshViewport()
}

func (m *Model) handleCancelAll() {
	if m.chatCancel != nil {
		m.chatCancel()
		m.chatCancel = nil
	}
	if m.auto.kind != autoNone {
		m.stopAuto("用户取消全部")
	}
	m.busy = false
	m.followup = ""
	m.appendSystem("✓ 已取消：当前输出、/goal、/loop 与待发送 followup")
	m.refreshViewport()
}

func (m *Model) handleLanguage(args []string) {
	if len(args) == 0 {
		current := m.agent.Language()
		if current == "" {
			current = "auto（跟随用户语言）"
		}
		m.appendSystem("当前回复语言: " + current + "\n用法: /language zh|en|auto")
		m.refreshViewport()
		return
	}
	if err := m.agent.SetLanguage(args[0]); err != nil {
		m.appendSystem("✗ " + err.Error())
	} else if m.agent.Language() == "" {
		m.appendSystem("✓ 回复语言: auto（跟随用户语言）")
	} else {
		m.appendSystem("✓ 回复语言: " + m.agent.Language() + "（已写入 config.toml）")
	}
	m.refreshViewport()
}

func (m *Model) handleWorktree(args []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := m.agent.WorkDir()
	if !worktree.Available(ctx, dir) {
		m.appendSystem("✗ 当前目录不在 git 仓库中（或 git 不可用）")
		m.refreshViewport()
		return
	}
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "list", "ls":
		list, err := worktree.List(ctx, dir)
		if err != nil {
			m.appendSystem("✗ " + err.Error())
			break
		}
		if len(list) == 0 {
			m.appendSystem("没有 worktree")
			break
		}
		var lines []string
		for _, w := range list {
			lines = append(lines, "  • "+w.Display())
		}
		m.appendSystem(fmt.Sprintf("Worktrees（%d）:\n%s", len(list), strings.Join(lines, "\n")))
	case "add":
		if len(args) < 2 {
			m.appendSystem("用法: /worktree add <path> [branch]")
			break
		}
		path := args[1]
		branch := ""
		if len(args) > 2 {
			branch = args[2]
		}
		if branch == "" {
			branch = filepath.Base(path)
		}
		if err := worktree.Add(ctx, dir, path, branch, true); err != nil {
			m.appendSystem("✗ " + err.Error())
			break
		}
		m.appendSystem(fmt.Sprintf("✓ 已创建 worktree %s（分支 %s）", path, branch))
	case "remove", "rm":
		if len(args) < 2 {
			m.appendSystem("用法: /worktree remove <path> [--force]")
			break
		}
		force := len(args) > 2 && (args[2] == "--force" || args[2] == "-f")
		if err := worktree.Remove(ctx, dir, args[1], force); err != nil {
			m.appendSystem("✗ " + err.Error())
			break
		}
		m.appendSystem("✓ 已移除 worktree " + args[1])
	case "prune":
		if err := worktree.Prune(ctx, dir); err != nil {
			m.appendSystem("✗ " + err.Error())
			break
		}
		m.appendSystem("✓ 已清理失效的 worktree 记录")
	default:
		m.appendSystem("用法: /worktree [list|add <path> [branch]|remove <path> [--force]|prune]")
	}
	m.refreshViewport()
}

func (m *Model) runUpgrade(args []string) tea.Cmd {
	check := len(args) > 0 && (args[0] == "check" || args[0] == "--check")
	m.appendSystem("正在检查更新…")
	m.refreshViewport()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		res, err := upgrade.Run(ctx, upgrade.Options{Current: version.Version}, check, false)
		if err != nil {
			return noticeMsg{text: "✗ 升级失败: " + err.Error()}
		}
		if res == nil {
			return noticeMsg{text: "已是最新版本"}
		}
		switch {
		case res.Updated:
			return noticeMsg{text: fmt.Sprintf("✓ 已升级 %s → %s，重启 opentmd 生效", res.Current, res.Latest)}
		case upgrade.Newer(res.Current, res.Latest):
			return noticeMsg{text: fmt.Sprintf("发现新版本 %s（当前 %s）。运行 /upgrade 安装。", res.Latest, res.Current)}
		default:
			return noticeMsg{text: fmt.Sprintf("已是最新版本（%s）", res.Current)}
		}
	}
}

func (m *Model) handleToolbox(args []string) {
	if len(args) == 0 || args[0] == "list" {
		m.appendSystem(m.agent.ToolboxSummary())
		m.refreshViewport()
		return
	}
	switch args[0] {
	case "off", "on":
		if len(args) < 2 {
			m.appendSystem("用法: /toolbox " + args[0] + " <pattern>（支持通配符，如 mcp__*）")
			m.refreshViewport()
			return
		}
		enabled := args[0] == "on"
		n, err := m.agent.SetToolEnabled(args[1], enabled)
		if err != nil {
			m.appendSystem("✗ " + err.Error())
		} else if enabled {
			m.appendSystem(fmt.Sprintf("✓ 已启用 %d 个工具（%s）", n, args[1]))
		} else {
			m.appendSystem(fmt.Sprintf("✓ 已禁用 %d 个工具（%s）", n, args[1]))
		}
	case "all":
		n, err := m.agent.SetToolEnabled("*", true)
		if err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem(fmt.Sprintf("✓ 已启用全部 %d 个工具", n))
		}
	default:
		m.appendSystem("用法: /toolbox [list|on <pattern>|off <pattern>|all]")
	}
	m.refreshViewport()
}

func (m *Model) handlePatch(args []string) {
	path := ""
	if len(args) > 0 {
		path = args[0]
	}
	if path == "" {
		m.handleDiff(nil)
		m.refreshViewport()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := m.agent.FilePatch(ctx, path)
	if err != nil {
		m.appendSystem("✗ " + err.Error())
	} else {
		m.appendSystem(out)
	}
	m.refreshViewport()
}

func (m *Model) handleProxy(args []string) {
	if len(args) == 0 || args[0] == "status" {
		current := os.Getenv("HTTPS_PROXY")
		if current == "" {
			current = os.Getenv("HTTP_PROXY")
		}
		stored := m.agent.Config().Network.Proxy
		if current == "" {
			current = "（未设置）"
		}
		if stored == "" {
			stored = "（未设置）"
		}
		m.appendSystem(fmt.Sprintf("HTTP 代理:\n  环境变量: %s\n  配置值:   %s\n用法: /proxy <url> | /proxy off", current, stored))
		m.refreshViewport()
		return
	}
	if args[0] == "off" || args[0] == "none" {
		os.Unsetenv("HTTP_PROXY")
		os.Unsetenv("HTTPS_PROXY")
		os.Unsetenv("http_proxy")
		os.Unsetenv("https_proxy")
		m.agent.Config().Network.Proxy = ""
		if err := config.Save(m.agent.Config()); err != nil {
			m.appendSystem("✗ 保存配置失败: " + err.Error())
		} else {
			m.appendSystem("✓ 已关闭代理（新进程生效）")
		}
		m.refreshViewport()
		return
	}
	url := args[0]
	if !strings.Contains(url, "://") {
		url = "http://" + url
	}
	os.Setenv("HTTP_PROXY", url)
	os.Setenv("HTTPS_PROXY", url)
	m.agent.Config().Network.Proxy = url
	if err := config.Save(m.agent.Config()); err != nil {
		m.appendSystem("✗ 保存配置失败: " + err.Error())
	} else {
		m.appendSystem("✓ 已设置代理 " + url + "（当前进程与新进程均生效）")
	}
	m.refreshViewport()
}

func (m *Model) handleOpenRouter(args []string) {
	cfg := m.agent.Config()
	pc := cfg.Providers["openrouter"]
	if pc.BaseURL == "" {
		pc.BaseURL = "https://openrouter.ai/api/v1"
	}
	if len(args) > 0 {
		pc.APIKey = strings.TrimSpace(args[0])
	}
	cfg.Providers["openrouter"] = pc
	cfg.Default.Provider = "openrouter"
	if cfg.Default.Model == "" || cfg.Default.Model == config.DefaultModel {
		cfg.Default.Model = "anthropic/claude-sonnet-4"
	}
	if err := config.Save(cfg); err != nil {
		m.appendSystem("✗ 保存配置失败: " + err.Error())
		m.refreshViewport()
		return
	}
	if pc.APIKey == "" {
		m.appendSystem("已切换到 OpenRouter（https://openrouter.ai/api/v1）。\n下一步: /openrouter <api_key> 或 /login 设置 API Key，然后 /reload。")
	} else {
		m.appendSystem("✓ 已配置 OpenRouter（模型 " + cfg.Default.Model + "）。运行 /reload 生效。")
	}
	m.refreshViewport()
}

func (m *Model) handleSpec(args []string) {
	if len(args) == 0 || args[0] == "list" {
		m.appendSystem("已固定的 Specs:\n" + m.agent.SpecSummary())
		m.refreshViewport()
		return
	}
	switch args[0] {
	case "pin":
		if len(args) < 2 {
			m.appendSystem("用法: /spec pin <path> [name]")
			break
		}
		name := ""
		if len(args) > 2 {
			name = args[2]
		}
		msg, err := m.agent.PinSpec(args[1], name)
		if err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem("✓ " + msg)
		}
	case "unpin":
		if len(args) < 2 {
			m.appendSystem("用法: /spec unpin <name>")
			break
		}
		if err := m.agent.UnpinSpec(args[1]); err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem("✓ 已取消固定 " + args[1])
		}
	case "show":
		if len(args) < 2 {
			m.appendSystem("用法: /spec show <name>")
			break
		}
		s, ok := spec.Get(m.agent.WorkDir(), args[1])
		if !ok {
			m.appendSystem("✗ 未找到 spec: " + args[1])
			break
		}
		m.appendSystem(fmt.Sprintf("spec %s（%s）:\n\n%s", s.Name, s.Path, s.Content))
	default:
		m.appendSystem("用法: /spec [list|pin <path> [name]|unpin <name>|show <name>]")
	}
	m.refreshViewport()
}

func (m *Model) handleImport(args []string) {
	workDir := m.agent.WorkDir()
	assets := migrate.Scan(workDir)
	if len(assets) == 0 {
		m.appendSystem("没有发现可导入的其它 agent 资产（CLAUDE.md / .claude/skills / .cursor/rules / .mcp.json 等）")
		m.refreshViewport()
		return
	}
	if len(args) == 0 || args[0] == "scan" {
		m.appendSystem("发现可导入资产（/import all 全部导入）:\n" + migrate.Summary(assets))
		m.refreshViewport()
		return
	}
	if args[0] != "all" {
		m.appendSystem("用法: /import [scan|all]")
		m.refreshViewport()
		return
	}
	written, err := migrate.Import(workDir, assets)
	msg := fmt.Sprintf("✓ 已导入 %d 个资产:\n%s", len(written), migrate.Summary(written))
	if err != nil {
		msg += "\n\n✗ " + err.Error()
	}
	m.appendSystem(msg)
	m.refreshViewport()
}

func (m *Model) handleSchedule(args []string) {
	if m.sched == nil {
		st, err := schedule.Load()
		if err != nil {
			m.appendSystem("✗ 读取定时任务失败: " + err.Error())
			m.refreshViewport()
			return
		}
		m.sched = st
	}
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "list", "ls":
		m.appendSystem("定时任务:\n" + m.sched.Summary())
	case "add":
		if len(args) < 3 {
			m.appendSystem("用法: /schedule add <every> <prompt>（every 如 30m、2h、15）")
			break
		}
		task, err := m.sched.Add(strings.Join(args[2:], " "), args[1], time.Now())
		if err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem(fmt.Sprintf("✓ 已添加定时任务 %s，每 %s 执行；下次 %s", task.ID, task.Every, task.Next.Format("15:04")))
		}
	case "remove", "rm":
		if len(args) < 2 {
			m.appendSystem("用法: /schedule remove <id|序号>")
			break
		}
		if err := m.sched.Remove(args[1]); err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem("✓ 已删除定时任务 " + args[1])
		}
	default:
		m.appendSystem("用法: /schedule [list|add <every> <prompt>|remove <id>]")
	}
	m.refreshViewport()
}

// pollSchedule fires at most one due task. It is called from the tick handler.
func (m *Model) pollSchedule() tea.Cmd {
	m.tickCount++
	if m.sched == nil || m.busy || m.tickCount%50 != 0 {
		return nil
	}
	due := m.sched.Due(time.Now())
	if len(due) == 0 {
		return nil
	}
	task := due[0]
	m.appendSystem(fmt.Sprintf("⏰ 定时任务 %s: %s", task.ID, task.Prompt))
	return m.sendPrompt(task.Prompt)
}

func (m *Model) handleTeam(args []string) tea.Cmd {
	if len(args) == 0 {
		m.appendSystem("Team 用法:\n  /team <prompt>              所有自定义 Agent 并行处理\n  /team @a,@b <prompt>       指定 Agent\n\n" + m.agentsSummary())
		m.refreshViewport()
		return nil
	}
	if m.busy {
		m.appendSystem("当前有任务在运行，请稍后再试")
		m.refreshViewport()
		return nil
	}
	var names []string
	rest := args
	if strings.HasPrefix(args[0], "@") {
		for _, name := range strings.Split(strings.TrimPrefix(args[0], "@"), ",") {
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
		}
		rest = args[1:]
	}
	prompt := strings.TrimSpace(strings.Join(rest, " "))
	if prompt == "" {
		m.appendSystem("用法: /team [@agent,...] <prompt>")
		m.refreshViewport()
		return nil
	}
	m.appendSystem("Team 已启动（并行子 Agent，完成后汇总）…")
	m.refreshViewport()
	ag := m.agent
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		out, _, err := ag.RunTeam(ctx, prompt, names, nil)
		if err != nil {
			if out == "" {
				return noticeMsg{text: "✗ team: " + err.Error()}
			}
			return noticeMsg{text: out + "\n\n✗ " + err.Error()}
		}
		return noticeMsg{text: out}
	}
}

func (m *Model) handlePlugin(args []string) {
	workDir := m.agent.WorkDir()
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "list", "ls":
		plugins := plugin.Load(workDir)
		if len(plugins) == 0 {
			m.appendSystem("没有安装插件。\n用法: /plugin install <path> [user|project]")
			break
		}
		var lines []string
		for _, p := range plugins {
			desc := p.Description
			if desc == "" {
				desc = "(无描述)"
			}
			lines = append(lines, fmt.Sprintf("  • %s %s — %s\n      %s", p.Name, p.Version, desc, collapseHome(p.Path)))
		}
		m.appendSystem(fmt.Sprintf("插件（%d）:\n%s", len(plugins), strings.Join(lines, "\n")))
	case "install", "add":
		if len(args) < 2 {
			m.appendSystem("用法: /plugin install <path> [user|project]")
			break
		}
		scope := "user"
		if len(args) > 2 {
			scope = args[2]
		}
		p, err := plugin.Install(workDir, args[1], scope)
		if err != nil {
			m.appendSystem("✗ " + err.Error())
			break
		}
		m.appendSystem(fmt.Sprintf("✓ 已安装插件 %s（%s）→ %s", p.Name, scope, collapseHome(p.Path)))
	case "remove", "uninstall", "rm":
		if len(args) < 2 {
			m.appendSystem("用法: /plugin remove <name>")
			break
		}
		if err := plugin.Remove(workDir, args[1]); err != nil {
			m.appendSystem("✗ " + err.Error())
			break
		}
		m.appendSystem("✓ 已移除插件 " + args[1])
	case "show":
		if len(args) < 2 {
			m.appendSystem("用法: /plugin show <name>")
			break
		}
		p, ok := plugin.Find(workDir, args[1])
		if !ok {
			m.appendSystem("✗ 未找到插件 " + args[1])
			break
		}
		m.appendSystem(fmt.Sprintf("插件 %s %s\n%s\n路径: %s\nskills: %s\nagents: %s\nrules: %s",
			p.Name, p.Version, p.Description, collapseHome(p.Path),
			collapseHome(p.SkillsDir), collapseHome(p.AgentsDir), collapseHome(p.RulesDir)))
	default:
		m.appendSystem("用法: /plugin [list|show <name>|install <path> [user|project]|remove <name>]")
	}
	m.refreshViewport()
}

func (m *Model) handleWebUI(args []string) {
	if len(args) > 0 && (args[0] == "off" || args[0] == "stop") {
		if m.webSrv == nil {
			m.appendSystem("WebUI 未运行")
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = m.webSrv.Shutdown(ctx)
			cancel()
			m.webSrv = nil
			m.webURL = ""
			m.appendSystem("✓ 已停止 WebUI")
		}
		m.refreshViewport()
		return
	}
	if m.webSrv != nil {
		m.appendSystem("WebUI 已在运行: " + m.webURL)
		m.refreshViewport()
		return
	}
	port := daemon.DefaultPort
	if len(args) > 0 {
		if p := strings.TrimSpace(args[0]); p != "" {
			var parsed int
			if _, err := fmt.Sscanf(p, "%d", &parsed); err == nil && parsed > 0 {
				port = parsed
			} else {
				m.appendSystem("✗ 端口无效: " + p)
				m.refreshViewport()
				return
			}
		}
	}
	srv := daemon.New(m.agent.Config(), port)
	srv.SetWorkDir(m.agent.WorkDir())
	go func() { _ = srv.ListenAndServe() }()
	m.webSrv = srv
	m.webURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	m.appendSystem(fmt.Sprintf("✓ WebUI/HTTP API 已启动: %s\n  浏览器打开: /browser   （聊天 + 审批弹窗）\n  API: POST /chat（SSE）、GET /health、GET /sessions\n  停止: /webui off", m.webURL))
	m.refreshViewport()
}

func (m *Model) handleBrowser(args []string) {
	target := ""
	if len(args) > 0 {
		target = args[0]
	}
	if target == "" {
		if m.webURL != "" {
			target = m.webURL
		} else {
			m.appendSystem("用法: /browser <url|path>（/webui 启动后可直接 /browser 打开）")
			m.refreshViewport()
			return
		}
	}
	if !strings.Contains(target, "://") {
		if abs, err := pathutil.Resolve(m.agent.WorkDir(), target); err == nil {
			if _, statErr := os.Stat(abs); statErr == nil {
				target = "file://" + abs
			}
		}
	}
	opener := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		opener = "open"
	case "windows":
		opener = "rundll32"
	}
	var cmd *exec.Cmd
	if opener == "rundll32" {
		cmd = exec.Command(opener, "url.dll,FileProtocolHandler", target)
	} else {
		cmd = exec.Command(opener, target)
	}
	if err := cmd.Start(); err != nil {
		m.appendSystem("✗ 无法打开浏览器: " + err.Error())
	} else {
		m.appendSystem("✓ 已在浏览器打开 " + target)
	}
	m.refreshViewport()
}

func (m *Model) onboardingReport() string {
	cfg := m.agent.Config()
	workDir := m.agent.WorkDir()
	var sb strings.Builder
	sb.WriteString("Onboarding 检查清单:\n")

	check := func(ok bool, label, hint string) {
		mark := "✓"
		if !ok {
			mark = "✗"
		}
		sb.WriteString(fmt.Sprintf("  [%s] %s", mark, label))
		if !ok && hint != "" {
			sb.WriteString(" — " + hint)
		}
		sb.WriteString("\n")
	}

	pc := cfg.Providers[cfg.Default.Provider]
	check(pc.APIKey != "" || cfg.Default.Provider == "ollama", "Provider 已配置（"+cfg.Default.Provider+" / "+cfg.Default.Model+"）", "运行 /login 或 /provider")
	trusted, _ := trust.IsTrusted(workDir)
	check(trusted || m.trustOpts.Skip || m.trustOpts.AutoTrust, "工作目录已信任", "重启并选择信任，或使用 --trust")
	_, projErr := os.Stat(filepath.Join(workDir, ".opentmd"))
	check(projErr == nil, "项目已初始化 .opentmd/", "运行任意修改命令或 opentmd config init")
	check(len(m.agent.ListSkills()) > 0, "已加载 Skills", "在 .opentmd/skills/<name>/SKILL.md 定义，或 /import 从其它工具导入")
	check(len(m.agent.ListAgents()) > 0, "已加载自定义 Agents", "在 .opentmd/agents/<name>.md 定义，或 /import")
	mcpCfg, _ := mcp.LoadConfig(workDir)
	check(len(mcpCfg.MCPServers)+len(mcpCfg.Servers) > 0, "已配置 MCP 服务器", "在 .opentmd/mcp.json 添加，或 /import")
	check(len(cfg.Quality.Commands) > 0, "质量检查命令", "在 config.toml 的 [quality] commands 添加，/quality 可自动探测")
	sb.WriteString("\n下一步建议: /mode edits → 直接描述任务；/plan 先做方案；/help 查看全部命令。")
	return sb.String()
}

func welcomeText(workDir, mode string) string {
	return fmt.Sprintf(`OpenTMD %s — 终端 AI 编码助手
工作目录: %s
模式: %s

快速开始:
  • 直接输入任务（可 @ 补全文件路径）
  • /plan 只读探索 → /build 切回编辑
  • /help 查看全部命令，/keys 查看快捷键
  • /onboarding 检查环境配置`, appVersion(), workDir, mode)
}

func usageGuide() string {
	return strings.Join([]string{
		"OpenTMD 使用指南:",
		"",
		"1. 配置模型: /provider 向导，或 /login 输入 API Key；/model 切换模型",
		"2. 描述任务: 直接输入；@ 补全文件；/read /view 查看文件与文档",
		"3. 控制自主性: /plan（只读方案）、/mode ask（只问答）、/mode auto（免确认）、/auto-run",
		"4. 长任务: /goal <目标> 自主多轮；/loop 定时循环；/stop 或 /cancel-all 停止",
		"5. 质量: /diff /review /quality /patch <file>；/undo /rewind 回滚",
		"6. 上下文: /context /compact /showinject /todo /memory /remember",
		"7. 扩展: /skills /agents /rules /mcp /plugin /import /spec /team",
		"8. 自动化: /schedule add 30m <prompt>；/worktree 并行分支；/webui 启动 HTTP API",
		"9. 维护: /status /whoami /config /reload /lsp /hooks /errors /transcript /save",
	}, "\n")
}

// loadBookmarks lazily opens ~/.opentmd/bookmarks.json.
func (m *Model) loadBookmarks() *bookmark.Store {
	if m.bookmarks != nil {
		return m.bookmarks
	}
	dir, err := config.Dir()
	if err != nil {
		m.bookmarks = &bookmark.Store{Named: map[string]string{}}
		return m.bookmarks
	}
	st, err := bookmark.Load(bookmark.Path(dir))
	if err != nil {
		st = &bookmark.Store{Path: bookmark.Path(dir), Named: map[string]string{}}
	}
	m.bookmarks = st
	return st
}

// resolveBookmark maps a bookmark name to its directory.
func (m *Model) resolveBookmark(name string) (string, bool) {
	return m.loadBookmarks().Resolve(name)
}

// rememberDir records a visited working directory.
func (m *Model) rememberDir(dir string) {
	st := m.loadBookmarks()
	st.Remember(dir)
	_ = st.Save()
}

// handleCdBookmark implements /cd pin|unpin|list and reports whether it handled
// the command.
func (m *Model) handleCdBookmark(args []string) bool {
	if len(args) == 0 {
		return false
	}
	st := m.loadBookmarks()
	switch args[0] {
	case "pin":
		name := ""
		if len(args) > 1 {
			name = args[1]
		}
		dir := m.agent.WorkDir()
		if len(args) > 1 {
			if resolved, ok := st.Resolve(args[1]); ok {
				dir = resolved
			}
		}
		got, err := st.Pin(dir, name)
		if err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem(fmt.Sprintf("✓ 已固定书签 %s → %s", got, collapseHome(dir)))
		}
		m.refreshViewport()
		return true
	case "unpin":
		if len(args) < 2 {
			m.appendSystem("用法: /cd unpin <name>")
			m.refreshViewport()
			return true
		}
		if err := st.Unpin(args[1]); err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem("✓ 已删除书签 " + args[1])
		}
		m.refreshViewport()
		return true
	case "list", "ls":
		m.appendSystem(st.Summary())
		m.refreshViewport()
		return true
	}
	return false
}

// handleLook switches to another session by id or index (hidden /look).
func (m *Model) handleLook(args []string) {
	if len(args) == 0 {
		m.appendSystem("用法: /look <session-id|序号>（/session list 查看）")
		m.refreshViewport()
		return
	}
	target := args[0]
	if n, err := strconv.Atoi(target); err == nil {
		list, err := m.agent.ListSessions()
		if err != nil {
			m.appendSystem("✗ " + err.Error())
			m.refreshViewport()
			return
		}
		if n < 1 || n > len(list) {
			m.appendSystem(fmt.Sprintf("序号需在 1..%d 之间", len(list)))
			m.refreshViewport()
			return
		}
		target = list[n-1].ID
	}
	if err := m.agent.LoadSession(target); err != nil {
		m.appendSystem("✗ " + err.Error())
		m.refreshViewport()
		return
	}
	m.loadSessionMessages()
	m.appendSystem("✓ 已切换到 session " + target)
	m.refreshViewport()
}

// handleShellBang runs "!cmd" locally without involving the model.
func (m *Model) handleShellBang(command string) tea.Cmd {
	if strings.TrimSpace(command) == "" {
		m.appendSystem("用法: !<shell 命令>（在本机执行，不进入模型上下文）")
		m.refreshViewport()
		return nil
	}
	workDir := m.agent.WorkDir()
	m.appendMsg("user", "!"+command)
	m.appendMsg("tool", "$ "+command)
	m.refreshViewport()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), shell.DefaultTimeout)
		defer cancel()
		res, err := shell.Run(ctx, command, workDir, shell.DefaultTimeout, shell.DefaultMaxOutput)
		if err != nil {
			return noticeMsg{text: "✗ " + err.Error()}
		}
		out := strings.TrimRight(res.Stdout, "\n")
		if strings.TrimSpace(res.Stderr) != "" {
			if out != "" {
				out += "\n"
			}
			out += strings.TrimRight(res.Stderr, "\n")
		}
		if out == "" {
			out = fmt.Sprintf("(无输出，退出码 %d)", res.ExitCode)
		}
		if res.TimedOut {
			out = fmt.Sprintf("%s\n(命令超时 %s，已终止)", out, res.Timeout)
		} else if res.ExitCode != 0 {
			out = fmt.Sprintf("%s\n(退出码 %d)", out, res.ExitCode)
		}
		return noticeMsg{text: out}
	}
}

// expandSkillPrefix rewrites "$name args" / "¥name args" into /skills when the
// skill exists.
func (m *Model) expandSkillPrefix(input string) (string, bool) {
	if !strings.HasPrefix(input, "$") && !strings.HasPrefix(input, "¥") {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(input, "$"), "¥"))
	if rest == "" {
		return "", false
	}
	name := strings.Fields(rest)[0]
	for _, sk := range m.agent.ListSkills() {
		if strings.EqualFold(sk, name) {
			return "/skills " + rest, true
		}
	}
	return "", false
}
