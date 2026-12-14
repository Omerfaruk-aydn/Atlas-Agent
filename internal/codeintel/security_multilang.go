package codeintel

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type securityFileTarget struct {
	path string
	lang string
}

const maxSecurityFileSize = 1 << 20 // 1 MiB

var securitySkipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true,
	"build": true, "target": true, ".venv": true, "venv": true,
	"__pycache__": true, ".next": true, ".nuxt": true, "coverage": true,
	".idea": true, ".vscode": true, "testdata": true, ".terraform": true,
}

func collectSecurityFiles(root string, opts SecurityScanOptions) ([]securityFileTarget, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("cannot scan %s: %w", root, err)
	}
	if !info.IsDir() {
		lang := detectSecurityLanguage(root)
		if lang == "" {
			return nil, fmt.Errorf("%s is not a supported source or configuration file", root)
		}
		if !languageAllowed(lang, opts.Languages) {
			return nil, nil
		}
		return []securityFileTarget{{path: root, lang: lang}}, nil
	}

	var targets []securityFileTarget
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if securitySkipDirs[name] {
				return filepath.SkipDir
			}
			// Allow .github (for workflow YAML scanning) while skipping other dotfiles.
			if path != root && strings.HasPrefix(name, ".") && name != ".github" {
				return filepath.SkipDir
			}
			return nil
		}

		lang := detectSecurityLanguage(path)
		if lang == "" || !languageAllowed(lang, opts.Languages) {
			return nil
		}
		if !opts.IncludeTests && isSecurityTestFile(path, lang) {
			return nil
		}
		if fi, statErr := d.Info(); statErr == nil && fi.Size() > maxSecurityFileSize {
			return nil
		}
		targets = append(targets, securityFileTarget{path: path, lang: lang})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return targets, nil
}

func languageAllowed(lang string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(a), lang) {
			return true
		}
	}
	return false
}

func detectSecurityLanguage(path string) string {
	slash := strings.ToLower(filepath.ToSlash(path))
	base := strings.ToLower(filepath.Base(path))

	if strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".min.css") {
		return ""
	}
	if base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") || strings.HasSuffix(base, ".dockerfile") {
		return "dockerfile"
	}
	if strings.Contains(slash, "/.github/workflows/") && (strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")) {
		return "github-actions"
	}

	switch strings.ToLower(filepath.Ext(base)) {
	case ".go":
		return "go"
	case ".ts", ".tsx", ".mts", ".cts":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	default:
		return ""
	}
}

func isSecurityTestFile(path, lang string) bool {
	lower := strings.ToLower(filepath.ToSlash(path))
	base := strings.ToLower(filepath.Base(path))
	if strings.Contains(lower, "/__tests__/") || strings.Contains(lower, "/fixtures/") || strings.Contains(lower, "/testdata/") {
		return true
	}
	switch lang {
	case "go":
		return strings.HasSuffix(base, "_test.go")
	case "typescript", "javascript":
		return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.")
	case "python":
		return strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py")
	case "rust":
		return strings.HasSuffix(base, "_test.rs") || strings.Contains(lower, "/tests/")
	default:
		return false
	}
}

func hasSecuritySuppression(line string) bool {
	lower := strings.ToLower(line)
	return strings.Contains(lower, "atlas:ignore-security") || strings.Contains(lower, "nosec")
}

var (
	reCredentialAssign = regexp.MustCompile(`(?i)\b([a-z0-9_]*(?:password|passwd|secret|api_?key|token|private_?key)[a-z0-9_]*)\b\s*[:=]\s*(['"` + "`" + `])([^'"` + "`" + `\r\n]{8,})['"` + "`" + `]`)
	reJSInputSource    = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s*=\s*(?:await\s+)?(?:req\.(?:body|query|params|headers)|request\.(?:json|formData|headers|url)|searchParams\.get|window\.location)`)
	reJSXSS            = regexp.MustCompile(`dangerouslySetInnerHTML\s*=\s*\{\s*\{\s*__html\s*:|\.\s*innerHTML\s*=|\bdocument\.write\s*\(`)
	reJSEval           = regexp.MustCompile(`\b(?:eval|new\s+Function)\s*\(`)
	reJSExecDynamic    = regexp.MustCompile(`\b(?:exec|execSync)\s*\(\s*(?:` + "`" + `[^` + "`" + `]*\$\{[^}]+\}|[^)]*\+\s*[a-zA-Z_])`)
	reJSShellTrue      = regexp.MustCompile(`\b(?:spawn|spawnSync|execFile|execFileSync)\s*\([^)]*shell\s*:\s*true`)
	reJSSQLDynamic     = regexp.MustCompile(`\.\s*(?:query|execute|raw|prepare)\s*\(\s*(?:` + "`" + `[^` + "`" + `]*\b(?:SELECT|INSERT|UPDATE|DELETE)\b[^` + "`" + `]*\$\{|['"][^'"]*\b(?:SELECT|INSERT|UPDATE|DELETE)\b[^'"]*['"]\s*\+)`)
	reJSInsecureTLS    = regexp.MustCompile(`rejectUnauthorized\s*:\s*false|NODE_TLS_REJECT_UNAUTHORIZED\s*=\s*['"]0['"]`)
	reJSPathCall       = regexp.MustCompile(`\b(?:fs\.(?:readFile|readFileSync|writeFile|writeFileSync|createReadStream)|res\.sendFile)\s*\(\s*([^,)]+)`)
	reJSSSRFCall       = regexp.MustCompile(`\b(?:fetch|axios(?:\.(?:get|post|put|delete|request))?)\s*\(\s*([^,)]+)`)
	reJSWeakCrypto     = regexp.MustCompile(`createHash\s*\(\s*['"](?:md5|sha1)['"]\s*\)`)
	reJSProtoPollution = regexp.MustCompile(`__proto__|constructor\.prototype`)

	rePyInputSource = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s*=\s*(?:request\.(?:args|form|json|values|headers|files)|sys\.argv|input\s*\()`)
	rePyEvalExec    = regexp.MustCompile(`\b(?:eval|exec)\s*\(`)
	rePyOSSystem    = regexp.MustCompile(`\bos\.system\s*\(`)
	rePyShellTrue   = regexp.MustCompile(`\bsubprocess\.(?:run|Popen|call|check_output|check_call)\s*\([^)]*shell\s*=\s*True`)
	rePyPickle      = regexp.MustCompile(`\bpickle\.loads?\s*\(`)
	rePyUnsafeYAML  = regexp.MustCompile(`\byaml\.load\s*\([^)]*\)`)
	rePySQLDynamic  = regexp.MustCompile(`\.\s*execute\s*\(\s*(?:f['"]|['"][^'"]*\b(?:SELECT|INSERT|UPDATE|DELETE)\b[^'"]*['"]\s*(?:%|\+|\.format\())`)
	rePyInsecureTLS = regexp.MustCompile(`verify\s*=\s*False|_create_unverified_context`)
	rePyWeakCrypto  = regexp.MustCompile(`\bhashlib\.(?:md5|sha1)\s*\(`)

	reRustShellFormat = regexp.MustCompile(`Command::new\s*\(\s*"(?:sh|bash|cmd)"\s*\).*format!`)
	reRustInsecureTLS = regexp.MustCompile(`danger_accept_invalid_certs\s*\(\s*true\s*\)`)
	reRustSQLFormat   = regexp.MustCompile(`\.\s*(?:query|execute)\s*\(\s*&?\s*format!\s*\(\s*"[^"]*\b(?:SELECT|INSERT|UPDATE|DELETE)\b`)

	reDockerPipeShell  = regexp.MustCompile(`(?i)^\s*RUN\b.*(?:curl|wget)[^|]*\|\s*(?:ba)?sh\b`)
	reDockerSecretArg  = regexp.MustCompile(`(?i)^\s*(?:ENV|ARG)\s+([a-z0-9_]*(?:password|passwd|secret|api_?key|token|private_?key)[a-z0-9_]*)\s*[=\s]\s*([^\s#]+)`)
	reDockerLatestTag  = regexp.MustCompile(`(?i)^\s*FROM\s+[^\s:]+:latest(?:\s|$)`)
	reDockerUser       = regexp.MustCompile(`(?i)^\s*USER\s+([^\s#]+)`)
	reGHUntrustedInput = regexp.MustCompile(`\$\{\{\s*(?:github\.event\.(?:issue|pull_request|comment|review|discussion|head_commit|commits|workflow_run)\.[^}]+|github\.head_ref)\s*\}\}`)
	reGHWriteAll       = regexp.MustCompile(`(?i)^\s*permissions\s*:\s*write-all\b`)
	reGHUnpinnedAction = regexp.MustCompile(`(?i)^\s*(?:-\s*)?uses\s*:\s*([^@\s]+)@(?:main|master)\b`)
)

func scanMultiLangSource(path, lang string, src []byte) []SecurityFinding {
	lines := strings.Split(string(src), "\n")
	switch lang {
	case "typescript", "javascript":
		return scanJSOrTS(path, lang, lines)
	case "python":
		return scanPython(path, lines)
	case "rust":
		return scanRust(path, lines)
	case "dockerfile":
		return scanDockerfile(path, lines)
	case "github-actions":
		return scanGitHubActions(path, lines)
	default:
		return nil
	}
}

func scanJSOrTS(path, lang string, lines []string) []SecurityFinding {
	var findings []SecurityFinding
	tainted := map[string]string{}

	for i, raw := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}

		if m := reJSInputSource.FindStringSubmatch(raw); len(m) == 2 {
			tainted[m[1]] = m[1] + " (request input)"
		}

		if f, ok := matchHardcodedCredLine(path, lang, lineNo, raw); ok {
			findings = append(findings, f)
		}
		if reJSXSS.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "xss-risk",
				Severity:    "high",
				CWE:         "CWE-79",
				OWASP:       "A03:2021-Injection",
				Language:    lang,
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Direct DOM/HTML injection sinks (dangerouslySetInnerHTML, innerHTML, document.write) risk XSS",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use framework text binding or sanitize HTML with DOMPurify before rendering.",
			})
		}
		if reJSEval.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "code-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-94",
				OWASP:       "A03:2021-Injection",
				Language:    lang,
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Dynamic code evaluation (eval / new Function) allows arbitrary JavaScript execution",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Remove eval/new Function and use structured JSON parsing or explicit dispatch.",
			})
		}
		if reJSExecDynamic.MatchString(raw) || reJSShellTrue.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "command-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-78",
				OWASP:       "A03:2021-Injection",
				Language:    lang,
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Child process invoked via shell interpolation or shell: true",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use execFile/spawn with an argument array and shell: false.",
			})
		}
		if reJSSQLDynamic.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "sql-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-89",
				OWASP:       "A03:2021-Injection",
				Language:    lang,
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "SQL query constructed with template interpolation or string concatenation",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Pass bound parameters ($1, ?) instead of interpolating variables into SQL.",
			})
		}
		if reJSInsecureTLS.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "insecure-tls",
				Severity:    "high",
				CWE:         "CWE-295",
				OWASP:       "A07:2021-Identification and Authentication Failures",
				Language:    lang,
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "TLS certificate validation disabled (rejectUnauthorized: false / NODE_TLS_REJECT_UNAUTHORIZED=0)",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Remove TLS verification bypass and trust the proper CA certificate.",
			})
		}
		if m := reJSPathCall.FindStringSubmatch(raw); len(m) == 2 {
			if flow := matchInlineOrTaintedExpr(m[1], tainted, `req\.(?:params|query|body)`); flow != "" {
				findings = append(findings, SecurityFinding{
					Kind:        "path-traversal-risk",
					Severity:    "high",
					CWE:         "CWE-22",
					OWASP:       "A01:2021-Broken Access Control",
					Language:    lang,
					Confidence:  "high",
					File:        path,
					Line:        lineNo,
					Message:     "Filesystem path comes from request input without path normalization and base-dir containment",
					Snippet:     clipSnippet(trimmed),
					TaintFlow:   flow + " -> fs/sendFile",
					Remediation: "Resolve with path.resolve(baseDir, input) and verify prefix starts with baseDir.",
				})
			}
		}
		if m := reJSSSRFCall.FindStringSubmatch(raw); len(m) == 2 {
			if flow := matchInlineOrTaintedExpr(m[1], tainted, `req\.(?:params|query|body)`); flow != "" {
				findings = append(findings, SecurityFinding{
					Kind:        "ssrf-risk",
					Severity:    "high",
					CWE:         "CWE-918",
					OWASP:       "A10:2021-Server-Side Request Forgery",
					Language:    lang,
					Confidence:  "high",
					File:        path,
					Line:        lineNo,
					Message:     "Outbound HTTP request URL is derived from request input (SSRF risk)",
					Snippet:     clipSnippet(trimmed),
					TaintFlow:   flow + " -> fetch/axios",
					Remediation: "Validate target URL scheme/host against an explicit allowlist.",
				})
			}
		}
		if reJSWeakCrypto.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "weak-crypto",
				Severity:    "medium",
				CWE:         "CWE-327",
				OWASP:       "A02:2021-Cryptographic Failures",
				Language:    lang,
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Broken hash algorithm (md5/sha1) used in createHash",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use sha256 or sha512 for integrity, and bcrypt/argon2/scrypt for passwords.",
			})
		}
		if reJSProtoPollution.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "prototype-pollution-risk",
				Severity:    "medium",
				CWE:         "CWE-1321",
				OWASP:       "A03:2021-Injection",
				Language:    lang,
				Confidence:  "medium",
				File:        path,
				Line:        lineNo,
				Message:     "Access to __proto__ or constructor.prototype risks prototype pollution",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use Object.create(null) or Map, and reject __proto__/constructor keys on merges.",
			})
		}
	}
	return findings
}

func scanPython(path string, lines []string) []SecurityFinding {
	var findings []SecurityFinding
	tainted := map[string]string{}

	for i, raw := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if m := rePyInputSource.FindStringSubmatch(raw); len(m) == 2 {
			tainted[m[1]] = m[1] + " (user input)"
		}
		if f, ok := matchHardcodedCredLine(path, "python", lineNo, raw); ok {
			findings = append(findings, f)
		}
		if rePyEvalExec.MatchString(raw) {
			sev := "critical"
			conf := "high"
			findings = append(findings, SecurityFinding{
				Kind:        "code-injection-risk",
				Severity:    sev,
				CWE:         "CWE-94",
				OWASP:       "A03:2021-Injection",
				Language:    "python",
				Confidence:  conf,
				File:        path,
				Line:        lineNo,
				Message:     "Dynamic eval()/exec() call enables arbitrary Python code execution",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use ast.literal_eval for data literals or explicit dispatch instead of eval/exec.",
			})
		}
		if rePyOSSystem.MatchString(raw) || rePyShellTrue.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "command-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-78",
				OWASP:       "A03:2021-Injection",
				Language:    "python",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "OS command invoked via os.system or subprocess(..., shell=True)",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use subprocess.run([...], shell=False) with an explicit argument list.",
			})
		}
		if rePyPickle.MatchString(raw) || (rePyUnsafeYAML.MatchString(raw) && !strings.Contains(raw, "SafeLoader") && !strings.Contains(raw, "CSafeLoader")) {
			findings = append(findings, SecurityFinding{
				Kind:        "insecure-deserialization",
				Severity:    "high",
				CWE:         "CWE-502",
				OWASP:       "A08:2021-Software and Data Integrity Failures",
				Language:    "python",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Unsafe deserialization (pickle.load/loads or yaml.load without SafeLoader)",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use json or yaml.safe_load instead of pickle or unrestricted yaml.load.",
			})
		}
		if rePySQLDynamic.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "sql-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-89",
				OWASP:       "A03:2021-Injection",
				Language:    "python",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "SQL execute() uses string interpolation/formatting instead of bind parameters",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Pass parameters as the second tuple/dict argument to cursor.execute(sql, params).",
			})
		}
		if rePyInsecureTLS.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "insecure-tls",
				Severity:    "high",
				CWE:         "CWE-295",
				OWASP:       "A07:2021-Identification and Authentication Failures",
				Language:    "python",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "TLS certificate verification disabled (verify=False or _create_unverified_context)",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Keep verify=True and provide a custom CA bundle path if needed.",
			})
		}
		if rePyWeakCrypto.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "weak-crypto",
				Severity:    "medium",
				CWE:         "CWE-327",
				OWASP:       "A02:2021-Cryptographic Failures",
				Language:    "python",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Broken hash algorithm (hashlib.md5 / hashlib.sha1)",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use hashlib.sha256/sha512 or argon2/bcrypt for password hashing.",
			})
		}
		_ = tainted
	}
	return findings
}

func scanRust(path string, lines []string) []SecurityFinding {
	var findings []SecurityFinding
	for i, raw := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if f, ok := matchHardcodedCredLine(path, "rust", lineNo, raw); ok {
			findings = append(findings, f)
		}
		if reRustShellFormat.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "command-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-78",
				OWASP:       "A03:2021-Injection",
				Language:    "rust",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Shell Command::new invoked with format! command string",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Invoke the target binary directly via Command::new(bin).arg(...) without a shell.",
			})
		}
		if reRustInsecureTLS.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "insecure-tls",
				Severity:    "high",
				CWE:         "CWE-295",
				OWASP:       "A07:2021-Identification and Authentication Failures",
				Language:    "rust",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "TLS certificate validation disabled via danger_accept_invalid_certs(true)",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Remove danger_accept_invalid_certs(true) and add custom root certificates instead.",
			})
		}
		if reRustSQLFormat.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "sql-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-89",
				OWASP:       "A03:2021-Injection",
				Language:    "rust",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "SQL query/execute uses format! instead of bound query parameters",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Use sqlx/tokio-postgres bind parameters ($1, ?) instead of format!.",
			})
		}
	}
	return findings
}

func scanDockerfile(path string, lines []string) []SecurityFinding {
	var findings []SecurityFinding
	lastUser := ""
	lastUserLine := 0

	for i, raw := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if reDockerPipeShell.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "pipe-to-shell",
				Severity:    "high",
				CWE:         "CWE-829",
				OWASP:       "A08:2021-Software and Data Integrity Failures",
				Language:    "dockerfile",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Remote script piped directly to shell during image build",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Download artifact, verify SHA-256 checksum or GPG signature, then execute.",
			})
		}
		if m := reDockerSecretArg.FindStringSubmatch(raw); len(m) == 3 && !isPlaceholderLiteral(m[2]) {
			findings = append(findings, SecurityFinding{
				Kind:        "secret-in-build-arg",
				Severity:    "high",
				CWE:         "CWE-798",
				OWASP:       "A07:2021-Identification and Authentication Failures",
				Language:    "dockerfile",
				Confidence:  "medium",
				File:        path,
				Line:        lineNo,
				Message:     fmt.Sprintf("Credential-like %s baked into Dockerfile layer", m[1]),
				Snippet:     fmt.Sprintf("%s=%s", m[1], redactCredential(m[2])),
				Remediation: "Use BuildKit --mount=type=secret or runtime environment injection instead of ENV/ARG.",
			})
		}
		if reDockerLatestTag.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "unpinned-base-image",
				Severity:    "low",
				CWE:         "CWE-1104",
				OWASP:       "A08:2021-Software and Data Integrity Failures",
				Language:    "dockerfile",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Base image uses mutable :latest tag",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Pin an immutable version tag and/or @sha256 digest.",
			})
		}
		if m := reDockerUser.FindStringSubmatch(raw); len(m) == 2 {
			lastUser = strings.ToLower(m[1])
			lastUserLine = lineNo
		}
	}

	if lastUser == "root" || lastUser == "0" {
		findings = append(findings, SecurityFinding{
			Kind:        "container-root-user",
			Severity:    "medium",
			CWE:         "CWE-250",
			OWASP:       "A05:2021-Security Misconfiguration",
			Language:    "dockerfile",
			Confidence:  "high",
			File:        path,
			Line:        lastUserLine,
			Message:     "Container ends on USER root; processes run with root privileges",
			Snippet:     "USER " + lastUser,
			Remediation: "Switch to a dedicated non-root USER before ENTRYPOINT/CMD.",
		})
	}
	return findings
}

func scanGitHubActions(path string, lines []string) []SecurityFinding {
	var findings []SecurityFinding
	for i, raw := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if reGHUntrustedInput.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "ci-script-injection",
				Severity:    "critical",
				CWE:         "CWE-94",
				OWASP:       "A03:2021-Injection",
				Language:    "github-actions",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Untrusted GitHub event expression interpolated directly in workflow YAML",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Bind the expression to an env: variable and reference \"$ENV_VAR\" inside run:.",
			})
		}
		if reGHWriteAll.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "overprivileged-workflow",
				Severity:    "medium",
				CWE:         "CWE-250",
				OWASP:       "A05:2021-Security Misconfiguration",
				Language:    "github-actions",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Workflow grants permissions: write-all to GITHUB_TOKEN",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Grant least-privilege per-scope permissions (e.g. contents: read).",
			})
		}
		if reGHUnpinnedAction.MatchString(raw) {
			findings = append(findings, SecurityFinding{
				Kind:        "unpinned-action",
				Severity:    "low",
				CWE:         "CWE-829",
				OWASP:       "A08:2021-Software and Data Integrity Failures",
				Language:    "github-actions",
				Confidence:  "high",
				File:        path,
				Line:        lineNo,
				Message:     "Third-party GitHub Action pinned to mutable branch (@main/@master)",
				Snippet:     clipSnippet(trimmed),
				Remediation: "Pin third-party actions to a full 40-character commit SHA.",
			})
		}
	}
	return findings
}

func matchHardcodedCredLine(path, lang string, lineNo int, raw string) (SecurityFinding, bool) {
	m := reCredentialAssign.FindStringSubmatch(raw)
	if len(m) != 4 || isPlaceholderLiteral(m[3]) {
		return SecurityFinding{}, false
	}
	return SecurityFinding{
		Kind:        "hardcoded-credential",
		Severity:    "high",
		CWE:         "CWE-798",
		OWASP:       "A07:2021-Identification and Authentication Failures",
		Language:    lang,
		Confidence:  "medium",
		File:        path,
		Line:        lineNo,
		Message:     fmt.Sprintf("%s is assigned a literal string that looks like a real credential", m[1]),
		Snippet:     fmt.Sprintf("%s = %s", m[1], redactCredential(m[3])),
		Remediation: "Load secrets from environment variables or a secret manager rather than source literals.",
	}, true
}

func matchInlineOrTaintedExpr(argExpr string, tainted map[string]string, inlineSourceRe string) string {
	re := regexp.MustCompile(inlineSourceRe)
	if m := re.FindString(argExpr); m != "" {
		return m
	}
	for varName, src := range tainted {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(varName) + `\b`).MatchString(argExpr) {
			return src
		}
	}
	return ""
}

func clipSnippet(s string) string {
	const maxLen = 140
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}
