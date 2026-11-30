package permission

import (
	"regexp"
	"strings"
)

// Credential sources and network sinks are matched lexically on the whole
// command string (pipes, &&, ;, bash -c bodies included). A command is flagged
// only when it contains both, so plain `cat .env` or `curl https://…` keep
// their normal classification.
var (
	exfilSourceRes = []*regexp.Regexp{
		regexp.MustCompile(`(~|\$home|\$\{home\}|/home/[^/\s'"]+|/root)/\.(ssh|aws|gnupg|kube|netrc|npmrc|pypirc|docker/config\.json)`),
		regexp.MustCompile(`(^|[\s/='"])\.env(\.[a-z0-9_-]+)?($|[\s'";|&)])`),
		regexp.MustCompile(`\bid_(rsa|dsa|ecdsa|ed25519)\b`),
		regexp.MustCompile(`\$\{?[a-z0-9_]*(token|secret|password|passwd|api_?key|private_?key|credential)[a-z0-9_]*\}?`),
		regexp.MustCompile(`(^|[;&|(]\s*)(env|printenv)(\s|$|[;&|)])`),
	}
	exfilSinkRes = []*regexp.Regexp{
		regexp.MustCompile(`\b(curl|wget|nc|ncat|netcat|socat|telnet|scp|sftp|rsync|ssh)\b`),
		regexp.MustCompile(`\bgit\s+push\b`),
		regexp.MustCompile(`/dev/(tcp|udp)/`),
		regexp.MustCompile(`requests\.(post|put|get)|urllib\.request|http\.client`),
	}
	exampleEnvRe = regexp.MustCompile(`\.env\.(example|sample|template|dist)\b`)
)

// credentialExfil reports whether cmd both touches credential material and
// talks to the network. It is a best-effort lexical check, not a shell parser.
func credentialExfil(cmd string) bool {
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	if cmd == "" {
		return false
	}
	cmd = exampleEnvRe.ReplaceAllString(cmd, "")
	source := false
	for _, re := range exfilSourceRes {
		if re.MatchString(cmd) {
			source = true
			break
		}
	}
	if !source {
		return false
	}
	for _, re := range exfilSinkRes {
		if re.MatchString(cmd) {
			return true
		}
	}
	return false
}
