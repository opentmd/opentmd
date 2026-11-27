package tool

import "testing"

func TestRegistryParallelSafeDefaults(t *testing.T) {
	r := NewRegistry(t.TempDir())
	for _, name := range []string{"read_file", "grep", "glob", "list_directory", "fetch_output"} {
		if !r.ParallelSafe(name) {
			t.Errorf("%s should be parallel-safe by default", name)
		}
	}
	for _, name := range []string{"write_file", "edit_file", "bash", "todo", "mcp__fs__read", "unknown_tool"} {
		if r.ParallelSafe(name) {
			t.Errorf("%s should not be parallel-safe by default", name)
		}
	}
}

func TestRegistryParallelSafeOverride(t *testing.T) {
	r := NewRegistry(t.TempDir())
	r.SetParallelSafe("read_file", false)
	if r.ParallelSafe("read_file") {
		t.Fatal("explicit false should override the default")
	}
	r.SetParallelSafe("custom_tool", true)
	if !r.ParallelSafe("custom_tool") {
		t.Fatal("explicit true should allow a custom tool")
	}
}
