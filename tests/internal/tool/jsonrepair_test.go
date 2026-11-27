package tool

import (
	"encoding/json"
	"testing"
)

func TestRepairToolArgsTrailingComma(t *testing.T) {
	raw := `{"command":"ls",}`
	got := RepairToolArgs("bash", raw)
	if !json.Valid([]byte(got)) {
		t.Fatalf("expected valid json, got %q", got)
	}
}

func TestRepairToolArgsPassThroughValid(t *testing.T) {
	raw := `{"path":"src/main.go"}`
	got := RepairToolArgs("read_file", raw)
	if got != raw {
		t.Fatalf("expected unchanged, got %q", got)
	}
}

func TestRepairToolArgsCases(t *testing.T) {
	cases := []struct {
		name, raw string
		key, want string
	}{
		{"single quotes with apostrophe", `{'command': 'echo "it\'s"'}`, "command", `echo "it's"`},
		{"unquoted key", `{path: "a.go"}`, "path", "a.go"},
		{"missing comma", `{"path": "a.go" "pattern": "x"}`, "pattern", "x"},
		{"invalid escape", `{"pattern": "@app\.(get|post)"}`, "pattern", `@app\.(get|post)`},
		{"raw newline", "{\"content\": \"a\nb\"}", "content", "a\nb"},
		{"truncated", `{"path": "a.go", "content": "hi`, "content", "hi"},
		{"code fence", "```json\n{\"path\":\"a.go\"}\n```", "path", "a.go"},
		{"windows path", `{"path": "D:\test\foo.py"}`, "path", `D:\test\foo.py`},
	}
	for _, c := range cases {
		got := RepairToolArgs("bash", c.raw)
		var m map[string]any
		if err := json.Unmarshal([]byte(got), &m); err != nil {
			t.Errorf("%s: invalid json %q: %v", c.name, got, err)
			continue
		}
		if m[c.key] != c.want {
			t.Errorf("%s: %s = %q, want %q", c.name, c.key, m[c.key], c.want)
		}
	}
}

func TestRepairToolArgsFieldExtraction(t *testing.T) {
	got := RepairToolArgs("edit_file", `{"path": "a.go", "old_string": "fmt.Println("x")", "new_string": "y"}`)
	var m map[string]any
	if err := json.Unmarshal([]byte(got), &m); err != nil || m["path"] != "a.go" {
		t.Fatalf("expected recovered path, got %q (%v)", got, err)
	}
}
