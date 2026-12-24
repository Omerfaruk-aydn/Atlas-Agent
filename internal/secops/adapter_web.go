package secops

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	webUserAgent    = "Atlas-SecOps/1.0"
	corsProbeOrigin = "https://atlas-cors-probe.invalid"
	maxWebBodyBytes = 256 << 10
	maxWebRedirects = 5
)

type webAdapter struct{}

func (webAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "web",
		Name:        "Atlas Web Audit",
		Description: "Built-in HTTP and TLS baseline without external binaries: security headers, cookie flags, CORS reflection, redirect chain, TLS certificate health and basic exposure checks.",
		Category:    "web",
		Binary:      "built-in",
		Active:      true,
		Native:      true,
	}
}

// SupportsRequestHeaders reports that web applies custom headers and cookies.
func (webAdapter) SupportsRequestHeaders() bool { return true }

func (webAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }

func (webAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, fmt.Errorf("web is a built-in adapter and does not accept command output")
}

func (webAdapter) Execute(ctx context.Context, req Request, authorize func(string) error) (Result, error) {
	return runWebAudit(ctx, req, authorize, nil)
}

func webStartURL(target string) (*url.URL, error) {
	raw := strings.TrimSpace(target)
	if raw == "" {
		return nil, fmt.Errorf("target is empty")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid web target %q", target)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("web adapter supports only http and https targets")
	}
	if u.User != nil {
		return nil, fmt.Errorf("credentials are not allowed in web targets")
	}
	u.Fragment = ""
	return u, nil
}

// runWebAudit performs the bounded built-in web baseline. baseClient is nil
// in production and injected by tests to trust an httptest certificate.
func runWebAudit(ctx context.Context, req Request, authorize func(string) error, baseClient *http.Client) (Result, error) {
	start, err := webStartURL(req.Target)
	if err != nil {
		return Result{}, err
	}
	client := webHTTPClient(baseClient, false)
	var result Result
	appendEvidence := func(ev Evidence) string {
		result.Evidence = append(result.Evidence, ev)
		return ev.ID
	}
	appendFinding := func(f Finding) {
		f.Status = StatusUnconfirmed
		f.Tool = "web"
		f.Target = req.Target
		if f.MatchedAt == "" {
			f.MatchedAt = req.Target
		}
		result.Findings = append(result.Findings, f)
	}

	current := start
	var (
		finalURL     *url.URL
		finalStatus  int
		finalHeaders http.Header
		finalBody    []byte
		finalTLS     *tls.ConnectionState
		usedInsecure bool
		hasFinal     bool
	)
	for hop := 0; hop <= maxWebRedirects; hop++ {
		if authorize != nil {
			if err := authorize(current.String()); err != nil {
				ev := newEvidence("http-redirect", "web", "Redirect target outside authorized scope", "url="+current.String()+"\nreason="+err.Error())
				appendEvidence(ev)
				appendFinding(Finding{
					Title: "Redirect target leaves authorized scope (not followed)", Severity: SeverityMedium, Category: "redirect",
					Template: "web:redirect-out-of-scope", MatchedAt: current.String(),
					Description: "The response redirected to " + current.String() + ", which is not covered by the authorized scope, so it was not requested. " + err.Error(),
					Remediation: "Remove redirects to destinations outside the authorized scope.", Tags: []string{"redirect", "scope"},
					EvidenceIDs: []string{ev.ID},
				})
				break
			}
		}
		resp, reqErr := webGet(ctx, client, current, req)
		if reqErr != nil {
			if !usedInsecure && current.Scheme == "https" && isTLSError(reqErr) {
				usedInsecure = true
				reason := RedactSecrets(reqErr.Error())
				ev := newEvidence("tls-error", "web", "TLS certificate validation failed for "+current.Host, "url="+current.String()+"\nerror="+reason)
				appendEvidence(ev)
				appendFinding(Finding{
					Title: "TLS certificate validation failed", Severity: SeverityHigh, Category: "tls",
					Template: "web:tls-trust", MatchedAt: current.String(),
					Description: "The HTTPS certificate could not be verified: " + reason,
					Remediation: "Serve a certificate from a trusted CA that matches the hostname and includes the full chain. The remaining checks ran without trusting the certificate and are still unconfirmed.",
					Tags:        []string{"tls", "certificate"}, CWE: []string{"CWE-295"},
					EvidenceIDs: []string{ev.ID},
				})
				client = webHTTPClient(baseClient, true)
				resp, reqErr = webGet(ctx, client, current, req)
			}
			if reqErr != nil {
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				return Result{}, fmt.Errorf("request %s: %w", RedactSecrets(current.String()), reqErr)
			}
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxWebBodyBytes))
		_ = resp.Body.Close()
		if resp.TLS != nil && finalTLS == nil {
			state := *resp.TLS
			finalTLS = &state
		}
		location := strings.TrimSpace(resp.Header.Get("Location"))
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && location != "" {
			next, parseErr := current.Parse(location)
			if parseErr == nil {
				ev := newEvidence("http-redirect", "web",
					fmt.Sprintf("HTTP %d redirect %s -> %s", resp.StatusCode, current.String(), next.String()),
					fmt.Sprintf("status=%d\nfrom=%s\nto=%s", resp.StatusCode, current.String(), next.String()))
				appendEvidence(ev)
				appendFinding(Finding{
					Title: fmt.Sprintf("HTTP %d redirect", resp.StatusCode), Severity: SeverityInfo, Category: "redirect",
					Template: "web:redirect", MatchedAt: current.String(),
					Description: fmt.Sprintf("Redirects to %s.", next.String()),
					Tags:        []string{"redirect", "http"}, EvidenceIDs: []string{ev.ID},
				})
				if hop == maxWebRedirects {
					evLimit := newEvidence("http-redirect", "web", "Redirect limit reached", "limit="+fmt.Sprint(maxWebRedirects))
					appendEvidence(evLimit)
					appendFinding(Finding{
						Title: "Redirect limit reached", Severity: SeverityLow, Category: "redirect",
						Template: "web:redirect-limit", MatchedAt: next.String(),
						Description: fmt.Sprintf("Stopped after %d redirects.", maxWebRedirects),
						Tags:        []string{"redirect"}, EvidenceIDs: []string{evLimit.ID},
					})
					break
				}
				current = next
				continue
			}
		}
		finalURL = resp.Request.URL
		if finalURL == nil {
			finalURL = current
		}
		finalStatus = resp.StatusCode
		finalHeaders = resp.Header.Clone()
		finalBody = body
		hasFinal = true
		break
	}

	if finalTLS != nil {
		appendTLSFindings(finalTLS, finalURL, usedInsecure, appendEvidence, appendFinding)
	}
	if !hasFinal || finalURL == nil {
		if len(result.Findings) > 0 {
			return result, nil
		}
		return Result{}, fmt.Errorf("no HTTP response received")
	}

	// Header checks only make sense on the final response, not on an
	// intermediate redirect response.
	if finalStatus < 300 || finalStatus >= 400 {
		headerExcerpt := fmt.Sprintf("url: %s\nstatus: %d\n%s", finalURL.String(), finalStatus, RedactHeaders(finalHeaders))
		headerEv := newEvidence("http-headers", "web", fmt.Sprintf("HTTP %d response headers for %s", finalStatus, finalURL.String()), headerExcerpt)
		appendEvidence(headerEv)
		eid := headerEv.ID
		scheme := finalURL.Scheme
		contentType := strings.ToLower(finalHeaders.Get("Content-Type"))
		csp := strings.TrimSpace(finalHeaders.Get("Content-Security-Policy"))
		cspLower := strings.ToLower(csp)

		if scheme == "https" && strings.TrimSpace(finalHeaders.Get("Strict-Transport-Security")) == "" {
			appendFinding(Finding{
				Title: "Missing HSTS header", Severity: SeverityMedium, Category: "headers", Template: "web:hsts",
				MatchedAt: finalURL.String(), Description: "HTTPS responses do not send Strict-Transport-Security, so downgrade and cookie-exposure windows remain open.",
				Remediation: "Enable HSTS after every subdomain is HTTPS-ready: Strict-Transport-Security: max-age=31536000; includeSubDomains.",
				Tags:        []string{"headers", "hsts", "tls"}, CWE: []string{"CWE-319"}, EvidenceIDs: []string{eid},
			})
		}
		if (strings.Contains(contentType, "text/html") || contentType == "") && csp == "" {
			appendFinding(Finding{
				Title: "Missing Content-Security-Policy", Severity: SeverityMedium, Category: "headers", Template: "web:csp",
				MatchedAt: finalURL.String(), Description: "No Content-Security-Policy header is set; script injection has no browser-enforced second line of defense.",
				Remediation: "Define a restrictive CSP (default-src 'self'; object-src 'none'; base-uri 'self') and roll it out with reporting.",
				Tags:        []string{"headers", "csp"}, CWE: []string{"CWE-1021"}, EvidenceIDs: []string{eid},
			})
		}
		if strings.Contains(cspLower, "unsafe-inline") || strings.Contains(cspLower, "unsafe-eval") {
			appendFinding(Finding{
				Title: "Content-Security-Policy allows unsafe directives", Severity: SeverityLow, Category: "headers", Template: "web:csp-unsafe",
				MatchedAt: finalURL.String(), Description: "The CSP includes unsafe-inline or unsafe-eval, weakening its XSS protection.",
				Remediation: "Replace unsafe directives with nonces or hashes and remove unsafe-eval.", Tags: []string{"headers", "csp"}, EvidenceIDs: []string{eid},
			})
		}
		if !strings.EqualFold(strings.TrimSpace(finalHeaders.Get("X-Content-Type-Options")), "nosniff") {
			appendFinding(Finding{
				Title: "Missing X-Content-Type-Options: nosniff", Severity: SeverityLow, Category: "headers", Template: "web:nosniff",
				MatchedAt: finalURL.String(), Description: "Browsers may MIME-sniff responses when the header is absent or not nosniff.",
				Remediation: "Send X-Content-Type-Options: nosniff on all responses.", Tags: []string{"headers", "nosniff"}, EvidenceIDs: []string{eid},
			})
		}
		if strings.TrimSpace(finalHeaders.Get("X-Frame-Options")) == "" && !strings.Contains(cspLower, "frame-ancestors") {
			appendFinding(Finding{
				Title: "Missing clickjacking protection", Severity: SeverityMedium, Category: "headers", Template: "web:frame",
				MatchedAt: finalURL.String(), Description: "Neither X-Frame-Options nor CSP frame-ancestors restricts framing.",
				Remediation: "Set Content-Security-Policy frame-ancestors 'none' (or 'self') or X-Frame-Options: DENY.",
				Tags:        []string{"headers", "clickjacking"}, CWE: []string{"CWE-1021"}, EvidenceIDs: []string{eid},
			})
		}
		if strings.TrimSpace(finalHeaders.Get("Referrer-Policy")) == "" {
			appendFinding(Finding{
				Title: "Missing Referrer-Policy", Severity: SeverityLow, Category: "headers", Template: "web:referrer",
				MatchedAt: finalURL.String(), Description: "The browser default referrer behavior may leak paths or query strings to third parties.",
				Remediation: "Send Referrer-Policy: strict-origin-when-cross-origin or no-referrer.", Tags: []string{"headers", "referrer"}, EvidenceIDs: []string{eid},
			})
		}
		if strings.TrimSpace(finalHeaders.Get("Permissions-Policy")) == "" {
			appendFinding(Finding{
				Title: "Missing Permissions-Policy", Severity: SeverityInfo, Category: "headers", Template: "web:permissions",
				MatchedAt: finalURL.String(), Description: "No Permissions-Policy was sent; powerful browser features are not explicitly restricted.",
				Remediation: "Disable unused features with Permissions-Policy (camera=(), microphone=(), geolocation=()).",
				Tags:        []string{"headers", "permissions-policy"}, EvidenceIDs: []string{eid},
			})
		}
		if disclosure := serverDisclosure(finalHeaders); disclosure != "" {
			appendFinding(Finding{
				Title: "Server technology disclosed", Severity: SeverityInfo, Category: "exposure", Template: "web:server-disclosure",
				MatchedAt: finalURL.String(), Description: "Response headers expose: " + disclosure,
				Remediation: "Remove product/version headers or place a proxy that strips Server and X-Powered-By.",
				Tags:        []string{"headers", "disclosure"}, EvidenceIDs: []string{eid},
			})
		}

		for _, raw := range finalHeaders.Values("Set-Cookie") {
			cookieName, attrs := parseSetCookieAttributes(raw)
			if cookieName == "" {
				continue
			}
			attrsLower := strings.ToLower(attrs)
			if scheme == "https" && !strings.Contains(attrsLower, "secure") {
				appendFinding(Finding{
					Title: fmt.Sprintf("Cookie %s missing Secure flag", cookieName), Severity: SeverityMedium, Category: "session", Template: "web:cookie-secure:" + cookieName,
					MatchedAt: finalURL.String(), Description: fmt.Sprintf("Cookie %q can be sent over plain HTTP because the Secure attribute is absent.", cookieName),
					Remediation: "Add the Secure attribute to every session cookie.", Tags: []string{"cookie", "secure"}, CWE: []string{"CWE-614"}, EvidenceIDs: []string{eid},
				})
			}
			if !strings.Contains(attrsLower, "httponly") {
				appendFinding(Finding{
					Title: fmt.Sprintf("Cookie %s missing HttpOnly flag", cookieName), Severity: SeverityLow, Category: "session", Template: "web:cookie-httponly:" + cookieName,
					MatchedAt: finalURL.String(), Description: fmt.Sprintf("Cookie %q is readable from JavaScript because HttpOnly is absent.", cookieName),
					Remediation: "Add HttpOnly to cookies that scripts do not need to read.", Tags: []string{"cookie", "httponly"}, CWE: []string{"CWE-1004"}, EvidenceIDs: []string{eid},
				})
			}
			if !strings.Contains(attrsLower, "samesite") {
				appendFinding(Finding{
					Title: fmt.Sprintf("Cookie %s missing SameSite attribute", cookieName), Severity: SeverityLow, Category: "session", Template: "web:cookie-samesite:" + cookieName,
					MatchedAt: finalURL.String(), Description: fmt.Sprintf("Cookie %q does not set SameSite, so cross-site sending depends on browser defaults.", cookieName),
					Remediation: "Set SameSite=Lax or Strict on session cookies.", Tags: []string{"cookie", "samesite"}, CWE: []string{"CWE-1275"}, EvidenceIDs: []string{eid},
				})
			} else if strings.Contains(attrsLower, "samesite=none") && !strings.Contains(attrsLower, "secure") {
				appendFinding(Finding{
					Title: fmt.Sprintf("Cookie %s uses SameSite=None without Secure", cookieName), Severity: SeverityMedium, Category: "session", Template: "web:cookie-none-insecure:" + cookieName,
					MatchedAt: finalURL.String(), Description: fmt.Sprintf("Cookie %q requests SameSite=None but lacks Secure, which browsers reject or expose.", cookieName),
					Remediation: "Use SameSite=Lax/Strict or add Secure when None is required.", Tags: []string{"cookie", "samesite"}, EvidenceIDs: []string{eid},
				})
			}
		}

		bodyLower := strings.ToLower(string(finalBody))
		if strings.Contains(bodyLower, "<title>index of /") || strings.Contains(bodyLower, "directory listing for") {
			ev := newEvidence("http-body", "web", "Directory listing marker found on "+finalURL.String(), "url="+finalURL.String()+"\nmarker=directory listing")
			appendEvidence(ev)
			appendFinding(Finding{
				Title: "Directory listing appears enabled", Severity: SeverityMedium, Category: "exposure", Template: "web:directory-listing",
				MatchedAt: finalURL.String(), Description: "The response body contains markers of a web server directory index.",
				Remediation: "Disable auto-indexing or require authentication for directory browsing.",
				Tags:        []string{"exposure", "listing"}, CWE: []string{"CWE-548"}, EvidenceIDs: []string{ev.ID},
			})
		}

		// One CORS probe with a unique inert Origin shows whether arbitrary
		// origins are reflected or credentialed.
		if authorize == nil || authorize(finalURL.String()) == nil {
			corsReq, reqBuildErr := newWebRequest(ctx, http.MethodGet, finalURL.String(), req)
			if reqBuildErr == nil {
				corsReq.Header.Set("Origin", corsProbeOrigin)
				if resp2, err2 := client.Do(corsReq); err2 == nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp2.Body, 16<<10))
					_ = resp2.Body.Close()
					acao := strings.TrimSpace(resp2.Header.Get("Access-Control-Allow-Origin"))
					acac := strings.EqualFold(strings.TrimSpace(resp2.Header.Get("Access-Control-Allow-Credentials")), "true")
					if acao != "" {
						ev2 := newEvidence("http-headers", "web", "CORS probe response headers for "+finalURL.String(), RedactHeaders(resp2.Header))
						appendEvidence(ev2)
						title, severity, desc := "", Severity(""), ""
						switch {
						case acao == corsProbeOrigin && acac:
							title, severity, desc = "CORS reflects arbitrary origin with credentials", SeverityHigh, "The server echoed the probe Origin and allows credentials, so any website can make authenticated cross-origin reads."
						case acao == corsProbeOrigin:
							title, severity, desc = "CORS reflects arbitrary origin", SeverityMedium, "The server echoed an arbitrary probe Origin in Access-Control-Allow-Origin."
						case acao == "*" && acac:
							title, severity, desc = "CORS wildcard with credentials", SeverityMedium, "Access-Control-Allow-Origin is * while Allow-Credentials is true; browsers reject the combination, but the policy is misconfigured."
						case acao == "*":
							title, severity, desc = "CORS allows any origin", SeverityLow, "Access-Control-Allow-Origin is *, so any site may read public responses."
						}
						if title != "" {
							appendFinding(Finding{
								Title: title, Severity: severity, Category: "cors", Template: "web:cors",
								MatchedAt: finalURL.String(), Description: desc,
								Remediation: "Echo only an allow-listed set of origins and set Allow-Credentials only for trusted origins.",
								Tags:        []string{"cors", "headers"}, CWE: []string{"CWE-942"}, EvidenceIDs: []string{ev2.ID},
							})
						}
					}
				}
			}
		}
	}

	return result, nil
}

func newWebRequest(ctx context.Context, method, target string, secReq Request) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", webUserAgent)
	req.Header.Set("Accept", "*/*")
	applyRequestHeaders(req, secReq)
	return req, nil
}

func webGet(ctx context.Context, client *http.Client, target *url.URL, secReq Request) (*http.Response, error) {
	req, err := newWebRequest(ctx, http.MethodGet, target.String(), secReq)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}

func webHTTPClient(base *http.Client, insecure bool) *http.Client {
	var transport http.RoundTripper
	if base != nil && base.Transport != nil {
		transport = base.Transport
	} else {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if insecure {
			if tr.TLSClientConfig == nil {
				tr.TLSClientConfig = &tls.Config{}
			} else {
				tr.TLSClientConfig = tr.TLSClientConfig.Clone()
			}
			// Only reached after normal verification failed; the finding
			// explicitly records that trust was not established.
			tr.TLSClientConfig.InsecureSkipVerify = true
		}
		transport = tr
	}
	if insecure && base != nil {
		if tr, ok := base.Transport.(*http.Transport); ok {
			cloned := tr.Clone()
			if cloned.TLSClientConfig == nil {
				cloned.TLSClientConfig = &tls.Config{}
			} else {
				cloned.TLSClientConfig = cloned.TLSClientConfig.Clone()
			}
			cloned.TLSClientConfig.InsecureSkipVerify = true
			transport = cloned
		}
	}
	timeout := 15 * time.Second
	if base != nil && base.Timeout > 0 {
		timeout = base.Timeout
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func isTLSError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "x509:") || strings.Contains(lower, "tls:") || strings.Contains(lower, "certificate")
}

func serverDisclosure(headers http.Header) string {
	parts := []string{}
	if value := strings.TrimSpace(headers.Get("Server")); value != "" {
		parts = append(parts, "Server: "+value)
	}
	if value := strings.TrimSpace(headers.Get("X-Powered-By")); value != "" {
		parts = append(parts, "X-Powered-By: "+value)
	}
	return strings.Join(parts, "; ")
}

func parseSetCookieAttributes(raw string) (name, attrs string) {
	parts := strings.Split(raw, ";")
	if len(parts) == 0 {
		return "", ""
	}
	first := strings.TrimSpace(parts[0])
	name = first
	if idx := strings.IndexByte(first, '='); idx >= 0 {
		name = strings.TrimSpace(first[:idx])
	}
	return name, strings.Join(parts[1:], ";")
}

func appendTLSFindings(
	state *tls.ConnectionState,
	finalURL *url.URL,
	untrusted bool,
	appendEvidence func(Evidence) string,
	appendFinding func(Finding),
) {
	info := map[string]any{
		"tls_version":  tlsVersionName(state.Version),
		"cipher_suite": tls.CipherSuiteName(state.CipherSuite),
		"server_name":  state.ServerName,
	}
	var leaf *x509.Certificate
	if len(state.PeerCertificates) > 0 {
		cert := state.PeerCertificates[0]
		leaf = cert
		info["subject"] = cert.Subject.String()
		info["issuer"] = cert.Issuer.String()
		info["dns_names"] = cert.DNSNames
		info["not_before"] = cert.NotBefore.UTC().Format(time.RFC3339)
		info["not_after"] = cert.NotAfter.UTC().Format(time.RFC3339)
		info["days_left"] = int(time.Until(cert.NotAfter).Hours() / 24)
	}
	excerpt, _ := json.MarshalIndent(info, "", "  ")
	host := ""
	if finalURL != nil {
		host = finalURL.String()
	}
	ev := newEvidence("tls", "web", "TLS connection details for "+host, string(excerpt))
	appendEvidence(ev)
	if state.Version != 0 && state.Version < tls.VersionTLS12 {
		appendFinding(Finding{
			Title: "Obsolete TLS protocol negotiated", Severity: SeverityHigh, Category: "tls", Template: "web:tls-version",
			MatchedAt: host, Description: "The server negotiated " + tlsVersionName(state.Version) + ", which is deprecated.",
			Remediation: "Disable TLS 1.0/1.1 and require TLS 1.2 or newer.", Tags: []string{"tls"}, CWE: []string{"CWE-327"}, EvidenceIDs: []string{ev.ID},
		})
	}
	if leaf != nil {
		cert := leaf
		now := time.Now()
		switch {
		case now.After(cert.NotAfter):
			appendFinding(Finding{
				Title: "TLS certificate has expired", Severity: SeverityHigh, Category: "tls", Template: "web:tls-expired",
				MatchedAt: host, Description: "The leaf certificate expired on " + cert.NotAfter.UTC().Format(time.RFC3339) + ".",
				Remediation: "Renew and deploy the certificate before expiry and monitor expiry dates.", Tags: []string{"tls", "certificate"}, CWE: []string{"CWE-298"}, EvidenceIDs: []string{ev.ID},
			})
		case time.Until(cert.NotAfter) < 14*24*time.Hour:
			appendFinding(Finding{
				Title: "TLS certificate expires soon", Severity: SeverityMedium, Category: "tls", Template: "web:tls-expiring",
				MatchedAt: host, Description: "The leaf certificate expires on " + cert.NotAfter.UTC().Format(time.RFC3339) + ".",
				Remediation: "Renew the certificate and verify automated renewal.", Tags: []string{"tls", "certificate"}, EvidenceIDs: []string{ev.ID},
			})
		}
	}
	if !untrusted && state.VerifiedChains != nil && len(state.VerifiedChains) == 0 {
		appendFinding(Finding{
			Title: "TLS certificate could not be verified", Severity: SeverityHigh, Category: "tls", Template: "web:tls-verify",
			MatchedAt: host, Description: "The certificate chain did not verify against the system trust store.",
			Remediation: "Install a trusted certificate chain.", Tags: []string{"tls", "certificate"}, CWE: []string{"CWE-295"}, EvidenceIDs: []string{ev.ID},
		})
	}
}

func tlsVersionName(version uint16) string {
	switch version {
	case tls.VersionTLS10:
		return "TLS 1.0"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS13:
		return "TLS 1.3"
	default:
		return fmt.Sprintf("0x%04x", version)
	}
}
