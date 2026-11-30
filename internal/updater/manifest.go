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
// using SemVer precedence (see compareSemver). A current version of "dev" (the default for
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

// compareSemver orders versions by SemVer 2.0 precedence: dotted core
// segments compare numerically (missing segments count as 0, so "1.0" ==
// "1.0.0"), a pre-release sorts before its release ("1.0.0-beta.1" <
// "1.0.0"), and build metadata ("+...") is ignored. Non-numeric core segments
// fall back to lexical order.
func compareSemver(a, b string) int {
	aCore, aPre := splitVersion(a)
	bCore, bPre := splitVersion(b)
	n := len(aCore)
	if len(bCore) > n {
		n = len(bCore)
	}
	for i := 0; i < n; i++ {
		ap, bp := "0", "0"
		if i < len(aCore) {
			ap = aCore[i]
		}
		if i < len(bCore) {
			bp = bCore[i]
		}
		if c := compareIdent(ap, bp); c != 0 {
			return c
		}
	}
	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre == "":
		return 1
	case bPre == "":
		return -1
	}
	ai, bi := strings.Split(aPre, "."), strings.Split(bPre, ".")
	for i := 0; i < len(ai) && i < len(bi); i++ {
		if c := compareIdent(ai[i], bi[i]); c != 0 {
			return c
		}
	}
	return cmpInt(len(ai), len(bi))
}

// compareIdent compares one version identifier: numbers numerically, numbers
// before non-numbers, otherwise lexically.
func compareIdent(a, b string) int {
	if a == b {
		return 0
	}
	an, aErr := atoi(a)
	bn, bErr := atoi(b)
	switch {
	case aErr == nil && bErr == nil:
		return cmpInt(an, bn)
	case aErr == nil:
		return -1
	case bErr == nil:
		return 1
	case a < b:
		return -1
	default:
		return 1
	}
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// splitVersion separates the dotted core from the pre-release tag and drops
// build metadata: "1.2.3-rc.1+abc" → ["1","2","3"], "rc.1".
func splitVersion(v string) (core []string, pre string) {
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v, pre = v[:i], v[i+1:]
	}
	return strings.Split(v, "."), pre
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
