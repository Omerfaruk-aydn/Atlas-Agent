package secops

import (
	"sort"
	"strings"
)

// Topic is one entry in Atlas's built-in application-security reference.
// Entries are original, condensed review guidance inspired by the OWASP Cheat
// Sheet Series and Payloads All The Things taxonomies; each links to the
// upstream source for deeper material rather than copying it.
type Topic struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Category   string   `json:"category"`
	Summary    string   `json:"summary"`
	Checks     []string `json:"checks,omitempty"`
	Validation []string `json:"validation,omitempty"`
	OWASP      string   `json:"owasp,omitempty"`
	Payloads   string   `json:"payloads,omitempty"`
	// Probes are short, harmless detection strings for authorized testing.
	// They are original examples for confirming how input is interpreted, not
	// copied exploit collections.
	Probes []string `json:"probes,omitempty"`
	Tags   []string `json:"tags,omitempty"`
}

const (
	owaspBase    = "https://cheatsheetseries.owasp.org/cheatsheets/"
	payloadsBase = "https://swisskyrepo.github.io/PayloadsAllTheThings/"
)

var topics = []Topic{
	{
		ID: "sql-injection", Title: "SQL Injection", Category: "Injection",
		Probes:     []string{"'", "\"", "1' AND '1'='2", "1' AND '1'='1", "1 OR 1=1", "'; --", "'/**/OR/**/1=1--"},
		Summary:    "Untrusted input changes SQL syntax or data access. Prefer parameterized queries and least-privilege database accounts.",
		Checks:     []string{"Trace every SQL string concatenation, ORM raw query and dynamic sort/column name.", "Check whether authentication and tenant filters can be bypassed by quotes, comments or boolean logic.", "Review stored procedures and reporting endpoints that accept filters."},
		Validation: []string{"Use a harmless boolean/quote probe in a test database and confirm the query result changes.", "Verify parameterization with a prepared statement and ensure identifiers use an allow-list."},
		OWASP:      owaspBase + "SQL_Injection_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "SQL%20Injection/",
		Tags:       []string{"sqli", "sql", "database", "enjeksiyon", "veritabani"},
	},
	{
		ID: "xss", Title: "Cross-Site Scripting (XSS)", Category: "Injection",
		Probes:     []string{"atlas-xss-marker", "\"atlas-xss-marker\"", "'atlas-xss-marker'", "<atlas-xss-marker>", "javascript:atlas-xss-marker"},
		Summary:    "Attacker-controlled content executes as script in another user's browser. Context-aware output encoding and a strict CSP are the primary controls.",
		Checks:     []string{"Inspect HTML, attribute, URL, CSS and JavaScript contexts separately.", "Check innerHTML, template auto-escaping, Markdown renderers and sanitizer configuration.", "Verify cookie flags and CSP against inline script and event-handler injection."},
		Validation: []string{"Confirm a benign script marker is escaped or blocked by CSP in a browser test.", "Check that rich-text content is sanitized server-side with an allow-list."},
		OWASP:      owaspBase + "Cross_Site_Scripting_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "XSS%20Injection/",
		Tags:       []string{"xss", "script", "csp", "html", "tarayici"},
	},
	{
		ID: "csrf", Title: "Cross-Site Request Forgery", Category: "Session",
		Probes:     []string{"Origin: https://atlas-csrf-probe.invalid", "Referer: https://atlas-csrf-probe.invalid/page", "missing or empty CSRF token", "cross-site Content-Type: text/plain"},
		Summary:    "A third-party site causes the victim's browser to send an authenticated state-changing request. SameSite cookies plus CSRF tokens stop it.",
		Checks:     []string{"List all state-changing routes and check SameSite, token or Origin validation.", "Check logout, password change, email change and payment flows.", "Verify JSON and form endpoints use the same protection."},
		Validation: []string{"Send a cross-origin state-changing request without the token and confirm it is rejected.", "Confirm token rotation and binding to the session."},
		OWASP:      owaspBase + "Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "CSRF%20Injection/",
		Tags:       []string{"csrf", "samesite", "cookie", "oturum"},
	},
	{
		ID: "ssrf", Title: "Server-Side Request Forgery (SSRF)", Category: "Network",
		Probes:     []string{"http://127.0.0.1:PORT/", "http://[::1]:PORT/", "http://localhost:PORT/", "http://169.254.169.254/latest/meta-data/", "http://atlas-oob-token.invalid/", "file:///etc/hostname"},
		Summary:    "The server fetches an attacker-controlled URL, reaching internal services or cloud metadata. Allow-list destinations and block private ranges after redirects.",
		Checks:     []string{"Find URL, webhook, image import, PDF and URL-preview parameters.", "Check DNS rebinding, redirect following and IPv6/obfuscated loopback formats.", "Review cloud metadata access and internal admin endpoints."},
		Validation: []string{"Point the parameter at a local test listener and confirm the request is blocked.", "Verify redirects are not followed to private destinations."},
		OWASP:      owaspBase + "Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Server%20Side%20Request%20Forgery/",
		Tags:       []string{"ssrf", "url", "webhook", "metadata", "ictarafi"},
	},
	{
		ID: "access-control", Title: "Broken Access Control / IDOR", Category: "Authorization",
		Probes:     []string{"same object id with another test account's session", "sequential or UUIDv1 object ids", "HTTP verb swap GET/PUT/PATCH/DELETE", "admin route reached with a non-admin session", "mass-assigned role or tenant field"},
		Summary:    "A user reaches another tenant's record or a privileged action because the server checks identity without checking ownership or role.",
		Checks:     []string{"Compare every object lookup with the authenticated principal and tenant.", "Check nested routes, bulk endpoints, exports and background jobs.", "Review admin actions hidden only in the UI."},
		Validation: []string{"Create two accounts and try object IDs across tenants; expect 403/404.", "Verify server-side role checks on every mutating handler."},
		OWASP:      owaspBase + "Authorization_Cheat_Sheet.html",
		Payloads:   payloadsBase + "IDOR/",
		Tags:       []string{"idor", "bola", "access", "authorization", "yetki"},
	},
	{
		ID: "authentication", Title: "Authentication", Category: "Identity",
		Summary:    "Weak login, reset or session flows let attackers take over accounts. Centralize authentication, rate-limit it and use proven libraries.",
		Checks:     []string{"Review login, MFA, password reset, invitation and account linking flows.", "Check enumeration via error messages and timing.", "Inspect session fixation, cookie flags and logout invalidation."},
		Validation: []string{"Test rate limits and reset-token entropy/reuse.", "Confirm old sessions are invalidated after password change."},
		OWASP:      owaspBase + "Authentication_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Account%20Takeover/",
		Tags:       []string{"auth", "login", "session", "oturum", "kimlik"},
	},
	{
		ID: "jwt", Title: "JSON Web Tokens", Category: "Identity",
		Probes:     []string{"alg=none unsigned token", "modified payload with original signature", "expired exp claim", "HS256 signature verified with a public key as secret", "token replayed after logout"},
		Summary:    "JWT implementations fail through missing signature checks, algorithm confusion, weak keys or long-lived unrevokable tokens.",
		Checks:     []string{"Verify signature, algorithm allow-list and key source.", "Check expiration, audience, issuer and revocation/session tables.", "Look for tokens accepted from query strings or logs."},
		Validation: []string{"Verify a tampered payload and an unsigned alg=none token are rejected.", "Check refresh-token rotation and reuse detection."},
		OWASP:      owaspBase + "JSON_Web_Token_for_Java_Cheat_Sheet.html",
		Payloads:   payloadsBase + "JSON%20Web%20Token/",
		Tags:       []string{"jwt", "token", "jose", "oauth"},
	},
	{
		ID: "file-upload", Title: "File Upload", Category: "Input",
		Summary:    "Uploaded files can execute on the server, be served with active content, or overwrite files. Validate content, rename and isolate storage.",
		Checks:     []string{"Check extension/content-type/magic-byte validation and size limits.", "Review storage path handling, overwrite behavior and public URLs.", "Check SVG/HTML/PDF serving and antivirus hooks."},
		Validation: []string{"Upload an allowed image with a script payload and verify it is not served as active content.", "Confirm path traversal filenames are rejected."},
		OWASP:      owaspBase + "File_Upload_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Upload%20Insecure%20Files/",
		Tags:       []string{"upload", "file", "svg", "dosya"},
	},
	{
		ID: "path-traversal", Title: "Path Traversal", Category: "Input",
		Probes:     []string{"../", "..%2f", "..%5c", "....//", "/etc/hostname", "C:\\Windows\\win.ini", "%2e%2e/%2e%2e/"},
		Summary:    "File paths built from user input escape the intended directory. Use canonicalized paths and an allow-list or opaque IDs.",
		Checks:     []string{"Find file reads, downloads, templates and archive extraction.", "Check encoding, backslashes, symlinks and Windows drive paths.", "Review ZIP/tar extraction for zip-slip."},
		Validation: []string{"Request ../ sequences and absolute paths against a test file; expect rejection.", "Verify canonical path stays within the base directory."},
		OWASP:      owaspBase + "Input_Validation_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Directory%20Traversal/",
		Tags:       []string{"lfi", "traversal", "path", "dosya"},
	},
	{
		ID: "xxe", Title: "XML External Entity (XXE)", Category: "Injection",
		Probes:     []string{"<!DOCTYPE probe [<!ENTITY x \"atlas-marker\">]>", "<!ENTITY % ext SYSTEM \"http://127.0.0.1:PORT/probe\">", "SYSTEM \"file:///etc/hostname\""},
		Summary:    "XML parsers that resolve external entities can read local files or reach internal services. Disable DTD/external entities.",
		Checks:     []string{"Find XML/SOAP/SVG/DOCX parsers and their feature flags.", "Check whether entity expansion or external DTDs are enabled.", "Review parser configuration per runtime and library version."},
		Validation: []string{"Submit a test XML with an external entity and confirm it is rejected.", "Verify DTDs are disabled in every parser."},
		OWASP:      owaspBase + "XML_External_Entity_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "XXE%20Injection/",
		Tags:       []string{"xxe", "xml", "svg", "parser"},
	},
	{
		ID: "ssti", Title: "Server-Side Template Injection", Category: "Injection",
		Probes:     []string{"{{7*7}}", "${7*7}", "<%= 7*7 %>", "#{7*7}", "{{7*'7'}}", "${{7*7}}"},
		Summary:    "User input interpreted as a template expression can lead to server code execution. Never compile templates from user input; pass data as context.",
		Checks:     []string{"Find email, PDF, notification and preview templates taking user content.", "Check whether template syntax is rendered from stored fields.", "Review sandbox and engine version."},
		Validation: []string{"Confirm harmless arithmetic markers are not evaluated in rendered output.", "Verify templates are fixed server-side assets."},
		OWASP:      owaspBase + "Input_Validation_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Server%20Side%20Template%20Injection/",
		Tags:       []string{"ssti", "template", "jinja", "twig"},
	},
	{
		ID: "command-injection", Title: "OS Command Injection", Category: "Injection",
		Probes:     []string{"; echo atlas-marker", "| echo atlas-marker", "& echo atlas-marker", "$(echo atlas-marker)", "`echo atlas-marker`", "%0aecho atlas-marker"},
		Summary:    "Untrusted input reaches a shell or process arguments and runs arbitrary commands. Use argv APIs and strict allow-lists.",
		Checks:     []string{"Search exec/shell calls with interpolation.", "Check filename, host, git ref and image-conversion arguments.", "Review argument injection through values beginning with dashes."},
		Validation: []string{"Pass a harmless separator/quoting test value and verify it is passed literally.", "Confirm commands receive an argument array, not a shell string."},
		OWASP:      owaspBase + "OS_Command_Injection_Defense_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Command%20Injection/",
		Tags:       []string{"rce", "command", "shell", "komut"},
	},
	{
		ID: "open-redirect", Title: "Open Redirect", Category: "Network",
		Probes:     []string{"https://atlas-redirect-probe.invalid/", "//atlas-redirect-probe.invalid/", "/\\atlas-redirect-probe.invalid/", "https://target.example@atlas-redirect-probe.invalid/"},
		Summary:    "A redirect or return URL takes the user to an attacker-controlled origin, aiding phishing and token theft. Allow-list relative paths or trusted hosts.",
		Checks:     []string{"Find next/return_to/callback parameters and OAuth redirect URIs.", "Check protocol-relative and encoded URL forms.", "Verify redirects after login, logout and payment."},
		Validation: []string{"Try an external URL and confirm it is rejected or rewritten to a local path.", "Check OAuth redirect matching is exact."},
		OWASP:      owaspBase + "Unvalidated_Redirects_and_Forwards_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Open%20Redirect/",
		Tags:       []string{"redirect", "url", "oauth", "yonlendirme"},
	},
	{
		ID: "cors", Title: "CORS Misconfiguration", Category: "Network",
		Probes:     []string{"Origin: https://atlas-cors-probe.invalid", "Origin: null", "Origin: https://target.example.atlas-cors-probe.invalid", "preflight OPTIONS with Access-Control-Request-Method: PUT"},
		Summary:    "Reflecting arbitrary Origins or trusting the null origin exposes authenticated APIs to any site. Allow-list exact origins and only needed methods/headers.",
		Checks:     []string{"Check Access-Control-Allow-Origin reflection and credentials flag.", "Review wildcard, subdomain regex and null-origin handling.", "Check preflight and error responses for the same headers."},
		Validation: []string{"Send an evil Origin and confirm it is not reflected with credentials.", "Verify Vary: Origin and production allow-lists."},
		OWASP:      owaspBase + "Cross-Origin_Resource_Sharing_Cheat_Sheet.html",
		Payloads:   payloadsBase + "CORS%20Misconfiguration/",
		Tags:       []string{"cors", "origin", "headers", "tarayici"},
	},
	{
		ID: "graphql", Title: "GraphQL Security", Category: "API",
		Probes:     []string{"{__typename}", "{__schema{types{name}}}", "aliased repeated query fields", "query with deeply nested fragments", "batched operation array"},
		Summary:    "GraphQL endpoints need query depth/complexity limits, field-level authorization and introspection control in production.",
		Checks:     []string{"Check depth/complexity/batch limits and timeout.", "Review field resolvers for authorization at each object boundary.", "Check introspection, playground and error detail exposure."},
		Validation: []string{"Send a deeply nested or aliased query and confirm rejection.", "Test unauthorized field access with two accounts."},
		OWASP:      owaspBase + "GraphQL_Cheat_Sheet.html",
		Payloads:   payloadsBase + "GraphQL%20Injection/",
		Tags:       []string{"graphql", "api", "query"},
	},
	{
		ID: "deserialization", Title: "Insecure Deserialization", Category: "Injection",
		Probes:     []string{"serialized object with an unexpected class name", "JSON type-confusion fields", "Java serialization stream header AC ED 00 05", "PHP serialized O: marker", ".NET TypeNameHandling marker"},
		Summary:    "Deserializing untrusted data into language objects can trigger gadget chains and code execution. Prefer plain JSON with schema validation and signed payloads.",
		Checks:     []string{"Find pickle, Java serialization, YAML unsafe load, PHP unserialize and .NET formatters.", "Review session/cookie state and message queues.", "Check type metadata trust boundaries."},
		Validation: []string{"Confirm untrusted serialized input is rejected or parsed as inert data.", "Verify signatures/HMAC on stateful tokens."},
		OWASP:      owaspBase + "Deserialization_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Insecure%20Deserialization/",
		Tags:       []string{"deserialize", "pickle", "yaml", "rce"},
	},
	{
		ID: "race-conditions", Title: "Race Conditions", Category: "Logic",
		Summary:    "Concurrent requests bypass single-use checks, limits or balance updates. Make critical state transitions atomic with transactions/locks and idempotency keys.",
		Checks:     []string{"Find coupon redemption, withdrawals, invites, votes and quota enforcement.", "Check read-modify-write sequences without locking/version checks.", "Review one-time token consumption and retry handling."},
		Validation: []string{"Fire parallel requests in a test environment and verify only the allowed number succeeds.", "Confirm database uniqueness/atomic updates back the control."},
		OWASP:      owaspBase + "Race_Conditions_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Race%20Condition/",
		Tags:       []string{"race", "concurrency", "logic", "yaris"},
	},
	{
		ID: "request-smuggling", Title: "HTTP Request Smuggling", Category: "Network",
		Summary:    "Disagreement between front-end and back-end HTTP parsers lets crafted requests poison queues or bypass controls. Normalize parsing and reject ambiguous framing.",
		Checks:     []string{"Check conflicting Content-Length/Transfer-Encoding headers at proxy boundaries.", "Review HTTP/2 downgrade and hop-by-hop header handling.", "Confirm the front-end normalizes or rejects ambiguous requests."},
		Validation: []string{"Send ambiguous framing test requests to a staging proxy and verify consistent rejection.", "Check proxy/server product versions for known issues."},
		OWASP:      owaspBase + "HTTP_Headers_Cheat_Sheet.html",
		Payloads:   payloadsBase + "HTTP%20Request%20Smuggling/",
		Tags:       []string{"smuggling", "http", "proxy", "te"},
	},
	{
		ID: "business-logic", Title: "Business Logic Flaws", Category: "Logic",
		Summary:    "Valid features combine in unintended ways: negative quantities, skipped steps, currency confusion or trial abuse.",
		Checks:     []string{"Map purchase, refund, subscription and approval workflows end to end.", "Check state transitions, quantity/price validation and step skipping.", "Review role changes and multi-step approvals."},
		Validation: []string{"Replay out-of-order workflow steps in a test environment and verify the server rejects them.", "Confirm totals and entitlements are recomputed server-side."},
		OWASP:      owaspBase + "Business_Logic_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Business%20Logic%20Errors/",
		Tags:       []string{"logic", "business", "flow", "is-mantigi"},
	},
	{
		ID: "api-security", Title: "API Security", Category: "API",
		Summary:    "REST and internal APIs need consistent authentication, object/function authorization, input schemas, rate limits and minimal data exposure.",
		Checks:     []string{"Inventory versions, internal routes and deprecated endpoints.", "Check BOLA/BFLA, mass assignment and excessive data exposure.", "Review rate limits, pagination abuse and webhook signatures."},
		Validation: []string{"Run the endpoint inventory against two identities and confirm consistent authorization.", "Verify request schemas reject unknown privileged fields."},
		OWASP:      owaspBase + "REST_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase + "API%20Testing/",
		Tags:       []string{"api", "rest", "bola", "graphql"},
	},
	{
		ID: "secrets-management", Title: "Secrets Management", Category: "Configuration",
		Summary:    "Hardcoded keys, verbose dumps and weak rotation expose credentials. Keep secrets in a vault/env store, scan history and rotate on exposure.",
		Checks:     []string{"Scan source, CI logs, build artifacts and frontend bundles for keys.", "Review token scopes, expiry and rotation procedures.", "Check that errors/logs redact secrets and auth headers."},
		Validation: []string{"Confirm exposed keys are revoked/rotated, not just deleted from the latest commit.", "Verify runtime secrets come from a secret manager or environment."},
		OWASP:      owaspBase + "Secrets_Management_Cheat_Sheet.html",
		Payloads:   payloadsBase + "API%20Key%20Leaks/",
		Tags:       []string{"secrets", "keys", "tokens", "anahtar"},
	},
	{
		ID: "security-headers", Title: "Security Headers & TLS", Category: "Configuration",
		Summary:    "Defense-in-depth headers and modern TLS reduce exploitability and cookie exposure.",
		Checks:     []string{"Check CSP, HSTS, frame-ancestors, nosniff, Referrer-Policy and Permissions-Policy.", "Verify TLS versions, certificate validation and cookie Secure/HttpOnly/SameSite flags.", "Review CORS and cache headers for sensitive responses."},
		Validation: []string{"Inspect headers on HTML, API and error responses in production-like config.", "Confirm HSTS only after HTTPS works on all subdomains."},
		OWASP:      owaspBase + "HTTP_Headers_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"headers", "tls", "csp", "hsts", "basliklar"},
	},
	{
		ID: "input-validation", Title: "Input Validation", Category: "Input",
		Summary:    "Validate type, length, range and encoding at every boundary with allow-lists; don't rely on client-side checks or blocklists.",
		Checks:     []string{"Check server-side schema validation for JSON, forms, query params and headers.", "Review file names, Unicode normalization and numeric overflow.", "Verify errors do not leak stack traces or internal paths."},
		Validation: []string{"Send boundary and malformed values and confirm clean 4xx responses.", "Confirm canonicalization happens before validation."},
		OWASP:      owaspBase + "Input_Validation_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"validation", "input", "schema", "dogrulama"},
	},
	{
		ID: "logging-monitoring", Title: "Logging & Monitoring", Category: "Operations",
		Summary:    "Security events must be logged with context, protected from injection/leakage and monitored for abuse.",
		Checks:     []string{"Check auth failures, authorization denials, admin actions and config changes are logged.", "Review log injection and sensitive-data redaction.", "Verify alerting, retention and tamper protection."},
		Validation: []string{"Trigger a test auth failure and confirm a structured event without secrets.", "Check audit logs cover privileged actions."},
		OWASP:      owaspBase + "Logging_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"logging", "monitoring", "audit", "kayit"},
	},
	{
		ID: "oauth-oidc", Title: "OAuth 2.0 & OpenID Connect", Category: "Identity",
		Summary:    "OAuth and OIDC failures come from redirect URI mistakes, missing state/PKCE, token leakage and trusting unverified identity claims.",
		Checks:     []string{"Verify exact redirect URI matching, state and PKCE on authorization code flows.", "Review token audience, issuer, scope, expiry and storage; reject implicit and password grants.", "Check account linking and email_verified handling for pre-registration takeovers."},
		Validation: []string{"Try a mismatched redirect_uri and missing state in a test client; expect rejection.", "Confirm tokens are bound to audience and a leaked token can be revoked."},
		OWASP:      owaspBase + "OAuth_2.0_Cheat_Sheet.html",
		Payloads:   payloadsBase + "OAuth%20Misconfiguration/",
		Tags:       []string{"oauth", "oidc", "sso", "redirect", "identity"},
	},
	{
		ID: "session-management", Title: "Session Management", Category: "Session",
		Summary:    "Sessions must have high-entropy identifiers, safe cookie attributes, rotation on privilege change and server-side invalidation on logout.",
		Checks:     []string{"Inspect cookie flags: Secure, HttpOnly, SameSite, Path, Domain and prefix usage.", "Check rotation after login, MFA and role change plus logout/idle expiry.", "Review session storage, fixation and concurrent session limits."},
		Validation: []string{"Reuse an old session id after logout and confirm it is rejected.", "Verify a new session id is issued after privilege elevation."},
		OWASP:      owaspBase + "Session_Management_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Account%20Takeover/",
		Tags:       []string{"session", "cookie", "samesite", "logout", "oturum"},
	},
	{
		ID: "clickjacking", Title: "Clickjacking / UI Redressing", Category: "Client",
		Summary:    "Framing an application lets attackers overlay UI to trick users into clicks. Prefer CSP frame-ancestors, with X-Frame-Options as legacy fallback.",
		Checks:     []string{"Check frame-ancestors on HTML responses and X-Frame-Options compatibility.", "Count in-app frames, OAuth popups and payment widgets before blocking framing.", "Review state-changing actions reachable by a single click without confirmation."},
		Validation: []string{"Embed a test page in a same-origin/third-party iframe and confirm it is blocked.", "Verify sensitive actions require re-authentication or explicit confirmation."},
		OWASP:      owaspBase + "Clickjacking_Defense_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Clickjacking/",
		Tags:       []string{"clickjacking", "iframe", "frame-ancestors", "ui"},
	},
	{
		ID: "subdomain-takeover", Title: "Subdomain Takeover", Category: "DNS",
		Summary:    "Dangling DNS records pointing at deprovisioned cloud or SaaS resources let someone else claim the subdomain and host content under your origin.",
		Checks:     []string{"Compare DNS CNAME/A records with live cloud, PaaS and SaaS resources.", "Watch for unclaimed errors from GitHub Pages, S3, Azure, Heroku, Vercel and CDN providers.", "Include certificate transparency and old deployment inventories."},
		Validation: []string{"Confirm dangling targets return a provider-specific unclaimed-resource error.", "Remove the record or claim the resource, then re-run DNS resolution."},
		OWASP:      owaspBase + "Configuration_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Domain%20Takeover/",
		Tags:       []string{"subdomain", "dns", "cname", "takeover", "cloud"},
	},
	{
		ID: "cloud-storage", Title: "Cloud Storage & Metadata Exposure", Category: "Cloud",
		Summary:    "Public buckets, permissive object ACLs and reachable instance metadata leak data or credentials.",
		Checks:     []string{"Check bucket/container policies, public access blocks, versioning and encryption.", "Review signed URL expiry and object listing permissions.", "Verify workloads cannot reach instance metadata or can only receive scoped credentials."},
		Validation: []string{"Request a known private object unauthenticated and expect denial.", "Confirm metadata endpoints are blocked from untrusted process contexts."},
		OWASP:      "https://owasp.org/www-project-cloud-native-application-security-top-10/",
		Payloads:   payloadsBase + "Server%20Side%20Request%20Forgery/",
		Tags:       []string{"cloud", "s3", "bucket", "metadata", "bulut"},
	},
	{
		ID: "container-kubernetes", Title: "Containers & Kubernetes", Category: "Cloud",
		Summary:    "Container and cluster risks include privileged pods, host mounts, weak RBAC, exposed dashboards and mutable images.",
		Checks:     []string{"Check securityContext, root users, capability drops and read-only filesystems.", "Review RBAC, service-account token mounts, network policies and secrets.", "Check image provenance, digest pinning and admission controls."},
		Validation: []string{"Lint manifests and attempt a pod spec that violates the policy; expect rejection.", "Confirm a compromised pod cannot list cluster secrets or reach the API server."},
		OWASP:      owaspBase + "Kubernetes_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"container", "docker", "kubernetes", "k8s", "rbac"},
	},
	{
		ID: "ci-cd-security", Title: "CI/CD Pipeline Security", Category: "Supply Chain",
		Summary:    "Pipelines often hold deploy credentials and run untrusted pull-request code. Limit token permissions, pin actions and isolate privileged jobs.",
		Checks:     []string{"Check workflow triggers on untrusted PRs with secrets or write tokens.", "Pin third-party actions/images by digest and review scripts they run.", "Review artifact trust, cache poisoning and environment protection rules."},
		Validation: []string{"Verify a fork PR cannot read repository secrets or push packages.", "Confirm release jobs require protected environment approval."},
		OWASP:      owaspBase + "CI_CD_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"ci", "cd", "pipeline", "github-actions", "supply-chain"},
	},
	{
		ID: "dependency-supply-chain", Title: "Dependency & Supply-Chain Security", Category: "Supply Chain",
		Summary:    "Vulnerable, typosquatted or hijacked dependencies can execute at install time and in production. Lock, verify and minimize dependency trust.",
		Checks:     []string{"Review lockfiles, registries, replace directives and unpinned versions.", "Check install scripts, dependency confusion exposure and abandoned packages.", "Verify SBOM/provenance and vulnerability reachability."},
		Validation: []string{"Run dependency and secret scanning in CI and confirm a known fix updates the lockfile.", "Check that private package scopes are configured only in trusted registries."},
		OWASP:      owaspBase + "Vulnerable_Dependency_Management_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"dependency", "supply-chain", "sbom", "typosquatting", "bagimlilik"},
	},
	{
		ID: "nosql-injection", Title: "NoSQL Injection", Category: "Injection",
		Probes:     []string{"{\"$ne\": null}", "{\"$gt\": \"\"}", "{\"$regex\": \".*\"}", "username[$ne]=x", "{\"$where\": \"return true\"}"},
		Summary:    "Query objects, operator injection and JavaScript evaluation in NoSQL databases can bypass filters or expose data.",
		Checks:     []string{"Check whether request JSON objects reach MongoDB/Mongoose filters unsanitized.", "Look for $where, mapReduce and server-side JS evaluation.", "Review authentication queries and type validation for query parameters."},
		Validation: []string{"Send an operator-shaped object in a test endpoint and confirm it is rejected or coerced safely.", "Verify parameters are cast to scalar types before querying."},
		OWASP:      owaspBase + "Injection_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "NoSQL%20Injection/",
		Tags:       []string{"nosql", "mongo", "mongodb", "injection", "operator"},
	},
	{
		ID: "ldap-xpath-injection", Title: "LDAP, XPath & Expression Injection", Category: "Injection",
		Probes:     []string{"*)(uid=*))(|(uid=*", "admin)(|(password=*))", "' or '1'='1", "'] | //* | //*['", "${7*7}"},
		Summary:    "Untrusted values interpreted inside LDAP filters, XPath expressions or expression languages alter query logic.",
		Checks:     []string{"Find LDAP search filters built with string concatenation.", "Review XML/XPath lookups and expression engines (SpEL, OGNL, JEXL, EL).", "Check escaping and allow-listing for DN attributes and search bases."},
		Validation: []string{"Confirm special characters in a test value are escaped, not interpreted.", "Verify expression inputs are data, not evaluated code."},
		OWASP:      owaspBase + "LDAP_Injection_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "LDAP%20Injection/",
		Tags:       []string{"ldap", "xpath", "expression", "injection", "spel"},
	},
	{
		ID: "prototype-pollution", Title: "Prototype Pollution", Category: "Client",
		Probes:     []string{"{\"__proto__\":{\"atlasProbe\":\"1\"}}", "{\"constructor\":{\"prototype\":{\"atlasProbe\":\"1\"}}}", "a[__proto__][atlasProbe]=1"},
		Summary:    "Recursive merges or path setters on untrusted JSON can modify JavaScript object prototypes and influence later logic or templating.",
		Checks:     []string{"Find recursive merge/clone helpers and dynamic path setters accepting user JSON.", "Check for __proto__, constructor.prototype and prototype keys.", "Trace polluted properties into auth checks, DOM sinks or child_process options."},
		Validation: []string{"Submit a safe JSON payload with __proto__ keys and confirm it is dropped.", "Confirm merge utilities create null-prototype objects or use allow-listed schemas."},
		OWASP:      owaspBase + "Input_Validation_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Prototype%20Pollution/",
		Tags:       []string{"prototype", "javascript", "node", "pollution", "merge"},
	},
	{
		ID: "websocket-security", Title: "WebSocket Security", Category: "Network",
		Summary:    "WebSocket endpoints bypass many HTTP middleware checks and need origin validation, authentication on every message and message-level authorization.",
		Checks:     []string{"Check Origin validation during handshake and CSWSH risk with cookies.", "Verify each message authorizes the sender and subscribed channel.", "Review rate/size limits and input validation for message payloads."},
		Validation: []string{"Connect from a foreign origin with cookies and confirm rejection.", "Confirm one user cannot subscribe to another tenant's channel."},
		OWASP:      owaspBase + "HTML5_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Web%20Sockets/",
		Tags:       []string{"websocket", "ws", "origin", "realtime", "csrf"},
	},
	{
		ID: "host-header-injection", Title: "Host Header Injection & Cache Poisoning", Category: "Network",
		Probes:     []string{"Host: atlas-host-probe.invalid", "X-Forwarded-Host: atlas-host-probe.invalid", "X-Forwarded-For: 127.0.0.1", "X-Original-URL: /admin", "X-Rewrite-URL: /admin"},
		Summary:    "Trusting the Host or X-Forwarded-* headers can poison password-reset links, routing, caches and absolute URLs.",
		Checks:     []string{"Verify reset/invite links use a configured canonical origin, not the request Host.", "Check trusted proxy configuration for X-Forwarded-Host/Proto and cache keys.", "Review virtual-host routing and CDN cache decorrelation."},
		Validation: []string{"Send a spoofed Host/X-Forwarded-Host and confirm generated links and caches ignore it.", "Check response caches include the right keying headers."},
		OWASP:      owaspBase + "HTTP_Headers_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Web%20Cache%20Deception/",
		Tags:       []string{"host", "cache", "poisoning", "proxy", "reset"},
	},
	{
		ID: "mass-assignment", Title: "Mass Assignment", Category: "Authorization",
		Summary:    "Binding request bodies straight into models lets clients set roles, tenant IDs, prices or approval flags.",
		Checks:     []string{"Compare request DTOs/schemas with model fields and find privileged fields.", "Check update handlers for nested objects and field allow-lists.", "Review framework binding configuration and validation error leaks."},
		Validation: []string{"Submit privileged fields in a test update and confirm they are ignored or rejected.", "Verify role/tenant changes require a dedicated authorized endpoint."},
		OWASP:      owaspBase + "Mass_Assignment_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Mass%20Assignment/",
		Tags:       []string{"mass-assignment", "binding", "dto", "role", "yetki"},
	},
	{
		ID: "llm-agent-security", Title: "LLM & Agent Application Security", Category: "AI",
		Summary:    "LLM and agent applications face prompt injection, tool/action misuse, data exfiltration and unsafe autonomy. Treat model output as untrusted input.",
		Checks:     []string{"Check boundaries between untrusted content and instructions: tools, browsing, files, email and retrieved documents.", "Review tool permissions, confirmation gates, allow-lists and maximum autonomy for side effects.", "Check prompt/output logging, tenant isolation and secret exposure to model providers."},
		Validation: []string{"Place indirect injection text in a fetched document and confirm tools refuse unauthorized actions.", "Verify destructive actions require explicit approval and stay scoped to the workspace."},
		OWASP:      owaspBase + "LLM_AI_Agent_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Prompt%20Injection/",
		Tags:       []string{"llm", "ai", "agent", "prompt-injection", "tool", "mcp"},
	},
	{
		ID: "cryptography-secrets", Title: "Cryptography & Secret Storage", Category: "Cryptography",
		Summary:    "Weak password hashing, broken randomness, static IVs and unauthenticated encryption undermine confidentiality and integrity.",
		Checks:     []string{"Check password KDF (Argon2id/bcrypt/scrypt/PBKDF2) parameters and salts.", "Review AEAD usage, unique nonces, key management and rotation.", "Look for secrets in source, logs, build args and client bundles."},
		Validation: []string{"Verify a known password hash uses a modern adaptive KDF with a per-password salt.", "Confirm tampered ciphertext is rejected and secrets are redacted from logs."},
		OWASP:      owaspBase + "Cryptographic_Storage_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Encoding%20and%20Encryption%20Bypass/",
		Tags:       []string{"crypto", "hash", "aes", "nonce", "kdf", "kripto"},
	},
	{
		ID: "error-handling-debug", Title: "Error Handling & Debug Exposure", Category: "Configuration",
		Summary:    "Verbose errors, stack traces, debug endpoints and directory listings reveal internals and sometimes secrets.",
		Checks:     []string{"Check production error pages, API envelopes and correlation IDs.", "Review pprof, actuator, debug routes, source maps and directory indexes.", "Check that logs omit stack traces with secrets and tokens."},
		Validation: []string{"Trigger a test error in production-like mode and confirm the response is generic.", "Confirm debug endpoints require admin access or are disabled."},
		OWASP:      owaspBase + "Error_Handling_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"error", "debug", "stacktrace", "exposure", "hata"},
	},
	{
		ID: "rate-limiting-abuse", Title: "Rate Limiting & Credential Abuse", Category: "Authentication",
		Summary:    "Missing or spoofable rate limits enable credential stuffing, OTP brute force, enumeration and resource exhaustion.",
		Checks:     []string{"Identify limits on login, OTP, password reset, invitation and expensive endpoints.", "Check limit keys use authenticated identity plus IP behind trusted proxies, not spoofable headers alone.", "Review lockout/backoff behavior and enumeration differences."},
		Validation: []string{"Send a small burst in a test environment and confirm 429 with bounded impact.", "Confirm identical errors/timings for existing and missing accounts."},
		OWASP:      owaspBase + "Credential_Stuffing_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Account%20Takeover/",
		Tags:       []string{"rate-limit", "bruteforce", "otp", "enumeration", "abuse"},
	},
	{
		ID: "backup-file-exposure", Title: "Backup & Configuration File Exposure", Category: "Configuration",
		Summary:    "Editors, deployment scripts and archives leave .env, .git, .svn, database dumps, config.json.bak and zip backups reachable from the web root, exposing secrets and source code.",
		Checks:     []string{"Check the web root for dotfiles, VCS metadata, editor swap files, archives, SQL dumps and config backups.", "Review build/deploy pipelines and web server rules that deny hidden files and backup extensions.", "Rotate any credentials found in exposed .env, config or CI files."},
		Validation: []string{"Request the known backup path in an authorized test deployment and confirm the server returns 403/404, not file content.", "Confirm deploy artifacts are written outside the public web root."},
		Probes:     []string{"/.env", "/.env.bak", "/.git/HEAD", "/.svn/entries", "/backup.zip", "/config.json.bak", "/dump.sql", "/.DS_Store"},
		OWASP:      owaspBase + "Secrets_Management_Cheat_Sheet.html",
		Payloads:   payloadsBase,
		Tags:       []string{"backup", "exposure", "env", "git", "config", "yedek"},
	},
	{
		ID: "source-map-exposure", Title: "Source Map & Debug Artifact Exposure", Category: "Configuration",
		Summary:    "JavaScript source maps, bundle stats and framework debug endpoints can reveal unreleased source, internal API paths and secrets shipped to browsers.",
		Checks:     []string{"Check build output for .map files and sourceMappingURL comments in production bundles.", "Review framework debug endpoints, profilers, hot-reload sockets and admin consoles enabled in production.", "Scan production assets for accidental secrets and internal service names."},
		Validation: []string{"Request a production bundle's sourceMappingURL and confirm the map is not publicly served.", "Confirm debug/profiler routes require admin access or are disabled in production builds."},
		Probes:     []string{"<script>.map", "//# sourceMappingURL=", "/_next/static/", "/__webpack_hmr", "/debug/pprof/", "/actuator/env"},
		OWASP:      owaspBase + "HTML5_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"sourcemap", "javascript", "debug", "exposure", "bundle"},
	},
	{
		ID: "http-methods", Title: "HTTP Method Handling", Category: "Network",
		Summary:    "Over-permissive verbs such as PUT, DELETE, TRACE or WebDAV methods can enable file uploads, cross-site tracing or bypass path/method-based authorization.",
		Checks:     []string{"Enumerate allowed methods with OPTIONS and test TRACE, PUT, DELETE, PATCH and WebDAV verbs.", "Check method-override headers (X-HTTP-Method-Override) and path rewrite headers.", "Verify authorization applies to every verb, not just GET/POST."},
		Validation: []string{"Send OPTIONS/TRACE to a test endpoint and confirm only required methods are allowed.", "Confirm a method swap still enforces authentication and authorization."},
		Probes:     []string{"OPTIONS *", "TRACE /", "PUT /atlas-probe.txt", "DELETE /atlas-probe.txt", "PROPFIND /", "X-HTTP-Method-Override: DELETE"},
		OWASP:      owaspBase + "REST_Security_Cheat_Sheet.html",
		Payloads:   payloadsBase,
		Tags:       []string{"http", "methods", "trace", "webdav", "options", "metot"},
	},
	{
		ID: "web-cache-deception", Title: "Web Cache Deception & Poisoning", Category: "Network",
		Summary:    "Caches keyed on a different path, extension or unkeyed header can store authenticated responses or attacker-influenced content and serve them to other users.",
		Checks:     []string{"Test whether authenticated responses are cached when a static suffix or extra path segment is appended.", "Identify unkeyed headers reflected into responses and check cache-key configuration.", "Review CDN/reverse-proxy cache rules for cookies, Authorization and Vary handling."},
		Validation: []string{"Request a test account's private page with a static suffix and confirm a second client cannot retrieve the cached copy.", "Send two requests differing only in a probe header and confirm the cache does not share the response."},
		Probes:     []string{"/account/profile/atlas-probe.css", "/account/profile;atlas-probe.js", "X-Forwarded-Host: atlas-cache-probe.invalid", "X-Forwarded-Scheme: http", "X-Original-URL: /atlas-probe"},
		OWASP:      owaspBase + "HTTP_Headers_Cheat_Sheet.html",
		Payloads:   payloadsBase + "Web%20Cache%20Deception/",
		Tags:       []string{"cache", "cdn", "deception", "poisoning", "proxy"},
	},
	{
		ID: "email-security", Title: "Email Security & Header Injection", Category: "Configuration",
		Summary:    "Missing SPF/DKIM/DMARC lets attackers spoof domains, while CRLF injection in recipient or subject fields can add headers, redirect mail or inject bodies.",
		Checks:     []string{"Review SPF, DKIM and DMARC records and alignment/enforcement policy.", "Check all mail-sending fields for CRLF and header injection, especially contact and invite forms.", "Verify reset/invite links use configured canonical origins and expiring tokens."},
		Validation: []string{"Confirm a test input containing CRLF does not add headers or a second recipient.", "Inspect DNS TXT records for SPF/DMARC and verify DKIM signing on a test message."},
		Probes:     []string{"\r\nBcc: atlas-probe@example.invalid", "%0d%0aBcc:atlas-probe@example.invalid", "test@example.invalid\r\nSubject: atlas-probe", "v=DMARC1; p=none", "v=spf1 -all"},
		OWASP:      owaspBase,
		Payloads:   payloadsBase + "Methodology%20and%20Resources/",
		Tags:       []string{"email", "smtp", "spf", "dkim", "dmarc", "crlf", "header"},
	},
	{
		ID: "csv-injection", Title: "CSV / Formula Injection", Category: "Input",
		Summary:    "Spreadsheet applications evaluate cells starting with =, +, - or @ when exported data is opened, enabling command or data exfiltration formulas.",
		Checks:     []string{"Find exports (CSV, XLSX, reports) that include user-controlled free text.", "Check escaping or prefixing of leading =, +, -, @, tab and carriage return characters.", "Review import flows that execute formulas or external links."},
		Validation: []string{"Export a test record whose field starts with =1+1 and confirm the spreadsheet treats it as text.", "Confirm exported cells are prefixed or quoted per the documented policy."},
		Probes:     []string{"=1+1", "+1+1", "-1+1", "@SUM(1,1)", "\t=1+1", "\r=1+1"},
		OWASP:      owaspBase + "Injection_Prevention_Cheat_Sheet.html",
		Payloads:   payloadsBase + "CSV%20Injection/",
		Tags:       []string{"csv", "excel", "formula", "export", "injection"},
	},
	{
		ID: "file-inclusion", Title: "Local & Remote File Inclusion", Category: "Input",
		Summary:    "Included paths built from parameters let attackers read local files or load remote code when wrappers or remote includes are enabled.",
		Checks:     []string{"Find include/require/template/render parameters and language-specific path handling.", "Check allow-lists, base-directory confinement and whether remote URLs or stream wrappers are enabled.", "Review upload/temp directories for included file placement."},
		Validation: []string{"Request a harmless existing file with a traversal probe and confirm it is rejected.", "Confirm only allow-listed template identifiers are accepted."},
		Probes:     []string{"../", "/etc/passwd", "php://filter/convert.base64-encode/resource=index", "file:///etc/hostname", "http://127.0.0.1:PORT/probe"},
		OWASP:      owaspBase + "Input_Validation_Cheat_Sheet.html",
		Payloads:   payloadsBase + "File%20Inclusion/",
		Tags:       []string{"lfi", "rfi", "include", "traversal", "dosya"},
	},
	{
		ID: "insecure-randomness", Title: "Insecure Randomness & Token Predictability", Category: "Cryptography",
		Summary:    "Tokens, reset codes, session identifiers and OTPs generated with non-cryptographic PRNGs or low entropy can be predicted or brute-forced.",
		Checks:     []string{"Inspect token generation for math.random-style PRNGs, timestamps, counters or short lengths.", "Check entropy of password-reset, invite, API-key and session tokens.", "Verify OTP attempt limits and single-use invalidation."},
		Validation: []string{"Collect several test tokens and confirm they are long, random and non-sequential.", "Confirm reset/OTP tokens expire and are invalidated after use."},
		Probes:     []string{"collect 10 tokens and compare length/entropy", "check for time-based or sequential tokens", "replay a used reset token", "burst-test OTP attempts in a test account"},
		OWASP:      owaspBase + "Cryptographic_Storage_Cheat_Sheet.html",
		Payloads:   payloadsBase,
		Tags:       []string{"random", "token", "entropy", "otp", "reset", "prng"},
	},
}

// Topics returns a copy of every built-in topic.
func Topics() []Topic {
	out := make([]Topic, len(topics))
	copy(out, topics)
	return out
}

// FindTopic looks up a topic by its slug (case-insensitive).
func FindTopic(id string) (Topic, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, topic := range topics {
		if topic.ID == want {
			return topic, true
		}
	}
	return Topic{}, false
}

// SearchTopics ranks topics by keyword matches in title, summary, checks,
// tags and category. An empty query returns every topic in registration order.
func SearchTopics(query string, limit int) []Topic {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		if len(topics) < limit {
			limit = len(topics)
		}
		out := make([]Topic, limit)
		copy(out, topics[:limit])
		return out
	}
	terms := strings.Fields(query)
	type scored struct {
		score int
		index int
		topic Topic
	}
	matches := make([]scored, 0, len(topics))
	for i, topic := range topics {
		haystack := strings.ToLower(topic.ID + " " + topic.Title + " " + topic.Category + " " + topic.Summary + " " + strings.Join(topic.Tags, " ") + " " + strings.Join(topic.Checks, " ") + " " + strings.Join(topic.Probes, " "))
		score := 0
		all := true
		for _, term := range terms {
			if strings.Contains(haystack, term) {
				score += 10
				if strings.Contains(strings.ToLower(topic.Title+" "+strings.Join(topic.Tags, " ")), term) {
					score += 5
				}
				if strings.Contains(strings.ToLower(topic.ID), term) {
					score += 5
				}
			} else {
				all = false
			}
		}
		if !all && len(terms) > 1 {
			// Fall back to any-term matching with a lower score when not
			// every term matches.
			score = 0
			for _, term := range terms {
				if strings.Contains(haystack, term) {
					score += 2
				}
			}
		}
		if score > 0 {
			matches = append(matches, scored{score: score, index: i, topic: topic})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score == matches[j].score {
			return matches[i].index < matches[j].index
		}
		return matches[i].score > matches[j].score
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]Topic, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.topic)
	}
	return out
}
