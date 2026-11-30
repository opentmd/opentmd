// Package quality runs project check commands (build/vet/test) and reports evidence.
package quality

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/shell"
)

type Result struct {
	Command  string
	OK       bool
	Output   string // tail of combined output
	Duration time.Duration
}

const (
	checkTimeout = 5 * time.Minute
	tailBytes    = 4 * 1024
)

// Detect picks default check commands from project marker files.
func Detect(workDir string) []string {
	has := func(name string) bool { _, err := os.Stat(filepath.Join(workDir, name)); return err == nil }
	switch {
	case has("go.mod"):
		return []string{"go build ./...", "go vet ./..."}
	case has("Cargo.toml"):
		return []string{"cargo check"}
	case has("package.json"):
		if b, err := os.ReadFile(filepath.Join(workDir, "package.json")); err == nil && strings.Contains(string(b), `"test"`) {
			return []string{"npm test --silent"}
		}
	}
	return nil
}

// Run executes the commands in order and stops after the first failure.
func Run(ctx context.Context, workDir string, cmds []string) []Result {
	var out []Result
	for _, c := range cmds {
		start := time.Now()
		res, err := shell.Run(ctx, c, workDir, checkTimeout, 64*1024)
		r := Result{Command: c, Duration: time.Since(start)}
		switch {
		case err != nil:
			r.Output = err.Error()
		default:
			r.OK = res.ExitCode == 0
			r.Output = strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
			if res.TimedOut {
				r.Output = strings.TrimSpace(r.Output + "\n" + fmt.Sprintf("（命令超时 %s，已终止）", res.Timeout))
			}
		}
		if len(r.Output) > tailBytes {
			r.Output = "…" + r.Output[len(r.Output)-tailBytes:]
		}
		out = append(out, r)
		if !r.OK {
			break
		}
	}
	return out
}

// Format renders results; failures include the output tail.
func Format(rs []Result) string {
	if len(rs) == 0 {
		return "没有可运行的检查命令（在 config.toml 的 [quality] commands 中配置）"
	}
	var sb strings.Builder
	passed := true
	for _, r := range rs {
		mark := "✓"
		if !r.OK {
			mark, passed = "✗", false
		}
		fmt.Fprintf(&sb, "%s %s  (%.1fs)\n", mark, r.Command, r.Duration.Seconds())
		if !r.OK && r.Output != "" {
			sb.WriteString(r.Output + "\n")
		}
	}
	if passed {
		sb.WriteString("质量检查通过")
	} else {
		sb.WriteString("质量检查未通过")
	}
	return sb.String()
}
