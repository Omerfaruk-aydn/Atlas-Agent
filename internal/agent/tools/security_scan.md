Multi-language SAST and intra-function taint scanner for Go, TypeScript/JavaScript, Python, Rust, Dockerfiles, and GitHub Actions workflows, with CWE/OWASP metadata and SARIF 2.1.0 export.

WHEN TO USE THIS TOOL:
- Auditing a diff, package, or repository before merging to catch SQL/command/code injection, XSS, path traversal, SSRF, insecure deserialization, broken crypto, disabled TLS verification, hardcoded credentials, or CI/container misconfigurations.
- Exporting standardized SARIF 2.1.0 reports (`format: "sarif"` or `sarif_output: "path.sarif"`).

PARAMETERS:
- path: directory or single file to scan. Defaults to the working directory.
- include_tests: also scan _test.go files. Off by default, since mock secrets and fixtures in tests are normal.

HOW TO READ THE RESULTS:
This is name- and shape-based, not type-checked or data-flow aware -- it can't tell whether a Sprintf's inputs are actually attacker-controlled, and a credential-shaped variable holding a legitimately public value is a false positive. Every finding is a candidate for review, not a confirmed vulnerability; read the surrounding code and confirm exploitability before treating it as a real issue.
