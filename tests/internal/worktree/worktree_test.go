package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestParsePorcelain(t *testing.T) {
	out := `worktree /repo
HEAD 1234abc
branch refs/heads/main

worktree /repo-wt
HEAD def5678
detached

worktree /repo-bare
HEAD 9999999
bare
`
	list := ParsePorcelain(out)
	if len(list) != 3 {
		t.Fatalf("want 3 worktrees, got %d: %+v", len(list), list)
	}
	if list[0].Path != "/repo" || list[0].Branch != "main" || list[0].Head != "1234abc" {
		t.Fatalf("unexpected first: %+v", list[0])
	}
	if !list[1].Detached || list[1].Branch != "" {
		t.Fatalf("unexpected second: %+v", list[1])
	}
	if !list[2].Bare {
		t.Fatalf("unexpected third: %+v", list[2])
	}
	if got := list[0].Display(); got != "main  /repo" {
		t.Fatalf("Display = %q", got)
	}
}

func gitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("commit", "--allow-empty", "-q", "-m", "init")
	return dir
}

func TestWorktreeLifecycle(t *testing.T) {
	if !gitAvailable() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	dir := initRepo(t)

	if !Available(ctx, dir) {
		t.Fatal("expected repo to be available")
	}
	top, err := TopLevel(ctx, dir)
	if err != nil {
		t.Fatalf("TopLevel: %v", err)
	}
	if top == "" {
		t.Fatal("empty top level")
	}

	list, err := List(ctx, dir)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("want 1 worktree, got %d", len(list))
	}

	wt := filepath.Join(t.TempDir(), "wt")
	if err := Add(ctx, dir, wt, "feature", true); err != nil {
		t.Fatalf("Add: %v", err)
	}
	list, err = List(ctx, dir)
	if err != nil {
		t.Fatalf("List after add: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("want 2 worktrees, got %d: %+v", len(list), list)
	}
	found := false
	for _, w := range list {
		if w.Branch == "feature" {
			found = true
		}
	}
	if !found {
		t.Fatalf("feature worktree not listed: %+v", list)
	}

	if err := Remove(ctx, dir, wt, true); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	list, _ = List(ctx, dir)
	if len(list) != 1 {
		t.Fatalf("want 1 worktree after remove, got %d", len(list))
	}
}

func TestAddRequiresBranchWhenCreating(t *testing.T) {
	if !gitAvailable() {
		t.Skip("git not installed")
	}
	dir := initRepo(t)
	if err := Add(context.Background(), dir, filepath.Join(t.TempDir(), "wt"), "", true); err == nil {
		t.Fatal("expected error for empty branch")
	}
}
