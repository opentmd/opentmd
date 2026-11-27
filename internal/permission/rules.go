package permission

import "strings"

// Rules are user-configured allow/deny patterns, e.g. "bash(rm -rf *)",
// "write_file(*.env)" or a bare tool name. Deny always wins over allow.
type Rules struct {
	Allow []string
	Deny  []string
}

func (r Rules) denied(tool, args string) (string, bool) {
	for _, p := range r.Deny {
		if matchRule(p, tool, args) {
			return p, true
		}
	}
	return "", false
}

func (r Rules) allowed(tool, args string) bool {
	for _, p := range r.Allow {
		if matchRule(p, tool, args) {
			return true
		}
	}
	return false
}

// ruleSubject is the argument a rule pattern is matched against.
func ruleSubject(tool, args string) string {
	switch tool {
	case "bash", "run_shell", "bash_start":
		return extractField(args, "command")
	case "write_file", "edit_file", "search_replace", "read_file", "grep", "glob", "list_directory":
		return extractField(args, "path")
	}
	return args
}

func matchRule(rule, tool, args string) bool {
	rule = strings.TrimSpace(rule)
	name, pattern := rule, ""
	if i := strings.Index(rule, "("); i > 0 && strings.HasSuffix(rule, ")") {
		name, pattern = strings.TrimSpace(rule[:i]), rule[i+1:len(rule)-1]
	}
	if !strings.EqualFold(name, tool) && !(strings.EqualFold(name, "bash") && (tool == "run_shell" || tool == "bash_start")) {
		return false
	}
	if pattern == "" || pattern == "*" {
		return true
	}
	return globMatch(pattern, ruleSubject(tool, args))
}

// globMatch: '*' matches any run of characters (including '/'); '?' one char.
// A pattern without wildcards matches as a prefix, so "git push" covers "git push origin".
func globMatch(pattern, s string) bool {
	if !strings.ContainsAny(pattern, "*?") {
		return s == pattern || strings.HasPrefix(s, pattern+" ") || strings.HasPrefix(s, pattern+"/")
	}
	return wildcard(pattern, s)
}

func wildcard(p, s string) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			for len(p) > 0 && p[0] == '*' {
				p = p[1:]
			}
			if p == "" {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if wildcard(p, s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if s == "" {
				return false
			}
			p, s = p[1:], s[1:]
		default:
			if s == "" || s[0] != p[0] {
				return false
			}
			p, s = p[1:], s[1:]
		}
	}
	return s == ""
}
