package telemetry

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type UploadResult struct {
	Uploaded   int
	Dropped    int
	Retained   int
	RetryAfter time.Duration
	Err        error
}

// Upload sends queued NDJSON files to endpoint. 2xx deletes the file,
// 400/413 drops a permanently-rejected batch, 401/403 and 429 stop with a
// backoff hint, and everything else retains the queue for a later retry.
func Upload(ctx context.Context, queueDir, endpoint string, client *http.Client) (res UploadResult) {
	files, err := QueueFiles(queueDir)
	if err != nil {
		res.Err = err
		return res
	}
	defer func() { res.Retained = len(mustQueueFiles(queueDir)) }()

	if strings.TrimSpace(endpoint) == "" {
		res.Err = fmt.Errorf("telemetry endpoint is not configured")
		return res
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	for _, file := range files {
		select {
		case <-ctx.Done():
			res.Err = ctx.Err()
			return res
		default:
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
		if err != nil {
			res.Err = err
			return res
		}
		req.Header.Set("Content-Type", "application/x-ndjson")
		req.Header.Set("User-Agent", "opentmd-telemetry/1.0")

		resp, err := client.Do(req)
		if err != nil {
			res.Err = err
			return res
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4*1024))
		_ = resp.Body.Close()

		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			_ = os.Remove(file)
			res.Uploaded++
		case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestEntityTooLarge ||
			resp.StatusCode == http.StatusUnprocessableEntity:
			_ = os.Remove(file)
			res.Dropped++
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			res.RetryAfter = time.Hour
			res.Err = fmt.Errorf("telemetry rejected credentials (%d)", resp.StatusCode)
			return res
		case resp.StatusCode == http.StatusTooManyRequests:
			res.RetryAfter = parseRetryAfter(resp.Header)
			if res.RetryAfter <= 0 {
				res.RetryAfter = 5 * time.Minute
			}
			res.Err = fmt.Errorf("telemetry rate limited")
			return res
		default:
			res.Err = fmt.Errorf("telemetry upload failed: HTTP %d", resp.StatusCode)
			return res
		}
	}
	return res
}

func mustQueueFiles(dir string) []string {
	files, _ := QueueFiles(dir)
	return files
}

func parseRetryAfter(h http.Header) time.Duration {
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
