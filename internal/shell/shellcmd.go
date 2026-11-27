package shell

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

var (
	shellOnce sync.Once
	shellPath string
	shellArgs []string
)

// Shell returns the interpreter used to run tool commands and the arguments
// that precede the command string. On Windows PowerShell 7 (pwsh) is preferred
// over Windows PowerShell, matching atomcode's pwsh support; on Unix $SHELL is
// used when it is a real shell, falling back to bash and then sh.
func Shell() (string, []string) {
	shellOnce.Do(func() {
		shellPath, shellArgs = detectShell()
	})
	return shellPath, shellArgs
}

func detectShell() (string, []string) {
	if runtime.GOOS == "windows" {
		for _, name := range []string{"pwsh", "powershell"} {
			if p, err := exec.LookPath(name); err == nil {
				return p, []string{"-NoLogo", "-NonInteractive", "-Command"}
			}
		}
		return "cmd", []string{"/C"}
	}
	if sh := strings.TrimSpace(os.Getenv("OPENTMD_SHELL")); sh != "" {
		if p, err := exec.LookPath(sh); err == nil {
			return p, []string{"-c"}
		}
	}
	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" && !isFishOrCsh(sh) {
		if p, err := exec.LookPath(sh); err == nil {
			return p, []string{"-c"}
		}
	}
	for _, name := range []string{"bash", "sh"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, []string{"-c"}
		}
	}
	return "sh", []string{"-c"}
}

// isFishOrCsh reports whether the shell is incompatible with POSIX `-c`
// semantics used by the tool output contract.
func isFishOrCsh(path string) bool {
	base := strings.ToLower(path)
	base = base[strings.LastIndexAny(base, `/\`)+1:]
	return strings.HasPrefix(base, "fish") || strings.HasPrefix(base, "csh") || strings.HasPrefix(base, "tcsh")
}

// Command builds an exec.Cmd that runs command through the detected shell.
func Command(command string) *exec.Cmd {
	sh, args := Shell()
	return exec.Command(sh, append(args, command)...)
}

// CommandContext is Command bound to a context.
func CommandContext(ctx context.Context, command string) *exec.Cmd {
	sh, args := Shell()
	return exec.CommandContext(ctx, sh, append(args, command)...)
}
