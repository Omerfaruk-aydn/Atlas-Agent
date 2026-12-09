package codeintel

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
)

// SecurityFinding is one static security finding in source or config files.
type SecurityFinding struct {
	Kind        string `json:"kind"`
	Severity    string `json:"severity,omitempty"`
	CWE         string `json:"cwe,omitempty"`
	OWASP       string `json:"owasp,omitempty"`
	Language    string `json:"language,omitempty"`
	Confidence  string `json:"confidence,omitempty"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Func        string `json:"func,omitempty"`
	Message     string `json:"message"`
	Snippet     string `json:"snippet,omitempty"`
	TaintFlow   string `json:"taint_flow,omitempty"`
	Remediation string `json:"remediation,omitempty"`
}

// SecurityScanOptions narrows a scan.
type SecurityScanOptions struct {
	// IncludeTests scans test files too. Off by default: fixtures and
	// mock secrets in tests are normal and not worth flagging.
	IncludeTests bool
	// MinSeverity filters out findings below this severity ("low", "medium",
	// "high", "critical"). Empty includes all severities.
	MinSeverity string
	// Languages restricts scanning to the listed language identifiers (for
	// example "go", "typescript", "python"). Empty scans all supported
	// languages.
	Languages []string
}

// SecurityScanResult is the outcome of a scan.
type SecurityScanResult struct {
	Findings     []SecurityFinding `json:"findings"`
	FilesScanned int               `json:"files_scanned"`
	ByKind       map[string]int    `json:"by_kind"`
	BySeverity   map[string]int    `json:"by_severity,omitempty"`
	ByLanguage   map[string]int    `json:"by_language,omitempty"`
}

var severityRank = map[string]int{
	"critical": 0,
	"high":     1,
	"medium":   2,
	"low":      3,
}

func normalizeSeverity(sev string) string {
	s := strings.ToLower(strings.TrimSpace(sev))
	if _, ok := severityRank[s]; ok {
		return s
	}
	return ""
}

func meetsMinSeverity(sev, minSev string) bool {
	minNorm := normalizeSeverity(minSev)
	if minNorm == "" {
		return true
	}
	sevNorm := normalizeSeverity(sev)
	if sevNorm == "" {
		sevNorm = "medium"
	}
	return severityRank[sevNorm] <= severityRank[minNorm]
}

var weakCryptoPackages = map[string]string{
	"md5":  "crypto/md5",
	"sha1": "crypto/sha1",
	"des":  "crypto/des",
	"rc4":  "crypto/rc4",
}

var sqlExecMethods = map[string]bool{
	"Query": true, "QueryContext": true, "QueryRow": true, "QueryRowContext": true,
	"Exec": true, "ExecContext": true,
}

var credentialNameHints = []string{"password", "passwd", "secret", "apikey", "api_key", "token", "credential", "privatekey", "private_key"}

func looksLikeCredentialName(name string) bool {
	lower := strings.ToLower(name)
	for _, hint := range credentialNameHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

// isPlaceholderLiteral reports whether a string literal is too short or too
// generic to be a real secret -- an empty default, "TODO", "changeme", and
// the like show up constantly in legitimate struct field defaults.
func isPlaceholderLiteral(v string) bool {
	trimmed := strings.Trim(v, `"`+"`'")
	if len(trimmed) < 8 {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, placeholder := range []string{"todo", "changeme", "xxx", "example", "placeholder", "your-", "<", "$", "dummy", "sample"} {
		if strings.Contains(lower, placeholder) {
			return true
		}
	}
	return false
}

// SecurityScan walks root's source and configuration files and flags security
// risks across Go (AST + intra-function taint) and TypeScript/JavaScript,
// Python, Rust, Dockerfile, and GitHub Actions YAML.
func SecurityScan(root string, opts SecurityScanOptions) (SecurityScanResult, error) {
	files, err := collectSecurityFiles(root, opts)
	if err != nil {
		return SecurityScanResult{}, err
	}

	result := SecurityScanResult{
		ByKind:     map[string]int{},
		BySeverity: map[string]int{},
		ByLanguage: map[string]int{},
	}

	for _, f := range files {
		src, err := os.ReadFile(f.path)
		if err != nil {
			continue
		}
		if bytes.IndexByte(src, 0) >= 0 {
			continue
		}
		findings, ok := scanSingleContent(f.path, f.lang, src, opts)
		if !ok {
			continue
		}
		result.FilesScanned++
		result.Findings = append(result.Findings, findings...)
	}

	sortSecurityFindings(result.Findings)
	for _, f := range result.Findings {
		result.ByKind[f.Kind]++
		if f.Severity != "" {
			result.BySeverity[f.Severity]++
		}
		if f.Language != "" {
			result.ByLanguage[f.Language]++
		}
	}
	return result, nil
}

// SecurityScanContent scans an in-memory buffer as if it lived at filePath.
// Used by the real-time write/edit security gate and single-file audits.
func SecurityScanContent(filePath string, content []byte, opts SecurityScanOptions) []SecurityFinding {
	lang := detectSecurityLanguage(filePath)
	if lang == "" {
		return nil
	}
	if !opts.IncludeTests && isSecurityTestFile(filePath, lang) {
		return nil
	}
	if !languageAllowed(lang, opts.Languages) {
		return nil
	}
	if bytes.IndexByte(content, 0) >= 0 {
		return nil
	}
	findings, _ := scanSingleContent(filePath, lang, content, opts)
	sortSecurityFindings(findings)
	return findings
}

func scanSingleContent(filePath, lang string, src []byte, opts SecurityScanOptions) ([]SecurityFinding, bool) {
	var raw []SecurityFinding
	if lang == "go" {
		var ok bool
		raw, ok = scanGoSource(filePath, src)
		if !ok {
			return nil, false
		}
	} else {
		raw = scanMultiLangSource(filePath, lang, src)
	}

	lines := strings.Split(string(src), "\n")
	filtered := make([]SecurityFinding, 0, len(raw))
	seen := make(map[string]bool, len(raw))

	for _, f := range raw {
		if f.Language == "" {
			f.Language = lang
		}
		if f.Severity == "" {
			f.Severity = "medium"
		}
		if f.Line >= 1 && f.Line <= len(lines) && hasSecuritySuppression(lines[f.Line-1]) {
			continue
		}
		if !meetsMinSeverity(f.Severity, opts.MinSeverity) {
			continue
		}
		key := fmt.Sprintf("%s:%d:%s", f.File, f.Line, f.Kind)
		if seen[key] {
			continue
		}
		seen[key] = true
		filtered = append(filtered, f)
	}
	return filtered, true
}

func sortSecurityFindings(findings []SecurityFinding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri, okI := severityRank[normalizeSeverity(findings[i].Severity)]
		if !okI {
			ri = 99
		}
		rj, okJ := severityRank[normalizeSeverity(findings[j].Severity)]
		if !okJ {
			rj = 99
		}
		if ri != rj {
			return ri < rj
		}
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		if findings[i].Line != findings[j].Line {
			return findings[i].Line < findings[j].Line
		}
		return findings[i].Kind < findings[j].Kind
	})
}

func scanGoSource(path string, src []byte) ([]SecurityFinding, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}

	var findings []SecurityFinding
	imported := importedWeakCrypto(file)
	for _, imp := range file.Imports {
		importPath := strings.Trim(imp.Path.Value, `"`)
		for _, weakPath := range imported {
			if importPath == weakPath {
				pos := fset.Position(imp.Pos())
				findings = append(findings, SecurityFinding{
					Kind:        "weak-crypto",
					Severity:    "medium",
					CWE:         "CWE-327",
					OWASP:       "A02:2021-Cryptographic Failures",
					Language:    "go",
					Confidence:  "high",
					File:        path,
					Line:        pos.Line,
					Message:     fmt.Sprintf("imports %s, a broken or deprecated cryptographic primitive", importPath),
					Snippet:     fmt.Sprintf("import %q", importPath),
					Remediation: "Replace with crypto/sha256, crypto/sha512, or golang.org/x/crypto primitives.",
				})
				break
			}
		}
	}

	scanFileBody(file, path, fset, &findings)
	return findings, true
}

func importedWeakCrypto(file *ast.File) map[string]string {
	found := map[string]string{}
	for _, imp := range file.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		for name, weakPath := range weakCryptoPackages {
			if p == weakPath {
				found[name] = weakPath
			}
		}
	}
	return found
}

func scanFileBody(file *ast.File, path string, fset *token.FileSet, findings *[]SecurityFinding) {
	// Top-level declarations (package vars/consts) and struct literals outside funcs.
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			ast.Inspect(d, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.ValueSpec:
					checkHardcodedCredentialSpec(v, path, fset, "", findings)
				case *ast.KeyValueExpr:
					checkInsecureTLS(v, path, fset, "", findings)
				}
				return true
			})
		case *ast.FuncDecl:
			fnName := ""
			if d.Name != nil {
				fnName = d.Name.Name
			}
			scanGoFuncTaint(d, path, fset, fnName, findings)
		}
	}
}

func scanGoFuncTaint(fn *ast.FuncDecl, path string, fset *token.FileSet, fnName string, findings *[]SecurityFinding) {
	tainted := map[string]string{}
	// Seed taint from HTTP handler parameters (*http.Request) or named request args.
	if fn.Type != nil && fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			if isHTTPRequestType(field.Type) {
				for _, n := range field.Names {
					tainted[n.Name] = n.Name + " (*http.Request)"
				}
			}
		}
	}

	var walkBlock func(stmts []ast.Stmt)
	walkBlock = func(stmts []ast.Stmt) {
		for _, stmt := range stmts {
			switch s := stmt.(type) {
			case *ast.AssignStmt:
				checkHardcodedCredentialAssign(s, path, fset, fnName, findings)
				// Inspect RHS for calls/literals first.
				for _, rhs := range s.Rhs {
					inspectGoExpr(rhs, path, fset, fnName, tainted, findings)
				}
				// Propagate taint from RHS to LHS identifiers.
				if len(s.Lhs) == len(s.Rhs) {
					for i, lhs := range s.Lhs {
						id, ok := lhs.(*ast.Ident)
						if !ok || id.Name == "_" {
							continue
						}
						if flow := exprTaintSource(s.Rhs[i], tainted); flow != "" {
							tainted[id.Name] = flow + " -> " + id.Name
						} else if s.Tok == token.ASSIGN && isSafeSanitizerExpr(s.Rhs[i]) {
							delete(tainted, id.Name)
						}
					}
				} else if len(s.Rhs) == 1 {
					if flow := exprTaintSource(s.Rhs[0], tainted); flow != "" {
						for _, lhs := range s.Lhs {
							if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
								tainted[id.Name] = flow + " -> " + id.Name
							}
						}
					}
				}
			case *ast.DeclStmt:
				if gd, ok := s.Decl.(*ast.GenDecl); ok {
					for _, spec := range gd.Specs {
						if vs, ok := spec.(*ast.ValueSpec); ok {
							checkHardcodedCredentialSpec(vs, path, fset, fnName, findings)
							for i, val := range vs.Values {
								inspectGoExpr(val, path, fset, fnName, tainted, findings)
								if i < len(vs.Names) && vs.Names[i].Name != "_" {
									if flow := exprTaintSource(val, tainted); flow != "" {
										tainted[vs.Names[i].Name] = flow + " -> " + vs.Names[i].Name
									}
								}
							}
						}
					}
				}
			case *ast.ExprStmt:
				inspectGoExpr(s.X, path, fset, fnName, tainted, findings)
			case *ast.ReturnStmt:
				for _, res := range s.Results {
					inspectGoExpr(res, path, fset, fnName, tainted, findings)
				}
			case *ast.DeferStmt:
				inspectGoExpr(s.Call, path, fset, fnName, tainted, findings)
			case *ast.GoStmt:
				inspectGoExpr(s.Call, path, fset, fnName, tainted, findings)
			case *ast.IfStmt:
				if s.Init != nil {
					walkBlock([]ast.Stmt{s.Init})
				}
				inspectGoExpr(s.Cond, path, fset, fnName, tainted, findings)
				if s.Body != nil {
					walkBlock(s.Body.List)
				}
				if s.Else != nil {
					walkBlock([]ast.Stmt{s.Else})
				}
			case *ast.ForStmt:
				if s.Init != nil {
					walkBlock([]ast.Stmt{s.Init})
				}
				if s.Body != nil {
					walkBlock(s.Body.List)
				}
			case *ast.RangeStmt:
				if s.Body != nil {
					walkBlock(s.Body.List)
				}
			case *ast.SwitchStmt:
				if s.Init != nil {
					walkBlock([]ast.Stmt{s.Init})
				}
				if s.Body != nil {
					walkBlock(s.Body.List)
				}
			case *ast.CaseClause:
				walkBlock(s.Body)
			case *ast.BlockStmt:
				walkBlock(s.List)
			}
		}
	}

	if fn.Body != nil {
		walkBlock(fn.Body.List)
	}
}

func inspectGoExpr(expr ast.Expr, path string, fset *token.FileSet, fn string, tainted map[string]string, findings *[]SecurityFinding) {
	if expr == nil {
		return
	}
	ast.Inspect(expr, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.KeyValueExpr:
			checkInsecureTLS(v, path, fset, fn, findings)
		case *ast.CallExpr:
			checkSQLInjectionRisk(v, path, fset, fn, tainted, findings)
			checkCommandInjectionRisk(v, path, fset, fn, tainted, findings)
			checkPathTraversalRisk(v, path, fset, fn, tainted, findings)
			checkSSRFRisk(v, path, fset, fn, tainted, findings)
			checkGoXSSRisk(v, path, fset, fn, tainted, findings)
		}
		return true
	})
}

func isHTTPRequestType(expr ast.Expr) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "http" && sel.Sel.Name == "Request"
}

func isSafeSanitizerExpr(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	if pkg.Name == "filepath" && sel.Sel.Name == "Base" {
		return true
	}
	if pkg.Name == "strconv" && (sel.Sel.Name == "Atoi" || sel.Sel.Name == "ParseInt" || sel.Sel.Name == "ParseUint" || sel.Sel.Name == "ParseBool") {
		return true
	}
	if pkg.Name == "url" && sel.Sel.Name == "QueryEscape" {
		return true
	}
	return false
}

func exprTaintSource(expr ast.Expr, tainted map[string]string) string {
	if expr == nil || isSafeSanitizerExpr(expr) {
		return ""
	}
	switch v := expr.(type) {
	case *ast.Ident:
		if src, ok := tainted[v.Name]; ok {
			return src
		}
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			if src := exprTaintSource(v.X, tainted); src != "" {
				return src
			}
			if src := exprTaintSource(v.Y, tainted); src != "" {
				return src
			}
		}
	case *ast.SelectorExpr:
		// e.g. r.URL.Path, r.Host, r.RequestURI
		if src := exprTaintSource(v.X, tainted); src != "" {
			return src + "." + v.Sel.Name
		}
	case *ast.CallExpr:
		if src := directCallTaintSource(v, tainted); src != "" {
			return src
		}
		// Propagation through fmt.Sprintf or strings.*
		if isSprintfCall(v) {
			for _, arg := range v.Args[1:] {
				if src := exprTaintSource(arg, tainted); src != "" {
					return src + " -> fmt.Sprintf"
				}
			}
		}
		if sel, ok := v.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "strings" {
				for _, arg := range v.Args {
					if src := exprTaintSource(arg, tainted); src != "" {
						return src + " -> strings." + sel.Sel.Name
					}
				}
			}
		}
	case *ast.IndexExpr:
		if src := exprTaintSource(v.X, tainted); src != "" {
			return src
		}
	}
	return ""
}

func directCallTaintSource(call *ast.CallExpr, tainted map[string]string) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if pkg, ok := sel.X.(*ast.Ident); ok {
		if pkg.Name == "os" && sel.Sel.Name == "Getenv" {
			return "os.Getenv"
		}
		if src, ok := tainted[pkg.Name]; ok {
			switch sel.Sel.Name {
			case "FormValue", "PostFormValue", "PathValue":
				return pkg.Name + "." + sel.Sel.Name
			case "Query", "Param", "PostForm", "Get":
				return src + "." + sel.Sel.Name
			}
		}
	}
	// Chained calls such as r.URL.Query().Get("q") or r.Header.Get("X-...")
	if innerCall, ok := sel.X.(*ast.CallExpr); ok {
		if src := directCallTaintSource(innerCall, tainted); src != "" {
			return src + "." + sel.Sel.Name
		}
	}
	if innerSel, ok := sel.X.(*ast.SelectorExpr); ok {
		if base, ok := innerSel.X.(*ast.Ident); ok {
			if _, isReq := tainted[base.Name]; isReq && (innerSel.Sel.Name == "URL" || innerSel.Sel.Name == "Header") {
				return base.Name + "." + innerSel.Sel.Name + "." + sel.Sel.Name
			}
		}
	}
	return ""
}

func checkHardcodedCredentialAssign(v *ast.AssignStmt, path string, fset *token.FileSet, fn string, findings *[]SecurityFinding) {
	if len(v.Lhs) != len(v.Rhs) {
		return
	}
	for i, lhs := range v.Lhs {
		id, ok := lhs.(*ast.Ident)
		if !ok || !looksLikeCredentialName(id.Name) {
			continue
		}
		lit, ok := v.Rhs[i].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || isPlaceholderLiteral(lit.Value) {
			continue
		}
		*findings = append(*findings, SecurityFinding{
			Kind:        "hardcoded-credential",
			Severity:    "high",
			CWE:         "CWE-798",
			OWASP:       "A07:2021-Identification and Authentication Failures",
			Language:    "go",
			Confidence:  "medium",
			File:        path,
			Line:        fset.Position(lit.Pos()).Line,
			Func:        fn,
			Message:     fmt.Sprintf("%s is assigned a literal string that looks like a real credential", id.Name),
			Snippet:     fmt.Sprintf("%s = %s", id.Name, redactCredential(lit.Value)),
			Remediation: "Load secrets from environment variables or a secret manager rather than source literals.",
		})
	}
}

func checkHardcodedCredentialSpec(v *ast.ValueSpec, path string, fset *token.FileSet, fn string, findings *[]SecurityFinding) {
	if len(v.Names) != len(v.Values) {
		return
	}
	for i, name := range v.Names {
		if !looksLikeCredentialName(name.Name) {
			continue
		}
		lit, ok := v.Values[i].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || isPlaceholderLiteral(lit.Value) {
			continue
		}
		*findings = append(*findings, SecurityFinding{
			Kind:        "hardcoded-credential",
			Severity:    "high",
			CWE:         "CWE-798",
			OWASP:       "A07:2021-Identification and Authentication Failures",
			Language:    "go",
			Confidence:  "medium",
			File:        path,
			Line:        fset.Position(lit.Pos()).Line,
			Func:        fn,
			Message:     fmt.Sprintf("%s is declared with a literal string that looks like a real credential", name.Name),
			Snippet:     fmt.Sprintf("%s = %s", name.Name, redactCredential(lit.Value)),
			Remediation: "Load secrets from environment variables or a secret manager rather than source literals.",
		})
	}
}

func checkInsecureTLS(v *ast.KeyValueExpr, path string, fset *token.FileSet, fn string, findings *[]SecurityFinding) {
	key, ok := v.Key.(*ast.Ident)
	if !ok || key.Name != "InsecureSkipVerify" {
		return
	}
	val, ok := v.Value.(*ast.Ident)
	if !ok || val.Name != "true" {
		return
	}
	*findings = append(*findings, SecurityFinding{
		Kind:        "insecure-tls",
		Severity:    "high",
		CWE:         "CWE-295",
		OWASP:       "A07:2021-Identification and Authentication Failures",
		Language:    "go",
		Confidence:  "high",
		File:        path,
		Line:        fset.Position(v.Pos()).Line,
		Func:        fn,
		Message:     "InsecureSkipVerify: true disables TLS certificate verification",
		Snippet:     "InsecureSkipVerify: true",
		Remediation: "Remove InsecureSkipVerify: true or configure a pinned RootCAs pool.",
	})
}

func checkSQLInjectionRisk(v *ast.CallExpr, path string, fset *token.FileSet, fn string, tainted map[string]string, findings *[]SecurityFinding) {
	sel, ok := v.Fun.(*ast.SelectorExpr)
	if !ok || !sqlExecMethods[sel.Sel.Name] {
		return
	}
	argIdx := 0
	if strings.HasSuffix(sel.Sel.Name, "Context") {
		argIdx = 1
	}
	if len(v.Args) <= argIdx {
		return
	}
	queryArg := v.Args[argIdx]
	flow := exprTaintSource(queryArg, tainted)
	switch {
	case flow != "":
		sinkName := sel.Sel.Name
		if recv, ok := sel.X.(*ast.Ident); ok {
			sinkName = recv.Name + "." + sel.Sel.Name
		}
		*findings = append(*findings, SecurityFinding{
			Kind:        "sql-injection-risk",
			Severity:    "critical",
			CWE:         "CWE-89",
			OWASP:       "A03:2021-Injection",
			Language:    "go",
			Confidence:  "high",
			File:        path,
			Line:        fset.Position(v.Pos()).Line,
			Func:        fn,
			Message:     fmt.Sprintf("%s receives a tainted SQL query derived from untrusted input", sel.Sel.Name),
			Snippet:     fmt.Sprintf("%s(tainted_query)", sel.Sel.Name),
			TaintFlow:   flow + " -> " + sinkName,
			Remediation: "Use parameterized placeholders (?, $1) and pass untrusted values as query arguments.",
		})
	case isSprintfCall(queryArg):
		*findings = append(*findings, SecurityFinding{
			Kind:        "sql-injection-risk",
			Severity:    "high",
			CWE:         "CWE-89",
			OWASP:       "A03:2021-Injection",
			Language:    "go",
			Confidence:  "medium",
			File:        path,
			Line:        fset.Position(v.Pos()).Line,
			Func:        fn,
			Message:     fmt.Sprintf("%s query is built with fmt.Sprintf instead of a parameterized placeholder", sel.Sel.Name),
			Snippet:     fmt.Sprintf("%s(fmt.Sprintf(...))", sel.Sel.Name),
			Remediation: "Replace fmt.Sprintf with parameterized placeholders (?, $1).",
		})
	case isStringConcatExpr(queryArg):
		*findings = append(*findings, SecurityFinding{
			Kind:        "sql-injection-risk",
			Severity:    "high",
			CWE:         "CWE-89",
			OWASP:       "A03:2021-Injection",
			Language:    "go",
			Confidence:  "medium",
			File:        path,
			Line:        fset.Position(v.Pos()).Line,
			Func:        fn,
			Message:     fmt.Sprintf("%s query is built via string concatenation instead of parameterized placeholders", sel.Sel.Name),
			Snippet:     fmt.Sprintf("%s(query + ...)", sel.Sel.Name),
			Remediation: "Use parameterized placeholders (?, $1) instead of string concatenation.",
		})
	}
}

func checkCommandInjectionRisk(v *ast.CallExpr, path string, fset *token.FileSet, fn string, tainted map[string]string, findings *[]SecurityFinding) {
	sel, ok := v.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Command" && sel.Sel.Name != "CommandContext") {
		return
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "exec" {
		return
	}
	startIdx := 0
	if sel.Sel.Name == "CommandContext" {
		startIdx = 1
	}
	if len(v.Args) <= startIdx {
		return
	}
	for _, arg := range v.Args[startIdx:] {
		if flow := exprTaintSource(arg, tainted); flow != "" {
			*findings = append(*findings, SecurityFinding{
				Kind:        "command-injection-risk",
				Severity:    "critical",
				CWE:         "CWE-78",
				OWASP:       "A03:2021-Injection",
				Language:    "go",
				Confidence:  "high",
				File:        path,
				Line:        fset.Position(v.Pos()).Line,
				Func:        fn,
				Message:     fmt.Sprintf("exec.%s receives tainted input without strict allowlist validation", sel.Sel.Name),
				Snippet:     fmt.Sprintf("exec.%s(..., tainted)", sel.Sel.Name),
				TaintFlow:   flow + " -> exec." + sel.Sel.Name,
				Remediation: "Validate arguments against an allowlist and never invoke a shell with user input.",
			})
			return
		}
		if isSprintfCall(arg) {
			*findings = append(*findings, SecurityFinding{
				Kind:        "command-injection-risk",
				Severity:    "high",
				CWE:         "CWE-78",
				OWASP:       "A03:2021-Injection",
				Language:    "go",
				Confidence:  "medium",
				File:        path,
				Line:        fset.Position(v.Pos()).Line,
				Func:        fn,
				Message:     "exec.Command argument is built with fmt.Sprintf instead of passed as a separate argument",
				Snippet:     "exec.Command(..., fmt.Sprintf(...))",
				Remediation: "Pass discrete literal flags and validated arguments directly without fmt.Sprintf.",
			})
			return
		}
	}
}

func checkPathTraversalRisk(v *ast.CallExpr, path string, fset *token.FileSet, fn string, tainted map[string]string, findings *[]SecurityFinding) {
	sel, ok := v.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "os" {
		return
	}
	switch sel.Sel.Name {
	case "ReadFile", "Open", "WriteFile", "Create", "OpenFile":
	default:
		return
	}
	if len(v.Args) == 0 {
		return
	}
	if flow := exprTaintSource(v.Args[0], tainted); flow != "" {
		*findings = append(*findings, SecurityFinding{
			Kind:        "path-traversal-risk",
			Severity:    "high",
			CWE:         "CWE-22",
			OWASP:       "A01:2021-Broken Access Control",
			Language:    "go",
			Confidence:  "high",
			File:        path,
			Line:        fset.Position(v.Pos()).Line,
			Func:        fn,
			Message:     fmt.Sprintf("os.%s opens a path derived from untrusted input without filepath.Base/containment check", sel.Sel.Name),
			Snippet:     fmt.Sprintf("os.%s(tainted_path)", sel.Sel.Name),
			TaintFlow:   flow + " -> os." + sel.Sel.Name,
			Remediation: "Clean and verify the resolved path stays inside the intended base directory (filepath.Rel).",
		})
	}
}

func checkSSRFRisk(v *ast.CallExpr, path string, fset *token.FileSet, fn string, tainted map[string]string, findings *[]SecurityFinding) {
	sel, ok := v.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "http" {
		return
	}
	urlIdx := -1
	switch sel.Sel.Name {
	case "Get", "Post", "Head", "PostForm":
		urlIdx = 0
	case "NewRequest":
		urlIdx = 1
	case "NewRequestWithContext":
		urlIdx = 2
	}
	if urlIdx < 0 || len(v.Args) <= urlIdx {
		return
	}
	if flow := exprTaintSource(v.Args[urlIdx], tainted); flow != "" {
		*findings = append(*findings, SecurityFinding{
			Kind:        "ssrf-risk",
			Severity:    "high",
			CWE:         "CWE-918",
			OWASP:       "A10:2021-Server-Side Request Forgery",
			Language:    "go",
			Confidence:  "high",
			File:        path,
			Line:        fset.Position(v.Pos()).Line,
			Func:        fn,
			Message:     fmt.Sprintf("http.%s makes an outbound request using a URL derived from untrusted input", sel.Sel.Name),
			Snippet:     fmt.Sprintf("http.%s(..., tainted_url)", sel.Sel.Name),
			TaintFlow:   flow + " -> http." + sel.Sel.Name,
			Remediation: "Allowlist permitted hosts/schemes and block loopback/private metadata IP ranges.",
		})
	}
}

func checkGoXSSRisk(v *ast.CallExpr, path string, fset *token.FileSet, fn string, tainted map[string]string, findings *[]SecurityFinding) {
	sel, ok := v.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "template" {
		return
	}
	switch sel.Sel.Name {
	case "HTML", "JS", "URL":
	default:
		return
	}
	if len(v.Args) == 0 {
		return
	}
	if _, isLit := v.Args[0].(*ast.BasicLit); isLit {
		return
	}
	flow := exprTaintSource(v.Args[0], tainted)
	sev := "medium"
	conf := "medium"
	if flow != "" {
		sev = "high"
		conf = "high"
		flow += " -> template." + sel.Sel.Name
	}
	*findings = append(*findings, SecurityFinding{
		Kind:        "xss-risk",
		Severity:    sev,
		CWE:         "CWE-79",
		OWASP:       "A03:2021-Injection",
		Language:    "go",
		Confidence:  conf,
		File:        path,
		Line:        fset.Position(v.Pos()).Line,
		Func:        fn,
		Message:     fmt.Sprintf("template.%s bypasses Go html/template auto-escaping on a non-literal value", sel.Sel.Name),
		Snippet:     fmt.Sprintf("template.%s(...)", sel.Sel.Name),
		TaintFlow:   flow,
		Remediation: "Let html/template escape untrusted values automatically or sanitize with a strict HTML policy.",
	})
}

func isStringConcatExpr(e ast.Expr) bool {
	bin, ok := e.(*ast.BinaryExpr)
	if !ok || bin.Op != token.ADD {
		return false
	}
	_, leftLit := bin.X.(*ast.BasicLit)
	_, rightLit := bin.Y.(*ast.BasicLit)
	return !leftLit || !rightLit
}

func isSprintfCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Sprintf" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "fmt"
}

// redactCredential mirrors scan_secrets' own rule: a finding names the
// shape of a problem, never the value, so a value that turns out to be a
// live credential is never one field-read away from leaking into a
// transcript or a log.
func redactCredential(litValue string) string {
	v := strings.Trim(litValue, "`\"'")
	if len(v) <= 8 {
		return `"` + strings.Repeat("*", len(v)) + `"`
	}
	return `"` + v[:4] + strings.Repeat("*", len(v)-8) + v[len(v)-4:] + `"`
}
