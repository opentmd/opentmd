package tool

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/mcp"
)

func mcpTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	return &Runtime{
		Registry: *NewRegistry(t.TempDir()),
		mcpTools: map[string]struct{}{},
	}
}

func TestRegisterMCPToolsIsReversible(t *testing.T) {
	rt := mcpTestRuntime(t)

	first := mcp.NewRegistry([]mcp.ToolInfo{{Server: "alpha", Name: "one"}})
	if err := rt.registerMCPTools(first); err != nil {
		t.Fatal(err)
	}
	if !rt.Has("mcp__alpha__one") {
		t.Fatal("first MCP tool should be registered")
	}

	second := mcp.NewRegistry([]mcp.ToolInfo{{Server: "beta", Name: "two"}})
	if err := rt.registerMCPTools(second); err != nil {
		t.Fatal(err)
	}
	if rt.Has("mcp__alpha__one") {
		t.Fatal("removed MCP server tools must be unmounted")
	}
	if !rt.Has("mcp__beta__two") {
		t.Fatal("new MCP tool should be registered")
	}

	if err := rt.registerMCPTools(nil); err != nil {
		t.Fatal(err)
	}
	if rt.Has("mcp__beta__two") {
		t.Fatal("nil registry should clear MCP tools")
	}
}

func TestRegisterMCPToolsRejectsSlotConflictAndKeepsOldSet(t *testing.T) {
	rt := mcpTestRuntime(t)
	old := mcp.NewRegistry([]mcp.ToolInfo{{Server: "alpha", Name: "one"}})
	if err := rt.registerMCPTools(old); err != nil {
		t.Fatal(err)
	}

	// Simulate another source occupying the slot.
	rt.Register(llm.ToolDefinition{Name: "mcp__beta__two"}, func(context.Context, json.RawMessage) (string, error) {
		return "custom", nil
	})

	conflicting := mcp.NewRegistry([]mcp.ToolInfo{{Server: "beta", Name: "two"}})
	err := rt.registerMCPTools(conflicting)
	if err == nil || !strings.Contains(err.Error(), "mcp__beta__two") {
		t.Fatalf("expected slot conflict, got %v", err)
	}
	// Validation happens before any mutation.
	if !rt.Has("mcp__alpha__one") {
		t.Fatal("old MCP tool set should stay mounted after a conflict")
	}
}

func TestPlanModeAllowsReadOnlyMCP(t *testing.T) {
	reg := mcp.NewRegistry([]mcp.ToolInfo{
		{Server: "s", Name: "read", ReadOnlyHint: true},
		{Server: "s", Name: "write"},
		{Server: "s", Name: "destroy", ReadOnlyHint: true, DestructiveHint: true},
	})
	rt := &Runtime{Registry: *NewRegistry(t.TempDir()), mcp: reg}

	if rt.planBlocked("mcp__s__read") {
		t.Fatal("read-only MCP tool should be allowed in plan mode")
	}
	if !rt.planBlocked("mcp__s__write") {
		t.Fatal("non-read-only MCP tool must stay blocked")
	}
	if !rt.planBlocked("mcp__s__destroy") {
		t.Fatal("destructive MCP tool must stay blocked")
	}
	if !rt.mcpReadOnly("mcp__s__read") || rt.mcpReadOnly("mcp__s__write") {
		t.Fatal("mcpReadOnly classification is wrong")
	}
	if !rt.ParallelSafe("mcp__s__read") {
		t.Fatal("read-only MCP tools should be parallel-safe")
	}
}

func TestRegistryDefinitionsAreSorted(t *testing.T) {
	r := NewRegistry(t.TempDir())
	defs := r.Definitions()
	for i := 1; i < len(defs); i++ {
		if defs[i-1].Name > defs[i].Name {
			t.Fatalf("definitions not sorted: %q before %q", defs[i-1].Name, defs[i].Name)
		}
	}
}
