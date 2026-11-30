package permission

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type Level int

const (
	AutoApprove Level = iota
	RequireApproval
	RequireApprovalAlways
	// Denied means a configured deny rule blocks the call outright.
	Denied
)

type Request struct {
	// ID identifies this approval request. Clients must echo it back so a
	// stale answer cannot approve a later call.
	ID string
	// CallID is the tool-call id from the model response, when available.
	CallID string
	Tool   string
	Args   string
	Reason string
	Level  Level
}

type Decision int

const (
	Deny Decision = iota
	AllowOnce
	AllowSession
)

type Handler func(req Request) Decision

type Store struct {
	sessionGrants map[string]struct{}
	rules         Rules
}

func (s *Store) SetRules(r Rules) { s.rules = r }

func NewStore() *Store {
	return &Store{sessionGrants: map[string]struct{}{}}
}

func (s *Store) GrantSession(tool string) {
	s.sessionGrants[tool] = struct{}{}
}

func (s *Store) Allowed(tool string) bool {
	_, ok := s.sessionGrants[tool]
	return ok
}

func Classify(tool, args, workDir string) (Level, string) {
	if strings.HasPrefix(tool, "mcp__") {
		return RequireApproval, "external MCP tool"
	}
	switch tool {
	case "apply_patch", "parallel_edit_files", "import_patch":
		return RequireApproval, "multi-file patch"
	case "open_file":
		return RequireApproval, "launch external application"
	case "schedule_create", "schedule_update", "schedule_delete":
		return RequireApproval, "scheduled task change"
	case "memory":
		switch extractField(args, "action") {
		case "add", "remember", "forget", "remove":
			return RequireApproval, "persistent memory write"
		}
		return AutoApprove, ""
	case "write_file", "edit_file", "search_replace":
		if outsideWorkspace(args, workDir, "path") {
			return RequireApprovalAlways, "write outside workspace"
		}
		return RequireApproval, "file modification"
	case "read_file", "grep", "glob", "list_directory", "ast_grep", "todo_sources":
		return classifyExternalAccess(tool, args, workDir)
	case "bash", "run_shell", "bash_start", "pwsh":
		cmd := extractField(args, "command")
		if isDangerousShell(cmd) {
			return RequireApprovalAlways, "dangerous shell command"
		}
		if credentialExfil(cmd) {
			return RequireApprovalAlways, "possible credential exfiltration (credential source + network sink)"
		}
		return RequireApproval, "shell execution"
	default:
		return AutoApprove, ""
	}
}

func (s *Store) Check(tool, args, workDir string) (Level, string) {
	if rule, ok := s.rules.denied(tool, args); ok {
		return Denied, "denied by rule " + rule
	}
	level, reason := Classify(tool, args, workDir)
	if level == RequireApprovalAlways {
		return level, reason
	}
	if level == RequireApproval && (s.Allowed(tool) || s.rules.allowed(tool, args)) {
		return AutoApprove, ""
	}
	return level, reason
}

// classifyExternalAccess: inside workspace auto-approves; outside, plain
// enumeration is auto, reads need approval, sensitive paths always need it.
func classifyExternalAccess(tool, args, workDir string) (Level, string) {
	val := extractField(args, "path")
	if val == "" || !pathOutside(val, workDir) {
		return AutoApprove, ""
	}
	sensitive := isSensitivePath(resolvePath(val, workDir))
	enumerate := tool == "list_directory" || tool == "glob"
	switch {
	case sensitive:
		return RequireApprovalAlways, "sensitive path outside workspace"
	case enumerate:
		return AutoApprove, ""
	default:
		return RequireApproval, "read outside workspace"
	}
}

func outsideWorkspace(argsJSON, workDir, field string) bool {
	val := extractField(argsJSON, field)
	if val == "" {
		return false
	}
	return pathOutside(val, workDir)
}

func resolvePath(p, workDir string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(workDir, p)
	}
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

func pathOutside(p, workDir string) bool {
	root := filepath.Clean(workDir)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	rel, err := filepath.Rel(root, resolvePath(p, workDir))
	return err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

var (
	sensitivePrefixes = []string{
		"/bin", "/sbin", "/usr", "/var", "/etc", "/root", "/boot", "/sys", "/proc",
		"/System", "/private/etc", "/private/var",
	}
	sensitiveExceptions = []string{
		"/usr/local", "/var/tmp", "/var/folders", "/private/var/folders", "/private/var/tmp",
	}
	sensitiveHomeDirs  = []string{".ssh", ".aws", ".gnupg", ".config"}
	sensitiveFileNames = []string{
		".bashrc", ".bash_profile", ".zshrc", ".zprofile", ".profile", ".netrc", ".npmrc",
		".env", "id_rsa", "id_ed25519",
	}
	sensitiveExts = []string{".pem", ".key", ".p12", ".pfx"}
)

func hasPathPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// IsSensitivePath reports whether p is a credential or system path that must
// never be read implicitly (for example by @ mentions).
func IsSensitivePath(p string) bool { return isSensitivePath(p) }

func isSensitivePath(p string) bool {
	p = filepath.ToSlash(p)
	for _, pre := range sensitivePrefixes {
		if !hasPathPrefix(p, pre) {
			continue
		}
		excepted := false
		for _, ex := range sensitiveExceptions {
			if hasPathPrefix(p, ex) {
				excepted = true
				break
			}
		}
		if !excepted {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, d := range sensitiveHomeDirs {
			if hasPathPrefix(p, filepath.ToSlash(filepath.Join(home, d))) {
				return true
			}
		}
	}
	base := strings.ToLower(filepath.Base(p))
	for _, n := range sensitiveFileNames {
		if base == n || strings.HasPrefix(base, n+".") {
			return true
		}
	}
	for _, e := range sensitiveExts {
		if strings.HasSuffix(base, e) {
			return true
		}
	}
	return false
}

func extractField(argsJSON, field string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &m); err != nil {
		return ""
	}
	v, _ := m[field].(string)
	return v
}

func isDangerousShell(cmd string) bool {
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	patterns := []string{
		"rm -rf", "rm -fr", "sudo ", "mkfs", "dd if=", ":(){", "chmod -r",
		"> /dev/sd", "shutdown", "reboot", "curl | sh", "wget | sh",
		"git push --force", "git push -f", "git reset --hard", "drop table", "drop database",
	}
	for _, p := range patterns {
		if strings.Contains(cmd, p) {
			return true
		}
	}
	return false
}

func AutoHandler() Handler {
	return func(req Request) Decision { return AllowOnce }
}

func DenyHandler() Handler {
	return func(req Request) Decision { return Deny }
}
