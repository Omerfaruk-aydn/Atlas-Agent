package secops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	scriptMaxTrafficEvidence = 60
	scriptMaxFindings        = 200
)

type scriptAdapter struct{ root string }

func (scriptAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "script",
		Name:        "Atlas Workspace Script",
		Description: "Built-in runner for agent-authored workspace scripts in .atlas/security/scripts (Python, Node, PowerShell, Bash). Injects the scoped target, OOB callback URL and a scope-enforcing recording proxy through environment variables, bounds runtime and output, captures traffic as evidence and parses JSON/NDJSON findings from stdout.",
		Category:    "custom",
		Binary:      "built-in",
		Active:      true,
		Native:      true,
	}
}

func (scriptAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }

func (scriptAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, fmt.Errorf("script is a built-in adapter and does not accept command output")
}

type scriptOutputDoc struct {
	Findings []scriptFinding  `json:"findings"`
	Evidence []scriptEvidence `json:"evidence"`
}

type scriptFinding struct {
	Title       string   `json:"title"`
	Severity    string   `json:"severity"`
	Category    string   `json:"category"`
	Template    string   `json:"template"`
	MatchedAt   string   `json:"matched_at"`
	Description string   `json:"description"`
	Remediation string   `json:"remediation"`
	CWE         []string `json:"cwe"`
	CVE         []string `json:"cve"`
	References  []string `json:"references"`
	Tags        []string `json:"tags"`
	EvidenceIDs []string `json:"evidence_ids"`
}

type scriptEvidence struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Excerpt string `json:"excerpt"`
}

func (f scriptFinding) toFinding(req Request) Finding {
	severity := Severity(strings.ToLower(strings.TrimSpace(f.Severity)))
	if !severity.Valid() {
		severity = SeverityInfo
	}
	category := strings.TrimSpace(f.Category)
	if category == "" {
		category = "script"
	}
	tags := uniqueStrings(append([]string{"script"}, f.Tags...))
	return Finding{
		Title:       truncateText(RedactSecrets(strings.TrimSpace(f.Title)), 300),
		Severity:    severity,
		Status:      StatusUnconfirmed,
		Category:    truncateText(category, 64),
		Tool:        "script",
		Template:    truncateText(strings.TrimSpace(f.Template), 128),
		Target:      req.Target,
		MatchedAt:   truncateText(RedactSecrets(strings.TrimSpace(f.MatchedAt)), 2048),
		Description: truncateText(RedactSecrets(strings.TrimSpace(f.Description)), 4000),
		Remediation: truncateText(RedactSecrets(strings.TrimSpace(f.Remediation)), 2000),
		CWE:         cleanStrings(f.CWE),
		CVE:         cleanStrings(f.CVE),
		References:  cleanStrings(f.References),
		Tags:        tags,
		EvidenceIDs: cleanStrings(f.EvidenceIDs),
	}
}

func normalizeScriptEvidence(raw scriptEvidence, source string) Evidence {
	kind := strings.TrimSpace(raw.Kind)
	if kind == "" {
		kind = "script"
	}
	if !strings.HasPrefix(kind, "script") {
		kind = "script:" + kind
	}
	ev := newEvidence(kind, source, truncateText(RedactSecrets(strings.TrimSpace(raw.Summary)), 300), raw.Excerpt)
	if id := strings.TrimSpace(raw.ID); id != "" && len(id) <= 64 && scriptEvidenceIDPattern(id) {
		ev.ID = id
	}
	return ev
}

func scriptEvidenceIDPattern(id string) bool {
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.' {
			return false
		}
	}
	return id != ""
}

// parseScriptOutput parses whole-document JSON or newline-delimited JSON
// objects. The boolean reports whether structured output was recognised.
func parseScriptOutput(stdout []byte) (Result, bool) {
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return Result{}, false
	}
	var result Result
	if trimmed[0] == '{' {
		var doc scriptOutputDoc
		if err := json.Unmarshal(trimmed, &doc); err == nil && (len(doc.Findings) > 0 || len(doc.Evidence) > 0) {
			for _, ev := range doc.Evidence {
				result.Evidence = append(result.Evidence, normalizeScriptEvidence(ev, "script"))
			}
			for _, finding := range doc.Findings {
				result.Findings = append(result.Findings, finding.toFinding(Request{}))
			}
			return result, true
		}
	}
	// NDJSON: one object per line with a "type" field.
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var envelope struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil || envelope.Type == "" {
			continue
		}
		switch strings.ToLower(envelope.Type) {
		case "finding":
			var finding scriptFinding
			if err := json.Unmarshal(line, &finding); err == nil {
				result.Findings = append(result.Findings, finding.toFinding(Request{}))
			}
		case "evidence", "note":
			var ev scriptEvidence
			if err := json.Unmarshal(line, &ev); err == nil {
				if ev.Kind == "" && strings.EqualFold(envelope.Type, "note") {
					ev.Kind = "script:note"
				}
				result.Evidence = append(result.Evidence, normalizeScriptEvidence(ev, "script"))
			}
		}
	}
	if len(result.Findings) > 0 || len(result.Evidence) > 0 {
		return result, true
	}
	return Result{}, false
}

// scriptCommand resolves the interpreter and arguments for a workspace
// script.
func scriptCommand(root, name, scriptPath string, args []string) (string, []string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	lookup := func(candidates ...string) (string, error) {
		for _, candidate := range candidates {
			if path, err := exec.LookPath(candidate); err == nil {
				return path, nil
			}
		}
		return "", fmt.Errorf("%w: %s is required to run script %q; install it on PATH", ErrToolMissing, strings.Join(candidates, " or "), name)
	}
	switch ext {
	case ".py":
		binary, err := lookup("python", "python3", "py")
		if err != nil {
			return "", nil, err
		}
		return binary, append([]string{scriptPath}, args...), nil
	case ".js", ".mjs", ".cjs":
		binary, err := lookup("node")
		if err != nil {
			return "", nil, err
		}
		return binary, append([]string{scriptPath}, args...), nil
	case ".ps1":
		binary, err := lookup("powershell", "pwsh")
		if err != nil {
			return "", nil, err
		}
		return binary, append([]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath}, args...), nil
	case ".sh":
		binary, err := lookup("bash", "sh")
		if err != nil {
			return "", nil, err
		}
		return binary, append([]string{scriptPath}, args...), nil
	default:
		return "", nil, fmt.Errorf("unsupported script extension %q", ext)
	}
}

func (a scriptAdapter) Execute(ctx context.Context, req Request, authorize func(string) error) (Result, error) {
	store := NewStore(a.root)
	content, err := store.LoadScript(req.Script)
	if err != nil {
		return Result{}, err
	}
	scriptPath, _, err := resolveScriptPath(a.root, req.Script)
	if err != nil {
		return Result{}, err
	}
	binary, args, err := scriptCommand(a.root, req.Script, scriptPath, req.ScriptArgs)
	if err != nil {
		return Result{}, err
	}
	cfg, err := store.LoadIntegrations()
	if err != nil {
		return Result{}, err
	}
	oob, err := startOOBSession(cfg.OOB)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = oob.Close() }()
	token := oob.NewToken()
	callbackURL := oob.CallbackURL(token)

	proxy, err := StartRecordingProxy(ctx, a.root, authorize, ProxyOptions{
		CaptureBodies: true, MaxRecords: 250, MaxBodyBytes: defaultProxyBodyBytes,
	})
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = proxy.Close() }()
	proxyURL := proxy.URL()
	caFile := proxy.CAFile()
	env := append(os.Environ(),
		"ATLAS_TARGET="+req.Target,
		"ATLAS_ACTIVE=true",
		"ATLAS_SCOPE_FILE="+store.ScopePath(),
		"ATLAS_CALLBACK_URL="+callbackURL,
		"ATLAS_CALLBACK_HOST="+oob.CallbackHost(token),
		"ATLAS_PROXY_URL="+proxyURL,
		"ATLAS_PROXY_CA="+caFile,
		"ATLAS_CA_BUNDLE="+caFile,
		"HTTP_PROXY="+proxyURL,
		"HTTPS_PROXY="+proxyURL,
		"ALL_PROXY="+proxyURL,
		"http_proxy="+proxyURL,
		"https_proxy="+proxyURL,
		"all_proxy="+proxyURL,
		// The OOB callback listener is Atlas itself, not a target: scripts
		// may reach it directly to prove blind callbacks without routing it
		// through the recording proxy.
		"NO_PROXY="+oob.CallbackHost(token),
		"no_proxy="+oob.CallbackHost(token),
		"REQUESTS_CA_BUNDLE="+caFile,
		"CURL_CA_BUNDLE="+caFile,
		"SSL_CERT_FILE="+caFile,
		"NODE_EXTRA_CA_CERTS="+caFile,
		"NODE_USE_ENV_PROXY=1",
		"ATLAS_NOTE="+RedactSecrets(req.Note),
	)
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = a.root
	cmd.Env = env
	stdoutBuf := &limitedBuffer{limit: MaxOutputBytes}
	stderrBuf := &limitedBuffer{limit: 1 << 20}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return Result{}, fmt.Errorf("running script %s: %w", req.Script, runErr)
		}
	}
	// Stop the proxy before reading its traffic so the last response is
	// recorded.
	_ = proxy.Close()
	traffic := proxy.Log()

	parsed, structured := parseScriptOutput(stdoutBuf.Bytes())
	if !structured && len(bytes.TrimSpace(stdoutBuf.Bytes())) > 0 {
		parsed.Evidence = append(parsed.Evidence, newEvidence("script:stdout", "script",
			fmt.Sprintf("stdout of %s", req.Script), string(stdoutBuf.Bytes())))
	}
	if exitCode != 0 && len(parsed.Findings) == 0 && len(parsed.Evidence) == 0 {
		msg := strings.TrimSpace(string(stderrBuf.Bytes()))
		if msg == "" {
			msg = "no output"
		}
		return Result{}, fmt.Errorf("script %s exited with code %d: %s", req.Script, exitCode, truncateText(RedactSecrets(msg), 600))
	}
	if stderrText := strings.TrimSpace(string(stderrBuf.Bytes())); stderrText != "" && (exitCode != 0 || stdoutBuf.truncated) {
		parsed.Evidence = append(parsed.Evidence, newEvidence("script:stderr", "script",
			fmt.Sprintf("stderr of %s", req.Script), stderrText))
	}
	// Normalize script findings so they always belong to this run and every
	// finding is backed by evidence.
	evidenceIDs := map[string]bool{}
	for _, ev := range parsed.Evidence {
		evidenceIDs[ev.ID] = true
	}
	findings := make([]Finding, 0, len(parsed.Findings))
	for _, finding := range parsed.Findings {
		finding.Tool = "script"
		finding.Status = StatusUnconfirmed
		finding.Target = req.Target
		if strings.TrimSpace(finding.Title) == "" {
			finding.Title = "Script finding"
		}
		validIDs := make([]string, 0, len(finding.EvidenceIDs))
		for _, id := range finding.EvidenceIDs {
			if evidenceIDs[id] {
				validIDs = append(validIDs, id)
			}
		}
		finding.EvidenceIDs = validIDs
		if len(finding.EvidenceIDs) == 0 {
			excerpt := fmt.Sprintf("script: %s\nfinding: %s\nseverity: %s\nmatched_at: %s\n\n%s", req.Script, finding.Title, finding.Severity, finding.MatchedAt, finding.Description)
			if len(strings.TrimSpace(finding.Description)) == 0 && len(strings.TrimSpace(finding.Remediation)) > 0 {
				excerpt += "\n\nremediation: " + finding.Remediation
			}
			ev := newEvidence("script:"+finding.TemplateOrTitle(), "script", finding.Title, excerpt)
			parsed.Evidence = append(parsed.Evidence, ev)
			finding.EvidenceIDs = []string{ev.ID}
			evidenceIDs[ev.ID] = true
		}
		findings = append(findings, finding)
		if len(findings) >= scriptMaxFindings {
			break
		}
	}
	parsed.Findings = findings

	// Traffic evidence from the scope-enforcing proxy.
	blockedEvidence := []string{}
	blockedHosts := []string{}
	blockedSeen := map[string]bool{}
	recordCount := 0
	for index := 0; index < len(traffic.Records) && recordCount < scriptMaxTrafficEvidence; index++ {
		record := traffic.Records[index]
		ev := record.Evidence()
		parsed.Evidence = append(parsed.Evidence, ev)
		recordCount++
		if record.Blocked {
			blockedEvidence = append(blockedEvidence, ev.ID)
			host := hostFromURL(record.URL)
			if host != "" && !blockedSeen[host] {
				blockedSeen[host] = true
				blockedHosts = append(blockedHosts, host)
			}
		}
	}
	if len(blockedEvidence) > 0 {
		parsed.Findings = append(parsed.Findings, Finding{
			Title:       "Script attempted out-of-scope requests (blocked)",
			Severity:    SeverityLow,
			Status:      StatusUnconfirmed,
			Category:    "script",
			Tool:        "script",
			Template:    "script:scope-block",
			Target:      req.Target,
			MatchedAt:   req.Target,
			Description: "The script routed requests to out-of-scope hosts through the recording proxy, which blocked them: " + strings.Join(blockedHosts, ", "),
			Tags:        []string{"script", "scope"},
			EvidenceIDs: blockedEvidence,
		})
	}

	// Wait for an out-of-band callback only when the script references the
	// callback environment contract, so ordinary scripts do not pay the wait.
	usesCallback := bytes.Contains(content, []byte("ATLAS_CALLBACK")) ||
		bytes.Contains(stdoutBuf.Bytes(), []byte(callbackURL)) || bytes.Contains(stdoutBuf.Bytes(), []byte(oob.CallbackHost(token)))
	if usesCallback {
		hits := oob.WaitFor(ctx, token, time.Duration(cfg.OOB.Normalized().WaitMS)*time.Millisecond)
		if len(hits) > 0 {
			var excerpt strings.Builder
			fmt.Fprintf(&excerpt, "callback url: %s\n", callbackURL)
			for _, hit := range hits {
				fmt.Fprintf(&excerpt, "- %s\n", hit.summary())
			}
			ev := newEvidence("script:oob-callback", "script", "Out-of-band callback received during script run", excerpt.String())
			parsed.Evidence = append(parsed.Evidence, ev)
			parsed.Findings = append(parsed.Findings, Finding{
				Title:       "Script triggered an out-of-band callback",
				Severity:    SeverityMedium,
				Status:      StatusUnconfirmed,
				Category:    "oob",
				Tool:        "script",
				Template:    "script:oob-callback",
				Target:      req.Target,
				MatchedAt:   req.Target,
				Description: fmt.Sprintf("The target under test called back to the Atlas OOB listener (%s). This typically confirms blind SSRF, XXE, template injection or command injection; correlate it with the script finding that injected the callback URL.", hits[0].summary()),
				Tags:        []string{"script", "oob", "callback"},
				EvidenceIDs: []string{ev.ID},
			})
		}
	}
	return parsed, nil
}

// ValidateScopeFile is a small helper for scripts that want to consult the
// workspace scope directly. It is exported for documentation purposes.
func ValidateScopeFile(scopeFile, target string) error {
	data, err := os.ReadFile(scopeFile)
	if err != nil {
		return err
	}
	var scope Scope
	if err := json.Unmarshal(data, &scope); err != nil {
		return err
	}
	return scope.Check(target)
}
