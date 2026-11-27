package lsp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
)

func TestManagerStickyUnavailable(t *testing.T) {
	root := t.TempDir()
	cfg := Config{
		Enabled:    true,
		AutoDetect: false,
		Servers: map[string]config.LSPServerConfig{
			"go": {Command: "true"}, // starts, then exits without an LSP handshake
		},
	}
	m := NewManager(root, cfg, nil)

	if _, ok, err := m.EnsureServer(context.Background(), filepath.Join(root, "x.go")); ok || err != nil {
		t.Fatalf("expected unavailable server, ok=%v err=%v", ok, err)
	}
	if m.failed["go"] == "" {
		t.Fatal("startup failure should be recorded")
	}

	start := time.Now()
	if _, ok, err := m.EnsureServer(context.Background(), filepath.Join(root, "y.go")); ok || err != nil {
		t.Fatalf("second attempt should stay sticky, ok=%v err=%v", ok, err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("sticky failure must not restart the server")
	}

	st := m.Status()
	if !strings.Contains(st.Text, "不可用") {
		t.Fatalf("status should report unavailable server:\n%s", st.Text)
	}
}
