package tui

import (
	"testing"

	"github.com/opentmd/opentmd-cli/internal/permission"
)

func TestResolveApprovalAutoRunSkipsPrompt(t *testing.T) {
	ch := make(chan approvalResponse, 1)
	m := &Model{
		autoRun:    true,
		approvalCh: ch,
	}
	dec := m.resolveApproval(permission.Request{
		Tool: "bash", Level: permission.RequireApproval, Reason: "shell execution",
	})
	if dec != permission.AllowOnce {
		t.Fatalf("expected AllowOnce, got %v", dec)
	}
	select {
	case <-ch:
		t.Fatal("should not send approval prompt when auto-run is on")
	default:
	}
}

func TestResolveApprovalAutoRunStillPromptsDangerous(t *testing.T) {
	ch := make(chan approvalResponse, 1)
	m := &Model{
		autoRun:    true,
		approvalCh: ch,
	}
	req := permission.Request{
		ID: "req-1", Tool: "bash", Level: permission.RequireApprovalAlways, Reason: "dangerous shell command",
	}
	go func() {
		ch <- approvalResponse{id: req.ID, decision: permission.Deny}
	}()
	dec := m.resolveApproval(req)
	if dec != permission.Deny {
		t.Fatalf("expected Deny, got %v", dec)
	}
}

func TestResolveApprovalIgnoresStaleResponse(t *testing.T) {
	ch := make(chan approvalResponse, 2)
	m := &Model{autoRun: true, approvalCh: ch}
	req := permission.Request{
		ID: "req-2", Tool: "bash", Level: permission.RequireApprovalAlways, Reason: "dangerous shell command",
	}
	go func() {
		ch <- approvalResponse{id: "req-old", decision: permission.Deny}
		ch <- approvalResponse{id: req.ID, decision: permission.AllowOnce}
	}()
	dec := m.resolveApproval(req)
	if dec != permission.AllowOnce {
		t.Fatalf("stale response must not win, got %v", dec)
	}
}
