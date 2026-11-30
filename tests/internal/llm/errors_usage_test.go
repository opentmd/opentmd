package llm

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestProviderErrorMessage(t *testing.T) {
	tests := []struct {
		name       string
		err        ProviderError
		wantPrefix string
		wantSuffix string
	}{
		{"auth by code", ProviderError{Code: CodeAuthFailed}, "认证失败（401）", ""},
		{"auth by status", ProviderError{HTTPStatus: 401, Message: "bad key"}, "认证失败（401）", ": bad key"},
		{"payment", ProviderError{HTTPStatus: 402}, "余额或额度不足（402）", ""},
		{"wrong path", ProviderError{Code: CodeWrongPath}, "接口不存在（404）", ""},
		{"404 status", ProviderError{HTTPStatus: 404}, "接口不存在（404）", ""},
		{"rate limited no retry", ProviderError{HTTPStatus: 429}, "请求过于频繁（429）", "请求过于频繁（429）"},
		{"rate limited retry", ProviderError{Code: CodeRateLimited, RetryAfter: 30 * time.Second}, "请求过于频繁（429）", "建议 30 秒后重试"},
		{"first token", ProviderError{Code: CodeFirstTokenTimeout}, "等待模型首个响应超时", ""},
		{"idle", ProviderError{Code: CodeStreamIdleTimeout}, "模型流式响应空闲超时", ""},
		{"open", ProviderError{Code: CodeOpenTimeout}, "连接模型服务超时", ""},
		{"transport", ProviderError{Code: CodeTransport}, "模型流式连接中断", ""},
		{"not sse", ProviderError{Code: CodeNotEventStream}, "响应不是 SSE 事件流", ""},
		{"slots", ProviderError{Code: CodeTooManyToolSlots}, "工具调用槽位超过上限", ""},
		{"deltas", ProviderError{Code: CodeTooManyDeltas}, "流式增量超过上限", ""},
		{"upstream", ProviderError{Code: CodeUpstream, Message: "boom"}, "上游返回错误", ": boom"},
		{"canceled", ProviderError{Code: CodeCanceled}, "请求已取消", ""},
		{"generic status", ProviderError{HTTPStatus: 503, Message: "down"}, "API error 503", ": down"},
		{"default", ProviderError{}, "provider error", "provider error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.err.Error()
			if !strings.HasPrefix(got, tc.wantPrefix) {
				t.Fatalf("Error() = %q, want prefix %q", got, tc.wantPrefix)
			}
			if tc.wantSuffix != "" && !strings.HasSuffix(got, tc.wantSuffix) {
				t.Fatalf("Error() = %q, want suffix %q", got, tc.wantSuffix)
			}
			if tc.err.Message == "" && strings.Contains(got, ": ") {
				t.Fatalf("Error() = %q should not append separator for empty message", got)
			}
		})
	}
}

func TestAsProviderErrorAndIsCode(t *testing.T) {
	pe := &ProviderError{Code: CodeRateLimited, HTTPStatus: 429}
	wrapped := fmt.Errorf("chat: %w", pe)

	got, ok := AsProviderError(wrapped)
	if !ok || got != pe {
		t.Fatalf("AsProviderError(wrapped) = %v, %v", got, ok)
	}
	if !IsCode(wrapped, CodeRateLimited) {
		t.Fatal("IsCode should match wrapped rate-limit error")
	}
	if IsCode(wrapped, CodeAuthFailed) {
		t.Fatal("IsCode should not match a different code")
	}

	plain := errors.New("plain")
	if got, ok := AsProviderError(plain); ok || got != nil {
		t.Fatalf("AsProviderError(plain) = %v, %v", got, ok)
	}
	if IsCode(plain, CodeRateLimited) || IsCode(nil, CodeRateLimited) {
		t.Fatal("IsCode should be false for non-provider errors")
	}
}

func TestUsageAdd(t *testing.T) {
	a := Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}
	b := Usage{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3}
	got := a.Add(b)
	want := Usage{PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18}
	if got != want {
		t.Fatalf("Add = %+v, want %+v", got, want)
	}
	if a.TotalTokens != 15 {
		t.Fatal("Add must not mutate the receiver")
	}
}

func feed(chunks ...StreamChunk) <-chan StreamChunk {
	ch := make(chan StreamChunk, len(chunks))
	for _, c := range chunks {
		ch <- c
	}
	close(ch)
	return ch
}

func TestCollectStreamChunkError(t *testing.T) {
	want := &ProviderError{Code: CodeTransport}
	resp, err := CollectStream(feed(StreamChunk{Content: "a"}, StreamChunk{Error: want}), nil)
	if resp != nil || !errors.Is(err, want) {
		t.Fatalf("resp=%v err=%v", resp, err)
	}
}

func TestCollectStreamOnChunkErrorAborts(t *testing.T) {
	stop := errors.New("stop")
	resp, err := CollectStream(feed(StreamChunk{Content: "a"}, StreamChunk{Content: "b"}), func(string) error {
		return stop
	})
	if resp != nil || !errors.Is(err, stop) {
		t.Fatalf("resp=%v err=%v", resp, err)
	}
}

func TestCollectStreamUsageKeepsLastNonZero(t *testing.T) {
	resp, err := CollectStream(feed(
		StreamChunk{Usage: Usage{PromptTokens: 1, TotalTokens: 1}},
		StreamChunk{Content: "x", Usage: Usage{PromptTokens: 4, CompletionTokens: 2, TotalTokens: 6}},
		StreamChunk{Usage: Usage{}},
		StreamChunk{Done: true},
		StreamChunk{Content: "after-done"},
	), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.TotalTokens != 6 || resp.Usage.CompletionTokens != 2 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
	if resp.Content != "x" {
		t.Fatalf("content after Done must be ignored, got %q", resp.Content)
	}
	if resp.ToolCalls != nil {
		t.Fatalf("expected nil tool calls, got %+v", resp.ToolCalls)
	}
}

func TestCollectStreamOrdersToolCallsByIndex(t *testing.T) {
	resp, err := CollectStream(feed(
		StreamChunk{ToolDelta: &ToolCallDelta{Index: 2, ID: "c", Name: "third"}},
		StreamChunk{ToolDelta: &ToolCallDelta{Index: 0, ID: "a", Name: "first"}},
		StreamChunk{ToolDelta: &ToolCallDelta{Index: 1, ID: "b", Name: "second", Arguments: "{}"}},
	), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range resp.ToolCalls {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "first,second,third" {
		t.Fatalf("order = %v", names)
	}
}

func TestToolCallAccumulatorSlotLimit(t *testing.T) {
	acc := newToolCallAccumulator()
	for i := 0; i < MaxToolCallSlots; i++ {
		if err := acc.add(ToolCallDelta{Index: i}); err != nil {
			t.Fatalf("slot %d: %v", i, err)
		}
	}
	// Re-using an existing slot is fine.
	if err := acc.add(ToolCallDelta{Index: 0, Arguments: "x"}); err != nil {
		t.Fatalf("existing slot: %v", err)
	}
	err := acc.add(ToolCallDelta{Index: MaxToolCallSlots})
	if !IsCode(err, CodeTooManyToolSlots) {
		t.Fatalf("err = %v, want %s", err, CodeTooManyToolSlots)
	}
}

func TestCollectStreamTooManyToolSlots(t *testing.T) {
	chunks := make([]StreamChunk, 0, MaxToolCallSlots+1)
	for i := 0; i <= MaxToolCallSlots; i++ {
		chunks = append(chunks, StreamChunk{ToolDelta: &ToolCallDelta{Index: i}})
	}
	_, err := CollectStream(feed(chunks...), nil)
	if !IsCode(err, CodeTooManyToolSlots) {
		t.Fatalf("err = %v", err)
	}
}

func TestCollectStreamTooManyDeltas(t *testing.T) {
	ch := make(chan StreamChunk)
	go func() {
		defer close(ch)
		for i := 0; i <= MaxStreamDeltas+5; i++ {
			select {
			case ch <- StreamChunk{Content: "x"}:
			case <-time.After(2 * time.Second):
				return
			}
		}
	}()
	_, err := CollectStream(ch, nil)
	if !IsCode(err, CodeTooManyDeltas) {
		t.Fatalf("err = %v", err)
	}
	// Drain so the producer exits promptly.
	for range ch {
	}
}
