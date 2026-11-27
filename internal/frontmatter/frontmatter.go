// Package frontmatter parses the small YAML-like header used by skill, agent
// and rule markdown files. It is intentionally not a full YAML parser: it
// supports "key: value", inline lists ("[a, b]" or "a, b") and block lists
// ("key:" followed by "- item" lines).
package frontmatter

import (
	"path/filepath"
	"strings"
)

// Meta holds the parsed header. Keys are lower-cased.
type Meta map[string][]string

// Parse splits raw into its frontmatter and body. Files without a leading
// "---" line return an empty Meta and the whole (trimmed) text as body.
func Parse(raw string) (Meta, string) {
	meta := Meta{}
	text := strings.TrimPrefix(raw, "\ufeff")
	if !strings.HasPrefix(text, "---") {
		return meta, strings.TrimSpace(text)
	}
	rest := strings.TrimPrefix(text, "---")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return meta, strings.TrimSpace(text)
	}
	header := rest[:end]
	body := rest[end+len("\n---"):]
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		body = body[i+1:]
	} else {
		body = ""
	}

	lastKey := ""
	for _, line := range strings.Split(header, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && lastKey != "" {
			if v := unquote(strings.TrimSpace(trimmed[2:])); v != "" {
				meta[lastKey] = append(meta[lastKey], v)
			}
			continue
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		lastKey = key
		meta[key] = splitList(strings.TrimSpace(val))
	}
	return meta, strings.TrimSpace(body)
}

// String returns the first value of key joined back for scalar fields.
func (m Meta) String(key string) string {
	vals := m[strings.ToLower(key)]
	if len(vals) == 0 {
		return ""
	}
	return strings.Join(vals, ", ")
}

// List returns all values of key.
func (m Meta) List(key string) []string {
	return m[strings.ToLower(key)]
}

// Bool reports whether key is set to a truthy value.
func (m Meta) Bool(key string) bool {
	switch strings.ToLower(m.String(key)) {
	case "true", "yes", "1", "on":
		return true
	}
	return false
}

func splitList(val string) []string {
	if val == "" {
		return nil
	}
	if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
		val = strings.TrimSuffix(strings.TrimPrefix(val, "["), "]")
	} else if !strings.Contains(val, ",") || strings.HasPrefix(val, "\"") || strings.HasPrefix(val, "'") {
		if v := unquote(val); v != "" {
			return []string{v}
		}
		return nil
	}
	var out []string
	for _, part := range strings.Split(val, ",") {
		if v := unquote(strings.TrimSpace(part)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// DirChain returns workDir and its ancestors ordered from the filesystem root
// down to workDir, so later (deeper) directories can override earlier ones.
func DirChain(workDir string) []string {
	var chain []string
	for dir := workDir; ; dir = filepath.Dir(dir) {
		chain = append(chain, dir)
		if filepath.Dir(dir) == dir {
			break
		}
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}
