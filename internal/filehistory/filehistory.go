package filehistory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/config"
)

const maxVersionsPerFile = 50

type fileVersions struct {
	next    uint32
	backups []string
}

// backupRef is one pre-change snapshot taken inside a turn. When created is
// true the file did not exist before the turn and undoing removes it.
type backupRef struct {
	path    string
	name    string
	created bool
}

// turnRecord groups the snapshots taken during one conversation turn.
// conversationTurn is the zero-based index of the user turn this record
// belongs to, which lets /rewind align file restores with session rewind.
type turnRecord struct {
	conversationTurn int
	backups          []backupRef
}

// Session tracks per-turn file backups for /undo and /rewind.
type Session struct {
	sessionID string
	backupDir string
	files     map[string]*fileVersions
	turns     []turnRecord
}

func NewSession(sessionID string) (*Session, error) {
	root, err := config.Dir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "file-history", sessionID)
	return &Session{
		sessionID: sessionID,
		backupDir: dir,
		files:     map[string]*fileVersions{},
	}, nil
}

// BeginTurn starts a new file-history record for the conversation turn at
// index conversationTurn (the number of real user turns before this one).
func (s *Session) BeginTurn(conversationTurn int) {
	s.turns = append(s.turns, turnRecord{conversationTurn: conversationTurn})
}

func (s *Session) currentTurn() *turnRecord {
	if len(s.turns) == 0 {
		s.turns = append(s.turns, turnRecord{conversationTurn: 0})
	}
	return &s.turns[len(s.turns)-1]
}

// Reset drops every turn record and backup bundle. It is used after
// compaction or when the conversation is replaced, because the stored turn
// indices no longer correspond to the surviving messages.
func (s *Session) Reset() error {
	s.files = map[string]*fileVersions{}
	s.turns = nil
	return os.RemoveAll(s.backupDir)
}

func (s *Session) Backup(path string) error {
	rec := s.currentTurn()

	if _, err := os.Stat(path); os.IsNotExist(err) {
		rec.backups = append(rec.backups, backupRef{path: path, created: true})
		return nil
	} else if err != nil {
		return err
	}

	if err := os.MkdirAll(s.backupDir, 0o755); err != nil {
		return err
	}
	fv := s.files[path]
	if fv == nil {
		fv = &fileVersions{next: 1}
		s.files[path] = fv
	}
	name := backupName(path, fv.next)
	dest := filepath.Join(s.backupDir, name)
	if err := copyFile(path, dest); err != nil {
		return err
	}
	fv.backups = append(fv.backups, name)
	fv.next++
	for len(fv.backups) > maxVersionsPerFile {
		old := filepath.Join(s.backupDir, fv.backups[0])
		_ = os.Remove(old)
		fv.backups = fv.backups[1:]
	}
	rec.backups = append(rec.backups, backupRef{path: path, name: name})
	return nil
}

// UndoLastTurn restores the most recent turn that changed files. Turns with no
// file changes are skipped, so /undo keeps working after read-only turns.
func (s *Session) UndoLastTurn() ([]string, error) {
	for i := len(s.turns) - 1; i >= 0; i-- {
		if len(s.turns[i].backups) == 0 {
			continue
		}
		return s.undoRecord(&s.turns[i])
	}
	return nil, fmt.Errorf("no file changes to undo")
}

// UndoTurnsFrom restores every recorded change belonging to conversation turn
// `cut` or later. It is used by /rewind before the conversation is truncated.
func (s *Session) UndoTurnsFrom(cut int) ([]string, error) {
	first := len(s.turns)
	for i, rec := range s.turns {
		if rec.conversationTurn >= cut {
			first = i
			break
		}
	}
	if first == len(s.turns) {
		return nil, nil
	}

	var restored []string
	for i := len(s.turns) - 1; i >= first; i-- {
		paths, err := s.undoRecord(&s.turns[i])
		for _, p := range paths {
			restored = appendUnique(restored, p)
		}
		if err != nil {
			s.turns = s.turns[:i+1]
			return restored, err
		}
	}
	s.turns = s.turns[:first]
	return restored, nil
}

// undoRecord restores the pre-turn state for every path touched in rec.
func (s *Session) undoRecord(rec *turnRecord) ([]string, error) {
	if len(rec.backups) == 0 {
		return nil, nil
	}

	// The first snapshot per path is the state at the start of the turn.
	earliest := map[string]backupRef{}
	var order []string
	names := map[string]struct{}{}
	for _, ref := range rec.backups {
		if _, ok := earliest[ref.path]; !ok {
			earliest[ref.path] = ref
			order = append(order, ref.path)
		}
		if ref.name != "" {
			names[ref.name] = struct{}{}
		}
	}

	var restored []string
	for _, path := range order {
		ref := earliest[path]
		if ref.created {
			if err := removeIfExists(path); err != nil {
				return restored, fmt.Errorf("remove created file %s: %w", path, err)
			}
		} else {
			src := filepath.Join(s.backupDir, ref.name)
			if err := copyFile(src, path); err != nil {
				return restored, fmt.Errorf("restore %s: %w", path, err)
			}
		}
		restored = append(restored, path)
	}

	for _, fv := range s.files {
		kept := fv.backups[:0]
		for _, name := range fv.backups {
			if _, drop := names[name]; drop {
				_ = os.Remove(filepath.Join(s.backupDir, name))
				continue
			}
			kept = append(kept, name)
		}
		fv.backups = kept
	}
	rec.backups = nil
	return restored, nil
}

func backupName(path string, version uint32) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:8]) + fmt.Sprintf("@v%d", version)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func appendUnique(list []string, item string) []string {
	for _, v := range list {
		if v == item {
			return list
		}
	}
	return append(list, item)
}

// LastTurnFiles lists the paths changed by the most recent turn that had file
// activity.
func (s *Session) LastTurnFiles() []string {
	for i := len(s.turns) - 1; i >= 0; i-- {
		if len(s.turns[i].backups) == 0 {
			continue
		}
		var out []string
		for _, ref := range s.turns[i].backups {
			out = appendUnique(out, ref.path)
		}
		return out
	}
	return nil
}

func RelDisplay(workDir, path string) string {
	if rel, err := filepath.Rel(workDir, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}
