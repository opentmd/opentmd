package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/llm"
)

type Message struct {
	Role      llm.Role  `json:"role"`
	Content   string    `json:"content"`
	Timestamp time.Time `json:"timestamp"`
	// Summary marks a synthetic message produced by /compact. It is a user-role
	// message for provider compatibility but is not a real conversation turn.
	Summary bool `json:"summary,omitempty"`
}

// summaryPrefix mirrors compaction.SummaryPrefix. It is duplicated here to
// avoid an import cycle (compaction imports session) and to recognize summaries
// written by older versions that predate Message.Summary.
const summaryPrefix = "[Previous conversation summary]"

func isSummaryMessage(m Message) bool {
	return m.Summary || strings.HasPrefix(strings.TrimSpace(m.Content), summaryPrefix)
}

type Session struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Messages  []Message `json:"messages"`
}

type Options struct {
	ContinueLast bool
}

// Store owns the active session. Sessions are persisted as an append-only
// `<id>.events` log plus an atomically written `<id>.index`; the in-memory
// Messages slice is the projection of that log.
type Store struct {
	dir     string
	persist bool
	current *Session
	nextSeq int64
}

func openStore(cfg *config.Config) (*Store, error) {
	dir, err := config.SessionsDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create sessions dir: %w", err)
	}
	return &Store{dir: dir, persist: cfg.Session.Persist}, nil
}

func NewStore(cfg *config.Config) (*Store, error) {
	return NewStoreWithOptions(cfg, Options{})
}

func NewStoreWithOptions(cfg *config.Config, opts Options) (*Store, error) {
	s, err := openStore(cfg)
	if err != nil {
		return nil, err
	}
	if opts.ContinueLast {
		if err := s.restoreLatest(); err != nil {
			return nil, err
		}
	} else if err := s.New(); err != nil {
		return nil, err
	}
	return s, nil
}

// NewIsolatedStore creates a store without restoring the latest session (for daemon/API use).
func NewIsolatedStore(cfg *config.Config) (*Store, error) {
	return openStore(cfg)
}

func (s *Store) restoreLatest() error {
	sessions, err := s.List()
	if err != nil {
		return err
	}
	if len(sessions) > 0 {
		return s.Load(sessions[0].ID)
	}
	return s.New()
}

func (s *Store) New() error {
	now := time.Now()
	sess := &Session{
		ID:        uuid.New().String(),
		Title:     "New Session",
		CreatedAt: now,
		UpdatedAt: now,
		Messages:  []Message{},
	}
	if s.persist {
		next, err := createEventLog(eventsPath(s.dir, sess.ID), sess)
		if err != nil {
			return fmt.Errorf("create session log: %w", err)
		}
		s.current = sess
		s.nextSeq = next
		return s.writeIndex()
	}
	s.current = sess
	s.nextSeq = 1
	return nil
}

// Rename sets the current session title.
func (s *Store) Rename(title string) error {
	title = strings.TrimSpace(title)
	if s.current == nil || title == "" {
		return fmt.Errorf("session title required")
	}
	now := time.Now()
	if err := s.append(logEvent{
		Seq:   s.nextSeq,
		At:    now,
		Event: eventPayload{Type: eventRename, Title: title},
	}); err != nil {
		return err
	}
	s.current.Title = title
	s.current.UpdatedAt = now
	return s.writeIndex()
}

// Fork copies the current session into a new one and switches to it.
func (s *Store) Fork() error {
	if s.current == nil {
		return fmt.Errorf("no active session")
	}
	now := time.Now()
	cp := &Session{
		ID:        uuid.New().String(),
		Title:     s.current.Title + " (fork)",
		CreatedAt: now,
		UpdatedAt: now,
		Messages:  append([]Message(nil), s.current.Messages...),
	}
	if s.persist {
		next, err := createEventLog(eventsPath(s.dir, cp.ID), cp)
		if err != nil {
			return fmt.Errorf("create forked session log: %w", err)
		}
		if err := writeIndex(s.dir, cp, next); err != nil {
			return err
		}
		s.current = cp
		s.nextSeq = next
		return nil
	}
	s.current = cp
	s.nextSeq = 1
	return nil
}

func (s *Store) Current() *Session {
	return s.current
}

// EventsPath returns the append-only log path for the current session.
func (s *Store) EventsPath() string {
	if s.current == nil {
		return ""
	}
	return eventsPath(s.dir, s.current.ID)
}

func (s *Store) AddMessage(role llm.Role, content string) error {
	if s.current == nil {
		if err := s.New(); err != nil {
			return err
		}
	}
	now := time.Now()
	title := ""
	if s.current.Title == "New Session" && role == llm.RoleUser {
		title = truncateTitle(content, 40)
	}
	if err := s.append(logEvent{
		Seq: s.nextSeq,
		At:  now,
		Event: eventPayload{
			Type:    eventMessage,
			Role:    role,
			Content: content,
			Title:   title,
		},
	}); err != nil {
		return err
	}

	s.current.Messages = append(s.current.Messages, Message{
		Role:      role,
		Content:   content,
		Timestamp: now,
	})
	if title != "" {
		s.current.Title = title
	}
	s.current.UpdatedAt = now
	return s.writeIndex()
}

func truncateTitle(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "..."
}

func (s *Store) ProviderMessages() []llm.Message {
	if s.current == nil {
		return nil
	}
	out := make([]llm.Message, len(s.current.Messages))
	for i, m := range s.current.Messages {
		out[i] = llm.Message{Role: m.Role, Content: m.Content}
	}
	return out
}

func (s *Store) Clear() error {
	return s.New()
}

// ReplaceMessages swaps the current session messages and appends a replacement
// event (used by compaction). History is never rewritten.
func (s *Store) ReplaceMessages(messages []Message) error {
	if s.current == nil {
		return fmt.Errorf("no active session")
	}
	now := time.Now()
	next := append([]Message{}, messages...)
	if err := s.append(logEvent{
		Seq:   s.nextSeq,
		At:    now,
		Event: eventPayload{Type: eventReplace, Messages: next},
	}); err != nil {
		return err
	}
	s.current.Messages = next
	s.current.UpdatedAt = now
	return s.writeIndex()
}

// TurnCount returns the number of real user turns, excluding compaction
// summaries. Each turn is one user message plus its (optional) assistant reply.
func (s *Store) TurnCount() int {
	if s.current == nil {
		return 0
	}
	n := 0
	for _, m := range s.current.Messages {
		if m.Role == llm.RoleUser && !isSummaryMessage(m) {
			n++
		}
	}
	return n
}

// RewindTurns removes the last n real conversation turns and persists the
// result. A leading /compact summary is preserved. It returns the removed
// messages (including the assistant replies that followed the cut).
func (s *Store) RewindTurns(n int) ([]Message, error) {
	total := s.TurnCount()
	if n < 1 {
		return nil, fmt.Errorf("rewind count must be at least 1")
	}
	if n > total {
		return nil, fmt.Errorf("only %d turn(s) available to rewind", total)
	}
	return s.RewindToTurn(total - n)
}

// RewindToTurn keeps only the first `turn` real user turns (0 means all real
// turns removed) and appends a replacement event. The returned slice holds the
// removed messages.
func (s *Store) RewindToTurn(turn int) ([]Message, error) {
	if s.current == nil {
		return nil, fmt.Errorf("no active session")
	}
	total := s.TurnCount()
	if turn < 0 || turn > total {
		return nil, fmt.Errorf("turn out of range: %d (0..%d)", turn, total)
	}

	cut := len(s.current.Messages)
	seen := 0
	for i, m := range s.current.Messages {
		if m.Role != llm.RoleUser || isSummaryMessage(m) {
			continue
		}
		if seen == turn {
			cut = i
			break
		}
		seen++
	}

	removed := append([]Message{}, s.current.Messages[cut:]...)
	if len(removed) == 0 {
		return nil, nil
	}
	now := time.Now()
	remaining := append([]Message{}, s.current.Messages[:cut]...)
	if err := s.append(logEvent{
		Seq:   s.nextSeq,
		At:    now,
		Event: eventPayload{Type: eventReplace, Messages: remaining},
	}); err != nil {
		return nil, err
	}
	s.current.Messages = remaining
	s.current.UpdatedAt = now
	if err := s.writeIndex(); err != nil {
		return nil, err
	}
	return removed, nil
}

func validateSessionID(id string) error {
	if id == "" {
		return fmt.Errorf("session id is empty")
	}
	if strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("invalid session id")
	}
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("invalid session id format")
	}
	return nil
}

func (s *Store) Load(id string) error {
	if err := validateSessionID(id); err != nil {
		return err
	}

	ep := eventsPath(s.dir, id)
	if _, err := os.Stat(ep); err == nil {
		sess, next, err := readEventLog(ep, true)
		if err != nil {
			return fmt.Errorf("load session %q: %w", id, err)
		}
		if sess.ID == "" {
			sess.ID = id
		} else if sess.ID != id {
			return fmt.Errorf("load session %q: header id %q does not match file", id, sess.ID)
		}
		s.current = sess
		s.nextSeq = next
		if s.persist {
			if err := s.writeIndex(); err != nil {
				return err
			}
		}
		return nil
	}

	// Lazy migration from the pre-event-log JSON format.
	lp := legacyPath(s.dir, id)
	data, err := os.ReadFile(lp)
	if err != nil {
		return fmt.Errorf("load session %q: %w", id, err)
	}
	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		return fmt.Errorf("parse session: %w", err)
	}
	sess.ID = id
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = time.Now()
	}
	if sess.UpdatedAt.IsZero() {
		sess.UpdatedAt = sess.CreatedAt
	}
	if sess.Messages == nil {
		sess.Messages = []Message{}
	}
	s.current = &sess
	if !s.persist {
		s.nextSeq = int64(len(sess.Messages)) + 1
		return nil
	}

	next, err := createEventLog(ep, &sess)
	if err != nil {
		return fmt.Errorf("migrate session %q: %w", id, err)
	}
	if err := writeIndex(s.dir, &sess, next); err != nil {
		return err
	}
	s.nextSeq = next
	_ = os.Rename(lp, lp+".migrated")
	return nil
}

func (s *Store) List() ([]Session, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	ids := map[string]struct{}{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := filepath.Ext(e.Name())
		if ext != ".events" && ext != ".json" {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ext)
		if validateSessionID(id) != nil {
			continue
		}
		ids[id] = struct{}{}
	}

	var sessions []Session
	for id := range ids {
		if ep := eventsPath(s.dir, id); fileExists(ep) {
			sess, _, err := readEventLog(ep, false)
			if err == nil && sess.ID != "" {
				sessions = append(sessions, *sess)
			}
			continue
		}
		lp := legacyPath(s.dir, id)
		data, err := os.ReadFile(lp)
		if err != nil {
			continue
		}
		var sess Session
		if err := json.Unmarshal(data, &sess); err != nil {
			continue
		}
		if sess.ID == "" {
			sess.ID = id
		}
		sessions = append(sessions, sess)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	return sessions, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// append writes one event to the current session log and advances the sequence.
// With persistence disabled it is a no-op.
func (s *Store) append(env logEvent) error {
	if !s.persist || s.current == nil {
		return nil
	}
	if err := appendEvent(eventsPath(s.dir, s.current.ID), env); err != nil {
		return fmt.Errorf("append session event: %w", err)
	}
	s.nextSeq++
	return nil
}

func (s *Store) writeIndex() error {
	if !s.persist || s.current == nil {
		return nil
	}
	return writeIndex(s.dir, s.current, s.nextSeq)
}
