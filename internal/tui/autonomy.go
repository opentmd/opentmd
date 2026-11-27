package tui

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	goalDoneMarker    = "[GOAL_ACHIEVED]"
	loopDoneMarker    = "[LOOP_DONE]"
	maxGoalRounds     = 30
	maxSelfPacedLoops = 50
	minLoopInterval   = 10 * time.Second
	maxLoopInterval   = 24 * time.Hour
	maxDiffBytes      = 60 * 1024
	maxReviewBytes    = 80 * 1024
)

type autoKind int

const (
	autoNone autoKind = iota
	autoGoal
	autoLoop
)

// autoState tracks /goal and /loop; they are mutually exclusive.
type autoState struct {
	kind     autoKind
	text     string
	interval time.Duration // 0 = self-paced (loop only)
	rounds   int
	gen      int // invalidates stale loop ticks
}

type loopTickMsg struct{ gen int }

// parseLoopArgs splits "/loop [interval] <prompt>"; interval units are s/m/h.
func parseLoopArgs(args []string) (time.Duration, string, error) {
	if len(args) == 0 {
		return 0, "", fmt.Errorf("缺少任务内容")
	}
	if d, ok := parseInterval(args[0]); ok {
		if d < minLoopInterval || d > maxLoopInterval {
			return 0, "", fmt.Errorf("间隔范围 10s–24h")
		}
		if len(args) < 2 {
			return 0, "", fmt.Errorf("缺少任务内容")
		}
		return d, strings.Join(args[1:], " "), nil
	}
	return 0, strings.Join(args, " "), nil
}

func parseInterval(s string) (time.Duration, bool) {
	if len(s) < 2 {
		return 0, false
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 0, false
	}
	switch s[len(s)-1] {
	case 's':
		return time.Duration(n) * time.Second, true
	case 'm':
		return time.Duration(n) * time.Minute, true
	case 'h':
		return time.Duration(n) * time.Hour, true
	}
	return 0, false
}

func goalPrompt(goal string, round int) string {
	if round == 0 {
		return fmt.Sprintf("目标: %s\n\n请自主推进直到目标完成。每轮结束时如果目标已完全达成并已验证，在回复末尾单独输出 %s；否则简述进展与下一步。", goal, goalDoneMarker)
	}
	return fmt.Sprintf("继续推进目标: %s\n（第 %d 轮）若已完全达成并验证，输出 %s。", goal, round+1, goalDoneMarker)
}

func loopPrompt(task string, selfPaced bool) string {
	if !selfPaced {
		return task
	}
	return task + fmt.Sprintf("\n\n（自驱循环）若任务已收敛无需继续，在回复末尾单独输出 %s。", loopDoneMarker)
}

func (m *Model) stopAuto(reason string) {
	if m.auto.kind == autoNone {
		return
	}
	name := map[autoKind]string{autoGoal: "/goal", autoLoop: "/loop"}[m.auto.kind]
	rounds := m.auto.rounds
	gen := m.auto.gen + 1
	m.auto = autoState{gen: gen}
	m.appendSystem(fmt.Sprintf("■ %s 已结束（%s，共 %d 轮）", name, reason, rounds))
}

func (m *Model) autoStatus() string {
	switch m.auto.kind {
	case autoGoal:
		return fmt.Sprintf("/goal: %s（已运行 %d 轮）", m.auto.text, m.auto.rounds)
	case autoLoop:
		mode := "自驱"
		if m.auto.interval > 0 {
			mode = "每 " + m.auto.interval.String()
		}
		return fmt.Sprintf("/loop [%s]: %s（已运行 %d 轮）", mode, m.auto.text, m.auto.rounds)
	}
	return "当前没有 /goal 或 /loop"
}

// sendPrompt submits input to the agent as a normal user turn.
func (m *Model) sendPrompt(input string) tea.Cmd {
	m.appendMsg("user", input)
	m.appendMsg("assistant", "")
	m.followOutput = true
	m.refreshViewport()
	m.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	m.chatCancel = cancel
	return m.streamChat(ctx, input)
}

func (m *Model) handleGoal(args []string) (tea.Model, tea.Cmd) {
	switch {
	case len(args) == 0:
		m.appendSystem(m.autoStatus())
	case args[0] == "clear" || args[0] == "stop":
		if m.auto.kind == autoGoal {
			m.stopAuto("手动停止")
		} else {
			m.appendSystem("当前没有 /goal")
		}
	case m.busy:
		m.appendSystem("当前有任务在运行，请稍后再设置目标")
	default:
		if m.auto.kind == autoLoop {
			m.stopAuto("被 /goal 取代")
		}
		m.auto = autoState{kind: autoGoal, text: strings.Join(args, " "), gen: m.auto.gen + 1}
		m.refreshViewport()
		return m, m.sendPrompt(goalPrompt(m.auto.text, 0))
	}
	m.refreshViewport()
	return m, nil
}

func (m *Model) handleLoop(args []string) (tea.Model, tea.Cmd) {
	if len(args) == 0 {
		m.appendSystem(m.autoStatus())
		m.refreshViewport()
		return m, nil
	}
	switch args[0] {
	case "stop", "off", "clear", "cancel":
		if m.auto.kind == autoLoop {
			m.stopAuto("手动停止")
		} else {
			m.appendSystem("当前没有 /loop")
		}
		m.refreshViewport()
		return m, nil
	}
	if m.busy {
		m.appendSystem("当前有任务在运行，请稍后再启动循环")
		m.refreshViewport()
		return m, nil
	}
	interval, task, err := parseLoopArgs(args)
	if err != nil {
		m.appendSystem("✗ /loop: " + err.Error() + "\n用法: /loop [10s–24h] <prompt 或 /command>")
		m.refreshViewport()
		return m, nil
	}
	if m.auto.kind == autoGoal {
		m.stopAuto("被 /loop 取代")
	}
	m.auto = autoState{kind: autoLoop, text: task, interval: interval, gen: m.auto.gen + 1}
	m.appendSystem("▶ " + m.autoStatus() + "；/loop stop 停止")
	return m, m.runLoopRound()
}

// runLoopRound executes one loop iteration (prompt or slash command).
func (m *Model) runLoopRound() tea.Cmd {
	task := m.auto.text
	if strings.HasPrefix(task, "/") {
		m.auto.rounds++
		_, cmd := m.handleSlash(task)
		return tea.Batch(cmd, m.scheduleLoop())
	}
	return m.sendPrompt(loopPrompt(task, m.auto.interval == 0))
}

func (m *Model) scheduleLoop() tea.Cmd {
	if m.auto.kind != autoLoop || m.auto.interval == 0 {
		return nil
	}
	gen := m.auto.gen
	return tea.Tick(m.auto.interval, func(time.Time) tea.Msg { return loopTickMsg{gen: gen} })
}

func (m *Model) handleLoopTick(msg loopTickMsg) tea.Cmd {
	if m.auto.kind != autoLoop || msg.gen != m.auto.gen {
		return nil
	}
	if m.busy {
		return m.scheduleLoop()
	}
	return m.runLoopRound()
}

// afterChat advances /goal and /loop once a chat turn finished, then sends any
// queued /followup prompt.
func (m *Model) afterChat(msg doneMsg) tea.Cmd {
	cmd := m.advanceAuto(msg)
	if cmd != nil {
		return cmd
	}
	if msg.err == nil {
		return m.fireFollowup()
	}
	return nil
}

// fireFollowup sends the queued /followup prompt, if any.
func (m *Model) fireFollowup() tea.Cmd {
	if m.followup == "" {
		return nil
	}
	text := m.followup
	m.followup = ""
	m.appendSystem("↪ followup: " + text)
	return m.sendPrompt(text)
}

func (m *Model) advanceAuto(msg doneMsg) tea.Cmd {
	if m.auto.kind == autoNone {
		return nil
	}
	if msg.err != nil {
		reason := "出错"
		if msg.err == context.Canceled {
			reason = "已取消"
		}
		m.stopAuto(reason)
		return nil
	}
	m.auto.rounds++
	switch m.auto.kind {
	case autoGoal:
		if strings.Contains(msg.content, goalDoneMarker) {
			m.stopAuto("目标已达成")
			return nil
		}
		if m.auto.rounds >= maxGoalRounds {
			m.stopAuto("达到轮次上限")
			return nil
		}
		return m.sendPrompt(goalPrompt(m.auto.text, m.auto.rounds))
	case autoLoop:
		if m.auto.interval == 0 {
			if strings.Contains(msg.content, loopDoneMarker) {
				m.stopAuto("任务已收敛")
				return nil
			}
			if m.auto.rounds >= maxSelfPacedLoops {
				m.stopAuto("达到轮次上限")
				return nil
			}
			return m.sendPrompt(loopPrompt(m.auto.text, true))
		}
		return m.scheduleLoop()
	}
	return nil
}

// gitOutput runs git in dir and returns trimmed stdout, truncated to limit bytes.
func gitOutput(dir string, limit int, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "--no-pager"}, args...)...)
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		if s == "" {
			s = err.Error()
		}
		return "", fmt.Errorf("%s", s)
	}
	if len(s) > limit {
		s = s[:limit] + "\n…[已截断]"
	}
	return s, nil
}

// diffArgs maps "/diff [staged|<ref>]" to git arguments.
func diffArgs(args []string, stat bool) []string {
	out := []string{"diff"}
	if stat {
		out = append(out, "--stat")
	}
	switch {
	case len(args) == 0:
		out = append(out, "HEAD")
	case args[0] == "staged":
		out = append(out, "--staged")
	default:
		out = append(out, args[0]+"...HEAD")
	}
	return out
}

func (m *Model) handleDiff(args []string) {
	dir := m.agent.WorkDir()
	stat, err := gitOutput(dir, maxDiffBytes, diffArgs(args, true)...)
	if err != nil {
		m.appendSystem("✗ git diff 失败: " + err.Error())
		return
	}
	if stat == "" {
		m.appendSystem("没有改动")
		return
	}
	body, _ := gitOutput(dir, maxDiffBytes, diffArgs(args, false)...)
	m.appendSystem(stat + "\n\n" + body)
}

func reviewPrompt(scope, diff string) string {
	return fmt.Sprintf("请对下面的改动（%s）做代码审查。只报告高置信度的缺陷：逻辑错误、边界条件、并发/资源问题、安全风险、遗漏的测试。按严重程度排序，每条给出文件、行号与修复建议；没有问题就明确说明。不要修改任何文件。\n\n```diff\n%s\n```", scope, diff)
}

func (m *Model) handleReview(args []string) (tea.Model, tea.Cmd) {
	if m.busy {
		m.appendSystem("当前有任务在运行，请稍后再试")
		m.refreshViewport()
		return m, nil
	}
	scope := "工作区未提交改动"
	if len(args) > 0 {
		scope = map[bool]string{true: "已暂存改动", false: "相对 " + args[0] + " 的改动"}[args[0] == "staged"]
	}
	diff, err := gitOutput(m.agent.WorkDir(), maxReviewBytes, diffArgs(args, false)...)
	if err != nil {
		m.appendSystem("✗ git diff 失败: " + err.Error())
		m.refreshViewport()
		return m, nil
	}
	if diff == "" {
		m.appendSystem("没有可审查的改动")
		m.refreshViewport()
		return m, nil
	}
	return m, m.sendPrompt(reviewPrompt(scope, diff))
}
