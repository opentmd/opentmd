package shell

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

const DefaultTimeout = 60 * time.Second
const DefaultMaxOutput = 32 * 1024

// MaxTimeout bounds caller-supplied timeouts for agent shell tools.
const MaxTimeout = 10 * time.Minute

type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
	// TimedOut is set when the command was killed because its own timeout
	// elapsed (not when the caller's context was cancelled).
	TimedOut bool
	Timeout  time.Duration
}

func Run(ctx context.Context, command string, workDir string, timeout time.Duration, maxOutput int) (*Result, error) {
	return RunSandboxed(ctx, nil, command, workDir, timeout, maxOutput)
}

// RunSandboxed is Run with an optional sandbox (nil = unrestricted).
func RunSandboxed(ctx context.Context, sb *Sandbox, command string, workDir string, timeout time.Duration, maxOutput int) (*Result, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("command is empty")
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if maxOutput <= 0 {
		maxOutput = DefaultMaxOutput
	}

	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := sb.commandContext(ctx, command)
	if workDir != "" {
		cmd.Dir = workDir
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := &Result{
		Stdout: truncate(stdout.String(), maxOutput),
		Stderr: truncate(stderr.String(), maxOutput),
	}
	if err != nil {
		if parent.Err() == nil && ctx.Err() == context.DeadlineExceeded {
			// Keep the partial output: it usually shows where the command hung.
			res.TimedOut = true
			res.Timeout = timeout
			res.ExitCode = -1
			return res, nil
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		return res, fmt.Errorf("run command: %w", err)
	}
	return res, nil
}

// truncate keeps the head and the tail of s: build and test failures are
// usually reported at the end, while the start shows what was being run.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	head := max / 2
	tail := max - head
	for head > 0 && !utf8.RuneStart(s[head]) {
		head--
	}
	start := len(s) - tail
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[:head] + fmt.Sprintf("\n[... output truncated: %d bytes omitted ...]\n", start-head) + s[start:]
}

func FormatResult(res *Result) string {
	var sb strings.Builder
	if res.Stdout != "" {
		sb.WriteString("stdout:\n")
		sb.WriteString(res.Stdout)
	}
	if res.Stderr != "" {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString("stderr:\n")
		sb.WriteString(res.Stderr)
	}
	if res.TimedOut {
		fmt.Fprintf(&sb, "\n[command timed out after %s and was killed; output above is partial]", res.Timeout)
	}
	sb.WriteString(fmt.Sprintf("\nexit_code: %d", res.ExitCode))
	return sb.String()
}
