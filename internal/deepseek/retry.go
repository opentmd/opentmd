package deepseek

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts: 3,
		BaseDelay:   500 * time.Millisecond,
		MaxDelay:    8 * time.Second,
	}
}

func isRetryableStatus(code int) bool {
	switch code {
	case 408, 425, 429, 500, 502, 503, 504:
		return true
	default:
		return false
	}
}

func backoff(attempt int, policy RetryPolicy) time.Duration {
	exp := policy.BaseDelay << attempt
	if exp > policy.MaxDelay {
		exp = policy.MaxDelay
	}
	jitter := time.Duration(rand.Int63n(int64(exp / 4)))
	return exp - exp/8 + jitter
}

func (c *Client) CompleteWithRetry(ctx context.Context, req llm.ChatRequest, policy RetryPolicy) (*llm.ChatResponse, error) {
	if policy.MaxAttempts <= 0 {
		policy = DefaultRetryPolicy()
	}
	var lastErr error
	for attempt := 0; attempt < policy.MaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		resp, err := c.completeOnce(ctx, req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		pe, ok := llm.AsProviderError(err)
		if !ok || !pe.Retryable {
			return nil, err
		}
		if attempt+1 >= policy.MaxAttempts {
			break
		}
		delay := backoff(attempt, policy)
		if pe.RetryAfter > 0 {
			delay = pe.RetryAfter
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
	return nil, fmt.Errorf("request failed after %d attempts: %w", policy.MaxAttempts, lastErr)
}

func parseRetryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := time.ParseDuration(v + "s"); err == nil {
		return secs
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
