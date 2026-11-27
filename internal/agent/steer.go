package agent

import "strings"

// steerQueueSize bounds messages queued for the currently running turn.
const steerQueueSize = 16

// Steer folds an extra user message into the running turn. The message is
// appended at the next round boundary, so the model sees it before its next
// request. It returns false when no turn is active or the queue is full.
func (a *Agent) Steer(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if !a.steerActive || a.steerCh == nil {
		return false
	}
	select {
	case a.steerCh <- text:
		return true
	default:
		return false
	}
}

func (a *Agent) beginSteer() {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if a.steerCh == nil {
		a.steerCh = make(chan string, steerQueueSize)
	}
	drainSteer(a.steerCh)
	a.steerActive = true
}

func (a *Agent) endSteer() {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	a.steerActive = false
	if a.steerCh != nil {
		drainSteer(a.steerCh)
	}
}

// takeSteer returns and clears all messages queued so far.
func (a *Agent) takeSteer() []string {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if a.steerCh == nil || !a.steerActive {
		return nil
	}
	var out []string
	for {
		select {
		case msg := <-a.steerCh:
			out = append(out, msg)
		default:
			return out
		}
	}
}

func drainSteer(ch chan string) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
