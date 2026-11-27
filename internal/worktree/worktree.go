// Package worktree manages git worktrees for the workspace repository.
//
// It shells out to git so it works with any installed version that supports
// `git worktree` (2.5+). All functions take the directory to run git in.
package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Worktree is one entry of `git worktree list --porcelain`.
type Worktree struct {
	Path     string
	Head     string
	Branch   string // short branch name, empty when detached or bare
	Bare     bool
	Detached bool
}

// Display returns a compact one-line label.
func (w Worktree) Display() string {
	name := w.Branch
	if name == "" {
		if w.Bare {
			name = "(bare)"
		} else if w.Detached {
			name = "(detached)"
		} else {
			name = "(unknown)"
		}
	}
	return fmt.Sprintf("%s  %s", name, w.Path)
}

// Available reports whether git is installed and dir is inside a work tree.
func Available(ctx context.Context, dir string) bool {
	out, err := git(ctx, dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// List returns the repository's worktrees.
func List(ctx context.Context, dir string) ([]Worktree, error) {
	out, err := git(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("git worktree list: %w", err)
	}
	return ParsePorcelain(out), nil
}

// ParsePorcelain parses `git worktree list --porcelain` output.
func ParsePorcelain(out string) []Worktree {
	var list []Worktree
	var cur *Worktree
	flush := func() {
		if cur != nil && cur.Path != "" {
			list = append(list, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			flush()
			cur = &Worktree{Path: strings.TrimPrefix(line, "worktree ")}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			b := strings.TrimPrefix(line, "branch ")
			cur.Branch = strings.TrimPrefix(b, "refs/heads/")
		case line == "bare":
			cur.Bare = true
		case line == "detached":
			cur.Detached = true
		}
	}
	flush()
	return list
}

// Add creates a worktree at path. When createBranch is true, branch is the new
// branch name (-b); otherwise branch (if non-empty) is the existing ref to
// check out.
func Add(ctx context.Context, dir, path, branch string, createBranch bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("worktree path is required")
	}
	args := []string{"worktree", "add"}
	if createBranch {
		if strings.TrimSpace(branch) == "" {
			return fmt.Errorf("new branch name is required when creating a worktree branch")
		}
		args = append(args, "-b", branch, path)
	} else {
		args = append(args, path)
		if strings.TrimSpace(branch) != "" {
			args = append(args, branch)
		}
	}
	if out, err := git(ctx, dir, args...); err != nil {
		return fmt.Errorf("git %s: %s", strings.Join(args, " "), firstLine(out, err))
	}
	return nil
}

// Remove deletes the worktree at path. force allows removing one with local
// changes.
func Remove(ctx context.Context, dir, path string, force bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("worktree path is required")
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, path)
	if out, err := git(ctx, dir, args...); err != nil {
		return fmt.Errorf("git %s: %s", strings.Join(args, " "), firstLine(out, err))
	}
	return nil
}

// Prune removes stale worktree administrative files.
func Prune(ctx context.Context, dir string) error {
	if out, err := git(ctx, dir, "worktree", "prune"); err != nil {
		return fmt.Errorf("git worktree prune: %s", firstLine(out, err))
	}
	return nil
}

// TopLevel returns the repository root for dir.
func TopLevel(ctx context.Context, dir string) (string, error) {
	out, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s", firstLine(out, err))
	}
	return strings.TrimSpace(out), nil
}

func firstLine(out string, err error) string {
	s := strings.TrimSpace(out)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if s != "" {
		return s
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return strings.TrimRight(buf.String(), "\n"), err
}
