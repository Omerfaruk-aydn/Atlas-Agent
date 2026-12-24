package secops

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const (
	maxRequestHeaders     = 32
	maxHeaderValueBytes   = 4096
	maxRequestHeaderBytes = 16 << 10
	maxRequestCookieBytes = 8192
)

var (
	headerNamePattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	forbiddenHeaders  = map[string]bool{
		"host":              true,
		"content-length":    true,
		"transfer-encoding": true,
		"connection":        true,
		"upgrade":           true,
		"proxy-connection":  true,
		"te":                true,
		"trailer":           true,
		"expect":            true,
	}
)

// headerCapableAdapter is implemented by native adapters that apply
// Request.Headers and Request.Cookies to their outbound requests.
type headerCapableAdapter interface {
	SupportsRequestHeaders() bool
}

// validateRequestHeaders checks custom request headers and cookies before a
// run is accepted. Error messages never include header values because they
// may contain credentials.
func validateRequestHeaders(req Request) error {
	if len(req.Headers) > maxRequestHeaders {
		return fmt.Errorf("%w: at most %d custom headers are allowed", ErrInvalidRun, maxRequestHeaders)
	}
	total := 0
	for rawName, value := range req.Headers {
		name := strings.TrimSpace(rawName)
		if name == "" || len(name) > 128 || !headerNamePattern.MatchString(name) {
			return fmt.Errorf("%w: invalid request header name", ErrInvalidRun)
		}
		canonical := http.CanonicalHeaderKey(name)
		if forbiddenHeaders[strings.ToLower(canonical)] {
			return fmt.Errorf("%w: request header %s cannot be overridden", ErrInvalidRun, canonical)
		}
		if strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("%w: header %s contains control characters", ErrInvalidRun, canonical)
		}
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return fmt.Errorf("%w: header %s has an empty value", ErrInvalidRun, canonical)
		}
		if len(trimmed) > maxHeaderValueBytes {
			return fmt.Errorf("%w: header %s value is too long", ErrInvalidRun, canonical)
		}
		total += len(canonical) + len(trimmed) + 4
	}
	if total > maxRequestHeaderBytes {
		return fmt.Errorf("%w: custom headers exceed %d bytes", ErrInvalidRun, maxRequestHeaderBytes)
	}
	if len(req.Cookies) > maxRequestCookieBytes {
		return fmt.Errorf("%w: cookies value is too long", ErrInvalidRun)
	}
	if strings.ContainsAny(req.Cookies, "\x00\r\n") {
		return fmt.Errorf("%w: cookies value contains control characters", ErrInvalidRun)
	}
	return nil
}

func normalizeRequestHeaders(req Request) Request {
	req.Cookies = strings.TrimSpace(req.Cookies)
	if len(req.Headers) == 0 {
		req.Headers = nil
		return req
	}
	clean := make(map[string]string, len(req.Headers))
	for name, value := range req.Headers {
		canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
		if canonical == "" {
			continue
		}
		clean[canonical] = strings.TrimSpace(value)
	}
	req.Headers = clean
	return req
}

// isSensitiveHeaderName reports whether a request header value should be
// masked when a request is persisted in a run record or report.
func isSensitiveHeaderName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "api-key",
		"x-auth-token", "x-access-token", "x-csrf-token", "x-xsrf-token", "token", "x-token":
		return true
	}
	for _, needle := range []string{"secret", "token", "api-key", "apikey", "auth", "session", "bearer", "jwt"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// sanitizeRequest returns a copy safe to persist: credential-bearing header
// values and cookies are replaced with [redacted]. The live request used for
// execution keeps the real values.
func sanitizeRequest(req Request) Request {
	if len(req.Headers) > 0 {
		clean := make(map[string]string, len(req.Headers))
		for name, value := range req.Headers {
			if isSensitiveHeaderName(name) {
				clean[name] = "[redacted]"
			} else {
				clean[name] = RedactSecrets(value)
			}
		}
		req.Headers = clean
	}
	if req.Cookies != "" {
		req.Cookies = "[redacted]"
	}
	if req.Note != "" {
		req.Note = RedactSecrets(req.Note)
	}
	if req.BrowserScript != "" {
		req.BrowserScript = RedactSecrets(req.BrowserScript)
	}
	if len(req.Vars) > 0 {
		clean := make(map[string]string, len(req.Vars))
		for name, value := range req.Vars {
			if isSensitiveHeaderName(name) {
				clean[name] = "[redacted]"
			} else {
				clean[name] = RedactSecrets(value)
			}
		}
		req.Vars = clean
	}
	if len(req.ScriptArgs) > 0 {
		args := make([]string, len(req.ScriptArgs))
		for i, arg := range req.ScriptArgs {
			args[i] = RedactSecrets(arg)
		}
		req.ScriptArgs = args
	}
	return req
}

// applyRequestHeaders sets custom headers and cookies on an outbound request.
func applyRequestHeaders(httpReq *http.Request, req Request) {
	for name, value := range req.Headers {
		httpReq.Header.Set(name, value)
	}
	if req.Cookies != "" {
		if existing := httpReq.Header.Get("Cookie"); existing != "" {
			httpReq.Header.Set("Cookie", existing+"; "+req.Cookies)
		} else {
			httpReq.Header.Set("Cookie", req.Cookies)
		}
	}
}
