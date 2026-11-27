package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

// FormatVersion is the on-disk event-log version. Readers reject logs from a
// newer version and accept older ones.
const FormatVersion = 2

const (
	eventMessage = "message"
	eventReplace = "replace"
	eventRename  = "rename"
)

type logHeader struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
}

type logHeaderLine struct {
	Header logHeader `json:"header"`
}

// logEvent is one append-only fact. Streaming fragments are never persisted;
// each line is a complete message, rename or message-list replacement.
type logEvent struct {
	Seq   int64        `json:"seq"`
	At    time.Time    `json:"at"`
	Event eventPayload `json:"event"`
}

type eventPayload struct {
	Type     string    `json:"type"`
	Role     llm.Role  `json:"role,omitempty"`
	Content  string    `json:"content,omitempty"`
	Summary  bool      `json:"summary,omitempty"`
	Title    string    `json:"title,omitempty"`
	Messages []Message `json:"messages,omitempty"`
}

type indexFile struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Messages  int       `json:"messages"`
	NextSeq   int64     `json:"next_seq"`
}

func eventsPath(dir, id string) string { return filepath.Join(dir, id+".events") }
func indexPath(dir, id string) string  { return filepath.Join(dir, id+".index") }
func legacyPath(dir, id string) string { return filepath.Join(dir, id+".json") }

// createEventLog writes a fresh header (and an initial replace event when the
// session already has messages). It returns the next sequence number.
func createEventLog(path string, sess *Session) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	now := sess.CreatedAt
	if now.IsZero() {
		now = time.Now()
		sess.CreatedAt = now
	}
	h := logHeaderLine{Header: logHeader{
		Version: FormatVersion, ID: sess.ID, Title: sess.Title, CreatedAt: now,
	}}
	line, err := json.Marshal(h)
	if err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return 0, err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}

	next := int64(1)
	if len(sess.Messages) > 0 {
		at := sess.UpdatedAt
		if at.IsZero() {
			at = now
		}
		env := logEvent{
			Seq:   1,
			At:    at,
			Event: eventPayload{Type: eventReplace, Messages: sess.Messages},
		}
		if err := appendEvent(path, env); err != nil {
			return 0, err
		}
		next = 2
	}
	return next, nil
}

// appendEvent appends one complete line, repairing a torn tail first so a
// partial write from an earlier crash cannot swallow the next event.
func appendEvent(path string, env logEvent) error {
	line, err := json.Marshal(env)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := ensureTrailingNewline(f); err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func ensureTrailingNewline(f *os.File) error {
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	size := info.Size()
	var last [1]byte
	if _, err := f.ReadAt(last[:], size-1); err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	const tail = 64 * 1024
	start := size - tail
	if start < 0 {
		start = 0
	}
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil {
		return err
	}
	cut := int64(0)
	if idx := bytes.LastIndexByte(buf, '\n'); idx >= 0 {
		cut = start + int64(idx) + 1
	}
	return f.Truncate(cut)
}

type rawLine struct {
	start int64
	text  []byte
}

func splitRawLines(data []byte) []rawLine {
	var out []rawLine
	start := 0
	for i, b := range data {
		if b == '\n' {
			out = append(out, rawLine{start: int64(start), text: data[start:i]})
			start = i + 1
		}
	}
	if start < len(data) {
		out = append(out, rawLine{start: int64(start), text: data[start:]})
	}
	return out
}

// readEventLog replays an event log into a Session. A torn (unparseable) final
// line is ignored and truncated when repair is true; corruption anywhere else
// is an error.
func readEventLog(path string, repair bool) (*Session, int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	lines := splitRawLines(data)
	if len(lines) == 0 || len(bytes.TrimSpace(lines[0].text)) == 0 {
		return nil, 0, fmt.Errorf("session event log has no header")
	}
	var h logHeaderLine
	if err := json.Unmarshal(lines[0].text, &h); err != nil {
		return nil, 0, fmt.Errorf("parse session header: %w", err)
	}
	if h.Header.Version == 0 {
		return nil, 0, fmt.Errorf("session header missing version")
	}
	if h.Header.Version > FormatVersion {
		return nil, 0, fmt.Errorf("session format version %d is newer than supported %d", h.Header.Version, FormatVersion)
	}

	sess := &Session{
		ID:        h.Header.ID,
		Title:     h.Header.Title,
		CreatedAt: h.Header.CreatedAt,
		UpdatedAt: h.Header.CreatedAt,
		Messages:  []Message{},
	}
	seq := int64(0)
	tornAt := int64(-1)
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		if len(bytes.TrimSpace(line.text)) == 0 {
			continue
		}
		var env logEvent
		if err := json.Unmarshal(line.text, &env); err != nil {
			if i == len(lines)-1 {
				tornAt = line.start
				break
			}
			return nil, 0, fmt.Errorf("session event line %d: %w", i+1, err)
		}
		switch env.Event.Type {
		case eventMessage:
			sess.Messages = append(sess.Messages, Message{
				Role:      env.Event.Role,
				Content:   env.Event.Content,
				Timestamp: env.At,
				Summary:   env.Event.Summary,
			})
			if env.Event.Title != "" {
				sess.Title = env.Event.Title
			}
		case eventReplace:
			sess.Messages = append([]Message{}, env.Event.Messages...)
		case eventRename:
			if env.Event.Title != "" {
				sess.Title = env.Event.Title
			}
		}
		if env.Seq > seq {
			seq = env.Seq
		}
		if env.At.After(sess.UpdatedAt) {
			sess.UpdatedAt = env.At
		}
	}
	if tornAt >= 0 && repair {
		if err := os.Truncate(path, tornAt); err != nil {
			return nil, 0, err
		}
	}
	if sess.UpdatedAt.IsZero() {
		sess.UpdatedAt = sess.CreatedAt
	}
	return sess, seq + 1, nil
}

func writeIndex(dir string, sess *Session, nextSeq int64) error {
	idx := indexFile{
		Version:   FormatVersion,
		ID:        sess.ID,
		Title:     sess.Title,
		CreatedAt: sess.CreatedAt,
		UpdatedAt: sess.UpdatedAt,
		Messages:  len(sess.Messages),
		NextSeq:   nextSeq,
	}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(indexPath(dir, sess.ID), data, 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
