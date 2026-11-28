package graph

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

const fixtureA = `package svc

import "example.com/app/util"

type Server struct{}

func Main() { Handle() }

func Handle() {
	s := &Server{}
	s.Run()
	util.Log("x")
}

func (s *Server) Run() { helper() }

func helper() {}
`

const fixtureB = `package util

func Log(s string) {}
`

func newFixture(t *testing.T) *Index {
	t.Helper()
	dir := t.TempDir()
	mustMkdirAll(t, filepath.Join(dir, "svc"))
	mustMkdirAll(t, filepath.Join(dir, "util"))
	mustWriteFile(t, filepath.Join(dir, "svc", "a.go"), fixtureA)
	mustWriteFile(t, filepath.Join(dir, "util", "b.go"), fixtureB)
	idx := NewIndex(dir)
	if err := idx.Build(); err != nil {
		t.Fatal(err)
	}
	return idx
}

func TestCallersIncludePlainAndMethodCalls(t *testing.T) {
	idx := newFixture(t)
	if out := idx.TraceCallers("Handle"); !strings.Contains(out, "Main") {
		t.Fatalf("plain call missing: %s", out)
	}
	if out := idx.TraceCallers("Run"); !strings.Contains(out, "Handle") {
		t.Fatalf("method call missing: %s", out)
	}
}

func TestFindReferences(t *testing.T) {
	out := newFixture(t).FindReferences("Run")
	if !strings.Contains(out, "method Server.Run") || !strings.Contains(out, "in Handle") {
		t.Fatalf("unexpected: %s", out)
	}
}

func TestTraceChainAndBlastRadius(t *testing.T) {
	idx := newFixture(t)
	if got := idx.TraceChain("Main", "helper"); got != "Main -> Handle -> Run -> helper" {
		t.Fatalf("chain = %q", got)
	}
	if got := idx.TraceChain("helper", "Main"); !strings.HasPrefix(got, "no call path") {
		t.Fatalf("expected no path, got %q", got)
	}
	out := idx.BlastRadius("helper", 3)
	for _, want := range []string{"Run", "Handle", "Main", "svc/a.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("blast radius missing %q: %s", want, out)
		}
	}
}

func TestFileDependencies(t *testing.T) {
	idx := newFixture(t)
	out := idx.FileDependencies("util/b.go")
	if !strings.Contains(out, "func Log") || !strings.Contains(out, "svc/a.go") {
		t.Fatalf("expected symbol and importer: %s", out)
	}
	if out := idx.FileDependencies("svc/a.go"); !strings.Contains(out, "example.com/app/util") {
		t.Fatalf("imports missing: %s", out)
	}
}

func TestCallees(t *testing.T) {
	out := newFixture(t).TraceCallees("Main", 3)
	if !strings.Contains(out, "Handle") || !strings.Contains(out, "helper") {
		t.Fatalf("unexpected: %s", out)
	}
}

func TestMarkDirtyRebuildsOnQuery(t *testing.T) {
	idx := newFixture(t)
	if out := idx.TraceCallers("newcall"); !strings.Contains(out, "no callers") {
		t.Fatalf("unexpected: %s", out)
	}
	src := fixtureA + "\nfunc Extra() { newcall() }\nfunc newcall() {}\n"
	mustWriteFile(t, filepath.Join(idx.workDir, "svc", "a.go"), src)
	idx.MarkDirty()
	if out := idx.TraceCallers("newcall"); !strings.Contains(out, "Extra") {
		t.Fatalf("index not refreshed: %s", out)
	}
}
