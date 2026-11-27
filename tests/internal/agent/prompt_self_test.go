package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/tool"
)

func TestBuildSystemPromptUsesRegisteredFragmentOrder(t *testing.T) {
	a := &Agent{}
	a.RegisterPromptFragment(PromptFragment{Name: "zeta", Priority: 75, Render: func() string { return "ZETA" }})
	a.RegisterPromptFragment(PromptFragment{Name: "alpha", Priority: 65, Render: func() string { return "ALPHA" }})

	out := buildSystemPrompt(promptInputs{
		WorkDir: t.TempDir(),
		Mode:    ModePlan,
		Skills:  "SKILLS",
		Memory:  "MEMORY",
	}, a.promptFragmentSnapshot())

	for _, want := range []string{"Mode: PLAN", "ALPHA", "ZETA", "SKILLS", "MEMORY"} {
		if !strings.Contains(out, want) {
			t.Fatalf("prompt missing %q:\n%s", want, out)
		}
	}
	order := []string{"Mode: PLAN", "ALPHA", "ZETA", "SKILLS", "MEMORY"}
	last := -1
	for _, marker := range order {
		idx := strings.Index(out, marker)
		if idx <= last {
			t.Fatalf("%q out of order in prompt:\n%s", marker, out)
		}
		last = idx
	}
}

func TestDescribeSelfToolIsReadOnlyAndInformative(t *testing.T) {
	rt := &tool.Runtime{Registry: *tool.NewRegistry(t.TempDir())}
	a := &Agent{tools: rt}
	a.registerSelfTool()

	found := false
	for _, d := range rt.Definitions() {
		if d.Name == "describe_self" {
			found = true
		}
	}
	if !found {
		t.Fatal("describe_self should be registered")
	}
	if !rt.ParallelSafe("describe_self") {
		t.Fatal("describe_self should be parallel-safe")
	}

	out, err := a.describeSelf(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# OpenTMD self-description", "## Tools", "## Skills", "## Memory", "How to change state", "describe_self"} {
		if !strings.Contains(out, want) {
			t.Fatalf("self-description missing %q:\n%s", want, out)
		}
	}
}
