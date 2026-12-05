package activity

import (
	"regexp"
	"strings"
)

// Masked stands in for a value that looks secret.
const Masked = "***"

// A value: quoted, or up to the next space or ;.
const value = `(?:'[^']*'|"[^"]*"|[^\s;'"]+)`

var (
	// mysql -pSECRET: a value glued to -p.
	glued = regexp.MustCompile(`(^|\s)-p` + value)
	// --password=x, --token x, --client-secret 'x'.
	flagged = regexp.MustCompile(`(?i)(^|\s)(--?[a-z0-9_-]*(?:password|passwd|token|secret)[a-z0-9_-]*)(=|\s+)` + value)
	// NAME=value where the name looks secret.
	assigned = regexp.MustCompile(`(?i)(^|[\s;&|(])([a-z_][a-z0-9_]*(?:password|pass|token|secret|key)[a-z0-9_]*)=` + value)
	// scheme://user:password@host
	userinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@]+:)[^\s/@]+@`)
)

// MaskCommand hides what looks like a secret in a command before it's logged:
// values of -p<value>, of password, token and secret flags, of variables whose
// names contain PASSWORD, PASS, TOKEN, SECRET or KEY, and passwords in URLs.
func MaskCommand(s string) string {
	s = glued.ReplaceAllStringFunc(s, func(m string) string {
		return m[:strings.Index(m, "-p")+2] + Masked
	})
	s = flagged.ReplaceAllString(s, "${1}${2}${3}"+Masked)
	s = assigned.ReplaceAllString(s, "${1}${2}="+Masked)
	return userinfo.ReplaceAllString(s, "${1}"+Masked+"@")
}
