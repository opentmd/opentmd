package provider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/provider"
)

func TestProbeClassifiesResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Header.Get("Authorization") == "Bearer bad" {
			http.Error(w, `{"error":"invalid key"}`, http.StatusUnauthorized)
			return
		}
		switch body.Model {
		case "missing":
			http.Error(w, `{"error":"model not found"}`, http.StatusBadRequest)
		case "limited":
			w.Header().Set("Retry-After", "5")
			http.Error(w, "slow down", http.StatusTooManyRequests)
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
		}
	}))
	defer srv.Close()

	cases := []struct {
		name   string
		pc     config.ProviderConfig
		model  string
		status provider.ProbeStatus
	}{
		{"reachable", config.ProviderConfig{BaseURL: srv.URL, APIKey: "good"}, "deepseek-chat", provider.ProbeReachable},
		{"key rejected", config.ProviderConfig{BaseURL: srv.URL, APIKey: "bad"}, "deepseek-chat", provider.ProbeKeyRejected},
		{"model missing", config.ProviderConfig{BaseURL: srv.URL + "/v1", APIKey: "good"}, "missing", provider.ProbeModelMissing},
		{"rate limited", config.ProviderConfig{BaseURL: srv.URL, APIKey: "good"}, "limited", provider.ProbeRateLimited},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := provider.Probe(context.Background(), c.pc, c.model)
			if res.Status != c.status {
				t.Fatalf("status = %s, want %s (%s)", res.Status, c.status, res.Message)
			}
		})
	}

	res := provider.Probe(context.Background(), config.ProviderConfig{BaseURL: srv.URL, APIKey: "good"}, "limited")
	if res.RetryAfter != 5*time.Second {
		t.Fatalf("retry after = %v", res.RetryAfter)
	}
}

func TestProbeWrongPathAndUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	res := provider.Probe(context.Background(), config.ProviderConfig{BaseURL: srv.URL, APIKey: "k"}, "m")
	if res.Status != provider.ProbeWrongPath {
		t.Fatalf("status = %s (%s)", res.Status, res.Message)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res = provider.Probe(ctx, config.ProviderConfig{BaseURL: "http://127.0.0.1:1", APIKey: "k"}, "m")
	if res.Status != provider.ProbeUnreachable {
		t.Fatalf("status = %s (%s)", res.Status, res.Message)
	}
	if strings.TrimSpace(res.BaseURL) == "" {
		t.Fatal("base url should be reported")
	}
}
