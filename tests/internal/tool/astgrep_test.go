package tool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newAstGrepRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	dir := t.TempDir()
	src := `package demo

import "os"

func run(f *os.File) error {
	if err := f.Close(); err != nil {
		return err
	}
	defer f.Close()
	return nil
}

func check(err error) error {
	if err != nil {
		return err
	}
	return nil
}

func other() {
	f, _ := os.Open("x")
	f.Close()
}
`
	if err := os.WriteFile(filepath.Join(dir, "demo.go"), []byte(src), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rt, err := NewRuntime(dir, Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	return rt, dir
}

func runAstGrep(t *testing.T, rt *Runtime, args map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	out, err := rt.astGrep(context.Background(), payload)
	if err != nil {
		t.Fatalf("ast_grep: %v", err)
	}
	return out
}

func TestAstGrepGoCallPattern(t *testing.T) {
	rt, _ := newAstGrepRuntime(t)
	out := runAstGrep(t, rt, map[string]any{"pattern": "$X.Close()"})
	if !strings.Contains(out, "demo.go:") {
		t.Fatalf("expected matches, got %q", out)
	}
	if !strings.Contains(out, "X=f") && !strings.Contains(out, "X=") {
		t.Fatalf("expected metavariable capture, got %q", out)
	}
	if n := strings.Count(out, "demo.go:"); n < 2 {
		t.Fatalf("expected at least 2 matches, got %d in %q", n, out)
	}
}

func TestAstGrepGoIfPattern(t *testing.T) {
	rt, _ := newAstGrepRuntime(t)
	out := runAstGrep(t, rt, map[string]any{"pattern": "if $E != nil { $$$BODY }"})
	if !strings.Contains(out, "demo.go:") {
		t.Fatalf("expected if-statement match, got %q", out)
	}
	if !strings.Contains(out, "E=") {
		t.Fatalf("expected E capture, got %q", out)
	}
}

func TestAstGrepGoDeclPattern(t *testing.T) {
	rt, _ := newAstGrepRuntime(t)
	out := runAstGrep(t, rt, map[string]any{"pattern": "func $NAME($$$P) error"})
	if !strings.Contains(out, "NAME=run") {
		t.Fatalf("expected func declaration match, got %q", out)
	}
}

func TestAstGrepNoMatch(t *testing.T) {
	rt, _ := newAstGrepRuntime(t)
	out := runAstGrep(t, rt, map[string]any{"pattern": "$X.Shutdown()"})
	if !strings.Contains(out, "no structural matches") {
		t.Fatalf("expected no matches, got %q", out)
	}
}

func TestAstGrepGlobAndLimit(t *testing.T) {
	rt, _ := newAstGrepRuntime(t)
	out := runAstGrep(t, rt, map[string]any{"pattern": "$X.Close()", "limit": 1})
	if n := strings.Count(out, "demo.go:"); n != 1 {
		t.Fatalf("expected limit=1, got %d in %q", n, out)
	}
	out = runAstGrep(t, rt, map[string]any{"pattern": "$X.Close()", "glob": "*.md"})
	if !strings.Contains(out, "no structural matches") {
		t.Fatalf("expected glob filter to skip go files, got %q", out)
	}
}

func TestAstGrepRewritePreview(t *testing.T) {
	rt, dir := newAstGrepRuntime(t)
	out := runAstGrep(t, rt, map[string]any{"pattern": "$X.Close()", "rewrite": "$X.CloseNow()"})
	if !strings.Contains(out, "preview only") {
		t.Fatalf("expected preview header, got %q", out)
	}
	if !strings.Contains(out, "+") || !strings.Contains(out, "CloseNow") {
		t.Fatalf("expected diff lines, got %q", out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "demo.go"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(data), "CloseNow") {
		t.Fatalf("rewrite must not write to disk")
	}
}

func TestAstGrepUnsupportedLanguage(t *testing.T) {
	rt, _ := newAstGrepRuntime(t)
	payload, _ := json.Marshal(map[string]any{"pattern": "$X", "lang": "cobol99"})
	if _, err := rt.astGrep(context.Background(), payload); err == nil {
		t.Fatalf("expected error for unsupported language")
	}
}

func TestAstGrepRequiresPattern(t *testing.T) {
	rt, _ := newAstGrepRuntime(t)
	payload, _ := json.Marshal(map[string]any{})
	if _, err := rt.astGrep(context.Background(), payload); err == nil {
		t.Fatalf("expected error for missing pattern")
	}
}

func TestSubstituteTemplate(t *testing.T) {
	got := substituteTemplate("$A + $B", astBindings{"A": "x", "B": "y"})
	if got != "x + y" {
		t.Fatalf("got %q", got)
	}
	got = substituteTemplate("f($$$ARGS)", astBindings{"ARGS": "a, b"})
	if got != "f(a, b)" {
		t.Fatalf("variadic: got %q", got)
	}
	got = substituteTemplate("$FOOBAR", astBindings{"FOO": "x", "FOOBAR": "y"})
	if got != "y" {
		t.Fatalf("longest-name-first: got %q", got)
	}
}

func TestAstGrepJSPattern(t *testing.T) {
	dir := t.TempDir()
	src := "function f(a) {\n  console.log(a, 1);\n  const x = 1;\n  console.warn(x);\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte(src), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rt, err := NewRuntime(dir, Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	out := runAstGrep(t, rt, map[string]any{"pattern": "console.log($$$ARGS)"})
	if !strings.Contains(out, "app.js:2") {
		t.Fatalf("expected js match, got %q", out)
	}
	if strings.Contains(out, "app.js:4") {
		t.Fatalf("must not match console.warn, got %q", out)
	}
}

func TestAstGrepPythonPattern(t *testing.T) {
	dir := t.TempDir()
	src := "def run(f):\n    f.close()\n    g = open('x')\n    g.close()\n"
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(src), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rt, err := NewRuntime(dir, Options{AutoApprove: true})
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	out := runAstGrep(t, rt, map[string]any{"pattern": "$X.close()"})
	if n := strings.Count(out, "app.py:"); n != 2 {
		t.Fatalf("expected 2 python matches, got %d in %q", n, out)
	}
}
