package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func has(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		ok := true
		for j, s := range seq {
			if args[i+j] != s {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func TestBwrapArgsPolicy(t *testing.T) {
	all := func(string) bool { return true }
	a := BwrapArgs(SandboxPolicy{Mode: SandboxWorkspaceWrite, WorkDir: "/w", ExtraWritable: []string{"/x"}}, "/home/u", all)
	for _, want := range [][]string{{"--ro-bind", "/", "/"}, {"--bind", "/w", "/w"}, {"--bind", "/x", "/x"}, {"--unshare-net"}, {"--tmpfs", "/home/u/.ssh"}, {"--chdir", "/w"}} {
		if !has(a, want...) {
			t.Errorf("missing %v in %v", want, a)
		}
	}
	r := BwrapArgs(SandboxPolicy{Mode: SandboxReadOnly, Network: true, WorkDir: "/w"}, "/home/u", all)
	if has(r, "--bind", "/w", "/w") || has(r, "--unshare-net") {
		t.Errorf("read-only/network policy wrong: %v", r)
	}
}

func TestNewSandboxRejectsBadMode(t *testing.T) {
	if _, err := NewSandbox(SandboxPolicy{Mode: "bogus"}); err == nil {
		t.Fatal("want error")
	}
}

func bwrapSandbox(t *testing.T, p SandboxPolicy) *Sandbox {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap not installed")
	}
	sb, err := NewSandbox(p)
	if err != nil {
		t.Skipf("bwrap unusable: %v", err)
	}
	return sb
}

func TestSandboxWriteConfinement(t *testing.T) {
	ws := t.TempDir()
	outside, err := os.MkdirTemp(os.Getenv("HOME"), "sbx-outside-")
	if err != nil {
		t.Skip("no writable HOME")
	}
	defer os.RemoveAll(outside)
	sb := bwrapSandbox(t, SandboxPolicy{WorkDir: ws})
	ctx := context.Background()

	if _, err := RunSandboxed(ctx, sb, "echo hi > in.txt", ws, 10*time.Second, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, "in.txt")); err != nil {
		t.Fatalf("workspace write should succeed: %v", err)
	}
	res, err := RunSandboxed(ctx, sb, "echo x > "+filepath.Join(outside, "o.txt"), ws, 10*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, serr := os.Stat(filepath.Join(outside, "o.txt")); serr == nil {
		t.Fatalf("write outside workspace must be blocked; res=%s", FormatResult(res))
	}
}

func TestSandboxReadOnlyBlocksWorkspaceWrite(t *testing.T) {
	ws := t.TempDir()
	sb := bwrapSandbox(t, SandboxPolicy{Mode: SandboxReadOnly, WorkDir: ws})
	_, _ = RunSandboxed(context.Background(), sb, "echo hi > f.txt", ws, 10*time.Second, 0)
	if _, err := os.Stat(filepath.Join(ws, "f.txt")); err == nil {
		t.Fatal("read-only must block writes")
	}
}

func TestSandboxJobRuns(t *testing.T) {
	ws := t.TempDir()
	sb := bwrapSandbox(t, SandboxPolicy{WorkDir: ws})
	j, err := NewJobManager().StartSandboxed(sb, "echo job-ok", ws)
	if err != nil {
		t.Fatal(err)
	}
	if out := j.Poll(2*time.Second, true); !strings.Contains(out, "job-ok") {
		t.Fatalf("output=%q", out)
	}
}
