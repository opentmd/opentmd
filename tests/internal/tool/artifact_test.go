package tool

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

func TestSpillAndFetch(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	big := strings.Repeat("你好 line\n", 20000)
	out := spillOutput("bash", big)
	if len(out) >= len(big) || !strings.Contains(out, "fetch_output") {
		t.Fatalf("not truncated: %d", len(out))
	}
	id := regexp.MustCompile(`artifact ([0-9a-f]{16})`).FindStringSubmatch(out)
	if id == nil {
		t.Fatal("no artifact id")
	}
	page, err := fetchOutput(context.Background(), []byte(`{"artifact_id":"`+id[1]+`","offset":100,"limit":50}`))
	if err != nil || !strings.Contains(page, "showing bytes") {
		t.Fatalf("fetch: %v %q", err, page)
	}
	if strings.Contains(page, "\uFFFD") {
		t.Fatal("page split a multibyte rune")
	}
	if _, err := fetchOutput(context.Background(), []byte(`{"artifact_id":"../../etc/passwd"}`)); err == nil {
		t.Fatal("path traversal accepted")
	}
	if spillOutput("read_file", big) != big || spillOutput("bash", "small") != "small" {
		t.Fatal("self-bounded/small output must be untouched")
	}
}
