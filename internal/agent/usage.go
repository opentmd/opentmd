package agent

import "github.com/opentmd/opentmd-cli/internal/llm"

type UsageStats struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

func (s *UsageStats) Add(u llm.Usage) {
	s.PromptTokens += u.PromptTokens
	s.CompletionTokens += u.CompletionTokens
	s.TotalTokens += u.TotalTokens
}

func (s UsageStats) Snapshot() UsageStats { return s }

// addUsage accumulates token usage; safe for concurrent sub-agents.
func (a *Agent) addUsage(u llm.Usage) {
	a.usageMu.Lock()
	defer a.usageMu.Unlock()
	if a.usage != nil {
		a.usage.Add(u)
	}
}

func (a *Agent) Usage() UsageStats {
	a.usageMu.Lock()
	defer a.usageMu.Unlock()
	if a.usage == nil {
		return UsageStats{}
	}
	return a.usage.Snapshot()
}

func (a *Agent) ResetUsage() {
	a.usageMu.Lock()
	defer a.usageMu.Unlock()
	a.usage = &UsageStats{}
}
