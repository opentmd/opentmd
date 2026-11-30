package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/opentmd/opentmd-cli/internal/agent"
	"github.com/opentmd/opentmd-cli/internal/bookmark"
	"github.com/opentmd/opentmd-cli/internal/command"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/daemon"
	"github.com/opentmd/opentmd-cli/internal/filehistory"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/lsp"
	"github.com/opentmd/opentmd-cli/internal/permission"
	"github.com/opentmd/opentmd-cli/internal/pricing"
	"github.com/opentmd/opentmd-cli/internal/quality"
	"github.com/opentmd/opentmd-cli/internal/schedule"
	"github.com/opentmd/opentmd-cli/internal/tool"
	"github.com/opentmd/opentmd-cli/internal/trust"
)

type chunkMsg struct {
	content string
}

type statusMsg struct {
	text string
}

type qualityMsg struct{ text string }

type doneMsg struct {
	err     error
	content string
	stop    agent.StopReason
}

type compactDoneMsg struct {
	text string
	err  error
}

type approvalMsg struct {
	req permission.Request
}

// approvalResponse correlates a key press with the request it answers, so a
// stale decision cannot approve a later tool call.
type approvalResponse struct {
	id       string
	decision permission.Decision
}

type tickMsg struct{}

type lspConnectMsg struct {
	ev lsp.ConnectEvent
}

type Model struct {
	agent        *agent.Agent
	customCmds   customCmdCache
	program      *tea.Program
	viewport     viewport.Model
	input        textarea.Model
	messages     []displayMsg
	width        int
	height       int
	ready        bool
	busy         bool
	followOutput bool
	chatCancel   context.CancelFunc
	spinnerFrame int

	theme  Theme
	styles themeStyles

	approvalCh      chan approvalResponse
	approvalPending *permission.Request
	approvalShowMsg string

	// askCh / askReq back the ask_user tool's modal. The channel is buffered so
	// answering never blocks the update loop.
	askCh  chan string
	askReq tool.AskRequest

	trustPending  bool
	trustWorkDir  string
	trustSelected int
	trustShowMsg  string
	trustOpts     trust.Options

	slashSelected  int
	slashScroll    int
	slashLastQuery string

	mentionSelected  int
	mentionScroll    int
	mentionLastQuery string
	fileIndex        *fileIndex

	bgSessions []bgSession

	modalKind       modalKind
	modalItems      []pickerItem
	modalSelected   int
	modalTextBuf    string
	modalTextAction string
	modalTextTarget string
	modalTextHint   string
	modalTextMask   bool
	loginPreset     string
	loginAPIKey     string

	inputHistory   *inputHistory
	historyIndex   int
	historyDraft   string
	lastCtrlC      time.Time
	lastQuality    string
	messageAnchors []messageAnchor
	verbose        bool
	autoRun        bool
	auto           autoState
	// mouseCapture: true = wheel scrolling (terminal selection blocked);
	// false = selection mode, the terminal handles mouse drag/copy natively.
	mouseCapture bool

	// followup is a queued prompt sent right after the current turn ends
	// (/followup).
	followup string
	// sched is the lazily loaded scheduled-prompt store (/schedule).
	sched *schedule.Store
	// webSrv/webURL track the embedded web UI started by /webui.
	webSrv *daemon.Server
	webURL string
	// tickCount counts 120ms ticks so periodic work can run less often.
	tickCount int
	// bookmarks stores named working directories for /cd.
	bookmarks *bookmark.Store
}

func applyInputStyles(ta *textarea.Model, theme Theme) {
	is := theme.inputStyles()
	ta.FocusedStyle.Prompt = is.focused.prompt
	ta.FocusedStyle.Text = is.focused.text
	ta.FocusedStyle.Placeholder = is.focused.placeholder
	ta.FocusedStyle.CursorLine = is.focused.cursorLine
	ta.BlurredStyle.Prompt = is.blurred.prompt
	ta.BlurredStyle.Text = is.blurred.text
	ta.BlurredStyle.Placeholder = is.blurred.placeholder
}

func New(ag *agent.Agent, opts trust.Options) Model {
	theme := loadTheme(ag.Config().TUI.Theme)
	styles := theme.styles()

	ta := textarea.New()
	ta.Placeholder = "描述任务" + sym.Ellipsis + "  (/help  /provider  /login)"
	ta.Focus()
	ta.CharLimit = 4096
	ta.SetWidth(60)
	ta.SetHeight(1)
	ta.ShowLineNumbers = false
	ta.Prompt = sym.Prompt
	applyInputStyles(&ta, theme)

	vp := viewport.New(80, 20)
	vp.Style = styles.viewport
	vp.MouseWheelEnabled = true
	vp.SetContent("")

	m := Model{
		agent:        ag,
		viewport:     vp,
		input:        ta,
		followOutput: true,
		theme:        theme,
		styles:       styles,
		trustOpts:    opts,
		mouseCapture: mouseCaptureDefault(),
	}
	m.initTrust(opts)
	if h, err := loadInputHistory(); err == nil {
		m.inputHistory = h
	}
	m.loadSessionMessages()
	return m
}

func (m *Model) loadSessionMessages() {
	m.messages = nil
	sess := m.agent.Session().Current()
	if sess == nil {
		m.refreshViewport()
		return
	}
	for _, msg := range sess.Messages {
		switch msg.Role {
		case llm.RoleUser:
			m.appendMsg("user", msg.Content)
		case llm.RoleAssistant:
			m.appendMsg("assistant", msg.Content)
		}
	}
	m.refreshViewport()
}

// rewindList summarizes the most recent turns for /rewind. max <= 0 lists all.
func (m *Model) rewindList(max int) ([]string, int) {
	sess := m.agent.Session().Current()
	if sess == nil {
		return nil, 0
	}
	type turnPreview struct{ user, assistant string }
	var turns []turnPreview
	for _, msg := range sess.Messages {
		switch msg.Role {
		case llm.RoleUser:
			// Compaction summaries are user-role for provider compatibility
			// but are not real turns.
			if msg.Summary || strings.HasPrefix(strings.TrimSpace(msg.Content), "[Previous conversation summary]") {
				continue
			}
			turns = append(turns, turnPreview{user: msg.Content})
		case llm.RoleAssistant:
			if len(turns) > 0 && turns[len(turns)-1].assistant == "" {
				turns[len(turns)-1].assistant = msg.Content
			}
		}
	}
	total := len(turns)
	start := 0
	if max > 0 && total > max {
		start = total - max
	}
	var lines []string
	for i := total - 1; i >= start; i-- {
		line := fmt.Sprintf("  倒数第 %d 轮: %s", total-i, oneLine(turns[i].user, 60))
		if a := oneLine(turns[i].assistant, 40); a != "" {
			line += " → " + a
		}
		lines = append(lines, line)
	}
	return lines, total
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(textarea.Blink, m.tick())
}

func (m *Model) tick() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		m.adjustLayout()
		m.refreshViewport()
		return m, nil

	case tickMsg:
		if m.busy {
			m.spinnerFrame++
			m.refreshViewport()
		}
		if schedCmd := m.pollSchedule(); schedCmd != nil {
			return m, tea.Batch(m.tick(), schedCmd)
		}
		return m, m.tick()

	case noticeMsg:
		m.appendSystem(msg.text)
		m.refreshViewport()
		return m, nil

	case chunkMsg:
		if idx := m.lastAssistantIdx(); idx >= 0 {
			m.messages[idx].text += msg.content
		}
		m.followOutput = true
		m.refreshViewport()
		return m, nil

	case statusMsg:
		if n := len(m.messages); n > 0 && m.messages[n-1].kind == "tool" {
			m.messages[n-1].text += "\n" + msg.text
		} else {
			m.appendMsg("tool", msg.text)
		}
		m.followOutput = true
		m.refreshViewport()
		return m, nil

	case qualityMsg:
		m.lastQuality = msg.text
		m.appendSystem(msg.text)
		m.refreshViewport()
		return m, nil

	case approvalMsg:
		m.showApproval(msg.req)
		return m, nil

	case askMsg:
		m.openAsk(msg.req)
		return m, nil

	case doneMsg:
		m.busy = false
		m.chatCancel = nil
		if msg.err != nil && msg.err != context.Canceled {
			prefix := "✗ 错误: "
			if msg.stop == agent.StopReasonMaxIterations {
				prefix = "✗ 已达回合上限: "
			}
			m.appendSystem(prefix + msg.err.Error())
		} else if msg.content != "" {
			m.setAssistantContent(msg.content)
		}
		cmd := m.afterChat(msg)
		m.refreshViewport()
		return m, cmd

	case loopTickMsg:
		return m, m.handleLoopTick(msg)

	case compactDoneMsg:
		m.busy = false
		m.chatCancel = nil
		if msg.err != nil && msg.err != context.Canceled {
			m.appendSystem("✗ 压缩失败: " + msg.err.Error())
		} else if msg.text != "" {
			m.loadSessionMessages()
			m.appendSystem(msg.text)
		}
		m.refreshViewport()
		return m, nil

	case lspConnectMsg:
		if msg.ev.Started {
			m.appendSystem(fmt.Sprintf("✓ LSP %s started (.%s)", msg.ev.Command, msg.ev.Ext))
		} else if msg.ev.Error != "" {
			m.appendSystem(fmt.Sprintf("× LSP %s failed (.%s): %s", msg.ev.Command, msg.ev.Ext, msg.ev.Error))
		}
		m.refreshViewport()
		return m, nil

	case tea.QuitMsg:
		return m, tea.Quit

	case tea.MouseMsg:
		if m.handleViewportScroll(msg) {
			return m, nil
		}

	case tea.KeyMsg:
		// Ctrl+C is handled before any modal/prompt so it can never be swallowed.
		if isQuitKey(msg) {
			return m.handleQuitKey()
		}
		if m.trustPending {
			if m.handleTrustKey(msg.String()) {
				return m, nil
			}
		}
		if m.approvalPending != nil {
			if m.handleApprovalKey(msg.String()) {
				return m, nil
			}
		}
		if m.handleModalKey(msg) {
			m.refreshViewport()
			return m, nil
		}
		if isClearInputKey(msg) && !m.modalActive() {
			return m.handleEscKey()
		}
		if msg.Type == tea.KeyCtrlD {
			if model, cmd := m.handleCtrlD(); cmd != nil {
				return model, cmd
			}
		}
		if msg.Type == tea.KeyCtrlL {
			m.clearScreen()
			return m, nil
		}
		if msg.Type == tea.KeyCtrlO {
			m.verbose = !m.verbose
			m.refreshViewport()
			return m, nil
		}
		if msg.Type == tea.KeyCtrlY {
			m.handleCopyCommand(nil)
			m.refreshViewport()
			return m, nil
		}
		if msg.Type == tea.KeyF2 {
			cmd := m.toggleMouseCapture()
			m.refreshViewport()
			return m, cmd
		}
		if msg.Type == tea.KeyCtrlJ && !m.busy && !m.modalActive() {
			return m, m.insertNewline()
		}
		if msg.Type == tea.KeyEnd || msg.Type == tea.KeyCtrlG {
			m.viewport.GotoBottom()
			m.followOutput = true
			m.refreshViewport()
			return m, nil
		}
		if !m.busy {
			if handled, model, cmd := m.handleMentionMenuKey(msg); handled {
				return model, cmd
			}
			if handled, model, cmd := m.handleSlashMenuKey(msg); handled {
				return model, cmd
			}
		}
		if m.handleNavigationKey(msg) {
			m.refreshViewport()
			return m, nil
		}
		if m.handleHistoryKey(msg.Type) {
			return m, nil
		}
		// Ctrl+U clears a non-empty input line (as /keys advertises); on an
		// empty line it falls through to half-page scrolling.
		if msg.Type == tea.KeyCtrlU && m.input.Value() != "" {
			m.input.Reset()
			m.historyIndex = -1
			return m, nil
		}
		if m.handleViewportScroll(msg) {
			m.refreshViewport()
			return m, nil
		}
		switch msg.Type {
		case tea.KeyEnter:
			if m.shouldInsertNewline(msg) {
				return m, m.insertNewline()
			}
			return m.submitInput()
		}
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	prevLines := m.slashMenuLineCount() + m.mentionMenuLineCount()
	m.syncSlashMenu()
	m.syncMentionMenu()
	newLines := m.slashMenuLineCount() + m.mentionMenuLineCount()
	if newLines != prevLines {
		m.adjustLayout()
	}
	return m, cmd
}

func (m Model) View() string {
	if m.trustPending {
		return sym.Normalize(m.renderTrustScreen())
	}
	if m.modalActive() {
		return sym.Normalize(m.renderModalScreen())
	}
	if !m.ready {
		return sym.Normalize(m.styles.subtitle.Render("\n  初始化 OpenTMD" + sym.Ellipsis + "\n"))
	}

	parts := []string{m.viewport.View(), m.buildInputArea()}
	if footer := m.buildFooter(); footer != "" {
		parts = append(parts, footer)
	}
	return sym.Normalize(lipgloss.JoinVertical(lipgloss.Left, parts...))
}

func (m *Model) clearScreen() {
	m.messages = nil
	m.followOutput = true
	m.viewport.GotoTop()
	m.refreshViewport()
}

func (m *Model) adjustLayout() {
	if m.width == 0 || m.height == 0 {
		return
	}
	slashLines := m.slashMenuLineCount()
	mentionLines := m.mentionMenuLineCount()
	menuLines := slashLines
	if mentionLines > menuLines {
		menuLines = mentionLines
	}
	inputLines := 4 + menuLines
	vpHeight := m.height - inputLines
	if vpHeight < 8 {
		vpHeight = 8
	}
	m.viewport.Width = m.width
	m.viewport.Height = vpHeight
	m.input.SetWidth(m.width - 8)
}

func (m *Model) refreshViewport() {
	offset := m.viewport.YOffset
	atBottom := m.viewport.AtBottom()
	width := m.contentWidth()
	m.rebuildMessageAnchors(width)
	m.viewport.SetContent(m.renderMessages(width))
	if m.followOutput || atBottom {
		m.viewport.GotoBottom()
	} else {
		m.viewport.YOffset = offset
		if m.viewport.PastBottom() {
			m.viewport.GotoBottom()
		}
	}
}

func (m *Model) handleViewportScroll(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if (m.slashMenuVisible() || m.mentionMenuVisible()) && (msg.Type == tea.KeyUp || msg.Type == tea.KeyDown) {
			return false
		}
		if msg.Type == tea.KeyUp || msg.Type == tea.KeyDown {
			return false
		}
		if !isScrollKey(msg) {
			return false
		}
	case tea.MouseMsg:
		if msg.Action != tea.MouseActionPress {
			return false
		}
		if msg.Button != tea.MouseButtonWheelUp && msg.Button != tea.MouseButtonWheelDown {
			return false
		}
	default:
		return false
	}

	m.viewport, _ = m.viewport.Update(msg)
	m.followOutput = m.viewport.AtBottom()
	return true
}

func isScrollKey(msg tea.KeyMsg) bool {
	switch msg.Type {
	case tea.KeyUp, tea.KeyDown, tea.KeyPgUp, tea.KeyPgDown, tea.KeyHome, tea.KeyEnd:
		return true
	case tea.KeyCtrlU, tea.KeyCtrlD:
		return true
	}
	return false
}

func isQuitKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyCtrlC
}

func isClearInputKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyEsc
}

func (m *Model) handleSlash(input string) (tea.Model, tea.Cmd) {
	parts := strings.Fields(input)
	cmd := parts[0]
	if alias, ok := slashAliases[cmd]; ok {
		cmd = alias
		parts[0] = alias
	}
	if handled, model, extraCmd := m.handleExtraSlash(cmd, parts[1:], input); handled {
		return model, extraCmd
	}

	switch cmd {
	case "/tools":
		m.appendSystem("工具:\n  • " + strings.Join(m.agent.ToolSummaries(), "\n  • "))
		m.refreshViewport()
		return m, nil

	case "/output":
		out := m.agent.LastToolOutput()
		if out == "" {
			out = "还没有工具/shell 输出"
		}
		m.appendSystem(out)
		m.refreshViewport()
		return m, nil

	case "/context":
		m.appendSystem(m.agent.ContextReport())
		m.refreshViewport()
		return m, nil

	case "/hooks":
		if h := m.agent.HookSummary(); len(h) > 0 {
			m.appendSystem("Hooks:\n  • " + strings.Join(h, "\n  • "))
		} else {
			m.appendSystem("未配置 Hooks（~/.opentmd/hooks.json 或 .opentmd/hooks.json）")
		}
		m.refreshViewport()
		return m, nil

	case "/effort", "/think":
		level := strings.Join(parts[1:], " ")
		if cmd == "/think" && level == "" {
			level = "high"
		}
		if level == "" {
			cur := m.agent.Effort()
			if cur == "" {
				cur = "默认"
			}
			m.appendSystem("推理强度: " + cur + "（/effort low|medium|high|off）")
		} else if err := m.agent.SetEffort(level); err != nil {
			m.appendSystem("✗ " + err.Error())
		} else {
			m.appendSystem("✓ 推理强度已设为 " + level + "（仅本次运行有效；模型不支持时可能被服务端拒绝，用 off 恢复）")
		}
		m.refreshViewport()
		return m, nil

	case "/rename":
		if err := m.agent.RenameSession(strings.Join(parts[1:], " ")); err != nil {
			m.appendSystem("✗ " + err.Error() + "（用法 /rename <标题>）")
		} else {
			m.appendSystem("✓ 会话已重命名")
		}
		m.refreshViewport()
		return m, nil

	case "/fork":
		if err := m.agent.ForkSession(); err != nil {
			m.appendSystem("✗ 分叉失败: " + err.Error())
		} else {
			m.appendSystem("✓ 已从当前对话分叉出新会话（原会话保留，可用 /resume 返回）")
		}
		m.refreshViewport()
		return m, nil

	case "/quality":
		if len(parts) > 1 && parts[1] == "status" {
			if m.lastQuality == "" {
				m.appendSystem("还没有运行过 /quality")
			} else {
				m.appendSystem(m.lastQuality)
			}
			m.refreshViewport()
			return m, nil
		}
		cmds := m.agent.Config().Quality.Commands
		if len(cmds) == 0 {
			cmds = quality.Detect(m.agent.WorkDir())
		}
		m.appendSystem("▶ 运行质量检查: " + strings.Join(cmds, " && "))
		m.refreshViewport()
		dir := m.agent.WorkDir()
		return m, func() tea.Msg {
			return qualityMsg{text: quality.Format(quality.Run(context.Background(), dir, cmds))}
		}

	case "/todo":
		m.appendSystem(m.agent.TodoSummary())
		m.refreshViewport()
		return m, nil

	case "/stop":
		if m.auto.kind == autoNone {
			m.appendSystem("当前没有运行中的 /goal 或 /loop")
		} else {
			m.stopAuto("用户停止")
		}
		m.refreshViewport()
		return m, nil

	case "/help":
		m.appendSystem(strings.Join([]string{
			"可用命令:",
			"  /help              显示帮助",
			"  /clear             清屏（保留对话上下文）",
			"  /session           开始新会话（清除对话）",
			"  /resume            恢复历史 session",
			"  /session list      列出历史 session",
			"  /session <id>      切换到指定 session",
			"  /provider          Provider 管理向导（API Key / Base URL）",
			"  /login             配置 Provider 与 API Key",
			"  /cost              显示 token 用量与估算费用",
			"  /plan              切换到只读探索模式",
			"  /build             切换到可执行构建模式",
			"  /undo              撤销上一轮文件修改",
			"  /rewind [n]        回退最近 n 轮（对话 + 文件）；不带参数查看可回退轮次",
			"  /auto-run          切换自动执行（on/off/status）",
			"  /bg                后台 session 管理",
			"  /cd <dir>          切换工作目录",
			"  /status            当前 provider / 目录 / session / LSP",
			"  /config            配置文件路径与摘要",
			"  /reload            重新加载 config.toml",
			"  /lsp               显示 LSP 语言服务器状态",
			"  /lsp reload        重启 LSP 客户端",
			"  /skills [name] [args]  列出 Skills；带名称则展开该 Skill 并发送",
			"  /agents            列出自定义 Agents（task 工具 agent=<name> 调用）",
			"  /rules [name]      列出已加载的 Rules；带名称显示全文",
			"  /commands          列出自定义斜杠命令（.opentmd/commands/*.md，/<name> [参数] 展开并发送）",
			"  /mcp               显示 MCP 服务器状态",
			"  /mcp reload        重连 MCP",
			"  /copy              复制最近 AI 回复（无回复时复制最后一条输出）",
			"  /copy all          复制完整会话",
			"  /export [file]     导出会话到文件",
			"  /mouse [on|off]    切换鼠标模式：默认 off=选择模式（右键/拖拽复制粘贴），on=滚轮滚动；F2 同",
			"  /keys              显示快捷键",
			"  /resume            恢复历史 session",
			"  /remember <text>   记忆一条事实（全局）",
			"  /remember project <text>  记忆一条项目相关事实",
			"  /remember local <text>    记忆一条本机事实（.opentmd/local，不提交）",
			"  /forget <keyword>  删除匹配的记忆",
			"  /forget local <keyword>    删除本机记忆中匹配项",
			"  /memory            查看所有记忆",
			"  /compact [focus]   压缩对话历史（LLM 摘要）",
			"  /diff [staged|ref] 查看 git 改动",
			"  /review [staged|ref] 审查当前改动（只读）",
			"  /goal <text>       设定目标，自主多轮执行直到达成（/goal clear 停止）",
			"  /loop [10s-24h] <prompt|/cmd>  定时/自驱循环（/loop stop 停止）",
			"  /tools             列出可用工具",
			"  /todo              查看任务清单",
			"  /quality [status]  运行质量检查（[quality] commands，默认按项目自动检测）",
			"  /effort [low|medium|high|off]  设置推理强度；/think 等同 high",
			"  /rename <title>    重命名当前会话；/fork 分叉当前会话",
			"  /hooks             列出已加载的 Hooks",
			"  /context           查看上下文窗口占用（估算）",
			"  /output            显示最近一次工具/shell 的完整输出（/copy output 复制）",
			"  /stop              停止 /goal 或 /loop",
			"  /new               同 /session；/usage 同 /cost",
			"",
			"进阶命令:",
			"  /mode [plan|ask|edits|auto]  查看/切换工作模式",
			"  /whoami            当前 provider / 模型 / 身份摘要",
			"  /theme [dark|light] 切换主题（写入 config.toml）",
			"  /language [zh|en|auto] 设置回复语言",
			"  /reasoning [level] 同 /effort；/autonomy 同 /auto-run",
			"  /showinject        显示本轮注入的系统提示（含 memory/skills/rules/specs）",
			"  /raw               查看当前会话的原始消息 JSON",
			"  /read <path>       在对话中显示文件内容",
			"  /view [path]       浏览项目文档 / 查看文件",
			"  /paste [path]      把剪贴板（或文件）内容填入输入框",
			"  /transcript [file] 导出完整会话记录（Markdown）",
			"  /errors [show|hide|toggle] 切换工具详情显示",
			"  /followup set <text>  本轮结束后自动发送下一句",
			"  /cancel-all        取消输出、/goal、/loop 与 followup",
			"  /guide             使用指南；/welcome 欢迎信息；/onboarding 环境检查",
			"  /toolbox [list|on|off|all]  按名字启用/禁用工具（支持 mcp__* 通配）",
			"  /patch [path]      查看工作区 diff（同 /diff，可按文件）",
			"  /spec [list|pin|unpin|show] 固定 Spec 文档注入系统提示",
			"  /import [scan|all] 从 CLAUDE.md/.claude/.cursor/.mcp.json 导入资产",
			"  /plugin [list|show|install|remove] 插件管理（skills/agents/rules）",
			"  /team [@agent,...] <prompt> 多个子 Agent 并行处理后汇总",
			"  /schedule [list|add|remove] 定时任务（/schedule add 30m <prompt>）",
			"  /worktree [list|add|remove|prune] git worktree 管理",
			"  /init [--force]    生成 OPENTMD.md 项目指令草稿",
			"  /webui [port|off]  启动内置 HTTP/Web UI；/browser [url|path] 打开浏览器",
			"  /proxy [url|off]   设置 HTTP 代理；/openrouter [api_key] 一键切换 OpenRouter",
			"  /upgrade [check]   检查/安装新版本；/logout 清除已保存的 API Key",
			"  /findings          列出 report_finding 收集的审查发现",
			"  /recall <关键词>   在历史会话中检索",
			"  /architecture [n]  仓库结构概览（语言、清单、入口）",
			"  /quit              退出",
			"  /exit              同 /quit",
			"",
			"输入 @ 可补全项目文件路径",
			"",
			"快捷键:",
			"  Enter          发送",
			"  Ctrl+J / Alt+Enter  换行",
			"  Tab            斜杠命令补全",
			"  Esc            取消输出 / 清空输入",
			"  Ctrl+O         切换工具详情显示",
			"  Ctrl+L         清屏（保留对话）",
			"  Ctrl+G / End   滚到最新",
			"  F2             切换选择模式（默认，右键/拖拽复制粘贴）/ 滚轮模式",
			"  Ctrl+C         取消；连按两次退出",
			"",
			"提示: 默认选择模式，可用鼠标右键或拖拽复制粘贴；F2 切换滚轮滚动；Ctrl+Y 或 /copy 复制最近 AI 输出，/copy output 复制最近 shell 输出；内容同时写入 ~/.opentmd/last-copy.txt",
			"",
			"权限:  y/Y 允许  a/A 会话允许  n/N 拒绝",
		}, "\n"))
		m.refreshViewport()
		return m, nil

	case "/clear":
		m.clearScreen()
		m.refreshViewport()
		return m, nil

	case "/cost":
		u := m.agent.Usage()
		cfg := m.agent.Config()
		cost := pricing.EstimateCost(cfg.Default.Provider, cfg.Default.Model, u.PromptTokens, u.CompletionTokens)
		m.appendSystem(strings.Join([]string{
			"Token 用量（当前 session）:",
			fmt.Sprintf("  输入:   %d", u.PromptTokens),
			fmt.Sprintf("  输出:   %d", u.CompletionTokens),
			fmt.Sprintf("  合计:   %d", u.TotalTokens),
			fmt.Sprintf("  估算:   %s", pricing.FormatCost(cost)),
		}, "\n"))
		m.refreshViewport()
		return m, nil

	case "/undo":
		paths, err := m.agent.UndoLastTurn()
		if err != nil {
			m.appendSystem("✗ 撤销失败: " + err.Error())
		} else {
			var rel []string
			for _, p := range paths {
				rel = append(rel, filehistory.RelDisplay(m.agent.WorkDir(), p))
			}
			m.appendSystem("✓ 已恢复 " + fmt.Sprintf("%d", len(rel)) + " 个文件:\n  • " + strings.Join(rel, "\n  • "))
		}
		m.refreshViewport()
		return m, nil

	case "/rewind":
		if m.busy {
			m.appendSystem("当前有任务在运行；先 Esc 取消或等待完成后再回退")
			m.refreshViewport()
			return m, nil
		}
		if len(parts) < 2 || parts[1] == "list" {
			lines, total := m.rewindList(5)
			if total == 0 {
				m.appendSystem("当前会话没有可回退的轮次")
			} else {
				m.appendSystem(fmt.Sprintf("可回退轮次（共 %d 轮；/rewind <n> 回退最近 n 轮，同时恢复文件）:\n%s", total, strings.Join(lines, "\n")))
			}
			m.refreshViewport()
			return m, nil
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil || n < 1 {
			m.appendSystem("用法: /rewind [n]（n 为回退最近 n 轮）；/rewind 查看可回退轮次")
			m.refreshViewport()
			return m, nil
		}
		files, removed, err := m.agent.RewindTurns(n)
		if err != nil {
			m.appendSystem("✗ 回退失败: " + err.Error())
			m.refreshViewport()
			return m, nil
		}
		m.loadSessionMessages()
		lines := []string{fmt.Sprintf("✓ 已回退 %d 轮（移除 %d 条消息）", n, len(removed))}
		if len(files) == 0 {
			lines = append(lines, "该范围内没有需要恢复的文件改动")
		} else {
			var rel []string
			for _, p := range files {
				rel = append(rel, filehistory.RelDisplay(m.agent.WorkDir(), p))
			}
			lines = append(lines, fmt.Sprintf("已恢复 %d 个文件:\n  • %s", len(rel), strings.Join(rel, "\n  • ")))
		}
		m.appendSystem(strings.Join(lines, "\n"))
		m.refreshViewport()
		return m, nil

	case "/plan":
		m.agent.SetPlanMode(true)
		m.appendSystem("✓ 已切换到 /plan：只读探索模式（禁用写文件、bash、MCP）")
		m.refreshViewport()
		return m, nil

	case "/build":
		m.agent.SetPlanMode(false)
		m.appendSystem("✓ 已切换到 /build：可执行构建模式")
		m.refreshViewport()
		return m, nil

	case "/login":
		m.openLoginWizard()
		m.refreshViewport()
		return m, nil

	case "/auto-run":
		m.handleAutoRun(parts[1:])
		m.refreshViewport()
		return m, nil

	case "/bg":
		m.handleBgCommand(parts[1:])
		m.refreshViewport()
		return m, nil

	case "/keys":
		m.appendSystem(keybindingsHelp())
		m.refreshViewport()
		return m, nil

	case "/resume":
		m.openSessionPicker()
		m.refreshViewport()
		return m, nil

	case "/quit":
		return m, tea.Quit

	case "/session":
		if len(parts) == 1 {
			if err := m.agent.NewSession(); err != nil {
				m.appendSystem("✗ 新建 session 失败: " + err.Error())
			} else {
				m.messages = nil
				m.agent.ResetUsage()
				m.bgSessions = nil
				m.appendSystem("✓ 已开始新会话")
			}
			m.refreshViewport()
			return m, nil
		}
		return m.handleSessionCommand(parts[1:])

	case "/model":
		m.openModelPicker()
		m.refreshViewport()
		return m, nil

	case "/provider":
		m.openProviderWizard()
		m.refreshViewport()
		return m, nil

	case "/cd":
		if len(parts) < 2 {
			m.appendSystem("用法: /cd <目录|书签>\n  /cd pin [name]     固定当前目录为书签\n  /cd unpin <name>   删除书签\n  /cd list           列出书签与最近目录")
			m.refreshViewport()
			return m, nil
		}
		if m.handleCdBookmark(parts[1:]) {
			return m, nil
		}
		dir := parts[1]
		if resolved, ok := m.resolveBookmark(dir); ok {
			dir = resolved
		}
		if err := m.agent.SetWorkDir(dir); err != nil {
			m.appendSystem("✗ 切换目录失败: " + err.Error())
		} else {
			m.appendSystem("✓ 工作目录: " + m.agent.WorkDir())
			m.requireTrustForDir(m.agent.WorkDir())
			m.invalidateFileIndex()
			m.rememberDir(m.agent.WorkDir())
		}
		m.refreshViewport()
		return m, nil

	case "/reload":
		cfg, err := config.Load()
		if err != nil {
			m.appendSystem("✗ 加载配置失败: " + err.Error())
		} else if err := m.agent.Reload(cfg); err != nil {
			m.appendSystem("✗ 重载失败: " + err.Error())
		} else {
			m.theme = loadTheme(cfg.TUI.Theme)
			m.styles = m.theme.styles()
			m.viewport.Style = m.styles.viewport
			applyInputStyles(&m.input, m.theme)
			m.appendSystem(fmt.Sprintf("✓ 已重载: %s / %s", cfg.Default.Provider, cfg.Default.Model))
		}
		m.refreshViewport()
		return m, nil

	case "/status":
		sess := m.agent.Session().Current()
		cfg := m.agent.Config()
		msgCount := 0
		sessID := "(none)"
		title := ""
		if sess != nil {
			sessID = sess.ID
			title = sess.Title
			msgCount = len(sess.Messages)
		}
		lines := []string{
			fmt.Sprintf("Provider: %s / %s", cfg.Default.Provider, cfg.Default.Model),
			fmt.Sprintf("Workdir:  %s", m.agent.WorkDir()),
			fmt.Sprintf("Session:  %s (%d 条消息)", sessID, msgCount),
		}
		if cfg.Sandbox.Enabled {
			lines = append(lines, fmt.Sprintf("Sandbox:  已启用 (%s, 网络%s)", sandboxModeOrDefault(cfg.Sandbox.Mode), map[bool]string{true: "开", false: "关"}[cfg.Sandbox.Network]))
		}
		if m.agent.PlanMode() {
			lines = append(lines, "Mode:     plan (read-only)")
		} else {
			lines = append(lines, "Mode:     build (execution enabled)")
		}
		if title != "" {
			lines = append(lines, fmt.Sprintf("Title:    %s", title))
		}
		lines = append(lines, m.agent.LSPStatus())
		if m.autoRun {
			lines = append(lines, "Auto-run: 开启（常规工具自动执行）")
		}
		m.appendSystem(strings.Join(lines, "\n"))
		m.refreshViewport()
		return m, nil

	case "/config":
		path, err := config.Path()
		if err != nil {
			m.appendSystem("✗ 配置路径: " + err.Error())
		} else {
			cfg := m.agent.Config()
			m.appendSystem(strings.Join([]string{
				fmt.Sprintf("Config: %s", path),
				fmt.Sprintf("  provider: %s", cfg.Default.Provider),
				fmt.Sprintf("  model:    %s", cfg.Default.Model),
				fmt.Sprintf("  theme:    %s", cfg.TUI.Theme),
				fmt.Sprintf("  stream:   %v", cfg.TUI.Stream),
				fmt.Sprintf("  persist:  %v", cfg.Session.Persist),
				fmt.Sprintf("  lsp:      enabled=%v auto_detect=%v settle_ms=%d",
					cfg.LSP.Enabled, cfg.LSP.AutoDetect, cfg.LSP.DiagnosticsSettleDelayMs),
			}, "\n"))
		}
		m.refreshViewport()
		return m, nil

	case "/lsp":
		if len(parts) >= 2 && parts[1] == "reload" {
			m.agent.ReloadLSP()
			m.appendSystem("✓ LSP 已重启")
		} else {
			m.appendSystem(m.agent.LSPStatus())
		}
		m.refreshViewport()
		return m, nil

	case "/skills":
		if len(parts) >= 2 {
			_, rest := cutField(input)
			_, args := cutField(rest)
			prompt, err := m.agent.ExpandSkill(parts[1], args)
			if err != nil {
				m.appendSystem("✗ " + err.Error())
				m.refreshViewport()
				return m, nil
			}
			return m, m.sendPrompt(prompt)
		}
		names := m.agent.ListSkills()
		if len(names) == 0 {
			m.appendSystem("未找到 Skills")
		} else {
			m.appendSystem("Skills:\n  • " + strings.Join(names, "\n  • "))
		}
		m.refreshViewport()
		return m, nil

	case "/agents":
		m.appendSystem(m.agentsSummary())
		m.refreshViewport()
		return m, nil

	case "/commands":
		m.appendSystem(m.commandsSummary())
		m.refreshViewport()
		return m, nil

	case "/rules":
		m.appendSystem(m.rulesSummary(parts[1:]))
		m.refreshViewport()
		return m, nil

	case "/mcp":
		if len(parts) >= 2 && parts[1] == "reload" {
			if err := m.agent.ReloadMCP(context.Background()); err != nil {
				m.appendSystem("✗ MCP 重载失败: " + err.Error())
			} else {
				m.appendSystem("✓ MCP 已重载")
			}
		} else {
			m.appendSystem(m.agent.MCPStatus(context.Background()).Text)
		}
		m.refreshViewport()
		return m, nil

	case "/copy":
		m.handleCopyCommand(parts[1:])
		m.refreshViewport()
		return m, nil

	case "/export":
		m.handleExportCommand(parts[1:])
		m.refreshViewport()
		return m, nil

	case "/mouse", "/select":
		cmd := m.handleMouseCommand(parts[1:])
		m.refreshViewport()
		return m, cmd

	case "/exit":
		return m, tea.Quit

	case "/remember":
		m.handleRemember(parts[1:])
		m.refreshViewport()
		return m, nil

	case "/forget":
		m.handleForget(parts[1:])
		m.refreshViewport()
		return m, nil

	case "/memory":
		m.handleMemory()
		m.refreshViewport()
		return m, nil

	case "/diff":
		m.handleDiff(parts[1:])
		m.refreshViewport()
		return m, nil

	case "/review":
		return m.handleReview(parts[1:])

	case "/goal":
		return m.handleGoal(parts[1:])

	case "/loop":
		return m.handleLoop(parts[1:])

	case "/compact":
		focus := strings.TrimSpace(strings.Join(parts[1:], " "))
		if m.chatCancel != nil {
			m.chatCancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		m.chatCancel = cancel
		m.busy = true
		m.appendSystem("正在压缩对话历史…")
		m.refreshViewport()
		return m, m.runCompact(ctx, focus)

	default:
		if c, ok := command.Find(m.customCommands(), cmd); ok {
			_, args := cutField(input)
			return m, m.sendPrompt(c.Expand(args))
		}
		m.appendSystem("未知命令: " + cmd + "，输入 /help 查看帮助")
		m.refreshViewport()
		return m, nil
	}
}

func (m *Model) handleSessionCommand(args []string) (tea.Model, tea.Cmd) {
	if len(args) == 0 {
		sess := m.agent.Session().Current()
		m.appendSystem(fmt.Sprintf(
			"Session: %s\n标题: %s\n消息: %d 条",
			sess.ID, sess.Title, len(sess.Messages),
		))
		m.refreshViewport()
		return m, nil
	}

	switch args[0] {
	case "list":
		sessions, err := m.agent.ListSessions()
		if err != nil {
			m.appendSystem("✗ 列出 session 失败: " + err.Error())
			m.refreshViewport()
			return m, nil
		}
		var lines []string
		lines = append(lines, "历史 Sessions:")
		current := m.agent.Session().Current().ID
		for i, s := range sessions {
			if i >= 10 {
				lines = append(lines, fmt.Sprintf("  … 共 %d 个", len(sessions)))
				break
			}
			marker := " "
			if s.ID == current {
				marker = "●"
			}
			idShort := s.ID
			if len(idShort) > 8 {
				idShort = idShort[:8]
			}
			lines = append(lines, fmt.Sprintf("  %s [%s] %s (%d)", marker, idShort, s.Title, len(s.Messages)))
		}
		m.appendSystem(strings.Join(lines, "\n"))
		m.refreshViewport()
		return m, nil

	case "new":
		if err := m.agent.NewSession(); err != nil {
			m.appendSystem("✗ 新建失败: " + err.Error())
		} else {
			m.loadSessionMessages()
			m.agent.ResetUsage()
			m.appendSystem("✓ 已创建新 session")
		}
		m.refreshViewport()
		return m, nil

	default:
		prefix := args[0]
		sessions, err := m.agent.ListSessions()
		if err != nil {
			m.appendSystem("✗ 查找失败: " + err.Error())
			m.refreshViewport()
			return m, nil
		}
		var matches []string
		for _, s := range sessions {
			if strings.HasPrefix(s.ID, prefix) {
				matches = append(matches, s.ID)
			}
		}
		if len(matches) == 0 {
			m.appendSystem("未找到 session: " + prefix)
			m.refreshViewport()
			return m, nil
		}
		if len(matches) > 1 {
			m.appendSystem("匹配多个 session，请输入更长前缀")
			m.refreshViewport()
			return m, nil
		}
		if err := m.agent.LoadSession(matches[0]); err != nil {
			m.appendSystem("✗ 加载失败: " + err.Error())
		} else {
			m.loadSessionMessages()
			m.agent.ResetUsage()
			m.appendSystem("✓ 已切换: " + matches[0][:8])
		}
		m.refreshViewport()
		return m, nil
	}
}

func (m *Model) handleRemember(args []string) {
	if len(args) == 0 {
		m.appendSystem("用法: /remember <内容> 或 /remember project <内容>")
		return
	}
	scope := "global"
	content := strings.Join(args, " ")
	if len(args) >= 2 && (args[0] == "project" || args[0] == "local") {
		scope = args[0]
		content = strings.Join(args[1:], " ")
	}
	if err := m.agent.Remember(scope, content); err != nil {
		m.appendSystem("✗ 记忆失败: " + err.Error())
		return
	}
	m.appendSystem("✓ 已记忆（" + scope + "）: " + content)
}

func (m *Model) handleForget(args []string) {
	if len(args) == 0 {
		m.appendSystem("用法: /forget <关键字> 或 /forget project <关键字>")
		return
	}
	scope := "global"
	keyword := strings.Join(args, " ")
	if len(args) >= 2 && (args[0] == "project" || args[0] == "local") {
		scope = args[0]
		keyword = strings.Join(args[1:], " ")
	}
	removed, err := m.agent.Forget(scope, keyword)
	if err != nil {
		m.appendSystem("✗ 删除记忆失败: " + err.Error())
		return
	}
	if len(removed) == 0 {
		m.appendSystem("未找到包含「" + keyword + "」的记忆")
		return
	}
	m.appendSystem("✓ 已删除 " + fmt.Sprintf("%d", len(removed)) + " 条记忆:\n  • " + strings.Join(removed, "\n  • "))
}

func (m *Model) handleMemory() {
	entries := m.agent.MemoryList("all")
	if len(entries) == 0 {
		m.appendSystem("暂无记忆。使用 /remember <内容> 添加。")
		return
	}
	m.appendSystem("记忆:\n  • " + strings.Join(entries, "\n  • "))
}

func (m Model) streamChat(ctx context.Context, input string) tea.Cmd {
	return func() tea.Msg {
		// Run the agent outside the Cmd worker so bubbletea's command loop
		// stays responsive while tool status / stream chunks are delivered.
		go func() {
			res, err := m.agent.ChatTurn(ctx, input, func(chunk string) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if m.program != nil {
					m.program.Send(chunkMsg{content: chunk})
				}
				return nil
			}, func(status string) {
				if ctx.Err() != nil {
					return
				}
				if m.program != nil {
					m.program.Send(statusMsg{text: status})
				}
			})
			if m.program != nil {
				m.program.Send(doneMsg{err: err, content: res.Content, stop: res.StopReason})
			}
		}()
		return nil
	}
}

func (m Model) runCompact(ctx context.Context, focus string) tea.Cmd {
	return func() tea.Msg {
		go func() {
			result, err := m.agent.CompactWithStatus(ctx, focus, func(status string) {
				if ctx.Err() != nil {
					return
				}
				if m.program != nil {
					m.program.Send(statusMsg{text: status})
				}
			})
			if m.program != nil {
				m.program.Send(compactDoneMsg{text: result, err: err})
			}
		}()
		return nil
	}
}

func Run(ag *agent.Agent, trustOpts trust.Options) error {
	defer ag.Shutdown()
	InitTerminal()

	approvalCh := make(chan approvalResponse, 1)
	m := New(ag, trustOpts)
	m.approvalCh = approvalCh
	m.askCh = make(chan string, 1)

	// Default is selection mode (no mouse capture) so right-click / drag
	// copy-paste works; F2 / /mouse enables wheel capture when needed.
	var opts []tea.ProgramOption
	if m.mouseCapture {
		opts = append(opts, tea.WithMouseCellMotion())
	}
	if useAltScreen() {
		opts = append(opts, tea.WithAltScreen())
	}
	p := tea.NewProgram(&m, opts...)
	m.program = p

	// Only install the interactive approval handler when --dangerously-skip-permissions
	// is NOT active; otherwise the auto-approve handler set during agent construction
	// must remain in place so that all tool calls are approved without prompting.
	if !ag.AutoApprove() {
		ag.SetApprovalHandler(m.resolveApproval)
	}
	// ask_user renders a modal through m.program, so install the handler only
	// after the tea.Program exists.
	ag.SetAskHandler(m.resolveAsk)
	ag.SetLSPEventHandler(func(ev lsp.ConnectEvent) {
		if m.program != nil {
			m.program.Send(lspConnectMsg{ev: ev})
		}
	})

	_, err := p.Run()
	return err
}

func sandboxModeOrDefault(mode string) string {
	if mode == "" {
		return "workspace-write"
	}
	return mode
}
