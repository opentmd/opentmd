package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// bakSuffix holds the previous binary for `opentmd rollback`.
	bakSuffix = ".bak"
	// rollingSuffix is the intermediate slot used by the 3-step swap.
	rollingSuffix = ".rolling"
	// MaxApplyAttempts is the circuit breaker for deferred upgrades: after this
	// many consecutive failures to launch the staged binary it is discarded, so
	// a broken build cannot turn into a boot loop.
	MaxApplyAttempts = 3
)

// Result is the outcome of an immediate upgrade.
type Result struct {
	From     string // version before, may be "dev"
	Version  string // version now installed
	Exe      string // replaced executable path
	Backup   string // path of the retained previous binary
	Deferred bool   // true when applied on next start instead of immediately
}

// VerifyChecksum compares the file at path against a hex sha256 digest.
func VerifyChecksum(path, want string) error {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return fmt.Errorf("empty checksum")
	}

	got, err := fileSHA256(path)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", filepath.Base(path), got, want)
	}
	return nil
}

// fileSHA256 returns the lowercase hex sha256 digest of the file at path.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SwapBinary atomically replaces exe with incoming using a 3-step rename that
// keeps the previous binary as exe+".bak":
//
//  1. exe  → exe.bak
//  2. incoming → exe
//  3. (best effort) drop the stale rolling slot
//
// Steps 1 and 2 are the critical path; a failure after step 1 restores the
// original so the install is never left without a working binary.
func SwapBinary(exe, incoming string) (backup string, err error) {
	backup = exe + bakSuffix
	rolling := exe + rollingSuffix

	// Clear a staging leftover from an interrupted run.
	if _, statErr := os.Stat(rolling); statErr == nil {
		_ = os.Remove(rolling)
	}

	if _, statErr := os.Stat(exe); statErr != nil {
		return "", fmt.Errorf("locate executable: %w", statErr)
	}

	if err := os.Rename(exe, backup); err != nil {
		// A previous .bak may be locked (Windows). Try to replace it once.
		if rmErr := os.Remove(backup); rmErr == nil {
			err = os.Rename(exe, backup)
		}
		if err != nil {
			return "", fmt.Errorf("back up current binary: %w", err)
		}
	}

	if err := os.Rename(incoming, exe); err != nil {
		// Restore the original binary — the install must stay usable.
		if restoreErr := os.Rename(backup, exe); restoreErr != nil {
			return backup, fmt.Errorf("install new binary: %w (and restoring backup failed: %v)", err, restoreErr)
		}
		return "", fmt.Errorf("install new binary: %w", err)
	}

	_ = os.Chmod(exe, 0o755)
	return backup, nil
}

// Rollback swaps exe with its .bak, so upgrade and rollback can be toggled.
func Rollback(exe string) (string, error) {
	backup := exe + bakSuffix
	if _, err := os.Stat(backup); err != nil {
		return "", fmt.Errorf("no backup available at %s", backup)
	}
	rolling := exe + rollingSuffix
	if err := os.Rename(exe, rolling); err != nil {
		return "", fmt.Errorf("stage current binary: %w", err)
	}
	if err := os.Rename(backup, exe); err != nil {
		_ = os.Rename(rolling, exe)
		return "", fmt.Errorf("restore backup: %w", err)
	}
	if err := os.Rename(rolling, backup); err != nil {
		// Non-fatal: the rollback already succeeded, the slot will be cleaned later.
		_ = os.Remove(rolling)
	}
	_ = os.Chmod(exe, 0o755)
	return exe, nil
}

// ErrAlreadyLatest signals that the running version is not older than the manifest.
var ErrAlreadyLatest = errors.New("already latest")

// Plan decides whether an upgrade is needed.
func Plan(current string, m *Manifest) (BinaryEntry, bool, error) {
	entry, err := m.Lookup()
	if err != nil {
		return BinaryEntry{}, false, err
	}
	if !IsNewer(current, m.Version) {
		return entry, false, nil
	}
	return entry, true, nil
}
