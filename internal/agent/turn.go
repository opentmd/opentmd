package agent

// StopReason is the explicit terminal state of one agent turn.
type StopReason string

const (
	// StopReasonComplete means the model produced a final assistant reply.
	StopReasonComplete StopReason = "complete"
	// StopReasonMaxIterations means the step budget was exhausted.
	StopReasonMaxIterations StopReason = "max_iterations"
	// StopReasonCanceled means the caller canceled the turn via context.
	StopReasonCanceled StopReason = "canceled"
	// StopReasonProviderError means the provider request or stream failed.
	StopReasonProviderError StopReason = "provider_error"
	// StopReasonBlocked means a user-prompt hook rejected the input.
	StopReasonBlocked StopReason = "blocked"
	// StopReasonSessionError means the reply could not be persisted.
	StopReasonSessionError StopReason = "session_error"
)

// TurnResult carries the outcome of a single agent turn. Content is the final
// assistant reply (empty unless StopReason is complete); Err is non-nil for
// every stop reason except complete.
type TurnResult struct {
	Content    string
	StopReason StopReason
	Err        error
	// Steered lists user messages folded into this turn after it started.
	Steered []string
}
