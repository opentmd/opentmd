package frontmatter

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	raw := "---\nname: reviewer\ndescription: \"Finds bugs, fast\"\ntools: [read_file, grep]\npaths:\n  - \"**/*.go\"\n  - internal/**\n# comment\ndisabled: true\n---\n\nBody text\n"
	meta, body := Parse(raw)
	if body != "Body text" {
		t.Fatalf("body = %q", body)
	}
	if meta.String("name") != "reviewer" || meta.String("description") != "Finds bugs, fast" {
		t.Fatalf("scalars: %#v", meta)
	}
	if !reflect.DeepEqual(meta.List("tools"), []string{"read_file", "grep"}) {
		t.Fatalf("tools = %v", meta.List("tools"))
	}
	if !reflect.DeepEqual(meta.List("paths"), []string{"**/*.go", "internal/**"}) {
		t.Fatalf("paths = %v", meta.List("paths"))
	}
	if !meta.Bool("disabled") {
		t.Fatal("disabled should be true")
	}
}

func TestParseNoFrontmatter(t *testing.T) {
	meta, body := Parse("  just text \n")
	if len(meta) != 0 || body != "just text" {
		t.Fatalf("meta=%v body=%q", meta, body)
	}
}
