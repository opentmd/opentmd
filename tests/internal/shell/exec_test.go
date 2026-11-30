package shell

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTruncateKeepsHeadAndTail(t *testing.T) {
	s := "HEAD" + strings.Repeat("x", 1000) + "TAIL"
	out := truncate(s, 100)
	if !strings.HasPrefix(out, "HEAD") || !strings.HasSuffix(out, "TAIL") || !strings.Contains(out, "bytes omitted") {
		t.Fatalf("unexpected truncation: %q", out)
	}
}

func TestRunTimeoutKeepsPartialOutput(t *testing.T) {
	res, err := Run(context.Background(), "echo started; sleep 5", t.TempDir(), 300*time.Millisecond, 0)
	if err != nil {
		t.Fatalf("timeout should not be an error: %v", err)
	}
	if !res.TimedOut || !strings.Contains(res.Stdout, "started") {
		t.Fatalf("res = %+v", res)
	}
	if !strings.Contains(FormatResult(res), "timed out") {
		t.Fatalf("format: %q", FormatResult(res))
	}
}

func TestRunCallerCancelIsError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(ctx, "sleep 5", t.TempDir(), time.Minute, 0); err == nil {
		t.Fatal("cancelled parent context must surface as an error, not a timeout")
	}
}

func TestRunEmptyCommand(t *testing.T) {
	if _, err := Run(context.Background(), "   ", "", 0, 0); err == nil {
		t.Fatal("empty command must fail")
	}
}

func TestTruncateRespectsUTF8(t *testing.T) {
	s := strings.Repeat("中", 100)
	out := truncate(s, 31)
	if !utf8.ValidString(out) {
		t.Fatalf("invalid UTF-8: %q", out)
	}
}

func TestKillAll(t *testing.T) {
	m := NewJobManager()
	j, err := m.Start("sleep 30", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.KillAll()
	out := j.Poll(5*time.Second, true)
	if !strings.Contains(out, "exit") && !strings.Contains(out, "kill") {
		t.Fatalf("job still running after KillAll: %q", out)
	}
}
