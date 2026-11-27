package tool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

// Oversized tool output is spilled to disk and replaced by a head+tail preview
// plus a fetch_output hint, so a single noisy command cannot flood the context.
const (
	artifactThreshold = 50 * 1024
	previewHead       = 32 * 1024
	previewTail       = 12 * 1024
	maxArtifactBytes  = 4 * 1024 * 1024
	fetchMaxLimit     = 64 * 1024
)

var artifactIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

func artifactDir() string { return filepath.Join(os.TempDir(), "opentmd-artifacts") }

func artifactID(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// selfBounded tools paginate or cap their own output; truncating would break line numbers.
func selfBounded(name string) bool {
	switch name {
	case "read_file", "fetch_output", "read_symbol":
		return true
	}
	return false
}

func spillOutput(name, result string) string {
	if selfBounded(name) || len(result) <= artifactThreshold {
		return result
	}
	headEnd := charBoundary(result, previewHead)
	tailStart := charBoundary(result, len(result)-previewTail)
	head, tail := result[:headEnd], result[tailStart:]
	if len(result) > maxArtifactBytes {
		return head + "\n[… output too large to store (" + fmt.Sprint(len(result)) + " bytes); re-run with narrower output …]\n" + tail
	}
	id := artifactID([]byte(result))
	dir := artifactDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return head + "\n[… output truncated …]\n" + tail
	}
	path := filepath.Join(dir, id)
	if _, err := os.Stat(path); err != nil {
		tmp := path + ".tmp"
		if os.WriteFile(tmp, []byte(result), 0o600) != nil || os.Rename(tmp, path) != nil {
			return head + "\n[… output truncated …]\n" + tail
		}
	}
	return fmt.Sprintf("%s\n[opentmd: output truncated; full output saved as artifact %s. Read the missing middle with fetch_output(artifact_id=%q, offset=%d, limit=%d).]\n%s",
		head, id, id, headEnd, fetchMaxLimit, tail)
}

// charBoundary moves n to the nearest rune start at or before it.
func charBoundary(s string, n int) int {
	if n <= 0 {
		return 0
	}
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func fetchOutputDef() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "fetch_output",
		Description: "Read a page of a truncated tool output saved as an artifact.",
		Parameters: objParam(map[string]any{
			"artifact_id": strParam("Artifact id from the truncation notice"),
			"offset":      intParam("Byte offset (default 0)"),
			"limit":       intParam("Max bytes (default and max 65536)"),
		}, "artifact_id"),
	}
}

type fetchOutputArgs struct {
	ArtifactID string `json:"artifact_id"`
	Offset     int    `json:"offset"`
	Limit      int    `json:"limit"`
}

func fetchOutput(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[fetchOutputArgs](args, "fetch_output")
	if err != nil {
		return "", err
	}
	if !artifactIDRe.MatchString(a.ArtifactID) {
		return "", fmt.Errorf("invalid artifact_id")
	}
	data, err := os.ReadFile(filepath.Join(artifactDir(), a.ArtifactID))
	if err != nil {
		return "", fmt.Errorf("artifact %s is no longer available; re-run the original command", a.ArtifactID)
	}
	s := string(data)
	if a.Offset < 0 || a.Offset > len(s) {
		return "", fmt.Errorf("offset out of range (0-%d)", len(s))
	}
	if a.Limit <= 0 || a.Limit > fetchMaxLimit {
		a.Limit = fetchMaxLimit
	}
	start := charBoundary(s, a.Offset)
	end := charBoundary(s, start+a.Limit)
	if end == start && start < len(s) {
		end = len(s)
	}
	body := s[start:end]
	if end >= len(s) {
		return fmt.Sprintf("%s\n\n[showing bytes %d–%d of %d (end)]", body, start, end, len(s)), nil
	}
	return fmt.Sprintf("%s\n\n[showing bytes %d–%d of %d; call fetch_output(artifact_id=%q, offset=%d) for more]", body, start, end, len(s), a.ArtifactID, end), nil
}
