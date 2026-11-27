package agent

import "testing"

func TestEstimateTokens(t *testing.T) {
	if got := estimateTokens("abcdefgh"); got != 2 {
		t.Fatalf("ascii: %d", got)
	}
	if got := estimateTokens("你好世界"); got != 4 {
		t.Fatalf("cjk: %d", got)
	}
}

func TestContextWindow(t *testing.T) {
	if contextWindow("claude-sonnet") != 200_000 || contextWindow("unknown") != 128_000 {
		t.Fatal("unexpected window")
	}
}

func TestSetEffort(t *testing.T) {
	a := &Agent{}
	if err := a.SetEffort("HIGH"); err != nil || a.Effort() != "high" {
		t.Fatalf("effort: %v %q", err, a.Effort())
	}
	if err := a.SetEffort("off"); err != nil || a.Effort() != "" {
		t.Fatal("off should clear")
	}
	if a.SetEffort("max") == nil {
		t.Fatal("invalid level accepted")
	}
}
