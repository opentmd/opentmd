package tool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

func call(t *testing.T, h Handler, args string) string {
	t.Helper()
	out, err := h(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("args %s: %v", args, err)
	}
	return out
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func newTestRuntime(t *testing.T, dir string) *Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	rt, err := NewRuntime(dir, Options{AutoApprove: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestRegistryReadWriteList(t *testing.T) {
	dir := t.TempDir()
	r := NewRegistry(dir)
	if out := call(t, r.writeFile, `{"path":"sub/a.txt","content":"l1\nl2\nl3\n"}`); !strings.Contains(out, "wrote sub/a.txt (9 bytes)") {
		t.Fatalf("write: %q", out)
	}
	if out := call(t, r.readFile, `{"path":"sub/a.txt"}`); out != "l1\nl2\nl3\n" {
		t.Fatalf("read: %q", out)
	}
	if out := call(t, r.readFile, `{"path":"sub/a.txt","offset":2,"limit":1}`); !strings.HasPrefix(out, "     2\tl2") {
		t.Fatalf("paged read: %q", out)
	}
	if out := call(t, r.listDir, `{}`); !strings.Contains(out, "[dir]  sub") {
		t.Fatalf("list root: %q", out)
	}
	if out := call(t, r.listDir, `{"path":"sub"}`); !strings.Contains(out, "[file] a.txt") {
		t.Fatalf("list sub: %q", out)
	}
	if _, err := r.readFile(context.Background(), json.RawMessage(`{"path":"../escape"}`)); err == nil {
		t.Fatal("reading outside the workspace must fail")
	}
	if _, err := r.writeFile(context.Background(), json.RawMessage(`{"path":`)); err == nil {
		t.Fatal("malformed args must fail")
	}
}

func TestRegistryGrepGlob(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"pkg/a.go": "package pkg\nfunc Needle() {}\n", "b.txt": "x"})
	r := NewRegistry(dir)
	if out := call(t, r.grepTool, `{"pattern":"Needle","path":"pkg"}`); !strings.Contains(out, "a.go:2:") {
		t.Fatalf("grep: %q", out)
	}
	if out := call(t, r.globTool, `{"pattern":"**/*.go"}`); !strings.Contains(out, "pkg/a.go") || strings.Contains(out, "b.txt") {
		t.Fatalf("glob: %q", out)
	}
	if _, err := r.grepTool(context.Background(), json.RawMessage(`{"pattern":"x","path":"../.."}`)); err == nil {
		t.Fatal("grep outside workspace must fail")
	}
}

func TestRegistryBash(t *testing.T) {
	r := NewRegistry(t.TempDir())
	out := call(t, r.bash, `{"command":"echo out; echo err 1>&2; exit 3"}`)
	for _, want := range []string{"stdout:\nout", "stderr:\nerr", "exit_code: 3"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if _, err := r.bash(context.Background(), json.RawMessage(`{"command":"  "}`)); err == nil {
		t.Fatal("empty command must fail")
	}
}

func TestSearchReplace(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.go": "old old", "b.go": "keep", "c.txt": "old"})
	if err := os.Chmod(filepath.Join(dir, "a.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry(dir)
	var backedUp []string
	r.SetBeforeWrite(func(p string) error { backedUp = append(backedUp, filepath.Base(p)); return nil })

	out := call(t, r.searchReplace, `{"search":"old","replace":"new","glob":"*.go"}`)
	if !strings.Contains(out, "updated 1 file(s)") || !strings.Contains(out, "a.go") {
		t.Fatalf("out: %q", out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "a.go"))
	if err != nil || string(data) != "new new" {
		t.Fatalf("a.go = %q %v", data, err)
	}
	if st, err := os.Stat(filepath.Join(dir, "a.go")); err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("mode not preserved: %v %v", st.Mode(), err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "c.txt")); string(data) != "old" {
		t.Fatal("glob filter ignored")
	}
	if len(backedUp) != 1 || backedUp[0] != "a.go" {
		t.Fatalf("backup hook calls = %v", backedUp)
	}
	if out := call(t, r.searchReplace, `{"search":"absent","replace":"x"}`); out != "no occurrences found" {
		t.Fatalf("out: %q", out)
	}
	if _, err := r.searchReplace(context.Background(), json.RawMessage(`{"search":"","replace":"x"}`)); err == nil {
		t.Fatal("empty search must be rejected")
	}
}

func TestToolboxEnableDisable(t *testing.T) {
	r := NewRegistry(t.TempDir())
	if n := r.SetToolEnabled("*_file", false); n < 3 {
		t.Fatalf("wildcard matched %d tools", n)
	}
	for _, d := range r.Definitions() {
		if strings.HasSuffix(d.Name, "_file") {
			t.Fatalf("%s still visible", d.Name)
		}
	}
	if _, err := r.Execute(context.Background(), llm.ToolCall{Name: "read_file", Arguments: `{"path":"x"}`}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled tool executed: %v", err)
	}
	if got := r.DisabledPatterns(); len(got) != 1 || got[0] != "*_file" {
		t.Fatalf("patterns = %v", got)
	}
	if got := r.DisabledTools(); len(got) < 3 {
		t.Fatalf("disabled = %v", got)
	}
	if n := r.SetToolEnabled("*_file", true); n < 3 || len(r.DisabledTools()) != 0 || len(r.DisabledPatterns()) != 0 {
		t.Fatalf("re-enable failed: n=%d", n)
	}
	if r.SetToolEnabled("  ", false) != 0 || r.SetToolEnabled("nope", false) != 0 {
		t.Fatal("blank/unknown patterns must match nothing")
	}
}

func TestRegistryAliasesAndUnknown(t *testing.T) {
	r := NewRegistry(t.TempDir())
	if _, err := r.Execute(context.Background(), llm.ToolCall{Name: "run_shell", Arguments: `{"command":"echo hi"}`}); err != nil {
		t.Fatalf("run_shell alias: %v", err)
	}
	for _, d := range r.Definitions() {
		if d.Name == "run_shell" || d.Name == "list_dir" {
			t.Fatalf("alias %s exposed to the model", d.Name)
		}
	}
	if _, err := r.Execute(context.Background(), llm.ToolCall{Name: "nope"}); err == nil {
		t.Fatal("unknown tool must fail")
	}
}

func TestTodoTool(t *testing.T) {
	rt := newTestRuntime(t, t.TempDir())
	if out := call(t, rt.todoTool, `{"action":"list"}`); out != "No tasks." {
		t.Fatalf("empty list: %q", out)
	}
	call(t, rt.todoTool, `{"action":"add","content":"write tests"}`)
	call(t, rt.todoTool, `{"action":"add","content":"  "}`)
	call(t, rt.todoTool, `{"action":"update","id":1,"status":"completed"}`)
	call(t, rt.todoTool, `{"action":"update","id":2,"status":"in_progress"}`)
	want := "[x] 1. write tests\n[>] 2. Untitled task"
	if got := rt.TodoSummary(); got != want {
		t.Fatalf("summary = %q", got)
	}
	for _, bad := range []string{
		`{"action":"update","status":"completed"}`,
		`{"action":"update","id":1}`,
		`{"action":"update","id":1,"status":"done"}`,
		`{"action":"update","id":9,"status":"pending"}`,
		`{"action":"remove"}`,
	} {
		if _, err := rt.todoTool(context.Background(), json.RawMessage(bad)); err == nil {
			t.Errorf("%s should fail", bad)
		}
	}
}

func TestJobTools(t *testing.T) {
	rt := newTestRuntime(t, t.TempDir())
	out := call(t, rt.bashStart, `{"command":"echo started; sleep 30"}`)
	if !strings.HasPrefix(out, "job_id: ") {
		t.Fatalf("start: %q", out)
	}
	id := strings.TrimSpace(strings.SplitN(strings.TrimPrefix(out, "job_id: "), "\n", 2)[0])
	call(t, rt.bashPoll, `{"job_id":"`+id+`"}`)
	if out := call(t, rt.bashKill, `{"job_id":"`+id+`"}`); out != "killed "+id {
		t.Fatalf("kill: %q", out)
	}
	if out := call(t, rt.bashPoll, `{"job_id":"`+id+`","wait_until":"exit","wait_ms":5000}`); !strings.Contains(out, "exit") && !strings.Contains(out, "kill") {
		t.Fatalf("poll after kill: %q", out)
	}
	if _, err := rt.bashPoll(context.Background(), json.RawMessage(`{"job_id":"missing"}`)); err == nil {
		t.Fatal("unknown job must fail")
	}
}

func TestFileHistoryUndoCoversAllWriteTools(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.txt": "orig", "b.txt": "orig"})
	rt := newTestRuntime(t, dir)
	if _, err := rt.UndoLastTurn(); err == nil {
		t.Fatal("undo before init must fail")
	}
	if err := rt.InitFileHistory("test-session"); err != nil {
		t.Fatal(err)
	}
	rt.BeginTurn(0)
	call(t, rt.editFile, `{"path":"a.txt","old_string":"orig","new_string":"changed"}`)
	call(t, rt.searchReplace, `{"search":"orig","replace":"changed","glob":"b.txt"}`)
	restored, err := rt.UndoLastTurn()
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 2 {
		t.Fatalf("restored = %v", restored)
	}
	for _, f := range []string{"a.txt", "b.txt"} {
		if data, _ := os.ReadFile(filepath.Join(dir, f)); string(data) != "orig" {
			t.Fatalf("%s not restored: %q", f, data)
		}
	}
	if err := rt.ResetFileHistory(); err != nil {
		t.Fatal(err)
	}
}

func TestPlanModeHidesWriteTools(t *testing.T) {
	rt := newTestRuntime(t, t.TempDir())
	rt.SetPlanMode(true)
	if !rt.PlanMode() {
		t.Fatal("plan mode not set")
	}
	for _, d := range rt.Definitions() {
		if planModeBlockedTool(d.Name) {
			t.Fatalf("%s visible in plan mode", d.Name)
		}
	}
	if rt.SafeToRunConcurrently(llm.ToolCall{Name: "bash", Arguments: `{"command":"ls"}`}) {
		t.Fatal("bash must never run concurrently")
	}
	if !rt.SafeToRunConcurrently(llm.ToolCall{Name: "read_file", Arguments: `{"path":"x"}`}) {
		t.Fatal("in-workspace read_file should be concurrent-safe")
	}
	rt.SetPlanMode(false)
	rt.SetAutoApprove(false)
	if rt.AutoApprove() {
		t.Fatal("auto-approve still on")
	}
}

func TestCodeGraphTools(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.22\n",
		"main.go": "package main\n\nfunc main() { helper() }\n\nfunc helper() { leaf() }\n\nfunc leaf() {}\n",
	})
	rt := newTestRuntime(t, dir)
	if rt.graph == nil {
		t.Skip("code graph unavailable")
	}
	checks := []struct {
		h    Handler
		args string
		want string
	}{
		{rt.traceCallers, `{"symbol":"leaf"}`, "helper"},
		{rt.traceCallees, `{"symbol":"main","depth":3}`, "leaf"},
		{rt.findReferences, `{"symbol":"helper"}`, "main.go"},
		{rt.traceChain, `{"from":"main","to":"leaf"}`, "helper"},
		{rt.blastRadius, `{"symbol":"leaf"}`, "main"},
		{rt.fileDeps, `{"path":"main.go"}`, "helper"},
	}
	for _, c := range checks {
		if out := call(t, c.h, c.args); !strings.Contains(out, c.want) {
			t.Errorf("%s: missing %q in %q", c.args, c.want, out)
		}
	}
}

func TestExtractPathArg(t *testing.T) {
	cases := []struct{ tool, args, want string }{
		{"edit_file", `{"path":"a.go"}`, "a.go"},
		{"write_file", `{"file_path":"b.go"}`, "b.go"},
		{"read_file", `{"path":"a.go"}`, ""},
		{"edit_file", `not json`, ""},
	}
	for _, c := range cases {
		if got := extractPathArg(c.tool, c.args); got != c.want {
			t.Errorf("extractPathArg(%s, %s) = %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}

func TestExtractJSONFields(t *testing.T) {
	got := extractJSONFields(`garbage {"path": "a.go", "limit": 5, "path": "dup", "flag": true trailing`)
	if got["path"] != "a.go" || got["limit"] != float64(5) || got["flag"] != true {
		t.Fatalf("got %#v", got)
	}
	if extractJSONFields("no fields here") != nil {
		t.Fatal("expected nil for unrecoverable input")
	}
}

func TestModifiesCode(t *testing.T) {
	for _, n := range []string{"edit_file", "bash", "apply_patch"} {
		if !modifiesCode(n) {
			t.Errorf("%s should modify code", n)
		}
	}
	for _, n := range []string{"read_file", "grep", "mcp__x__y"} {
		if modifiesCode(n) {
			t.Errorf("%s should not modify code", n)
		}
	}
}

// Regression: NewRuntime used to copy the Registry, leaving built-in handlers
// bound to the original so SetWorkDir/SetBeforeWrite on the runtime were lost.
func TestRuntimeSettersReachBuiltinTools(t *testing.T) {
	dir := t.TempDir()
	rt := newTestRuntime(t, dir)
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "only-here.txt"), []byte("moved"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt.SetWorkDir(other)
	var hooked []string
	rt.SetBeforeWrite(func(p string) error { hooked = append(hooked, p); return nil })

	out, err := rt.Registry.Execute(context.Background(), llm.ToolCall{Name: "read_file", Arguments: `{"path":"only-here.txt"}`})
	if err != nil || !strings.Contains(out, "moved") {
		t.Fatalf("read_file after SetWorkDir: out=%q err=%v (old dir %s)", out, err, dir)
	}
	if _, err := rt.Registry.Execute(context.Background(), llm.ToolCall{Name: "write_file", Arguments: `{"path":"n.txt","content":"x"}`}); err != nil {
		t.Fatal(err)
	}
	if len(hooked) != 1 || filepath.Base(hooked[0]) != "n.txt" {
		t.Fatalf("beforeWrite hook calls = %v", hooked)
	}
}
