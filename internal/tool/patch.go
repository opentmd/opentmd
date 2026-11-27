package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

func (r *Runtime) registerPatchTools() {
	r.Register(llm.ToolDefinition{
		Name: "apply_patch",
		Description: "Apply a unified diff (git format) to the workspace atomically: the patch is validated first and nothing is " +
			"changed if any hunk fails. Prefer for multi-file or multi-hunk edits. Set check_only to validate without applying.",
		Parameters: objParam(map[string]any{
			"patch":      strParam("Unified diff text (as produced by git diff)"),
			"check_only": map[string]any{"type": "boolean", "description": "Only validate, do not modify files"},
		}, "patch"),
	}, r.applyPatch)
	r.Register(llm.ToolDefinition{
		Name:        "git_status",
		Description: "Show branch, changed files and diff stat of the workspace repository.",
		Parameters:  objParam(map[string]any{}),
	}, r.gitStatus)
}

type applyPatchArgs struct {
	Patch     string `json:"patch"`
	CheckOnly bool   `json:"check_only"`
}

func (r *Runtime) git(ctx context.Context, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = r.WorkDir()
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimRight(out.String(), "\n"), err
}

func (r *Runtime) applyPatch(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[applyPatchArgs](args, "apply_patch")
	if err != nil {
		return "", err
	}
	patch := a.Patch
	if strings.TrimSpace(patch) == "" {
		return "", fmt.Errorf("apply_patch: empty patch")
	}
	if !strings.HasSuffix(patch, "\n") {
		patch += "\n"
	}
	tmp, err := os.CreateTemp("", "opentmd-*.patch")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(patch); err != nil {
		tmp.Close()
		return "", err
	}
	tmp.Close()

	flags := []string{"apply", "--whitespace=nowarn"}
	if out, err := r.git(ctx, "", append(flags, "--check", tmp.Name())...); err != nil {
		return "", fmt.Errorf("apply_patch: patch does not apply, no files changed:\n%s", out)
	}
	stat, _ := r.git(ctx, "", "apply", "--stat", tmp.Name())
	if a.CheckOnly {
		return "patch applies cleanly (check only)\n" + stat, nil
	}
	if out, err := r.git(ctx, "", append(flags, tmp.Name())...); err != nil {
		return "", fmt.Errorf("apply_patch: %s", out)
	}
	return "patch applied\n" + stat, nil
}

func (r *Runtime) gitStatus(ctx context.Context, _ json.RawMessage) (string, error) {
	out, err := r.git(ctx, "", "status", "--short", "--branch")
	if err != nil {
		return "", fmt.Errorf("git_status: %s", out)
	}
	if stat, _ := r.git(ctx, "", "diff", "--stat", "HEAD"); stat != "" {
		out += "\n\n" + stat
	}
	return out, nil
}
