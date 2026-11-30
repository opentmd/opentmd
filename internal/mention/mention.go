// Package mention expands @path references in a user prompt into inline file
// or directory content.
//
// Only paths inside the workspace are expanded; sensitive paths (credentials,
// system files), binary files and anything unreadable are skipped and
// reported, never silently read. The prompt text itself is left untouched: the
// referenced content is appended in a <referenced_files> block.
package mention

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/opentmd/opentmd-cli/internal/pathutil"
	"github.com/opentmd/opentmd-cli/internal/permission"
)

const (
	maxFileBytes  = 64 << 10
	maxTotalBytes = 256 << 10
	maxDirEntries = 200
	maxMentions   = 20
)

var token = regexp.MustCompile(`(?:^|\s)@([^\s@]+)`)

// Result describes what Expand did.
type Result struct {
	Text     string   // prompt with the referenced content appended
	Included []string // workspace-relative paths that were expanded
	Skipped  []string // "path: reason" for tokens that looked like paths but were not expanded
}

// Expand resolves @mentions in text against workDir.
func Expand(workDir, text string) Result {
	res := Result{Text: text}
	if workDir == "" || !strings.Contains(text, "@") {
		return res
	}
	root, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		return res
	}
	seen := map[string]bool{}
	var blocks []string
	total := 0
	for _, m := range token.FindAllStringSubmatch(text, -1) {
		if len(seen) >= maxMentions {
			break
		}
		raw := strings.TrimRight(m[1], ".,;:!?)]}\"'`")
		if raw == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		abs, err := pathutil.Resolve(root, raw)
		if err != nil {
			if looksLikePath(raw) {
				res.Skipped = append(res.Skipped, raw+": 在工作区之外")
			}
			continue
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			continue // not an existing path: leave the token alone
		}
		if _, err := pathutil.Resolve(root, real); err != nil {
			res.Skipped = append(res.Skipped, raw+": 符号链接指向工作区之外")
			continue
		}
		if permission.IsSensitivePath(real) {
			res.Skipped = append(res.Skipped, raw+": 敏感路径")
			continue
		}
		info, err := os.Stat(real)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(root, real)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			rel = "./"
		}
		var block string
		if info.IsDir() {
			block, err = dirBlock(real, rel)
		} else {
			block, err = fileBlock(real, rel)
		}
		if err != nil {
			res.Skipped = append(res.Skipped, raw+": "+err.Error())
			continue
		}
		if total+len(block) > maxTotalBytes {
			res.Skipped = append(res.Skipped, raw+": 超出引用总量上限")
			continue
		}
		total += len(block)
		blocks = append(blocks, block)
		res.Included = append(res.Included, rel)
	}
	if len(blocks) > 0 {
		res.Text = text + "\n\n<referenced_files>\n" + strings.Join(blocks, "\n") + "\n</referenced_files>"
	}
	return res
}

// looksLikePath avoids reporting things like "@here" or "@Override" as skips.
func looksLikePath(s string) bool {
	return strings.ContainsAny(s, "/\\") || strings.HasPrefix(s, "..") || strings.HasPrefix(s, "~")
}

func fileBlock(abs, rel string) (string, error) {
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("无法读取")
	}
	probe := data
	if len(probe) > 8192 {
		probe = probe[:8192]
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		return "", fmt.Errorf("二进制文件")
	}
	note := ""
	if len(data) > maxFileBytes {
		data = data[:maxFileBytes]
		note = fmt.Sprintf(" truncated=\"%d bytes\"", maxFileBytes)
	}
	return fmt.Sprintf("<file path=%q%s>\n%s\n</file>", rel, note, strings.TrimRight(string(data), "\n")), nil
}

func dirBlock(abs, rel string) (string, error) {
	entries, err := os.ReadDir(abs)
	if err != nil {
		return "", fmt.Errorf("无法读取目录")
	}
	var names []string
	for _, e := range entries {
		if pathutil.ShouldSkipDir(e.Name()) {
			continue
		}
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	sort.Strings(names)
	note := ""
	if len(names) > maxDirEntries {
		names = names[:maxDirEntries]
		note = fmt.Sprintf(" truncated=\"%d entries\"", maxDirEntries)
	}
	return fmt.Sprintf("<directory path=%q%s>\n%s\n</directory>", rel, note, strings.Join(names, "\n")), nil
}
