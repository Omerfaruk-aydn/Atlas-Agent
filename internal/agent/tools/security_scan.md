Multi-language SAST and intra-function taint scanner for Go, TypeScript/JavaScript, Python, Rust, Dockerfiles, and GitHub Actions workflows, with CWE/OWASP metadata and SARIF 2.1.0 export.

WHEN TO USE THIS TOOL:
- Auditing a diff, package, or repository before merging to catch SQL/command/code injection, XSS, path traversal, SSRF, insecure deserialization, broken crypto, disabled TLS verification, hardcoded credentials, or CI/container misconfigurations.
- Exporting standardized SARIF 2.1.0 reports (`format: "sarif"` or `sarif_output: "path.sarif"`).

PARAMETERS:
- path: directory or single file to scan. Defaults to the working directory.
- include_tests: also scan test/fixture files. Off by default.
- min_severity: filter to findings at or above "low", "medium", "high", or "critical".
- languages: optional list of languages to include ("go", "typescript", "javascript", "python", "rust", "dockerfile", "github-actions").
- format: "text" (default) or "sarif" (SARIF 2.1.0 JSON).
- sarif_output: optional path to write SARIF 2.1.0 JSON while returning the text summary.

HOW TO READ THE RESULTS:
Findings include severity, CWE ID, language, and intra-function taint flow when traced from HTTP/CLI input sources. This scanner is not whole-program type-checked across packages; confirm exploitability in context. Intentional safe lines can be suppressed with `atlas:ignore-security` or `nosec`.
