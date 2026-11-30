package shell

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Sandbox modes.
const (
	SandboxWorkspaceWrite = "workspace-write"
	SandboxReadOnly       = "read-only"
)

// SandboxPolicy describes the restrictions applied to shell commands.
type SandboxPolicy struct {
	Mode          string   // workspace-write (default) | read-only
	Network       bool     // false unshares the network namespace
	WorkDir       string   // writable in workspace-write mode
	ExtraWritable []string // additional writable directories
}

// Sandbox runs commands inside bubblewrap (Linux). It is a second line of
// defence below the approval gates, not a replacement for them.
type Sandbox struct {
	policy SandboxPolicy
	bwrap  string
}

var (
	probeOnce sync.Once
	probePath string
	probeErr  error
)

// ErrSandboxUnavailable explains why the configured sandbox cannot be used.
type ErrSandboxUnavailable struct{ Reason string }

func (e *ErrSandboxUnavailable) Error() string {
	return "沙箱已启用但不可用: " + e.Reason + "（命令未执行；安装 bubblewrap 或在配置中关闭 [sandbox] enabled）"
}

func probeBwrap() (string, error) {
	probeOnce.Do(func() {
		if runtime.GOOS != "linux" {
			probeErr = &ErrSandboxUnavailable{Reason: "当前仅支持 Linux（" + runtime.GOOS + " 未实现）"}
			return
		}
		p, err := exec.LookPath("bwrap")
		if err != nil {
			probeErr = &ErrSandboxUnavailable{Reason: "未找到 bwrap（bubblewrap）"}
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, p, "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
			probeErr = &ErrSandboxUnavailable{Reason: fmt.Sprintf("bwrap 无法运行: %v %s", err, strings.TrimSpace(string(out)))}
			return
		}
		probePath = p
	})
	return probePath, probeErr
}

// NewSandbox returns a Sandbox or an *ErrSandboxUnavailable (fail-closed).
func NewSandbox(p SandboxPolicy) (*Sandbox, error) {
	if p.Mode == "" {
		p.Mode = SandboxWorkspaceWrite
	}
	if p.Mode != SandboxWorkspaceWrite && p.Mode != SandboxReadOnly {
		return nil, fmt.Errorf("未知的沙箱模式 %q（可选 %s | %s）", p.Mode, SandboxWorkspaceWrite, SandboxReadOnly)
	}
	path, err := probeBwrap()
	if err != nil {
		return nil, err
	}
	return &Sandbox{policy: p, bwrap: path}, nil
}

// Describe summarises the policy for status output.
func (s *Sandbox) Describe() string {
	if s == nil {
		return "off"
	}
	net := "network on"
	if !s.policy.Network {
		net = "network off"
	}
	return fmt.Sprintf("bwrap %s, %s", s.policy.Mode, net)
}

var maskedHomeDirs = []string{".ssh", ".aws", ".gnupg", ".kube"}

// BwrapArgs builds the bubblewrap arguments that precede the real command.
// It is pure (filesystem checks go through exists) so it is unit-testable.
func BwrapArgs(p SandboxPolicy, home string, exists func(string) bool) []string {
	args := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--unshare-pid", "--unshare-ipc", "--unshare-uts",
		"--die-with-parent", "--new-session",
	}
	if !p.Network {
		args = append(args, "--unshare-net")
	}
	if p.Mode != SandboxReadOnly {
		writable := []string{}
		if p.WorkDir != "" {
			writable = append(writable, p.WorkDir)
		}
		writable = append(writable, p.ExtraWritable...)
		for _, w := range writable {
			if w != "" && exists(w) {
				args = append(args, "--bind", w, w)
			}
		}
	}
	// Mask credential dirs last so they hide anything bound above.
	for _, d := range maskedHomeDirs {
		dir := filepath.Join(home, d)
		if home != "" && exists(dir) && !within(p.WorkDir, dir) {
			args = append(args, "--tmpfs", dir)
		}
	}
	if p.WorkDir != "" {
		args = append(args, "--chdir", p.WorkDir)
	}
	return args
}

// within reports whether target is dir or lives under dir.
func within(target, dir string) bool {
	if target == "" {
		return false
	}
	rel, err := filepath.Rel(dir, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// commandContext builds the sandboxed command (plain when s is nil).
func (s *Sandbox) commandContext(ctx context.Context, command string) *exec.Cmd {
	if s == nil {
		return CommandContext(ctx, command)
	}
	sh, shArgs := Shell()
	home, _ := os.UserHomeDir()
	p := s.policy
	if p.WorkDir != "" {
		if abs, err := filepath.EvalSymlinks(p.WorkDir); err == nil {
			p.WorkDir = abs
		}
	}
	args := BwrapArgs(p, home, pathExists)
	args = append(args, "--", sh)
	args = append(args, shArgs...)
	args = append(args, command)
	return exec.CommandContext(ctx, s.bwrap, args...)
}
