package tool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/session"
)

func testRuntime(t *testing.T, dir string) *Runtime {
	t.Helper()
	r := &Runtime{Registry: *NewRegistry(dir), findings: &findingLog{}}
	return r
}

func jsonArg(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustWriteFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestParallelEditFiles(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "a.txt"), "alpha\nbeta\n")
	mustWriteFile(t, filepath.Join(dir, "b.txt"), "gamma\n")
	r := testRuntime(t, dir)
	ctx := context.Background()

	args := jsonArg(t, map[string]any{"edits": []map[string]any{
		{"path": "a.txt", "old_string": "beta", "new_string": "BETA"},
		{"path": "b.txt", "old_string": "gamma", "new_string": "GAMMA"},
	}})
	out, err := r.parallelEditFiles(ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a.txt") || !strings.Contains(out, "b.txt") {
		t.Fatalf("unexpected output: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "alpha\nBETA\n" {
		t.Fatalf("a.txt not edited: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(b) != "GAMMA\n" {
		t.Fatalf("b.txt not edited: %q", b)
	}

	// A missing old_string must abort the whole batch.
	args = jsonArg(t, map[string]any{"edits": []map[string]any{
		{"path": "a.txt", "old_string": "BETA", "new_string": "beta"},
		{"path": "b.txt", "old_string": "missing", "new_string": "x"},
	}})
	if _, err := r.parallelEditFiles(ctx, args); err == nil {
		t.Fatal("expected error for missing old_string")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "alpha\nBETA\n" {
		t.Fatalf("failed batch modified a.txt: %q", b)
	}

	// Ambiguous match without replace_all is rejected.
	mustWriteFile(t, filepath.Join(dir, "c.txt"), "x x\n")
	args = jsonArg(t, map[string]any{"edits": []map[string]any{
		{"path": "c.txt", "old_string": "x", "new_string": "y"},
	}})
	if _, err := r.parallelEditFiles(ctx, args); err == nil {
		t.Fatal("expected ambiguity error")
	}
	args = jsonArg(t, map[string]any{"edits": []map[string]any{
		{"path": "c.txt", "old_string": "x", "new_string": "y", "replace_all": true},
	}})
	if _, err := r.parallelEditFiles(ctx, args); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "c.txt")); string(b) != "y y\n" {
		t.Fatalf("replace_all failed: %q", b)
	}
}

func TestReportFinding(t *testing.T) {
	r := testRuntime(t, t.TempDir())
	ctx := context.Background()
	if _, err := r.reportFinding(ctx, jsonArg(t, map[string]any{
		"title": "SQL injection", "severity": "HIGH", "file": "db.go", "line": 42,
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reportFinding(ctx, jsonArg(t, map[string]any{"title": "nit"})); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reportFinding(ctx, jsonArg(t, map[string]any{"title": "bad", "severity": "urgent"})); err == nil {
		t.Fatal("expected severity error")
	}
	items := r.Findings()
	if len(items) != 2 {
		t.Fatalf("want 2 findings, got %d", len(items))
	}
	if items[0].Severity != "high" || items[1].Severity != "medium" {
		t.Fatalf("unexpected severities: %+v", items)
	}
	summary := r.FindingsSummary()
	if !strings.Contains(summary, "SQL injection") || !strings.Contains(summary, "db.go:42") {
		t.Fatalf("unexpected summary: %s", summary)
	}
}

func TestAskUser(t *testing.T) {
	r := testRuntime(t, t.TempDir())
	ctx := context.Background()

	// Without a handler the model is told to proceed on its own.
	if _, err := r.askUser(ctx, jsonArg(t, map[string]any{"question": "which?"})); err == nil {
		t.Fatal("expected error without an ask handler")
	}
	out, err := r.askUser(ctx, jsonArg(t, map[string]any{"question": "which?", "default": "a"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "default answer: a") {
		t.Fatalf("unexpected output: %s", out)
	}

	var got AskRequest
	r.SetAskHandler(func(_ context.Context, req AskRequest) (string, error) {
		got = req
		return "option-b", nil
	})
	out, err = r.askUser(ctx, jsonArg(t, map[string]any{
		"question": "which?", "options": []string{"option-a", "option-b"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "user answered: option-b") {
		t.Fatalf("unexpected output: %s", out)
	}
	if len(got.Options) != 2 || got.Question != "which?" {
		t.Fatalf("handler received %+v", got)
	}
}

func TestMemoryTool(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	r := testRuntime(t, dir)
	ctx := context.Background()

	if _, err := r.memoryTool(ctx, jsonArg(t, map[string]any{"action": "add", "content": "always run gofmt"})); err != nil {
		t.Fatal(err)
	}
	if _, err := r.memoryTool(ctx, jsonArg(t, map[string]any{"action": "add", "content": "use tabs", "scope": "global"})); err != nil {
		t.Fatal(err)
	}
	out, err := r.memoryTool(ctx, jsonArg(t, map[string]any{"action": "list"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "always run gofmt") {
		t.Fatalf("project memory missing: %s", out)
	}
	out, err = r.memoryTool(ctx, jsonArg(t, map[string]any{"action": "list", "scope": "global"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "use tabs") {
		t.Fatalf("global memory missing: %s", out)
	}
	out, err = r.memoryTool(ctx, jsonArg(t, map[string]any{"action": "forget", "keyword": "gofmt"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "removed 1") {
		t.Fatalf("unexpected forget output: %s", out)
	}
}

func TestScheduleTools(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := testRuntime(t, t.TempDir())
	ctx := context.Background()

	out, err := r.scheduleCreate(ctx, jsonArg(t, map[string]any{"prompt": "run tests", "every": "30m"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "every 30m") {
		t.Fatalf("unexpected create output: %s", out)
	}
	list, err := r.scheduleList(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(list, "run tests") {
		t.Fatalf("schedule list missing task: %s", list)
	}
	if _, err := r.scheduleUpdate(ctx, jsonArg(t, map[string]any{"id": "1", "every": "2h"})); err != nil {
		t.Fatal(err)
	}
	list, _ = r.scheduleList(ctx, nil)
	if !strings.Contains(list, "2h") {
		t.Fatalf("interval not updated: %s", list)
	}
	if _, err := r.scheduleDelete(ctx, jsonArg(t, map[string]any{"id": "1"})); err != nil {
		t.Fatal(err)
	}
	list, _ = r.scheduleList(ctx, nil)
	if strings.Contains(list, "run tests") {
		t.Fatalf("task not deleted: %s", list)
	}
}

func TestRecallAndListSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := config.DefaultConfig()
	store, err := session.NewIsolatedStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.New(); err != nil {
		t.Fatal(err)
	}
	if err := store.AddMessage("user", "how do I fix the flaky parser test?"); err != nil {
		t.Fatal(err)
	}

	r := testRuntime(t, t.TempDir())
	r.opts.Sessions = store

	out, err := r.listSessions(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "flaky parser") && !strings.Contains(out, "*") {
		t.Fatalf("unexpected list output: %s", out)
	}
	out, err = r.recall(context.Background(), jsonArg(t, map[string]any{"query": "flaky parser"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "flaky parser") {
		t.Fatalf("recall missed the message: %s", out)
	}
	out, err = r.recall(context.Background(), jsonArg(t, map[string]any{"query": "zzz-not-there"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no matches") {
		t.Fatalf("unexpected empty result: %s", out)
	}
}

func TestRepoArchitecture(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "go.mod"), "module example.com/x\n")
	mustWriteFile(t, filepath.Join(dir, "main.go"), "package main\n")
	mustMkdirAll(t, filepath.Join(dir, "internal", "pkg"))
	mustWriteFile(t, filepath.Join(dir, "internal", "pkg", "x.go"), "package pkg\n")
	mustMkdirAll(t, filepath.Join(dir, "node_modules", "dep"))

	r := testRuntime(t, dir)
	out, err := r.repoArchitecture(context.Background(), jsonArg(t, map[string]any{"depth": 2}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"go.mod", "main.go", ".go", "internal/"} {
		if !strings.Contains(out, want) {
			t.Fatalf("architecture output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "node_modules") {
		t.Fatalf("skipped dir leaked into output:\n%s", out)
	}
	if got := r.RepoArchitecture(1); !strings.Contains(got, "go.mod") {
		t.Fatalf("RepoArchitecture helper failed: %s", got)
	}
}

func TestTodoSources(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "a.go"), "package a\n// TODO(alice): handle nil\n// FIXME later\n")
	r := testRuntime(t, dir)
	out, err := r.todoSources(context.Background(), jsonArg(t, map[string]any{"max_results": 10}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "TODO") || !strings.Contains(out, "FIXME") {
		t.Fatalf("markers missing: %s", out)
	}
	out, err = r.todoSources(context.Background(), jsonArg(t, map[string]any{"pattern": "TODO\\(alice\\)"}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "FIXME") {
		t.Fatalf("custom pattern not applied: %s", out)
	}
}

func TestImportPatch(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "a.txt"), "one\ntwo\n")
	r := testRuntime(t, dir)
	patch := "--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,2 @@\n one\n-two\n+three\n"
	patchPath := filepath.Join(dir, "change.patch")
	mustWriteFile(t, patchPath, patch)

	ctx := context.Background()
	out, err := r.importPatch(ctx, jsonArg(t, map[string]any{"path": "change.patch", "check_only": true}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "check only") {
		t.Fatalf("unexpected check output: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\ntwo\n" {
		t.Fatalf("check_only modified the file: %q", b)
	}
	if _, err := r.importPatch(ctx, jsonArg(t, map[string]any{"path": "change.patch"})); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\nthree\n" {
		t.Fatalf("patch not applied: %q", b)
	}
}

func TestExtraToolsRegistered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	r, err := NewRuntime(dir, Options{Config: config.DefaultConfig(), AutoApprove: true})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, d := range r.Definitions() {
		names[d.Name] = true
	}
	for _, want := range []string{
		"recall", "list_sessions", "memory", "repo_architecture", "parallel_edit_files",
		"import_patch", "report_finding", "ask_user", "todowrite", "todo_sources",
		"schedule_create", "schedule_list", "schedule_update", "schedule_delete",
	} {
		if !names[want] {
			t.Errorf("tool %q not registered", want)
		}
	}
	if len(r.Findings()) != 0 {
		t.Fatal("fresh runtime should have no findings")
	}
	_ = time.Now()
}
