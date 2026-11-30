package tool

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/permission"
)

// ToolHandler is the inner half of a middleware chain.
type ToolHandler func(ctx context.Context) (string, error)

// ToolMiddleware wraps tool execution. Implementations call next to continue;
// they may inspect or rewrite call.Arguments before doing so.
type ToolMiddleware func(ctx context.Context, call *llm.ToolCall, next ToolHandler) (string, error)

// Use appends a middleware inside the built-in chain (closest to the tool).
func (r *Runtime) Use(mw ToolMiddleware) {
	r.middlewares = append(r.middlewares, mw)
}

// defaultMiddlewares is the fixed order from the harness design:
// plan mode → repair/coerce → PreToolUse hooks → permission/approval.
func (r *Runtime) defaultMiddlewares() []ToolMiddleware {
	return []ToolMiddleware{
		func(ctx context.Context, call *llm.ToolCall, next ToolHandler) (string, error) {
			if r.planMode && r.planBlocked(call.Name) {
				return "", fmt.Errorf("%s is disabled in /plan mode; switch to /build to enable execution", call.Name)
			}
			return next(ctx)
		},
		func(ctx context.Context, call *llm.ToolCall, next ToolHandler) (string, error) {
			call.Arguments = RepairToolArgs(call.Name, call.Arguments)
			if def, ok := r.Registry.Definition(call.Name); ok {
				call.Arguments = CoerceArgsToSchema(call.Arguments, def.Parameters)
			}
			return next(ctx)
		},
		func(ctx context.Context, call *llm.ToolCall, next ToolHandler) (string, error) {
			if r.hooks == nil {
				return next(ctx)
			}
			pre := r.hooks.RunPre(ctx, call.Name, call.ID, call.Arguments)
			if !pre.Allow {
				return "", fmt.Errorf("blocked by hook: %s", pre.Reason)
			}
			if pre.Args != "" {
				call.Arguments = pre.Args
			}
			if pre.Ask {
				ctx = withForcedApproval(ctx)
			}
			return next(ctx)
		},
		func(ctx context.Context, call *llm.ToolCall, next ToolHandler) (string, error) {
			forced := forcedApproval(ctx)
			// MCP servers may declare a tool read-only; those need no prompt
			// unless a hook explicitly asked for one.
			if r.mcpReadOnly(call.Name) && !forced {
				return next(ctx)
			}
			if r.perm == nil && !forced {
				return next(ctx)
			}
			level, reason := permission.AutoApprove, ""
			if r.perm != nil {
				level, reason = r.perm.Check(call.Name, call.Arguments, r.WorkDir())
			}
			if forced && level == permission.AutoApprove {
				level, reason = permission.RequireApproval, "hook requested approval"
			}
			if level == permission.Denied {
				return "", fmt.Errorf("permission denied for %s: %s", call.Name, reason)
			}
			if level != permission.AutoApprove {
				if r.opts.OnApproval == nil {
					return "", fmt.Errorf("permission required for %s: %s", call.Name, reason)
				}
				if r.hooks != nil {
					msg := fmt.Sprintf("OpenTMD needs approval for %s: %s", call.Name, reason)
					go r.hooks.RunNotification(context.Background(), "permission_prompt", msg)
				}
				decision := r.opts.OnApproval(permission.Request{
					ID:     uuid.New().String(),
					CallID: call.ID,
					Tool:   call.Name, Args: call.Arguments, Reason: reason, Level: level,
				})
				switch decision {
				case permission.Deny:
					return "", fmt.Errorf("permission denied for %s", call.Name)
				case permission.AllowSession:
					r.perm.GrantSession(call.Name)
				}
			}
			return next(ctx)
		},
	}
}

// runChain composes the middlewares in declaration order (first = outermost).
func (r *Runtime) runChain(ctx context.Context, call *llm.ToolCall) (string, error) {
	next := ToolHandler(func(ctx context.Context) (string, error) {
		return r.executeBase(ctx, call)
	})
	for i := len(r.middlewares) - 1; i >= 0; i-- {
		mw := r.middlewares[i]
		inner := next
		next = func(ctx context.Context) (string, error) {
			return mw(ctx, call, inner)
		}
	}
	return next(ctx)
}

// executeBase runs the registered handler and the post-processing that must
// happen after every attempt: output spill, LSP notification, graph dirtying
// and PostToolUse hooks.
func (r *Runtime) executeBase(ctx context.Context, call *llm.ToolCall) (string, error) {
	result, err := r.Registry.Execute(ctx, *call)
	if err != nil {
		result = "error: " + err.Error()
	} else {
		result = spillOutput(call.Name, result)
		r.notifyLSPAfterTool(ctx, call.Name, call.Arguments)
		if r.graph != nil && modifiesCode(call.Name) {
			r.graph.MarkDirty()
		}
	}
	if r.hooks != nil {
		r.hooks.RunPost(ctx, call.Name, call.ID, call.Arguments, result)
	}
	return result, err
}

type forcedApprovalKey struct{}

func withForcedApproval(ctx context.Context) context.Context {
	return context.WithValue(ctx, forcedApprovalKey{}, true)
}

func forcedApproval(ctx context.Context) bool {
	forced, _ := ctx.Value(forcedApprovalKey{}).(bool)
	return forced
}
