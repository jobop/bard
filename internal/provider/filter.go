package provider

import (
	"regexp"
	"strings"
)

// Drop the entire block on common credential patterns before splitting it
// into chunks. This is defense in depth, not a general secrets classifier.
var credential = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:authorization|proxy-authorization|cookie|set-cookie|[a-z0-9_-]*(?:password|passwd|secret|token|api[_-]?key|access[_-]?key))["']?\s*[:=]|\bbearer\s+\S+|\b(?:[sp]k-|gh[pousr]_|github_pat_|xox[baprs]-|AKIA)[a-z0-9_-]{12,}|://[^/\s@:]+:[^/\s@]+@)`)

var receipt = regexp.MustCompile(`\[bard:delivered:00-[0-9a-f]{32}-[0-9a-f]{16}-0[01]\]`)

func filterEvidence(text string) string {
	if credential.MatchString(text) || strings.ContainsRune(text, 0) {
		return "[redacted]"
	}
	return receipt.ReplaceAllString(text, "")
}
