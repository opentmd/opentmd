package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/llm"
	"github.com/opentmd/opentmd-cli/internal/permission"
	"github.com/opentmd/opentmd-cli/internal/tool"
)

type scriptedProvider struct {
	replies []*llm.ChatResponse
	seen    [][]string // tool names offered per call
}

func (p *scriptedProvider) Chat(context.Context, llm.ChatRequest) (<-chan llm.StreamChunk, error) {
	return nil, nil
}

func (p *scriptedProvider) Complete(_ context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	var names []string
	for _, d := range req.Tools {
		names = append(names, d.Name)
	}
	p.seen = append(p.seen, names)
	r := p.replies[0]
	p.replies = p.replies[1:]
	return r, nil
}

func TestSubAgentReadOnlyAndReport(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("secret-token\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt, err := tool.NewRuntime(dir, tool.Options{Config: config.DefaultConfig(), OnApproval: permission.AutoHandler()})
	if err != nil {
		t.Fatal(err)
	}
	prov := &scriptedProvider{replies: []*llm.ChatResponse{
		{ToolCalls: []llm.ToolCall{
			{ID: "1", Name: "read_file", Arguments: `{"path":"a.txt"}`},
			{ID: "2", Name: "write_file", Arguments: `{"path":"b.txt","content":"x"}`},
		}},
		{Content: "found secret-token in a.txt"},
	}}
	a := &Agent{cfg: config.DefaultConfig(), prov: prov, tools: rt, usage: &UsageStats{}}
	a.registerSubAgent()

	out, err := a.runSubAgent(context.Background(), json.RawMessage(`{"prompt":"find the token"}`))
	if err != nil || !strings.Contains(out, "secret-token") {
		t.Fatalf("report: %v %q", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err == nil {
		t.Fatal("sub-agent wrote a file")
	}
	for _, n := range prov.seen[0] {
		if n == "write_file" || n == "bash" || n == "task" {
			t.Fatalf("sub-agent was offered %s", n)
		}
	}
	if _, err := a.runSubAgent(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("empty prompt accepted")
	}
}

func TestSubAgentCustomAgent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, ".opentmd", "agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: writer\ntools: read_file, write_file, task\nmodel: custom-model\n---\nYou write files."
	if err := os.WriteFile(filepath.Join(agentsDir, "writer.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	rt, err := tool.NewRuntime(dir, tool.Options{Config: config.DefaultConfig(), OnApproval: permission.AutoHandler()})
	if err != nil {
		t.Fatal(err)
	}
	prov := &recordingProvider{scriptedProvider: scriptedProvider{replies: []*llm.ChatResponse{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: "write_file", Arguments: `{"path":"b.txt","content":"x"}`}}},
		{Content: "wrote b.txt"},
	}}}
	a := &Agent{cfg: config.DefaultConfig(), prov: prov, tools: rt, usage: &UsageStats{}}
	a.registerSubAgent()

	out, err := a.runSubAgent(context.Background(), json.RawMessage(`{"prompt":"write b","agent":"writer"}`))
	if err != nil || out != "wrote b.txt" {
		t.Fatalf("report: %v %q", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal("custom agent with write_file should be able to write")
	}
	if got := strings.Join(prov.seen[0], ","); got != "read_file,write_file" && got != "write_file,read_file" {
		t.Fatalf("offered tools = %s", got)
	}
	if prov.model != "custom-model" || !strings.HasPrefix(prov.system, "You write files.") {
		t.Fatalf("model=%q system=%q", prov.model, prov.system)
	}
	if _, err := a.runSubAgent(context.Background(), json.RawMessage(`{"prompt":"x","agent":"nope"}`)); err == nil || !strings.Contains(err.Error(), "writer") {
		t.Fatalf("unknown agent error = %v", err)
	}
}

type recordingProvider struct {
	scriptedProvider
	model  string
	system string
}

func (p *recordingProvider) Complete(ctx context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	p.model = req.Model
	if len(req.Messages) > 0 {
		p.system = req.Messages[0].Content
	}
	return p.scriptedProvider.Complete(ctx, req)
}
