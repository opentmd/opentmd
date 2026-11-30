package diagnostics

import (
	"context"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/config"
)

func TestZeroCollectorIsSafe(t *testing.T) {
	var c Collector
	out, err := c.Collect(context.Background(), "x.go", "error")
	if err != nil || out != "LSP not available." {
		t.Fatalf("Collect = %q, %v", out, err)
	}
	if got := c.StatusText(); got != "LSP: not initialized" {
		t.Fatalf("StatusText = %q", got)
	}
	// Must not panic without a manager.
	c.NotifyFileChanged(context.Background(), "x.go", "package x")
	c.SetEventHandler(nil)
	c.Close()
}

func TestDisabledCollector(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.LSP.Enabled = false
	c := NewCollector(t.TempDir(), cfg, nil)
	defer c.Close()
	out, err := c.Collect(context.Background(), "", "")
	if err != nil || !strings.Contains(out, "disabled") {
		t.Fatalf("Collect = %q, %v", out, err)
	}
	if st := c.Status(); st.Enabled {
		t.Fatalf("status reports enabled: %+v", st)
	}
	if c.StatusText() == "" {
		t.Fatal("empty status text")
	}
}
