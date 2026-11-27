package tool

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// maxRepairBytes bounds best-effort salvage; larger blobs are returned as-is.
const maxRepairBytes = 512 * 1024

var (
	fenceRe       = regexp.MustCompile("(?s)^```(?:json)?\\s*")
	windowsPathRe = regexp.MustCompile(`"([A-Za-z]:\\[^"]*)"`)
	fieldRe       = regexp.MustCompile(`"([A-Za-z_]\w*)"\s*:\s*(?:"((?:\\.|[^"\\])*)"|(-?\d+(?:\.\d+)?|true|false|null))`)
)

// RepairToolArgs normalizes malformed LLM tool-call JSON before execution.
func RepairToolArgs(toolName, args string) string {
	args = strings.TrimSpace(args)
	if args == "" {
		return args
	}
	if len(args) > maxRepairBytes {
		return args
	}
	pre := preEscapeWindowsPaths(args)
	if json.Valid([]byte(pre)) {
		return pre
	}
	repaired := repairJSON(pre)
	if json.Valid([]byte(repaired)) {
		return repaired
	}
	if toolName == "edit_file" {
		if v := extractEditFileArgs(pre); v != nil {
			if b, err := json.Marshal(v); err == nil {
				return string(b)
			}
		}
	}
	if v := extractJSONFields(pre); v != nil {
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return args
}

// repairJSON fixes common weak-model JSON defects in a single scan: code
// fences, trailing commas, single-quoted strings, unquoted keys, missing
// commas, invalid backslash escapes, raw control characters inside strings and
// truncated output (unterminated strings / unclosed containers).
func repairJSON(s string) string {
	s = strings.TrimSpace(s)
	s = fenceRe.ReplaceAllString(s, "")
	s = strings.TrimSuffix(strings.TrimSpace(s), "```")

	var out strings.Builder
	var stack []byte
	afterValue := false
	r := []rune(s)

	needComma := func() {
		if afterValue && len(stack) > 0 {
			out.WriteByte(',')
		}
	}
	trimTrailingComma := func() {
		cur := strings.TrimRight(out.String(), " \t\r\n")
		if strings.HasSuffix(cur, ",") {
			cur = strings.TrimSuffix(cur, ",")
			out.Reset()
			out.WriteString(cur)
		}
	}
	nextNonSpace := func(from int) rune {
		for ; from < len(r); from++ {
			if !isSpace(r[from]) {
				return r[from]
			}
		}
		return 0
	}

	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case isSpace(c):
			out.WriteRune(c)
			i++
		case c == '{' || c == '[':
			needComma()
			out.WriteRune(c)
			stack = append(stack, byte(c))
			afterValue = false
			i++
		case c == '}' || c == ']':
			trimTrailingComma()
			out.WriteRune(c)
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			afterValue = true
			i++
		case c == ',' || c == ':':
			out.WriteRune(c)
			afterValue = false
			i++
		case c == '"' || c == '\'':
			needComma()
			i = writeFixedString(&out, r, i)
			afterValue = true
		default:
			j := i
			for j < len(r) && !isSpace(r[j]) && !strings.ContainsRune(`,:{}[]"'`, r[j]) {
				j++
			}
			word := string(r[i:j])
			needComma()
			isKey := nextNonSpace(j) == ':' && len(stack) > 0 && stack[len(stack)-1] == '{'
			if isKey {
				out.WriteString(`"` + word + `"`)
			} else {
				out.WriteString(word)
			}
			afterValue = true
			i = j
		}
	}
	for len(stack) > 0 {
		trimTrailingComma()
		if stack[len(stack)-1] == '{' {
			out.WriteByte('}')
		} else {
			out.WriteByte(']')
		}
		stack = stack[:len(stack)-1]
	}
	return strings.TrimSpace(out.String())
}

func isSpace(c rune) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// writeFixedString copies the string starting at r[start] as a valid
// double-quoted JSON string and returns the index after it.
func writeFixedString(out *strings.Builder, r []rune, start int) int {
	quote := r[start]
	out.WriteByte('"')
	i := start + 1
	for i < len(r) {
		c := r[i]
		switch {
		case c == quote:
			out.WriteByte('"')
			return i + 1
		case c == '\\' && i+1 < len(r):
			n := r[i+1]
			switch n {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't', 'u':
				out.WriteRune(c)
				out.WriteRune(n)
			case '\'':
				out.WriteRune('\'')
			default:
				// Invalid escape such as \. or \( (regexes): keep the backslash literally.
				out.WriteString(`\\`)
				out.WriteRune(n)
			}
			i += 2
			continue
		case c == '"':
			out.WriteString(`\"`)
		case c == '\n':
			out.WriteString(`\n`)
		case c == '\r':
			out.WriteString(`\r`)
		case c == '\t':
			out.WriteString(`\t`)
		case c < 0x20:
			fmt.Fprintf(out, `\u%04x`, c)
		default:
			out.WriteRune(c)
		}
		i++
	}
	out.WriteByte('"')
	return i
}

// extractJSONFields is the last resort: pull well-formed "key": value pairs
// out of garbage. Returns nil when nothing was recovered.
func extractJSONFields(s string) map[string]any {
	out := map[string]any{}
	for _, m := range fieldRe.FindAllStringSubmatch(s, -1) {
		key := m[1]
		if _, seen := out[key]; seen {
			continue
		}
		if m[3] != "" {
			var v any
			if json.Unmarshal([]byte(m[3]), &v) == nil {
				out[key] = v
			}
			continue
		}
		var str string
		if json.Unmarshal([]byte(`"`+m[2]+`"`), &str) != nil {
			str = strings.ReplaceAll(m[2], `\"`, `"`)
		}
		out[key] = str
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func preEscapeWindowsPaths(s string) string {
	// Fix D:\path style strings that JSON interprets as escape sequences.
	return windowsPathRe.ReplaceAllStringFunc(s, func(match string) string {
		inner := match[1 : len(match)-1]
		var b strings.Builder
		b.WriteByte('"')
		for i := 0; i < len(inner); i++ {
			if inner[i] == '\\' && i+1 < len(inner) {
				next := inner[i+1]
				if next == 't' || next == 'n' || next == 'r' || next == 'b' || next == 'f' || next == 'u' {
					b.WriteString(`\\`)
					continue
				}
			}
			b.WriteByte(inner[i])
		}
		b.WriteByte('"')
		return b.String()
	})
}

func extractEditFileArgs(s string) map[string]string {
	out := map[string]string{}
	for _, key := range []string{"path", "old_string", "new_string"} {
		re := regexp.MustCompile(`"` + key + `"\s*:\s*"((?:\\.|[^"\\])*)"`)
		if m := re.FindStringSubmatch(s); len(m) > 1 {
			out[key] = strings.ReplaceAll(m[1], `\"`, `"`)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
