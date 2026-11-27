package permission

import "testing"

func TestClassifyMCP(t *testing.T) {
	level, reason := Classify("mcp__fs__read", "{}", "/tmp")
	if level != RequireApproval {
		t.Fatalf("expected RequireApproval, got %v", level)
	}
	if reason == "" {
		t.Fatal("expected reason")
	}
}

func TestClassifyDangerousBash(t *testing.T) {
	level, _ := Classify("bash", `{"command":"rm -rf /"}`, "/tmp")
	if level != RequireApprovalAlways {
		t.Fatalf("expected RequireApprovalAlways, got %v", level)
	}
}

func TestClassifyNewStateChangingTools(t *testing.T) {
	for _, tool := range []string{"parallel_edit_files", "import_patch", "apply_patch",
		"schedule_create", "schedule_update", "schedule_delete"} {
		if level, _ := Classify(tool, `{}`, "/proj"); level != RequireApproval {
			t.Errorf("%s: expected RequireApproval, got %v", tool, level)
		}
	}
	if level, _ := Classify("memory", `{"action":"add","content":"x"}`, "/proj"); level != RequireApproval {
		t.Errorf("memory add: expected RequireApproval, got %v", level)
	}
	if level, _ := Classify("memory", `{"action":"list"}`, "/proj"); level != AutoApprove {
		t.Errorf("memory list: expected AutoApprove, got %v", level)
	}
	for _, tool := range []string{"ask_user", "recall", "list_sessions", "report_finding", "repo_architecture"} {
		if level, _ := Classify(tool, `{}`, "/proj"); level != AutoApprove {
			t.Errorf("%s: expected AutoApprove, got %v", tool, level)
		}
	}
}

func TestSessionGrant(t *testing.T) {
	s := NewStore()
	level, _ := s.Check("write_file", `{"path":"a.go"}`, "/proj")
	if level != RequireApproval {
		t.Fatalf("expected RequireApproval, got %v", level)
	}
	s.GrantSession("write_file")
	level, _ = s.Check("write_file", `{"path":"b.go"}`, "/proj")
	if level != AutoApprove {
		t.Fatalf("expected AutoApprove after grant, got %v", level)
	}
}

func TestAutoApproveRead(t *testing.T) {
	level, _ := Classify("read_file", `{"path":"main.go"}`, "/proj")
	if level != AutoApprove {
		t.Fatalf("expected AutoApprove, got %v", level)
	}
}

func TestClassifyExternalPaths(t *testing.T) {
	cases := []struct {
		tool, args string
		want       Level
	}{
		{"read_file", `{"path":"../secret.txt"}`, RequireApproval},
		{"read_file", `{"path":"/etc/passwd"}`, RequireApprovalAlways},
		{"read_file", `{"path":"sub/../main.go"}`, AutoApprove},
		{"list_directory", `{"path":"/tmp"}`, AutoApprove},
		{"list_directory", `{"path":"/etc"}`, RequireApprovalAlways},
		{"edit_file", `{"path":"../x.go"}`, RequireApprovalAlways},
		{"read_file", `{"path":"~/.ssh/id_rsa"}`, RequireApprovalAlways},
		{"bash", `{"command":"git push --force"}`, RequireApprovalAlways},
	}
	for _, c := range cases {
		if got, _ := Classify(c.tool, c.args, "/tmp/proj"); got != c.want {
			t.Errorf("%s %s: got %v want %v", c.tool, c.args, got, c.want)
		}
	}
}

func TestRules(t *testing.T) {
	s := NewStore()
	s.SetRules(Rules{
		Allow: []string{"bash(git status*)", "bash(go test)", "write_file(docs/*)"},
		Deny:  []string{"bash(rm -rf *)", "write_file(*.env)", "bash(git push)"},
	})
	dir := t.TempDir()
	cases := []struct {
		tool, args string
		want       Level
	}{
		{"bash", `{"command":"git status -s"}`, AutoApprove},
		{"bash", `{"command":"go test"}`, AutoApprove},
		{"bash", `{"command":"go test ./..."}`, AutoApprove},
		{"bash", `{"command":"go build"}`, RequireApproval},
		{"bash", `{"command":"rm -rf build"}`, Denied},
		{"bash", `{"command":"git push origin main"}`, Denied},
		{"write_file", `{"path":"docs/a.md"}`, AutoApprove},
		{"write_file", `{"path":"prod.env"}`, Denied},
		{"write_file", `{"path":"src/a.go"}`, RequireApproval},
	}
	for _, c := range cases {
		if got, _ := s.Check(c.tool, c.args, dir); got != c.want {
			t.Errorf("%s %s: got %v want %v", c.tool, c.args, got, c.want)
		}
	}
}
