// Package schedule stores user-defined prompts that OpenTMD runs on a timer.
//
// Tasks live in ~/.opentmd/schedule.json so they survive restarts:
//
//	{"tasks":[{"id":"t1","prompt":"run the tests","every":"30m","next":"...","enabled":true}]}
//
// The TUI polls Due() on its tick and submits the prompt as a normal turn.
package schedule

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
)

// Task is a single scheduled prompt.
type Task struct {
	ID      string    `json:"id"`
	Prompt  string    `json:"prompt"`
	Every   string    `json:"every"`
	Next    time.Time `json:"next"`
	Enabled bool      `json:"enabled"`
	LastRun time.Time `json:"last_run,omitempty"`
}

// Duration returns the parsed interval.
func (t Task) Duration() (time.Duration, error) { return ParseInterval(t.Every) }

// Store is the persisted task list.
type Store struct {
	Path  string `json:"-"`
	Tasks []Task `json:"tasks"`
}

// Path returns the schedule file location.
func Path() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "schedule.json"), nil
}

// Load reads the schedule file. A missing file yields an empty store.
func Load() (*Store, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	return LoadFile(path)
}

// LoadFile reads a schedule file from an explicit path.
func LoadFile(path string) (*Store, error) {
	s := &Store{Path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	s.Path = path
	return s, nil
}

// Save writes the store atomically.
func (s *Store) Save() error {
	if s.Path == "" {
		path, err := Path()
		if err != nil {
			return err
		}
		s.Path = path
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// Add registers a new task. It returns the stored task.
func (s *Store) Add(prompt, every string, now time.Time) (Task, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return Task{}, fmt.Errorf("prompt is required")
	}
	d, err := ParseInterval(every)
	if err != nil {
		return Task{}, err
	}
	task := Task{
		ID:      nextID(now),
		Prompt:  prompt,
		Every:   every,
		Next:    now.Add(d),
		Enabled: true,
	}
	s.Tasks = append(s.Tasks, task)
	return task, s.Save()
}

// Remove deletes the task with the given id or 1-based index.
func (s *Store) Remove(key string) error {
	for i, t := range s.Tasks {
		if t.ID == key || fmt.Sprint(i+1) == key {
			s.Tasks = append(s.Tasks[:i], s.Tasks[i+1:]...)
			return s.Save()
		}
	}
	return fmt.Errorf("no scheduled task %q", key)
}

// Due marks and returns the tasks whose Next time has passed.
func (s *Store) Due(now time.Time) []Task {
	var due []Task
	for i := range s.Tasks {
		t := &s.Tasks[i]
		if !t.Enabled || t.Next.IsZero() || t.Next.After(now) {
			continue
		}
		d, err := t.Duration()
		if err != nil {
			t.Enabled = false
			continue
		}
		t.LastRun = now
		t.Next = now.Add(d)
		due = append(due, *t)
	}
	if len(due) > 0 {
		_ = s.Save()
	}
	return due
}

// List returns the tasks sorted by next run time.
func (s *Store) List() []Task {
	out := append([]Task(nil), s.Tasks...)
	sort.Slice(out, func(i, j int) bool { return out[i].Next.Before(out[j].Next) })
	return out
}

// Summary renders the schedule as text.
func (s *Store) Summary() string {
	if len(s.Tasks) == 0 {
		return "No scheduled tasks. Add one with /schedule add <every> <prompt>."
	}
	var sb strings.Builder
	for i, t := range s.List() {
		state := "on"
		if !t.Enabled {
			state = "off"
		}
		fmt.Fprintf(&sb, "%d. [%s] %s every %s — next %s — %s\n",
			i+1, t.ID, t.Prompt, t.Every, t.Next.Format("2006-01-02 15:04"), state)
	}
	return strings.TrimRight(sb.String(), "\n")
}

func nextID(now time.Time) string {
	return fmt.Sprintf("t%d", now.UnixNano()%1_000_000_000)
}

// ParseInterval accepts "30s", "10m", "2h" and bare minutes ("15").
func ParseInterval(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("interval is required (for example 30m or 2h)")
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("interval must be positive")
		}
		return d, nil
	}
	var minutes int
	if _, err := fmt.Sscanf(s, "%d", &minutes); err == nil && minutes > 0 {
		return time.Duration(minutes) * time.Minute, nil
	}
	return 0, fmt.Errorf("invalid interval %q", s)
}
