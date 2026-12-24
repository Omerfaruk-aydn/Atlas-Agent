package secops

import (
	"regexp"
	"sort"
	"strings"
)

// Redaction patterns protect evidence and reports from leaking credentials,
// session identifiers and high-confidence secret material. They are applied
// before an evidence hash is computed, so the stored hash identifies the
// redacted excerpt that is actually persisted and reported.
var (
	privateKeyPattern   = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
	secretHeaderPattern = regexp.MustCompile(`(?im)^(\s*(authorization|proxy-authorization|cookie|set-cookie|x-api-key|api-key|x-auth-token)\s*:\s*)([^\r\n]+)`)
	secretJSONPattern   = regexp.MustCompile(`(?i)("(password|passwd|secret|client_secret|token|access_token|refresh_token|id_token|api_key|apikey|authorization|private_key)"\s*:\s*)"([^"\\]|\\.)*"`)
	envSecretPattern    = regexp.MustCompile(`(?im)^(\s*[A-Z][A-Z0-9_]*(?:PASSWORD|PASSWD|PASSPHRASE|CLIENT_SECRET|SECRET_KEY|SECRET|TOKEN|ACCESS_KEY|API_KEY|APP_KEY|PRIVATE_KEY|SIGNING_KEY|ENCRYPTION_KEY|DATABASE_URL|CONNECTION_STRING)\s*=\s*)([^\r\n]+)`)
	secretQueryPattern  = regexp.MustCompile(`(?i)([?&](token|access_token|refresh_token|id_token|api_key|apikey|key|secret|client_secret|password|passwd|signature|sig|session|sessionid|auth|code)=)[^&\s"'<>]+`)
	urlUserInfoPattern  = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/@\s:]+)(:[^/@\s]*)?@`)
	bearerPattern       = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	knownTokenPattern   = regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|xox[baprs]-[A-Za-z0-9-]{10,}|sk-[A-Za-z0-9_-]{16,})\b`)
	jwtPattern          = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
)

// RedactSecrets returns s with authentication headers, cookie values, URL
// credentials, query-string secrets, private keys and common token formats
// replaced by stable placeholders. It is idempotent and safe to apply to
// arbitrary tool output.
func RedactSecrets(s string) string {
	if s == "" {
		return s
	}
	s = privateKeyPattern.ReplaceAllString(s, "[redacted-private-key]")
	s = secretHeaderPattern.ReplaceAllString(s, "${1}[redacted]")
	s = secretJSONPattern.ReplaceAllString(s, `${1}"[redacted]"`)
	s = envSecretPattern.ReplaceAllString(s, "${1}[redacted]")
	s = secretQueryPattern.ReplaceAllString(s, "${1}[redacted]")
	s = urlUserInfoPattern.ReplaceAllString(s, "${1}[redacted]@")
	s = bearerPattern.ReplaceAllString(s, "Bearer [redacted]")
	s = knownTokenPattern.ReplaceAllString(s, "[redacted-token]")
	s = jwtPattern.ReplaceAllString(s, "[redacted-jwt]")
	return s
}

// RedactHeaders renders selected HTTP headers for evidence while masking
// cookie values and credential-bearing headers. Attributes of Set-Cookie are
// preserved so cookie-flag findings remain explainable without the value.
func RedactHeaders(headers map[string][]string) string {
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return strings.ToLower(keys[i]) < strings.ToLower(keys[j])
	})
	var b strings.Builder
	b.WriteString("headers:\n")
	for _, key := range keys {
		values := headers[key]
		switch strings.ToLower(key) {
		case "set-cookie":
			for _, value := range values {
				b.WriteString(key + ": " + sanitizeSetCookie(value) + "\n")
			}
		case "cookie", "authorization", "proxy-authorization", "x-api-key", "api-key", "x-auth-token":
			b.WriteString(key + ": [redacted]\n")
		default:
			for _, value := range values {
				b.WriteString(key + ": " + RedactSecrets(value) + "\n")
			}
		}
	}
	return b.String()
}

func sanitizeSetCookie(raw string) string {
	parts := strings.Split(raw, ";")
	if len(parts) == 0 {
		return "[redacted]"
	}
	name := parts[0]
	if idx := strings.IndexByte(name, '='); idx >= 0 {
		name = name[:idx]
	}
	out := strings.TrimSpace(name) + "=[redacted]"
	for _, attr := range parts[1:] {
		out += "; " + strings.TrimSpace(attr)
	}
	return out
}
