package agent

import (
	"encoding/json"
	"testing"
)

func TestStepBudgetGrowsWithEditedFiles(t *testing.T) {
	t.Setenv("OPENTMD_TURN_MAX_ROUNDS", "")
	b := newStepBudget(10)
	if b.limit() != 10 {
		t.Fatalf("base limit = %d", b.limit())
	}
	b.noteEdit("edit_file", `{"path":"a.go"}`)
	b.noteEdit("edit_file", `{"path":"a.go"}`)
	b.noteEdit("read_file", `{"path":"b.go"}`)
	b.noteEdit("write_file", `{"path":"c.go"}`)
	if b.limit() != 10+2*stepsPerEditedFile {
		t.Fatalf("limit = %d", b.limit())
	}
}

func TestStepBudgetApplyPatchCountsFiles(t *testing.T) {
	t.Setenv("OPENTMD_TURN_MAX_ROUNDS", "")
	b := newStepBudget(10)
	patch := "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n" +
		"diff --git a/y.go b/y.go\n--- a/y.go\n+++ b/y.go\n@@ -1 +1 @@\n-c\n+d\n"
	raw, err := json.Marshal(map[string]string{"patch": patch})
	if err != nil {
		t.Fatal(err)
	}
	b.noteEdit("apply_patch", string(raw))
	if b.limit() != 10+2*stepsPerEditedFile {
		t.Fatalf("limit = %d after apply_patch", b.limit())
	}
}

func TestStepBudgetUnboundedDefault(t *testing.T) {
	t.Setenv("OPENTMD_TURN_MAX_ROUNDS", "")
	b := newStepBudget(0)
	if b.limit() != 0 {
		t.Fatalf("limit = %d, want 0 (unbounded)", b.limit())
	}
	if b.exhausted(1000) {
		t.Fatal("unbounded budget should never exhaust")
	}
}

func TestStepBudgetCapAndEnv(t *testing.T) {
	t.Setenv("OPENTMD_TURN_MAX_ROUNDS", "")
	b := newStepBudget(10)
	for i := 0; i < 200; i++ {
		b.noteEdit("edit_file", `{"path":"`+string(rune('a'+i%26))+string(rune('a'+i/26))+`.go"}`)
	}
	if b.limit() != stepHardCap {
		t.Fatalf("limit = %d, want cap", b.limit())
	}
	t.Setenv("OPENTMD_TURN_MAX_ROUNDS", "0")
	if u := newStepBudget(10); u.exhausted(1000) {
		t.Fatal("0 should be unbounded")
	}
	t.Setenv("OPENTMD_TURN_MAX_ROUNDS", "4")
	if f := newStepBudget(10); !f.exhausted(4) || f.exhausted(3) {
		t.Fatal("fixed cap not applied")
	}
}
