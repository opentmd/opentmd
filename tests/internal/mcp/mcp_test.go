package mcp

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestToolKey(t *testing.T) {
	key := ToolKey("filesystem", "read_file")
	if key != "mcp__filesystem__read_file" {
		t.Fatalf("got %q", key)
	}
}

func TestCallHonorsContextDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	client, err := newStdioClient("sh", []string{"-c", "sleep 5"}, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err = client.call(ctx, "initialize", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
}

func TestToolKeySanitizesLongOrInvalidNames(t *testing.T) {
	key := ToolKey("my server", "read:all/items")
	if !validToolName(key) || len(key) > 64 {
		t.Fatalf("invalid sanitized key %q", key)
	}
	if again := ToolKey("my server", "read:all/items"); again != key {
		t.Fatalf("ToolKey must be deterministic: %q vs %q", key, again)
	}
	if other := ToolKey("my server", "write:all/items"); other == key {
		t.Fatal("different tools must map to different keys")
	}
	if plain := ToolKey("filesystem", "read_file"); plain != "mcp__filesystem__read_file" {
		t.Fatalf("valid names should stay readable: %q", plain)
	}
}

func TestToolInfoLookupPreservesAnnotations(t *testing.T) {
	reg := NewRegistry([]ToolInfo{{
		Server: "s", Name: "read", ReadOnlyHint: true,
	}})
	info, ok := reg.ToolInfo(ToolKey("s", "read"))
	if !ok || !info.ReadOnlyHint || info.Server != "s" || info.Name != "read" {
		t.Fatalf("unexpected info: %+v ok=%v", info, ok)
	}
	if _, ok := reg.ToolInfo("missing"); ok {
		t.Fatal("missing key should not resolve")
	}
}

func TestDefinitionsAreSortedByName(t *testing.T) {
	reg := NewRegistry([]ToolInfo{
		{Server: "zeta", Name: "b"},
		{Server: "alpha", Name: "z"},
		{Server: "alpha", Name: "a"},
	})
	defs := reg.Definitions()
	if len(defs) != 3 {
		t.Fatalf("got %d definitions", len(defs))
	}
	for i := 1; i < len(defs); i++ {
		if defs[i-1].Name > defs[i].Name {
			t.Fatalf("definitions not sorted: %q before %q", defs[i-1].Name, defs[i].Name)
		}
	}
	if defs[0].Name != "mcp__alpha__a" || defs[2].Name != "mcp__zeta__b" {
		t.Fatalf("unexpected order: %+v", defs)
	}
}
