package tool

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

func TestMiddlewareOrderAndShortCircuit(t *testing.T) {
	r := &Runtime{Registry: *NewRegistry(t.TempDir())}
	r.Register(llm.ToolDefinition{Name: "echo"}, func(_ context.Context, args json.RawMessage) (string, error) {
		return string(args), nil
	})

	var order []string
	r.Use(func(ctx context.Context, call *llm.ToolCall, next ToolHandler) (string, error) {
		order = append(order, "A pre")
		call.Arguments = `{"v":"A"}`
		result, err := next(ctx)
		order = append(order, "A post")
		return result, err
	})
	r.Use(func(ctx context.Context, _ *llm.ToolCall, next ToolHandler) (string, error) {
		order = append(order, "B pre")
		result, err := next(ctx)
		order = append(order, "B post")
		return result, err
	})

	result, err := r.Execute(context.Background(), llm.ToolCall{Name: "echo", Arguments: `{}`})
	if err != nil {
		t.Fatal(err)
	}
	if result != `{"v":"A"}` {
		t.Fatalf("handler saw %q", result)
	}
	if strings.Join(order, ",") != "A pre,B pre,B post,A post" {
		t.Fatalf("middleware order = %v", order)
	}
}

func TestMiddlewareCanBlockBeforeHandler(t *testing.T) {
	r := &Runtime{Registry: *NewRegistry(t.TempDir())}
	executed := false
	r.Register(llm.ToolDefinition{Name: "echo"}, func(_ context.Context, args json.RawMessage) (string, error) {
		executed = true
		return string(args), nil
	})
	r.Use(func(context.Context, *llm.ToolCall, ToolHandler) (string, error) {
		return "", context.Canceled
	})

	if _, err := r.Execute(context.Background(), llm.ToolCall{Name: "echo"}); err == nil {
		t.Fatal("expected middleware error")
	}
	if executed {
		t.Fatal("handler must not run after a blocking middleware")
	}
}

func TestDefaultChainRepairsAndCoercesArguments(t *testing.T) {
	r := &Runtime{Registry: *NewRegistry(t.TempDir())}
	r.Register(llm.ToolDefinition{
		Name:       "echo",
		Parameters: objParam(map[string]any{"n": intParam("number")}),
	}, func(_ context.Context, args json.RawMessage) (string, error) {
		return string(args), nil
	})
	r.middlewares = r.defaultMiddlewares()

	result, err := r.Execute(context.Background(), llm.ToolCall{Name: "echo", Arguments: `{"n":"5"}`})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, `"n":5`) {
		t.Fatalf("expected coerced integer, got %s", result)
	}
}

func TestDefaultChainRejectsPlanModeWrites(t *testing.T) {
	r := &Runtime{Registry: *NewRegistry(t.TempDir()), planMode: true}
	r.middlewares = r.defaultMiddlewares()

	_, err := r.Execute(context.Background(), llm.ToolCall{Name: "bash", Arguments: `{"command":"ls"}`})
	if err == nil || !strings.Contains(err.Error(), "/plan mode") {
		t.Fatalf("expected plan-mode rejection, got %v", err)
	}
}
