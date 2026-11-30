package updater

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// Options configures a single upgrade run.
type Options struct {
	// CurrentVersion is the running build's version (main.Version).
	CurrentVersion string
	// ConfigDir is ~/.opentmd, used for staged/deferred upgrades.
	ConfigDir string
	// Exe overrides the executable path. Defaults to os.Executable().
	Exe string
	// Force re-installs even when the running version is not older.
	Force bool
	// Defer stages the download instead of applying it now.
	Defer bool
	// Progress receives human-readable progress lines. May be nil.
	Progress func(string)
	// Compile-time target override, mainly for tests.
	Target string
}

// Run performs the upgrade and returns the result.
//
// Ordering is deliberate: nothing touches the live binary until the checksum
// has been verified. Only after that do we either swap in place or stage the
// download for the next start.
func Run(ctx context.Context, c *Client, opts Options) (*Result, error) {
	progress := opts.Progress
	if progress == nil {
		progress = func(string) {}
	}

	target := opts.Target
	if target == "" {
		target = Target()
	}

	progress("fetching manifest")
	m, err := c.FetchManifest(ctx)
	if err != nil {
		return nil, err
	}
	progress("latest version: " + m.Version)

	entry, err := m.LookupTarget(target)
	if err != nil {
		return nil, err
	}

	if !opts.Force && !IsNewer(opts.CurrentVersion, m.Version) {
		return &Result{From: opts.CurrentVersion, Version: NormalizeVersion(opts.CurrentVersion)}, ErrAlreadyLatest
	}

	exe, err := resolveExe(opts.Exe)
	if err != nil {
		return nil, err
	}

	asset := AssetName(target)
	url := c.Endpoints.AssetURL("v"+NormalizeVersion(m.Version), asset)

	// Download next to the executable for atomic renames; staged upgrades go
	// to the config dir instead since the target may be read-only.
	var workDir string
	if opts.Defer {
		workDir = StagedDir(opts.ConfigDir)
	} else {
		workDir = filepath.Dir(exe)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil, fmt.Errorf("create work dir: %w", err)
	}

	download := filepath.Join(workDir, "."+binaryName+".download")
	progress("downloading " + asset)
	if err := c.Download(ctx, url, download, entry.Size); err != nil {
		return nil, err
	}
	defer func() {
		// Best effort cleanup of the raw download; on success it has been
		// renamed/extracted away already.
		_ = os.Remove(download)
	}()

	progress("verifying sha256")
	if err := VerifyChecksum(download, entry.SHA256); err != nil {
		return nil, err
	}

	// Unpack archives into a real binary.
	binary := download
	if isGzip(download) {
		binary = filepath.Join(workDir, "."+binaryName+".extracted"+exeSuffix())
		if err := extractBinary(download, binary); err != nil {
			return nil, err
		}
		defer func() { _ = os.Remove(binary) }()
	}
	if err := os.Chmod(binary, 0o755); err != nil {
		return nil, fmt.Errorf("chmod new binary: %w", err)
	}

	res := &Result{From: opts.CurrentVersion, Version: m.Version, Exe: exe}

	if opts.Defer {
		if err := stageBinary(opts.ConfigDir, binary, m.Version); err != nil {
			return nil, err
		}
		res.Deferred = true
		return res, nil
	}

	progress("replacing " + exe)
	// Keep the incoming file in the executable's directory for an atomic rename.
	if filepath.Dir(binary) != filepath.Dir(exe) {
		incoming := exe + rollingSuffix
		if err := copyFile(binary, incoming); err != nil {
			return nil, err
		}
		binary = incoming
	}

	backup, swapErr := SwapBinary(exe, binary)
	if swapErr != nil {
		if !IsLockedError(swapErr) {
			return nil, swapErr
		}
		// Executable is locked: fall back to a deferred upgrade.
		progress("executable is locked, staging for next start")
		if err := stageBinary(opts.ConfigDir, binary, m.Version); err != nil {
			return nil, err
		}
		res.Deferred = true
		return res, nil
	}
	res.Backup = backup
	return res, nil
}

// RollbackToPrevious restores exe+".bak".
func RollbackToPrevious(exe string) (string, error) {
	resolved, err := resolveExe(exe)
	if err != nil {
		return "", err
	}
	return Rollback(resolved)
}

func resolveExe(exe string) (string, error) {
	if exe == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("locate executable: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			return resolved, nil
		}
		return exe, nil
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", exe, err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}

func exeSuffix() string {
	if isWindows() {
		return ".exe"
	}
	return ""
}

func isGzip(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var magic [2]byte
	if _, err := f.Read(magic[:]); err != nil {
		return false
	}
	return magic[0] == 0x1f && magic[1] == 0x8b
}

// stageBinary copies the verified binary into the staged dir and records it
// for the next start. The recorded digest is that of the staged file itself:
// for archive assets the manifest digest covers the archive, not the binary.
func stageBinary(configDir, binary, version string) error {
	staged := filepath.Join(StagedDir(configDir), binaryName+exeSuffix())
	if err := copyFile(binary, staged); err != nil {
		return err
	}
	sum, err := fileSHA256(staged)
	if err != nil {
		return err
	}
	info, err := os.Stat(staged)
	if err != nil {
		return fmt.Errorf("stat staged binary: %w", err)
	}
	return Stage(configDir, PendingUpgrade{
		Version: version,
		Staged:  staged,
		SHA256:  sum,
		Size:    info.Size(),
	})
}
