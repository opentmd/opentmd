package pricing

import (
	"math"
	"testing"
)

func TestEstimateCostLookupOrder(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	// model wins over provider
	if got := EstimateCost("deepseek", "gpt-4o", 1_000_000, 1_000_000); !near(got, 12.5) {
		t.Fatalf("model rate: %v", got)
	}
	// provider used when model unknown
	if got := EstimateCost("claude", "unknown-model", 1_000_000, 0); !near(got, 3.0) {
		t.Fatalf("provider rate: %v", got)
	}
	// unknown both falls back to deepseek
	if got := EstimateCost("x", "y", 0, 1_000_000); !near(got, 1.10) {
		t.Fatalf("fallback rate: %v", got)
	}
	if got := EstimateCost("ollama", "llama3", 5000, 5000); got != 0 {
		t.Fatalf("local should be free: %v", got)
	}
}

func TestFormatCost(t *testing.T) {
	cases := map[float64]string{
		0:      "$0.00 (local/free)",
		-1:     "$0.00 (local/free)",
		0.0012: "$0.0012",
		1.234:  "$1.23",
	}
	for in, want := range cases {
		if got := FormatCost(in); got != want {
			t.Errorf("FormatCost(%v) = %q, want %q", in, got, want)
		}
	}
}
