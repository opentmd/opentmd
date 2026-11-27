package tui

import "testing"

func TestCutFieldPreservesArgs(t *testing.T) {
	_, rest := cutField("  /skills   add-tool  do X\n  then Y ")
	name, args := cutField(rest)
	if name != "add-tool" || args != "do X\n  then Y" {
		t.Fatalf("name=%q args=%q", name, args)
	}
	if name, args := cutField("/skills"); name != "/skills" || args != "" {
		t.Fatalf("name=%q args=%q", name, args)
	}
}
