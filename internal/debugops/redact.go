package debugops

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Redaction keeps debugging evidence useful without persisting credentials.
// Stack traces, log messages and command output pass through it before they
// are written to .atlas/debug/.

var (
	reHeaderAuth   = regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|cookie|set-cookie)\s*:\s*([^\r\n]+)`)
	reHeaderBearer = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	reKVSecret     = regexp.MustCompile(`(?i)\b(password|passwd|pwd|passphrase|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|session[_-]?id|refresh[_-]?token|private[_-]?key|auth[_-]?token)\b(\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s"'&,;}\]]+)`)
	reJSONSecret   = regexp.MustCompile(`(?i)"(password|passwd|pwd|passphrase|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|session[_-]?id|refresh[_-]?token|private[_-]?key|auth[_-]?token)"\s*:\s*"[^"]*"`)
	reURLParam     = regexp.MustCompile(`(?i)([?&](?:token|key|secret|password|passwd|pwd|sig|signature|auth|access_token|api_key)=)[^&\s"'<>]+`)
	reURLCreds     = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@]+):([^/\s@]+)@`)
	rePrivateKey   = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reCloudKey     = regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)
	reKnownToken   = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|glpat-[A-Za-z0-9_-]{10,})\b`)
	reEnvSecret    = regexp.MustCompile(`(?im)^([A-Z0-9_]*(?:SECRET|TOKEN|PASSWORD|PASSWD|API_KEY|ACCESS_KEY|PRIVATE_KEY|CREDENTIAL)[A-Z0-9_]*)(\s*=\s*)(.+)$`)
	reJWT          = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
)

// Redact masks credential-looking values while leaving structure and line
// breaks intact so traces and logs stay readable.
func Redact(text string) string {
	if text == "" {
		return ""
	}
	text = strings.TrimPrefix(text, "\uFEFF")
	out := rePrivateKey.ReplaceAllString(text, "[redacted private key]")
	out = reHeaderAuth.ReplaceAllString(out, `${1}: [redacted]`)
	out = reHeaderBearer.ReplaceAllString(out, `${1} [redacted]`)
	out = reJSONSecret.ReplaceAllStringFunc(out, func(match string) string {
		if idx := strings.IndexByte(match, ':'); idx >= 0 {
			return match[:idx+1] + ` "[redacted]"`
		}
		return "[redacted]"
	})
	out = reKVSecret.ReplaceAllString(out, `${1}${2}[redacted]`)
	out = reURLParam.ReplaceAllString(out, `${1}[redacted]`)
	out = reURLCreds.ReplaceAllString(out, `${1}${2}:[redacted]@`)
	out = reEnvSecret.ReplaceAllString(out, `${1}${2}[redacted]`)
	out = reCloudKey.ReplaceAllString(out, "[redacted]")
	out = reKnownToken.ReplaceAllString(out, "[redacted]")
	out = reJWT.ReplaceAllString(out, "[redacted]")
	return out
}

// TruncateText bounds text to at most max bytes without splitting a UTF-8
// rune and reports whether it cut anything.
func TruncateText(text string, max int) (string, bool) {
	if max <= 0 || len(text) <= max {
		return text, false
	}
	const marker = "\n[truncated]"
	limit := max - len(marker)
	if limit < 0 {
		limit = 0
	}
	cut := text[:limit]
	for !utf8.ValidString(cut) && len(cut) > 0 {
		cut = cut[:len(cut)-1]
	}
	return strings.TrimRight(cut, " \t\r\n") + marker, true
}

// Excerpt bounds and redacts text for evidence storage.
func Excerpt(text string, max int) string {
	clean := strings.TrimRight(Redact(text), "\r\n")
	if max <= 0 {
		max = MaxEvidenceExcerpt
	}
	bounded, _ := TruncateText(clean, max)
	return bounded
}

// EnvNameLooksSecret reports whether an environment variable name suggests a
// value that must not be stored even in a snapshot of names.
func EnvNameLooksSecret(name string) bool {
	upper := strings.ToUpper(name)
	for _, part := range []string{"SECRET", "TOKEN", "PASSWORD", "PASSWD", "API_KEY", "APIKEY", "ACCESS_KEY", "PRIVATE_KEY", "CREDENTIAL", "SESSION", "COOKIE", "AUTH"} {
		if strings.Contains(upper, part) {
			return true
		}
	}
	return false
}
