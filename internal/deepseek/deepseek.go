package deepseek

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

const (
	defaultFirstTokenTimeout = 60 * time.Second
	defaultIdleTimeout       = 120 * time.Second
	maxSSELineBytes          = 16 * 1024 * 1024
	maxErrorPreview          = 4 * 1024
)

type Client struct {
	baseURL string
	apiKey  string
	client  *http.Client

	firstTokenTimeout time.Duration
	idleTimeout       time.Duration
	wireDumpDir       string
}

func New(baseURL, apiKey string) *Client {
	baseURL = strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(baseURL, "/v1") {
		baseURL += "/v1"
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       15 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	return &Client{
		baseURL:           baseURL,
		apiKey:            apiKey,
		client:            &http.Client{Transport: tr},
		firstTokenTimeout: defaultFirstTokenTimeout,
		idleTimeout:       defaultIdleTimeout,
	}
}

// SetWireDumpDir enables writing request bodies under dir
// (OPENTMD_WIRE_DUMP=1 wiring happens in internal/provider).
func (c *Client) SetWireDumpDir(dir string) { c.wireDumpDir = dir }

// SetTimeouts overrides the streaming watchdogs (tests use short values).
func (c *Client) SetTimeouts(firstToken, idle time.Duration) {
	c.firstTokenTimeout = firstToken
	c.idleTimeout = idle
}

type chatRequestBody struct {
	Model    string           `json:"model"`
	Messages []messagePayload `json:"messages"`
	Stream   bool             `json:"stream"`
	Tools    []toolPayload    `json:"tools,omitempty"`

	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

type messagePayload struct {
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	ToolCalls  []toolCallPayload `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
}

type toolPayload struct {
	Type     string         `json:"type"`
	Function functionSchema `json:"function"`
}

type functionSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type toolCallPayload struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type streamResponse struct {
	Usage   llm.Usage `json:"usage"`
	Choices []struct {
		Delta struct {
			Content   string            `json:"content"`
			ToolCalls []toolCallPayload `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

type completeResponse struct {
	Usage   llm.Usage `json:"usage"`
	Choices []struct {
		Message struct {
			Role      string            `json:"role"`
			Content   string            `json:"content"`
			ToolCalls []toolCallPayload `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

// maxPreStreamAttempts bounds retries before any stream data is delivered.
const maxPreStreamAttempts = 3

func (c *Client) Chat(ctx context.Context, req llm.ChatRequest) (<-chan llm.StreamChunk, error) {
	body, err := c.buildBody(req, true)
	if err != nil {
		return nil, err
	}
	c.dumpWire("chat-stream", body)

	var resp *http.Response
	for attempt := 0; ; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		c.setHeaders(httpReq, true, req.SessionID)

		resp, err = c.client.Do(httpReq)
		if err != nil {
			pe := transportError(err)
			if pe.Retryable && attempt+1 < maxPreStreamAttempts && waitRetry(ctx, chatRetryDelay(pe, attempt)) == nil {
				continue
			}
			return nil, pe
		}
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorPreview))
			_ = resp.Body.Close()
			pe := statusError(resp.StatusCode, resp.Header, string(b))
			if pe.Retryable && attempt+1 < maxPreStreamAttempts && waitRetry(ctx, chatRetryDelay(pe, attempt)) == nil {
				continue
			}
			return nil, pe
		}
		break
	}

	ch := make(chan llm.StreamChunk, 64)
	go c.readStream(ctx, resp.Body, ch)
	return ch, nil
}

func chatRetryDelay(pe *llm.ProviderError, attempt int) time.Duration {
	if pe.RetryAfter > 0 {
		return pe.RetryAfter
	}
	return backoff(attempt, DefaultRetryPolicy())
}

func waitRetry(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (c *Client) Complete(ctx context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	return c.CompleteWithRetry(ctx, req, DefaultRetryPolicy())
}

func (c *Client) completeOnce(ctx context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}
	body, err := c.buildBody(req, false)
	if err != nil {
		return nil, err
	}
	c.dumpWire("chat-complete", body)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	c.setHeaders(httpReq, false, req.SessionID)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, transportError(err)
	}
	defer resp.Body.Close()

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, transportError(err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode, resp.Header, string(b))
	}

	var cr completeResponse
	if err := json.Unmarshal(b, &cr); err != nil {
		return nil, &llm.ProviderError{Code: llm.CodeUpstream, Message: "parse response: " + err.Error()}
	}
	if len(cr.Choices) == 0 {
		return nil, &llm.ProviderError{Code: llm.CodeUpstream, Message: "empty response from API"}
	}

	msg := cr.Choices[0].Message
	out := &llm.ChatResponse{Content: msg.Content, Usage: cr.Usage}
	for _, tc := range msg.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, llm.ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: tc.Function.Arguments,
		})
	}
	return out, nil
}

func (c *Client) buildBody(req llm.ChatRequest, stream bool) ([]byte, error) {
	messages := make([]messagePayload, len(req.Messages))
	for i, m := range req.Messages {
		mp := messagePayload{
			Role:       string(m.Role),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
		}
		for _, tc := range m.ToolCalls {
			mp.ToolCalls = append(mp.ToolCalls, toolCallPayload{
				ID:   tc.ID,
				Type: "function",
				Function: struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				}{Name: tc.Name, Arguments: tc.Arguments},
			})
		}
		messages[i] = mp
	}

	payload := chatRequestBody{
		Model:    req.Model,
		Messages: messages,
		Stream:   stream,

		ReasoningEffort: req.ReasoningEffort,
	}
	for _, t := range req.Tools {
		payload.Tools = append(payload.Tools, toolPayload{
			Type: "function",
			Function: functionSchema{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  normalizeSchema(t.Parameters),
			},
		})
	}
	return json.Marshal(payload)
}

func (c *Client) setHeaders(req *http.Request, stream bool, sessionID string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if sessionID != "" {
		req.Header.Set("x-opentmd-session-id", sessionID)
	}
}

func (c *Client) readStream(ctx context.Context, body io.ReadCloser, ch chan<- llm.StreamChunk) {
	defer close(ch)
	defer body.Close()

	timeoutCh := make(chan *llm.ProviderError, 1)
	touch := make(chan struct{}, 1)
	done := make(chan struct{})
	defer close(done)
	go watchStream(done, touch, timeoutCh, body, c.firstTokenTimeout, c.idleTimeout)

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), maxSSELineBytes)

	sawData := false
	var preview strings.Builder

	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			if preview.Len() < maxErrorPreview {
				preview.WriteString(line)
				preview.WriteByte('\n')
			}
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		notifyTouch(touch)
		sawData = true
		if data == "[DONE]" {
			ch <- llm.StreamChunk{Done: true}
			return
		}

		var sr streamResponse
		if err := json.Unmarshal([]byte(data), &sr); err != nil {
			ch <- llm.StreamChunk{Error: &llm.ProviderError{
				Code:    llm.CodeUpstream,
				Message: "parse stream chunk: " + err.Error(),
			}}
			return
		}
		if len(sr.Choices) == 0 {
			continue
		}
		choice := sr.Choices[0]
		if sr.Usage.TotalTokens > 0 {
			ch <- llm.StreamChunk{Usage: sr.Usage}
		}
		if content := choice.Delta.Content; content != "" {
			ch <- llm.StreamChunk{Content: content}
		}
		for _, tc := range choice.Delta.ToolCalls {
			idx := 0
			if tc.Index != nil {
				idx = *tc.Index
			}
			ch <- llm.StreamChunk{ToolDelta: &llm.ToolCallDelta{
				Index:     idx,
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			}}
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			ch <- llm.StreamChunk{Done: true}
			return
		}
	}

	select {
	case perr := <-timeoutCh:
		ch <- llm.StreamChunk{Error: perr}
		return
	default:
	}
	if err := ctx.Err(); err != nil {
		ch <- llm.StreamChunk{Error: err}
		return
	}
	if err := scanner.Err(); err != nil {
		ch <- llm.StreamChunk{Error: transportError(err)}
		return
	}
	if !sawData {
		msg := strings.TrimSpace(preview.String())
		if msg == "" {
			msg = "response contained no data: lines"
		}
		ch <- llm.StreamChunk{Error: &llm.ProviderError{
			Code:    llm.CodeNotEventStream,
			Message: msg,
		}}
		return
	}
	// Both terminal branches return above, so reaching this point means the
	// stream ended without a finish_reason or [DONE].
	ch <- llm.StreamChunk{Error: &llm.ProviderError{
		Code:      llm.CodeTransport,
		Retryable: true,
		Message:   "stream ended without finish_reason or [DONE]",
	}}
}

func notifyTouch(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// watchStream closes the body when no first token arrives in time, or when a
// started stream goes idle.
func watchStream(done <-chan struct{}, touch <-chan struct{}, out chan<- *llm.ProviderError, body io.Closer, first, idle time.Duration) {
	if first <= 0 {
		first = defaultFirstTokenTimeout
	}
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	timer := time.NewTimer(first)
	defer timer.Stop()
	touched := false
	for {
		select {
		case <-done:
			return
		case <-touch:
			touched = true
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(idle)
		case <-timer.C:
			code, msg := llm.CodeFirstTokenTimeout, "no first token within "+first.String()
			if touched {
				code, msg = llm.CodeStreamIdleTimeout, "no data for "+idle.String()
			}
			out <- &llm.ProviderError{Code: code, Retryable: true, Message: msg}
			_ = body.Close()
			return
		}
	}
}

func statusError(status int, header http.Header, body string) *llm.ProviderError {
	code := llm.CodeUpstream
	switch status {
	case http.StatusUnauthorized:
		code = llm.CodeAuthFailed
	case http.StatusPaymentRequired:
		code = llm.CodePaymentRequired
	case http.StatusNotFound:
		code = llm.CodeWrongPath
	case http.StatusTooManyRequests:
		code = llm.CodeRateLimited
	}
	return &llm.ProviderError{
		HTTPStatus: status,
		Code:       code,
		Message:    strings.TrimSpace(body),
		Retryable:  isRetryableStatus(status),
		RetryAfter: parseRetryAfter(header),
	}
}

func transportError(err error) *llm.ProviderError {
	code := llm.CodeTransport
	retryable := true
	var ne net.Error
	if errors.Is(err, context.Canceled) {
		return &llm.ProviderError{Code: llm.CodeCanceled, Message: "canceled", Retryable: false}
	}
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		code = llm.CodeOpenTimeout
	}
	return &llm.ProviderError{Code: code, Message: err.Error(), Retryable: retryable}
}

func (c *Client) dumpWire(kind string, body []byte) {
	if c.wireDumpDir == "" {
		return
	}
	if err := os.MkdirAll(c.wireDumpDir, 0o700); err != nil {
		return
	}
	name := time.Now().Format("20060102-150405.000000000") + "-" + kind + ".json"
	_ = os.WriteFile(filepath.Join(c.wireDumpDir, name), body, 0o600)
}

// normalizeSchema fills strict-gateway requirements: object types always carry
// properties/required, and enums always carry a type. Input maps are copied.
func normalizeSchema(in map[string]any) map[string]any {
	empty := in == nil
	if in == nil {
		in = map[string]any{}
	}
	out := make(map[string]any, len(in)+3)
	for k, v := range in {
		out[k] = v
	}
	typ, _ := out["type"].(string)
	if typ == "" {
		if _, ok := out["properties"]; ok || empty {
			typ = "object"
		} else if enum, ok := out["enum"].([]any); ok && len(enum) > 0 {
			typ = enumType(enum[0])
		}
		if typ != "" {
			out["type"] = typ
		}
	}
	if typ == "object" {
		if props, ok := in["properties"].(map[string]any); ok {
			np := make(map[string]any, len(props))
			for k, v := range props {
				if m, ok := v.(map[string]any); ok {
					np[k] = normalizeSchema(m)
				} else {
					np[k] = v
				}
			}
			out["properties"] = np
		} else {
			out["properties"] = map[string]any{}
		}
		if _, ok := out["required"]; !ok {
			out["required"] = []any{}
		}
	}
	if items, ok := in["items"].(map[string]any); ok {
		out["items"] = normalizeSchema(items)
	}
	return out
}

func enumType(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, int, int64:
		return "number"
	}
	return ""
}

// ParseSSEData parses one SSE data line (exported for tests).
func ParseSSEData(data string) (content string, done bool, err error) {
	if data == "[DONE]" {
		return "", true, nil
	}
	var sr streamResponse
	if err := json.Unmarshal([]byte(data), &sr); err != nil {
		return "", false, err
	}
	if len(sr.Choices) == 0 {
		return "", false, nil
	}
	content = sr.Choices[0].Delta.Content
	if sr.Choices[0].FinishReason != nil && *sr.Choices[0].FinishReason != "" {
		done = true
	}
	return content, done, nil
}
