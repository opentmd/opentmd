package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// PendingUpgrade is the on-disk record of a staged upgrade waiting to be
// applied on next start (used when the executable is locked, e.g. on Windows).
type PendingUpgrade struct {
	Version   string `json:"version"`
	Staged    string `json:"staged_path"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
	Attempts  int    `json:"attempts"`
}

// StagedDir returns the directory holding deferred downloads.
func StagedDir(configDir string) string {
	return filepath.Join(configDir, "staged")
}

func pendingPath(configDir string) string {
	return filepath.Join(StagedDir(configDir), "pending.json")
}

// Stage records a downloaded binary for application on the next start.
func Stage(configDir string, p PendingUpgrade) error {
	dir := StagedDir(configDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create staged dir: %w", err)
	}
	p.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	return WritePending(configDir, p)
}

// WritePending serialises a pending record.
func WritePending(configDir string, p PendingUpgrade) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("encode pending upgrade: %w", err)
	}
	dir := StagedDir(configDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create staged dir: %w", err)
	}
	tmp := pendingPath(configDir) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write pending upgrade: %w", err)
	}
	if err := os.Rename(tmp, pendingPath(configDir)); err != nil {
		return fmt.Errorf("commit pending upgrade: %w", err)
	}
	return nil
}

// ReadPending loads the staged record, returning os.ErrNotExist when absent.
func ReadPending(configDir string) (*PendingUpgrade, error) {
	data, err := os.ReadFile(pendingPath(configDir))
	if err != nil {
		return nil, err
	}
	var p PendingUpgrade
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse pending upgrade: %w", err)
	}
	return &p, nil
}

// ClearPending removes the staged record and its downloaded binary.
func ClearPending(configDir string) {
	p, err := ReadPending(configDir)
	if err == nil && p.Staged != "" {
		_ = os.Remove(p.Staged)
	}
	_ = os.Remove(pendingPath(configDir))
}

// ApplyPending installs a previously staged binary, if any.
//
// It returns (nil, nil) when nothing is staged. The attempt counter is bumped
// before the swap so that a crash during install counts against the budget;
// MaxApplyAttempts consecutive failures discard the staged file to avoid a
// boot loop.
func ApplyPending(configDir string) (*PendingUpgrade, error) {
	p, err := ReadPending(configDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	if p.Attempts >= MaxApplyAttempts {
		ClearPending(configDir)
		return nil, fmt.Errorf("discarded staged upgrade to %s after %d failed attempts", p.Version, p.Attempts)
	}

	if _, err := os.Stat(p.Staged); err != nil {
		// Download vanished (cleaned by user or antivirus).
		ClearPending(configDir)
		return nil, nil
	}
	if err := VerifyChecksum(p.Staged, p.SHA256); err != nil {
		ClearPending(configDir)
		return nil, err
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate executable: %w", err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return nil, fmt.Errorf("resolve executable: %w", err)
	}

	p.Attempts++
	if err := WritePending(configDir, *p); err != nil {
		return nil, err
	}

	// Stage the binary next to the executable: rename must be atomic.
	incoming := exe + rollingSuffix
	if err := copyFile(p.Staged, incoming); err != nil {
		return nil, err
	}
	if _, err := SwapBinary(exe, incoming); err != nil {
		return nil, err
	}

	// Swap succeeded; the staged copy is no longer needed.
	ClearPending(configDir)
	return p, nil
}

// IsLockedError reports whether err looks like "text file busy" / sharing
// violation, i.e. the running binary cannot be replaced in place.
func IsLockedError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, needle := range []string{
		"text file busy",
		"being used by another process",
		"access is denied",
		"operation not permitted",
	} {
		if containsFold(msg, needle) {
			return true
		}
	}
	return false
}

func containsFold(s, sub string) bool {
	return len(sub) <= len(s) && indexFold(s, sub) >= 0
}

func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			if lower(s[i+j]) != lower(sub[j]) {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func lower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", src, err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		return fmt.Errorf("write %s: %w", dst, err)
	}
	return nil
}
