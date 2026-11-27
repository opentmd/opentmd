// Package version is the single runtime source of truth for OpenTMD's
// product version and build metadata (enterprise SemVer policy).
//
// Release scripts read the repo-root VERSION file; builds inject the same
// value via -ldflags into Version/Commit/Date. Callers must not hardcode
// version strings elsewhere.
package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Build-time variables. Overridden by:
//
//	-X github.com/opentmd/opentmd-cli/internal/version.Version=...
//	-X github.com/opentmd/opentmd-cli/internal/version.Commit=...
//	-X github.com/opentmd/opentmd-cli/internal/version.Date=...
//	-X github.com/opentmd/opentmd-cli/internal/version.Channel=...
var (
	// Version is the SemVer product version without a leading "v"
	// (e.g. "0.1.0", "0.2.0-beta.1"). Default "dev" for local builds.
	Version = "dev"
	// Commit is the short git SHA when available.
	Commit = ""
	// Date is the build UTC timestamp (RFC3339 or YYYY-MM-DD).
	Date = ""
	// Channel is the release train: stable | beta | nightly | dev.
	Channel = "dev"
)

// Channels recognized by upgrade and release tooling.
const (
	ChannelStable  = "stable"
	ChannelBeta    = "beta"
	ChannelNightly = "nightly"
	ChannelDev     = "dev"
)

// Info is a snapshot of version metadata for display and APIs.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
	Channel string `json:"channel"`
}

// Current returns the process build info.
func Current() Info {
	ch := strings.TrimSpace(Channel)
	if ch == "" {
		ch = InferChannel(Version)
	}
	return Info{
		Version: strings.TrimSpace(Version),
		Commit:  strings.TrimSpace(Commit),
		Date:    strings.TrimSpace(Date),
		Channel: ch,
	}
}

// String returns a human-readable version line for --version / UI.
func String() string {
	info := Current()
	s := info.Version
	if info.Commit != "" {
		s += "+" + short(info.Commit)
	}
	if info.Date != "" {
		s += " (" + info.Date + ")"
	}
	if info.Channel != "" && info.Channel != ChannelStable && info.Version != "dev" {
		s += " [" + info.Channel + "]"
	}
	return s
}

func short(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

// Normalize strips a leading "v" and surrounding space.
func Normalize(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// InferChannel derives a channel from a SemVer string.
func InferChannel(v string) string {
	v = Normalize(v)
	if v == "" || v == "dev" {
		return ChannelDev
	}
	lower := strings.ToLower(v)
	switch {
	case strings.Contains(lower, "nightly"):
		return ChannelNightly
	case strings.Contains(lower, "beta"),
		strings.Contains(lower, "rc"),
		strings.Contains(lower, "alpha"),
		strings.Contains(lower, "pre"):
		return ChannelBeta
	default:
		return ChannelStable
	}
}

// IsPrerelease reports whether v has a SemVer pre-release suffix.
func IsPrerelease(v string) bool {
	v = Normalize(v)
	i := strings.IndexByte(v, '-')
	return i >= 0 && i < len(v)-1
}

// SemVer is a parsed major.minor.patch with optional pre-release label.
type SemVer struct {
	Major, Minor, Patch int
	Pre                 string // without leading '-'
	Raw                 string
	OK                  bool
}

// ParseSemVer parses a SemVer-ish string (optional leading v, optional -pre / +build).
func ParseSemVer(v string) SemVer {
	raw := Normalize(v)
	out := SemVer{Raw: raw}
	if raw == "" || raw == "dev" {
		return out
	}
	core := raw
	if i := strings.IndexByte(core, '+'); i >= 0 {
		core = core[:i]
	}
	if i := strings.IndexByte(core, '-'); i >= 0 {
		out.Pre = core[i+1:]
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return out
	}
	nums := [3]int{}
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return out
		}
		nums[i] = n
	}
	out.Major, out.Minor, out.Patch = nums[0], nums[1], nums[2]
	out.OK = true
	return out
}

// Compare returns -1 if a<b, 0 if a==b, 1 if a>b (SemVer precedence).
// Non-parseable versions compare as older than parseable ones; two
// non-parseable equal strings compare equal.
func Compare(a, b string) int {
	sa, sb := ParseSemVer(a), ParseSemVer(b)
	if !sa.OK && !sb.OK {
		return strings.Compare(Normalize(a), Normalize(b))
	}
	if !sa.OK {
		return -1
	}
	if !sb.OK {
		return 1
	}
	if sa.Major != sb.Major {
		return cmpInt(sa.Major, sb.Major)
	}
	if sa.Minor != sb.Minor {
		return cmpInt(sa.Minor, sb.Minor)
	}
	if sa.Patch != sb.Patch {
		return cmpInt(sa.Patch, sb.Patch)
	}
	// Pre-release is older than release: 1.0.0-beta < 1.0.0
	switch {
	case sa.Pre == "" && sb.Pre == "":
		return 0
	case sa.Pre == "":
		return 1
	case sb.Pre == "":
		return -1
	default:
		return strings.Compare(sa.Pre, sb.Pre)
	}
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// Newer reports whether latest is a higher SemVer than current.
func Newer(current, latest string) bool {
	return Compare(current, latest) < 0
}

// Compatible reports whether running is within the supported window of
// target for enterprise N-1 minor compatibility (same major, minor diff <= 1).
func Compatible(running, target string) bool {
	a, b := ParseSemVer(running), ParseSemVer(target)
	if !a.OK || !b.OK {
		return false
	}
	if a.Major != b.Major {
		return false
	}
	d := a.Minor - b.Minor
	if d < 0 {
		d = -d
	}
	return d <= 1
}

// Tag returns the git/GitHub tag form (leading v).
func Tag(v string) string {
	v = Normalize(v)
	if v == "" || v == "dev" {
		return v
	}
	return "v" + v
}

// FormatBuild summarizes ldflag-friendly metadata for scripts.
func FormatBuild() string {
	info := Current()
	return fmt.Sprintf("version=%s commit=%s date=%s channel=%s",
		info.Version, info.Commit, info.Date, info.Channel)
}
