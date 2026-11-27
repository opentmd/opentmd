// Package updater implements self-upgrade for the opentmd binary.
//
// The flow mirrors the design recorded in docs/atomcode/70-engineering-build-release.md:
//
//	manifest (latest.json) → download to same dir → sha256 verify → 3-step rename swap
//
// Safety rules:
//   - The live binary is only touched after the checksum matches.
//   - Temporary files live next to the executable so the final rename is atomic
//     (same filesystem).
//   - The previous binary is kept as "<exe>.bak" so `opentmd rollback` can revert.
//   - When the executable is locked (typical on Windows) the upgrade is deferred:
//     the new binary is staged under ~/.opentmd/staged/ and applied on next start.
package updater

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
)

// BinaryEntry describes one downloadable artifact in the release manifest.
type BinaryEntry struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is the content of latest.json published alongside every release.
type Manifest struct {
	Version    string                 `json:"version"`
	ReleasedAt string                 `json:"released_at,omitempty"`
	Binaries   map[string]BinaryEntry `json:"binaries"`
}

// Target returns the "<goos>_<goarch>" key used for this build.
func Target() string {
	return runtime.GOOS + "_" + runtime.GOARCH
}

// AssetName returns the release asset filename for a given target.
//
// Windows ships a bare .exe (as produced by release.yml / build.sh); every
// other platform ships a .tar.gz containing the "opentmd" binary.
func AssetName(target string) string {
	if strings.HasPrefix(target, "windows_") {
		return "opentmd_" + target + ".exe"
	}
	return "opentmd_" + target + ".tar.gz"
}

// Lookup returns the manifest entry for this platform.
func (m *Manifest) Lookup() (BinaryEntry, error) {
	return m.LookupTarget(Target())
}

// LookupTarget returns the manifest entry for an explicit "<goos>_<goarch>" key.
func (m *Manifest) LookupTarget(target string) (BinaryEntry, error) {
	if m == nil {
		return BinaryEntry{}, fmt.Errorf("empty manifest")
	}
	entry, ok := m.Binaries[target]
	if !ok {
		return BinaryEntry{}, fmt.Errorf("no binary published for %s (manifest has: %s)",
			target, strings.Join(m.Targets(), ", "))
	}
	if entry.SHA256 == "" {
		return BinaryEntry{}, fmt.Errorf("manifest entry for %s has no sha256", target)
	}
	return entry, nil
}

// Targets lists the platform keys present in the manifest, sorted for stable output.
func (m *Manifest) Targets() []string {
	if m == nil {
		return nil
	}
	out := make([]string, 0, len(m.Binaries))
	for k := range m.Binaries {
		out = append(out, k)
	}
	// tiny insertion sort keeps this dependency-free and stable
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// ParseManifest decodes and validates a latest.json payload.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if strings.TrimSpace(m.Version) == "" {
		return nil, fmt.Errorf("manifest has no version")
	}
	if len(m.Binaries) == 0 {
		return nil, fmt.Errorf("manifest lists no binaries")
	}
	m.Version = strings.TrimPrefix(strings.TrimSpace(m.Version), "v")
	return &m, nil
}

// NormalizeVersion strips a leading "v" so "v0.1.0" and "0.1.0" compare equal.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	return v
}

// IsNewer reports whether candidate is a strictly higher version than current
// using dotted numeric comparison. A current version of "dev" (the default for
// local builds) never counts as "already latest", so `upgrade` stays useful
// for source builds.
func IsNewer(current, candidate string) bool {
	cur := NormalizeVersion(current)
	cand := NormalizeVersion(candidate)
	if cand == "" {
		return false
	}
	if cur == "" || cur == "dev" {
		return true
	}
	if cur == cand {
		return false
	}
	return compareSemver(cur, cand) < 0
}

// compareSemver compares dotted numeric versions. Non-numeric segments are
// compared lexically, which is enough for the vX.Y.Z tags this project uses.
func compareSemver(a, b string) int {
	aParts := splitVersion(a)
	bParts := splitVersion(b)
	n := len(aParts)
	if len(bParts) > n {
		n = len(bParts)
	}
	for i := 0; i < n; i++ {
		var ap, bp string
		if i < len(aParts) {
			ap = aParts[i]
		}
		if i < len(bParts) {
			bp = bParts[i]
		}
		if ap == bp {
			continue
		}
		an, aErr := atoi(ap)
		bn, bErr := atoi(bp)
		if aErr == nil && bErr == nil {
			if an < bn {
				return -1
			}
			return 1
		}
		if ap < bp {
			return -1
		}
		return 1
	}
	return 0
}

func splitVersion(v string) []string {
	// drop pre-release / build metadata: "1.2.3-rc1" → "1.2.3"
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	return strings.Split(v, ".")
}

func atoi(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not a number")
		}
		n = n*10 + int(r-'0')
	}
	return n, nil
}
