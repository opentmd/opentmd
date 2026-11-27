package provider

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
)

// ProbeStatus classifies a provider credential/endpoint check.
type ProbeStatus string

const (
	ProbeReachable       ProbeStatus = "reachable"
	ProbeKeyRejected     ProbeStatus = "key_rejected"
	ProbePaymentRequired ProbeStatus = "payment_required"
	ProbeModelMissing    ProbeStatus = "model_missing"
	ProbeWrongPath       ProbeStatus = "wrong_path"
	ProbeRateLimited     ProbeStatus = "rate_limited"
	ProbeUnreachable     ProbeStatus = "unreachable"
	ProbeError           ProbeStatus = "error"
)

type ProbeResult struct {
	Status     ProbeStatus
	HTTPStatus int
	BaseURL    string
	Message    string
	RetryAfter time.Duration
}

func (r ProbeResult) OK() bool {
	return r.Status == ProbeReachable || r.Status == ProbeRateLimited
}

var probeClient = &http.Client{Timeout: 15 * time.Second}

// Probe checks a provider without using the agent runtime. It tries base_url
// and base_url + "/v1" when the former 404s.
func Probe(ctx context.Context, pc config.ProviderConfig, model string) ProbeResult {
	base := strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/")
	if base == "" {
		return ProbeResult{Status: ProbeUnreachable, Message: "base_url is empty"}
	}
	candidates := []string{base}
	if !strings.HasSuffix(base, "/v1") {
		candidates = append(candidates, base+"/v1")
	}

	var last ProbeResult
	for _, candidate := range candidates {
		res := probeOnce(ctx, candidate, pc.APIKey, model)
		res.BaseURL = candidate
		if res.Status == ProbeWrongPath {
			last = res
			continue
		}
		return res
	}
	last.BaseURL = base
	return last
}

func probeOnce(ctx context.Context, base, apiKey, model string) ProbeResult {
	body := []byte(fmt.Sprintf(
		`{"model":%q,"messages":[{"role":"user","content":"ping"}],"max_tokens":1,"stream":false}`,
		model,
	))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return ProbeResult{Status: ProbeError, Message: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := probeClient.Do(req)
	if err != nil {
		return ProbeResult{Status: ProbeUnreachable, Message: err.Error()}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
	msg := strings.TrimSpace(string(data))
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}

	switch resp.StatusCode {
	case http.StatusOK:
		return ProbeResult{Status: ProbeReachable, HTTPStatus: resp.StatusCode, Message: "ok"}
	case http.StatusUnauthorized, http.StatusForbidden:
		return ProbeResult{Status: ProbeKeyRejected, HTTPStatus: resp.StatusCode, Message: msg}
	case http.StatusPaymentRequired:
		return ProbeResult{Status: ProbePaymentRequired, HTTPStatus: resp.StatusCode, Message: msg}
	case http.StatusNotFound:
		return ProbeResult{Status: ProbeWrongPath, HTTPStatus: resp.StatusCode, Message: msg}
	case http.StatusTooManyRequests:
		return ProbeResult{
			Status: ProbeRateLimited, HTTPStatus: resp.StatusCode, Message: msg,
			RetryAfter: parseProbeRetryAfter(resp.Header),
		}
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		low := strings.ToLower(msg)
		modelMissing := strings.Contains(low, "model") &&
			(strings.Contains(low, "not found") ||
				strings.Contains(low, "does not exist") ||
				strings.Contains(low, "invalid model") ||
				strings.Contains(low, "unknown model") ||
				strings.Contains(low, "no such model"))
		if modelMissing {
			return ProbeResult{Status: ProbeModelMissing, HTTPStatus: resp.StatusCode, Message: msg}
		}
		return ProbeResult{Status: ProbeError, HTTPStatus: resp.StatusCode, Message: msg}
	default:
		return ProbeResult{Status: ProbeError, HTTPStatus: resp.StatusCode, Message: msg}
	}
}

func parseProbeRetryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
