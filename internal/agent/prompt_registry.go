package agent

// PromptFragment is a named block contributed to the system prompt. Built-in
// blocks use priorities 0-100; later registrations can slot between them.
type PromptFragment struct {
	Name     string
	Priority int
	Render   func() string
}

// RegisterPromptFragment appends a fragment. Ordering is by Priority, then
// Name, so registration order does not affect the prompt.
func (a *Agent) RegisterPromptFragment(f PromptFragment) {
	a.promptMu.Lock()
	defer a.promptMu.Unlock()
	a.promptFragments = append(a.promptFragments, f)
}

func (a *Agent) promptFragmentSnapshot() []PromptFragment {
	a.promptMu.Lock()
	defer a.promptMu.Unlock()
	out := make([]PromptFragment, len(a.promptFragments))
	copy(out, a.promptFragments)
	return out
}
