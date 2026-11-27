package agent

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
)

const (
	stepsPerEditedFile = 3
	stepHardCap        = 100
)

// stepBudget is the per-turn round cap. It starts at the configured base and
// grows with the number of distinct files edited, so productive multi-file
// work isn't cut off while read-only loops stay bounded.
// base 0 (and OPENTMD_TURN_MAX_ROUNDS=0) means unbounded.
type stepBudget struct {
	base   int
	fixed  *int
	edited map[string]struct{}
}

func newStepBudget(base int) *stepBudget {
	if base < 0 {
		base = 0
	}
	b := &stepBudget{base: base, edited: map[string]struct{}{}}
	if v, err := strconv.Atoi(os.Getenv("OPENTMD_TURN_MAX_ROUNDS")); err == nil && v >= 0 {
		b.fixed = &v
	}
	return b
}

func (b *stepBudget) noteEdit(tool, args string) {
	if !stateChangingTools[tool] {
		return
	}
	for _, path := range editPaths(tool, args) {
		if path != "" {
			b.edited[path] = struct{}{}
		}
	}
}

func editPaths(tool, args string) []string {
	if tool == "apply_patch" {
		var a struct {
			Patch string `json:"patch"`
		}
		if json.Unmarshal([]byte(args), &a) != nil || a.Patch == "" {
			return nil
		}
		return pathsFromUnifiedDiff(a.Patch)
	}
	var a struct {
		Path string `json:"path"`
	}
	if json.Unmarshal([]byte(args), &a) != nil || a.Path == "" {
		return nil
	}
	return []string{a.Path}
}

// pathsFromUnifiedDiff collects file paths from +++ / diff --git lines.
func pathsFromUnifiedDiff(patch string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || p == "/dev/null" {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			p := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
			if strings.HasPrefix(p, "b/") {
				p = strings.TrimPrefix(p, "b/")
			}
			// Drop optional timestamp tab suffix: "path\t2024-01-01 ..."
			if i := strings.IndexByte(p, '\t'); i >= 0 {
				p = p[:i]
			}
			add(p)
		case strings.HasPrefix(line, "diff --git "):
			fields := strings.Fields(line)
			if len(fields) >= 4 {
				p := fields[3]
				if strings.HasPrefix(p, "b/") {
					p = strings.TrimPrefix(p, "b/")
				}
				add(p)
			}
		}
	}
	return out
}

// limit returns the current round cap; 0 means unbounded.
func (b *stepBudget) limit() int {
	if b.fixed != nil {
		return *b.fixed
	}
	if b.base == 0 {
		return 0
	}
	n := b.base + stepsPerEditedFile*len(b.edited)
	if ceiling := max(b.base, stepHardCap); n > ceiling {
		n = ceiling
	}
	return n
}

func (b *stepBudget) exhausted(round int) bool {
	l := b.limit()
	return l > 0 && round >= l
}
