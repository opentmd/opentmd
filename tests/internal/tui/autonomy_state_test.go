package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestParseInterval(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"90s", 90 * time.Second, true},
		{"5m", 5 * time.Minute, true},
		{"2h", 2 * time.Hour, true},
		{"0m", 0, false},
		{"-1m", 0, false},
		{"5d", 0, false},
		{"m", 0, false},
		{"abc", 0, false},
	}
	for _, c := range cases {
		got, ok := parseInterval(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parseInterval(%q) = %v,%v want %v,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestGoalAndLoopPrompts(t *testing.T) {
	first := goalPrompt("ship", 0)
	if !strings.Contains(first, "目标: ship") || !strings.Contains(first, goalDoneMarker) {
		t.Fatalf("first goal prompt: %q", first)
	}
	later := goalPrompt("ship", 2)
	if !strings.Contains(later, "（第 3 轮）") || !strings.Contains(later, goalDoneMarker) {
		t.Fatalf("later goal prompt: %q", later)
	}
	if got := loopPrompt("check", false); got != "check" {
		t.Fatalf("interval loop prompt should be the raw task, got %q", got)
	}
	if got := loopPrompt("check", true); !strings.HasPrefix(got, "check") || !strings.Contains(got, loopDoneMarker) {
		t.Fatalf("self-paced loop prompt: %q", got)
	}
}

func TestAutoStatus(t *testing.T) {
	m := newTestModel(t)
	if got := m.autoStatus(); got != "当前没有 /goal 或 /loop" {
		t.Fatalf("idle: %q", got)
	}
	m.auto = autoState{kind: autoGoal, text: "g", rounds: 2}
	if got := m.autoStatus(); got != "/goal: g（已运行 2 轮）" {
		t.Fatalf("goal: %q", got)
	}
	m.auto = autoState{kind: autoLoop, text: "t"}
	if got := m.autoStatus(); !strings.Contains(got, "[自驱]") {
		t.Fatalf("self-paced loop: %q", got)
	}
	m.auto = autoState{kind: autoLoop, text: "t", interval: time.Minute}
	if got := m.autoStatus(); !strings.Contains(got, "[每 1m0s]") {
		t.Fatalf("interval loop: %q", got)
	}
}

func TestStopAuto(t *testing.T) {
	m := newTestModel(t)
	before := len(m.messages)
	m.stopAuto("x")
	if len(m.messages) != before {
		t.Fatal("stopAuto without an active run must be silent")
	}

	m.auto = autoState{kind: autoGoal, text: "g", rounds: 3, gen: 7}
	m.stopAuto("手动停止")
	if m.auto.kind != autoNone || m.auto.gen != 8 || m.auto.rounds != 0 {
		t.Fatalf("state not reset: %+v", m.auto)
	}
	if got := lastSystem(m); got != "■ /goal 已结束（手动停止，共 3 轮）" {
		t.Fatalf("message: %q", got)
	}
}

func TestHandleGoalStartsAndSupersedesLoop(t *testing.T) {
	m := newTestModel(t)
	cancelChat(t, m)
	m.auto = autoState{kind: autoLoop, text: "old", rounds: 2, gen: 3}

	_, cmd := m.handleGoal([]string{"ship", "it"})
	if cmd == nil {
		t.Fatal("expected a chat command")
	}
	if !anySystemContains(m, "■ /loop 已结束（被 /goal 取代，共 2 轮）") {
		t.Fatalf("loop not superseded: %+v", m.messages)
	}
	if m.auto.kind != autoGoal || m.auto.text != "ship it" || m.auto.gen != 5 {
		t.Fatalf("goal state: %+v", m.auto)
	}
	if !m.busy || m.chatCancel == nil {
		t.Fatal("sendPrompt should mark the model busy")
	}
	if got := lastOfKind(m, "user"); !strings.Contains(got, "目标: ship it") {
		t.Fatalf("goal prompt not sent: %q", got)
	}
	if m.messages[len(m.messages)-1].kind != "assistant" {
		t.Fatal("an empty assistant placeholder should follow the prompt")
	}
}

func TestHandleGoalClear(t *testing.T) {
	m := newTestModel(t)
	m.auto = autoState{kind: autoGoal, text: "g"}
	m.handleGoal([]string{"stop"})
	if m.auto.kind != autoNone || !strings.Contains(lastSystem(m), "手动停止") {
		t.Fatalf("goal not stopped: %+v / %q", m.auto, lastSystem(m))
	}
}

func TestHandleLoopStartAndStop(t *testing.T) {
	m := newTestModel(t)
	cancelChat(t, m)
	m.auto = autoState{kind: autoGoal, text: "g", rounds: 4}

	_, cmd := m.handleLoop([]string{"1m", "check", "ci"})
	if cmd == nil {
		t.Fatal("expected the first round to be sent")
	}
	if !anySystemContains(m, "■ /goal 已结束（被 /loop 取代，共 4 轮）") {
		t.Fatal("goal not superseded")
	}
	if got := lastSystem(m); got != "▶ /loop [每 1m0s]: check ci（已运行 0 轮）；/loop stop 停止" {
		t.Fatalf("start message: %q", got)
	}
	if got := lastOfKind(m, "user"); got != "check ci" {
		t.Fatalf("interval loop should send the raw task, got %q", got)
	}

	m.busy = false
	m.handleLoop([]string{"off"})
	if m.auto.kind != autoNone || !strings.Contains(lastSystem(m), "■ /loop 已结束（手动停止") {
		t.Fatalf("loop not stopped: %+v / %q", m.auto, lastSystem(m))
	}
}

func TestHandleLoopSelfPacedSlashTask(t *testing.T) {
	m := newTestModel(t)
	m.handleLoop([]string{"/keys"})
	if m.auto.kind != autoLoop || m.auto.interval != 0 || m.auto.rounds != 1 {
		t.Fatalf("state: %+v", m.auto)
	}
	if !strings.Contains(lastSystem(m), "Ctrl+J / Alt+Enter") {
		t.Fatalf("slash task should run immediately, got %q", lastSystem(m))
	}
	if m.scheduleLoop() != nil {
		t.Fatal("self-paced loops never schedule ticks")
	}
	// NOTE: a self-paced loop whose task is a slash command never produces a
	// doneMsg, so it stays "active" after the first round and never repeats.
	// See the bug report; this test only pins the current state.
}

func TestAdvanceAuto(t *testing.T) {
	cases := []struct {
		name       string
		auto       autoState
		msg        doneMsg
		wantKind   autoKind
		wantReason string // "" means the run continues
		wantPrompt string // substring of the next user prompt
	}{
		{
			name:       "goal achieved",
			auto:       autoState{kind: autoGoal, text: "g"},
			msg:        doneMsg{content: "all done " + goalDoneMarker},
			wantKind:   autoNone,
			wantReason: "目标已达成，共 1 轮",
		},
		{
			name:       "goal round cap",
			auto:       autoState{kind: autoGoal, text: "g", rounds: maxGoalRounds - 1},
			msg:        doneMsg{content: "progress"},
			wantKind:   autoNone,
			wantReason: "达到轮次上限",
		},
		{
			name:       "goal continues",
			auto:       autoState{kind: autoGoal, text: "g"},
			msg:        doneMsg{content: "progress"},
			wantKind:   autoGoal,
			wantPrompt: "（第 2 轮）",
		},
		{
			name:       "error stops",
			auto:       autoState{kind: autoGoal, text: "g"},
			msg:        doneMsg{err: errors.New("boom")},
			wantKind:   autoNone,
			wantReason: "出错，共 0 轮",
		},
		{
			name:       "cancel stops",
			auto:       autoState{kind: autoLoop, text: "t"},
			msg:        doneMsg{err: context.Canceled},
			wantKind:   autoNone,
			wantReason: "已取消",
		},
		{
			name:       "self-paced converged",
			auto:       autoState{kind: autoLoop, text: "t"},
			msg:        doneMsg{content: loopDoneMarker},
			wantKind:   autoNone,
			wantReason: "任务已收敛",
		},
		{
			name:       "self-paced round cap",
			auto:       autoState{kind: autoLoop, text: "t", rounds: maxSelfPacedLoops - 1},
			msg:        doneMsg{content: "more"},
			wantKind:   autoNone,
			wantReason: "达到轮次上限",
		},
		{
			name:       "self-paced continues",
			auto:       autoState{kind: autoLoop, text: "t"},
			msg:        doneMsg{content: "more"},
			wantKind:   autoLoop,
			wantPrompt: "自驱循环",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newTestModel(t)
			cancelChat(t, m)
			m.auto = c.auto
			cmd := m.advanceAuto(c.msg)
			if m.auto.kind != c.wantKind {
				t.Fatalf("kind = %v, want %v", m.auto.kind, c.wantKind)
			}
			if c.wantReason != "" {
				if cmd != nil {
					t.Fatal("stopped run must not return a command")
				}
				if !strings.Contains(lastSystem(m), c.wantReason) {
					t.Fatalf("reason: want %q in %q", c.wantReason, lastSystem(m))
				}
				return
			}
			if cmd == nil || !m.busy {
				t.Fatal("continuing run should send the next prompt")
			}
			if !strings.Contains(lastOfKind(m, "user"), c.wantPrompt) {
				t.Fatalf("next prompt: want %q in %q", c.wantPrompt, lastOfKind(m, "user"))
			}
		})
	}
}

func TestAdvanceAutoIntervalLoopSchedulesTick(t *testing.T) {
	m := newTestModel(t)
	m.auto = autoState{kind: autoLoop, text: "t", interval: time.Minute}
	if cmd := m.advanceAuto(doneMsg{content: loopDoneMarker}); cmd == nil {
		t.Fatal("interval loop should schedule the next tick (marker is ignored)")
	}
	if m.auto.kind != autoLoop || m.auto.rounds != 1 || m.busy {
		t.Fatalf("state: %+v busy=%v", m.auto, m.busy)
	}
}

func TestHandleLoopTick(t *testing.T) {
	m := newTestModel(t)
	if m.handleLoopTick(loopTickMsg{gen: 0}) != nil {
		t.Fatal("no loop: tick must be ignored")
	}

	m.auto = autoState{kind: autoLoop, text: "/keys", interval: time.Minute, gen: 2}
	if m.handleLoopTick(loopTickMsg{gen: 1}) != nil {
		t.Fatal("stale generation must be ignored")
	}

	m.busy = true
	if m.handleLoopTick(loopTickMsg{gen: 2}) == nil || m.auto.rounds != 0 {
		t.Fatal("busy: tick should be rescheduled without running a round")
	}

	m.busy = false
	if m.handleLoopTick(loopTickMsg{gen: 2}) == nil {
		t.Fatal("expected the next tick to be scheduled")
	}
	if m.auto.rounds != 1 || !strings.Contains(lastSystem(m), "Ctrl+J / Alt+Enter") {
		t.Fatalf("slash task not executed: rounds=%d last=%q", m.auto.rounds, lastSystem(m))
	}
}

func TestAfterChatFollowup(t *testing.T) {
	m := newTestModel(t)
	m.followup = "next step"
	if cmd := m.afterChat(doneMsg{err: errors.New("x")}); cmd != nil || m.followup != "next step" {
		t.Fatal("failed turn must keep the followup queued")
	}

	cancelChat(t, m)
	if cmd := m.afterChat(doneMsg{content: "ok"}); cmd == nil {
		t.Fatal("followup should be sent")
	}
	if m.followup != "" || !anySystemContains(m, "↪ followup: next step") || lastOfKind(m, "user") != "next step" {
		t.Fatalf("followup not fired: %+v", m.messages)
	}

	m2 := newTestModel(t)
	if m2.afterChat(doneMsg{}) != nil {
		t.Fatal("nothing queued: no command expected")
	}
}

func TestStopCancelAllAndQuitKeyEndAutoRuns(t *testing.T) {
	t.Run("/stop", func(t *testing.T) {
		m := newTestModel(t)
		m.auto = autoState{kind: autoGoal, text: "g"}
		m.handleSlash("/stop")
		if m.auto.kind != autoNone || !strings.Contains(lastSystem(m), "用户停止") {
			t.Fatalf("got %+v / %q", m.auto, lastSystem(m))
		}
	})

	t.Run("/cancel-all", func(t *testing.T) {
		m := newTestModel(t)
		canceled := false
		m.chatCancel = func() { canceled = true }
		m.busy = true
		m.followup = "later"
		m.auto = autoState{kind: autoLoop, text: "t"}
		m.handleSlash("/cancel-all")
		if !canceled || m.chatCancel != nil || m.busy || m.followup != "" || m.auto.kind != autoNone {
			t.Fatalf("not fully cancelled: canceled=%v busy=%v followup=%q auto=%+v", canceled, m.busy, m.followup, m.auto)
		}
		if !anySystemContains(m, "用户取消全部") {
			t.Fatal("missing stop reason")
		}
	})

	t.Run("ctrl+c twice", func(t *testing.T) {
		m := newTestModel(t)
		canceled := false
		m.chatCancel = func() { canceled = true }
		m.busy = true
		m.auto = autoState{kind: autoGoal, text: "g"}

		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		if cmd != nil {
			t.Fatal("first Ctrl+C must not quit")
		}
		if !canceled || m.auto.kind != autoNone || !anySystemContains(m, "用户取消") {
			t.Fatal("first Ctrl+C should cancel output and auto runs")
		}
		if !strings.Contains(lastSystem(m), "再按一次 Ctrl+C 退出") {
			t.Fatalf("hint missing: %q", lastSystem(m))
		}
		_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		if cmd == nil {
			t.Fatal("second Ctrl+C should quit")
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatal("expected tea.QuitMsg")
		}
	})
}
