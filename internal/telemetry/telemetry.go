// Package telemetry provides optional, off-by-default anonymous event
// collection. Events are scrubbed, queued locally as NDJSON, and only uploaded
// when an explicit endpoint is configured.
package telemetry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// MarkerFile inside the telemetry directory opts in without environment vars.
	MarkerFile = "enabled"
	// DefaultEndpoint is intentionally empty: no data leaves the machine unless
	// the user/config explicitly supplies OPENTMD_TELEMETRY_ENDPOINT.
	DefaultEndpoint = ""

	maxString = 200
)

// Env reads an environment variable (os.Getenv in production, fake in tests).
type Env func(string) string

// Settings is the resolved telemetry policy.
type Settings struct {
	Enabled  bool
	Reason   string
	Endpoint string
	QueueDir string
}

// Resolve decides whether telemetry is enabled. Precedence:
// DO_NOT_TRACK → OPENTMD_TELEMETRY=0 → OPENTMD_TELEMETRY=1 → marker file.
func Resolve(baseDir string, getenv Env) Settings {
	if getenv == nil {
		getenv = os.Getenv
	}
	s := Settings{
		Endpoint: strings.TrimSpace(getenv("OPENTMD_TELEMETRY_ENDPOINT")),
		QueueDir: filepath.Join(baseDir, "telemetry", "queue"),
	}
	if strings.TrimSpace(getenv("DO_NOT_TRACK")) == "1" {
		s.Reason = "DO_NOT_TRACK=1"
		return s
	}
	switch strings.ToLower(strings.TrimSpace(getenv("OPENTMD_TELEMETRY"))) {
	case "0", "false", "off", "no":
		s.Reason = "OPENTMD_TELEMETRY=0"
		return s
	case "1", "true", "on", "yes":
		s.Enabled = true
		s.Reason = "OPENTMD_TELEMETRY=1"
		return s
	}
	if _, err := os.Stat(filepath.Join(baseDir, "telemetry", MarkerFile)); err == nil {
		s.Enabled = true
		s.Reason = "telemetry/enabled marker"
		return s
	}
	s.Reason = "default off"
	return s
}

// Enable writes the opt-in marker; Disable removes it.
func Enable(baseDir string) error {
	dir := filepath.Join(baseDir, "telemetry")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, MarkerFile), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

func Disable(baseDir string) error {
	err := os.Remove(filepath.Join(baseDir, "telemetry", MarkerFile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Recorder appends scrubbed events to the local queue.
type Recorder struct {
	settings Settings
	mu       sync.Mutex
}

func New(settings Settings) *Recorder { return &Recorder{settings: settings} }

func (r *Recorder) Enabled() bool { return r != nil && r.settings.Enabled }

// Record enqueues one event. It never returns an error for a disabled recorder.
func (r *Recorder) Record(name string, fields map[string]any) error {
	if !r.Enabled() {
		return nil
	}
	event := map[string]any{
		"event": name,
		"at":    time.Now().UTC().Format(time.RFC3339),
	}
	for k, v := range scrubMap(fields) {
		event[k] = v
	}
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if err := os.MkdirAll(r.settings.QueueDir, 0o700); err != nil {
		return err
	}
	name = fmt.Sprintf("%s-%d.ndjson", time.Now().UTC().Format("20060102"), os.Getpid())
	f, err := os.OpenFile(filepath.Join(r.settings.QueueDir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// Scrub removes identifying or sensitive fields from an event payload.
func Scrub(fields map[string]any) map[string]any { return scrubMap(fields) }

func scrubMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if dropKey(k) {
			continue
		}
		out[k] = scrubValue(v)
	}
	return out
}

func scrubValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return scrubMap(x)
	case []any:
		out := make([]any, 0, len(x))
		for _, item := range x {
			out = append(out, scrubValue(item))
		}
		return out
	case string:
		if len(x) > maxString {
			return x[:maxString] + "…"
		}
		return x
	default:
		return v
	}
}

func dropKey(k string) bool {
	low := strings.ToLower(k)
	for _, banned := range []string{
		"token", "secret", "password", "passwd", "api_key", "apikey",
		"authorization", "cookie", "credential", "private_key",
		"prompt", "content", "message", "args", "output", "diff", "command", "path",
	} {
		if strings.Contains(low, banned) {
			return true
		}
	}
	return false
}

// QueueFiles lists pending NDJSON files in stable order.
func QueueFiles(queueDir string) ([]string, error) {
	entries, err := os.ReadDir(queueDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ndjson") {
			continue
		}
		files = append(files, filepath.Join(queueDir, e.Name()))
	}
	return files, nil
}

// PendingEvents counts queued event lines.
func PendingEvents(queueDir string) int {
	files, _ := QueueFiles(queueDir)
	total := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) != "" {
				total++
			}
		}
	}
	return total
}

// Clear removes all queued files.
func Clear(queueDir string) error {
	files, err := QueueFiles(queueDir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
