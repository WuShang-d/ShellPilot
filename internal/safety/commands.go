// Package safety filters context before it can leave the local process.
package safety

import (
	"regexp"
	"strings"
)

var sensitiveAssignment = regexp.MustCompile(`(?i)(^|[[:space:];])(export[[:space:]]+)?[A-Z0-9_]*(PASSWORD|PASSWD|TOKEN|SECRET|API_?KEY|PRIVATE_?KEY|ACCESS_?KEY)[A-Z0-9_]*=`)

var sensitiveFragments = []string{
	"authorization:",
	"bearer ",
	"--password",
	"--passwd",
	"--token",
	"--api-key",
	"--apikey",
	"ghp_",
	"github_pat_",
	"sk-",
	"xoxb-",
	"xoxp-",
	"-----begin private key-----",
}

// Command returns command unchanged when no common credential signature is
// present. It deliberately drops the whole command rather than attempting a
// partial redaction that might miss or leak the secret value.
func Command(command string) (string, bool) {
	if command == "" {
		return "", false
	}
	if sensitiveAssignment.MatchString(command) {
		return "", false
	}
	lower := strings.ToLower(command)
	for _, fragment := range sensitiveFragments {
		if strings.Contains(lower, fragment) {
			return "", false
		}
	}
	return command, true
}

// Commands drops sensitive-looking entries while preserving order.
func Commands(commands []string) []string {
	out := make([]string, 0, len(commands))
	for _, command := range commands {
		if safe, ok := Command(command); ok {
			out = append(out, safe)
		}
	}
	return out
}
