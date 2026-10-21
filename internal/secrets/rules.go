// Package secrets detects credentials in session text and masks them for
// display; cleartext values are only ever held while a match is validated,
// masked and hashed.
package secrets

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// Rule is one detector. The Re match (or its Group capture) is the secret
// value; Keywords are lowercase literals of which at least one must occur in
// the text for the rule to run.
type Rule struct {
	Name     string
	Re       *regexp.Regexp
	Group    int
	Keywords []string
	// Window, when positive, restricts Re to that many bytes starting at each
	// keyword occurrence, and Re must then begin with the keyword.
	Window   int
	Validate func(text string, m []int) bool
	// Extend returns the end of the secret span given the end of the match.
	Extend func(text string, end int) int
	// MaskAs replaces the partial mask with a fixed label.
	MaskAs string

	// back and starts describe a rule whose keyword lies inside the match
	// (engine.go): before the keyword the match is a run of back bytes that
	// begins with one of starts. They only speed matching up.
	back, starts string
}

func rx(p string) *regexp.Regexp { return regexp.MustCompile(p) }

// kvSep matches the separator between a key name and its value in env,
// ini, shell, YAML and (possibly escaped) JSON forms.
const kvSep = `[\\"']{0,2}(?:\s*[:=]\s*|\s+)[\\"']{0,2}`

// kvAssign is kvSep restricted to an explicit ":" or "=" assignment.
const kvAssign = `[\\"']{0,2}\s*[:=]\s*[\\"']{0,2}`

// Rules is the detector list in priority order: when two matches overlap the
// earlier rule wins.
var Rules = []Rule{
	{
		Name: "aws-access-key-id",
		Re:   rx(`\b((?:AKIA|ASIA|AGPA|AIDA|AROA|ANPA|ANVA|AIPA)[A-Z0-9]{16})\b`), Group: 1,
		Keywords: []string{"akia", "asia", "agpa", "aida", "aroa", "anpa", "anva", "aipa"},
		Validate: func(t string, m []int) bool { return !isAWSExample(t[m[2]:m[3]]) },
	},
	{
		Name: "aws-secret-access-key",
		Re:   rx(`(?i:aws_secret_access_key|secret_?access_?key)` + kvSep + `([A-Za-z0-9/+=]{40})(?:[^A-Za-z0-9/+=]|$)`), Group: 1,
		Keywords: []string{"aws_secret_access_key", "secretaccesskey", "secret_access_key"}, Window: 200,
		Validate: func(t string, m []int) bool {
			v := t[m[2]:m[3]]
			return !isAWSExample(v) && classes(v) >= 2 && entropy(v) > 3.3
		},
	},
	{
		Name: "aws-session-token",
		Re:   rx(`(?i:aws_session_token|session_?token|security_token)` + kvSep + `([A-Za-z0-9/+=_-]{100,})`), Group: 1,
		Keywords: []string{"aws_session_token", "sessiontoken", "session_token", "security_token"}, Window: 4096,
		Validate: func(t string, m []int) bool { return entropy(t[m[2]:m[3]]) > 4 },
	},
	{
		Name:     "private-key",
		Re:       rx(`-----BEGIN (?:RSA |EC |OPENSSH |DSA |PGP )?PRIVATE KEY(?: BLOCK)?-----`),
		Keywords: []string{"-----begin"}, MaskAs: "private-key",
		Extend:   extendPEM,
		Validate: pemHasBody,
	},
	{
		Name: "github-token",
		Re:   rx(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})`), Group: 1,
		Keywords: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"},
		Validate: func(t string, m []int) bool { return entropy(t[m[2]:m[3]]) > 3.5 },
	},
	{
		Name: "gitlab-token",
		Re:   rx(`\b(glpat-[A-Za-z0-9_-]{20,})`), Group: 1,
		Keywords: []string{"glpat-"},
		Validate: func(t string, m []int) bool { return entropy(t[m[2]:m[3]]) > 3.2 },
	},
	{
		Name: "slack-token",
		Re:   rx(`\b(xox[abprs]-[A-Za-z0-9-]{10,})`), Group: 1,
		Keywords: []string{"xox"},
		Validate: func(t string, m []int) bool {
			v := t[m[2]:m[3]]
			return hasDigit(v) && entropy(v) > 2.8
		},
	},
	{
		Name: "anthropic-key",
		Re:   rx(`\b(sk-ant-[A-Za-z0-9_-]{20,})`), Group: 1,
		Keywords: []string{"sk-ant-"},
		Validate: func(t string, m []int) bool { return entropy(t[m[2]:m[3]]) > 3.2 },
	},
	{
		Name: "openai-key",
		Re:   rx(`\b(sk-(?:proj-)?[A-Za-z0-9_-]{20,})`), Group: 1,
		Keywords: []string{"sk-"},
		Validate: func(t string, m []int) bool {
			v := t[m[2]:m[3]]
			return !strings.HasPrefix(v, "sk-ant-") && classes(v) >= 3 && entropy(v) > 3.5
		},
	},
	{
		Name: "jwt",
		Re:   rx(`\b(eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`), Group: 1,
		Keywords: []string{"eyj"},
	},
	{
		Name: "url-credentials",
		Re:   rx(`\b[a-z][a-z0-9+.-]*://[^/\s:@"'<>]+:([^/\s@"'<>]+)@`), Group: 1,
		back: "abcdefghijklmnopqrstuvwxyz0123456789+.-", starts: "abcdefghijklmnopqrstuvwxyz",
		Keywords: []string{"://"},
		Validate: func(t string, m []int) bool { return !isPlaceholder(t[m[2]:m[3]]) },
	},
	{
		Name: "generic-assignment",
		Re:   rx(`(?i:password|passwd|secret|token|api[_-]?key)` + kvAssign + "([^\\s\"'`<>,;(){}\\[\\]\\\\|]{12,})"), Group: 1,
		Keywords: []string{"password", "passwd", "secret", "token", "api_key", "api-key", "apikey"}, Window: 300,
		Validate: validGeneric,
	},
}

var uuidRe = rx(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// hexRe matches digests and ids, nsRe namespaced labels such as "scope:name".
var (
	hexRe = rx(`^[0-9a-fA-F]+$`)
	nsRe  = rx(`^[A-Za-z][A-Za-z0-9_.-]*:`)
	segRe = rx(`^(?:[a-z]+[0-9]{0,3}|[0-9]{1,4})$`)
)

// isIdentifier reports whether v is lowercase words joined by "-", "_" or ".",
// such as a resource or variable name.
func isIdentifier(v string) bool {
	segs := strings.FieldsFunc(v, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	if len(segs) < 2 {
		return false
	}
	for _, s := range segs {
		if !segRe.MatchString(s) {
			return false
		}
	}
	return true
}

var placeholderWords = []string{
	"example", "placeholder", "changeme", "change_me", "your", "xxxx", "****", "redacted",
	"dummy", "sample", "secret_here", "token_here", "password", "<", "${", "{{", "...",
}

// isPlaceholder reports whether v is an obvious stand-in rather than a value.
func isPlaceholder(v string) bool {
	l := strings.ToLower(v)
	switch l {
	case "pass", "passwd", "pwd", "user", "token", "secret", "xxx", "***", "foo", "bar", "changeme", "null", "none", "true", "false":
		return true
	}
	if l == "" || l[0] == '$' || l[0] == '%' || l[0] == '*' || l[0] == '<' || l[0] == '{' {
		return true
	}
	for _, w := range placeholderWords {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

func validGeneric(t string, m []int) bool {
	v := t[m[2]:m[3]]
	if m[0] > 0 && t[m[0]-1] == ':' {
		return false
	}
	if hexRe.MatchString(v) || nsRe.MatchString(v) || isIdentifier(v) {
		return false
	}
	if isPlaceholder(v) || strings.Contains(v, "://") || uuidRe.MatchString(v) {
		return false
	}
	if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "./") || strings.HasPrefix(v, "~") ||
		strings.HasPrefix(v, "os.") || strings.HasPrefix(v, "process.") {
		return false
	}
	return hasDigit(v) && hasLetter(v) && classes(v) >= 2 && entropy(v) > 3.5
}

func isAWSExample(v string) bool {
	return strings.HasSuffix(v, "EXAMPLE") || strings.Contains(v, "EXAMPLEKEY") ||
		v == "AKIAIOSFODNN7EXAMPLE" || v == "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY" //nolint:gosec // the documented AWS example keys, recognised as placeholders
}

// extendPEM extends a private-key header over the body and END line when one
// follows, or over the base64 run of a truncated block.
func extendPEM(text string, end int) int {
	const limit = 16 << 10
	rest := text[end:min(len(text), end+limit)]
	if i := strings.Index(rest, "-----END"); i >= 0 {
		after := rest[i+len("-----END"):]
		if j := strings.Index(after, "-----"); j >= 0 && j < 80 {
			return end + i + len("-----END") + j + 5
		}
	}
	n := 0
	for n < len(rest) {
		c := rest[n]
		if c == '\n' || c == '\r' || c == ' ' || c == '\t' || c == '+' || c == '/' || c == '=' ||
			(c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			n++
		} else if c == '\\' && n+1 < len(rest) && (rest[n+1] == 'n' || rest[n+1] == 'r') {
			n += 2
		} else {
			break
		}
	}
	return end + n
}

// pemHasBody reports whether a private-key header is followed by key
// material rather than being a mention of the header.
func pemHasBody(t string, m []int) bool {
	body := t[m[1]:min(len(t), m[1]+16<<10)]
	if i := strings.Index(body, "-----END"); i >= 0 {
		body = body[:i]
	}
	body = strings.NewReplacer(`\n`, "", `\r`, "").Replace(body)
	n := 0
	for i := 0; i < len(body) && n < 40; i++ {
		c := body[i]
		switch {
		case c == '\n' || c == '\r' || c == ' ' || c == '\t':
		case c == '+' || c == '/' || c == '=' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			n++
		default:
			return n >= 40
		}
	}
	return n >= 40
}

func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	var freq [256]int
	for i := 0; i < len(s); i++ {
		freq[s[i]]++
	}
	var h float64
	n := float64(len(s))
	for _, c := range freq {
		if c > 0 {
			p := float64(c) / n
			h -= p * math.Log2(p)
		}
	}
	return h
}

func hasDigit(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0
}
func hasLetter(s string) bool { return strings.IndexFunc(s, isLetter) >= 0 }
func isLetter(r rune) bool    { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

// classes counts the character classes present: lower, upper, digit, other.
func classes(s string) int {
	var lo, up, dg, ot bool
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			lo = true
		case c >= 'A' && c <= 'Z':
			up = true
		case c >= '0' && c <= '9':
			dg = true
		default:
			ot = true
		}
	}
	n := 0
	for _, b := range []bool{lo, up, dg, ot} {
		if b {
			n++
		}
	}
	return n
}

// RuleSetID identifies the detector set: it changes whenever a rule is added,
// removed or its pattern, keywords, window, group or mask changes, so caches
// built from detector output can be dropped. A change that only touches a
// Validate or Extend function is not visible to it.
func RuleSetID() string {
	h := sha256.New()
	for _, r := range Rules {
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s\x00%d\x00%s\x00%v\x00%v\n", r.Name, r.Re.String(), r.Group,
			strings.Join(r.Keywords, ","), r.Window, r.MaskAs, r.Validate != nil, r.Extend != nil)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}
