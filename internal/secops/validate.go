package secops

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	maxValidationExcerpt  = 3000
	maxValidationBody     = 16 << 10
	maxValidationContains = 8
)

// ValidateRequest describes one controlled proof attempt for a finding.
// Kind "auto" replays the finding's matched location (evaluating native
// template matchers when available), "request" sends an explicit request,
// and "oob" injects a callback URL and waits for an out-of-band callback.
type ValidateRequest struct {
	RunID           string            `json:"run_id,omitempty"`
	FindingID       string            `json:"finding_id,omitempty"`
	Key             string            `json:"key,omitempty"`
	Kind            string            `json:"kind,omitempty"`
	Method          string            `json:"method,omitempty"`
	URL             string            `json:"url,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	Cookies         string            `json:"cookies,omitempty"`
	Body            string            `json:"body,omitempty"`
	BodyContains    []string          `json:"body_contains,omitempty"`
	BodyNotContains []string          `json:"body_not_contains,omitempty"`
	Regex           string            `json:"regex,omitempty"`
	ExpectStatus    []int             `json:"expect_status,omitempty"`
	OOB             bool              `json:"oob,omitempty"`
	WaitMS          int               `json:"wait_ms,omitempty"`
	Note            string            `json:"note,omitempty"`
}

// ValidationOutcome is the result of ValidateFinding.
type ValidationOutcome struct {
	RunID         string        `json:"run_id"`
	FindingID     string        `json:"finding_id"`
	Key           string        `json:"key"`
	FindingStatus FindingStatus `json:"finding_status"`
	Triage        TriageRecord  `json:"triage"`
	Validation    Validation    `json:"validation"`
}

// WaitFor overrides the OOB listener wait time for a single validation.
func validationWaitMS(req ValidateRequest, cfg OOBConfig) time.Duration {
	wait := cfg.Normalized().WaitMS
	if req.WaitMS > 0 {
		wait = req.WaitMS
	}
	if wait < 100 {
		wait = 100
	}
	if wait > 10000 {
		wait = 10000
	}
	return time.Duration(wait) * time.Millisecond
}

// ValidateFinding performs a scope-gated, active proof attempt and records
// the observed evidence on the finding, its run and its triage record.
func (s *Service) ValidateFinding(ctx context.Context, req ValidateRequest) (ValidationOutcome, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "auto"
	}
	switch kind {
	case "auto", "replay", "request", "oob":
	default:
		return ValidationOutcome{}, fmt.Errorf("%w: unknown validation kind %q (use auto, replay, request or oob)", ErrInvalidRun, req.Kind)
	}
	if s.store.KillSwitchActive() {
		_ = s.store.AppendAudit(AuditEvent{Event: "kill_switch_blocked", Target: req.URL, FindingKey: req.Key, Detail: "validation refused"})
		return ValidationOutcome{}, ErrKillSwitchActive
	}
	runID, findingID, key := strings.TrimSpace(req.RunID), strings.TrimSpace(req.FindingID), strings.TrimSpace(req.Key)
	if runID == "" && findingID == "" && key != "" {
		if records, err := s.store.LoadTriage(); err == nil {
			if existing, ok := records[key]; ok {
				runID, findingID = existing.RunID, existing.FindingID
			}
		}
	}
	run, finding, key, err := s.resolveFinding(runID, findingID, key)
	if err != nil {
		return ValidationOutcome{}, err
	}
	scope, err := s.store.LoadScope()
	if err != nil {
		return ValidationOutcome{}, err
	}
	if err := scope.CanRun(true); err != nil {
		return ValidationOutcome{}, err
	}
	if !scope.AllowActive {
		return ValidationOutcome{}, fmt.Errorf("%w: validation sends active requests; enable allow_active in the workspace security scope", ErrInvalidRun)
	}
	merged := Request{Headers: map[string]string{}, Cookies: req.Cookies}
	for name, value := range run.Options.Headers {
		if value == "[redacted]" {
			continue
		}
		merged.Headers[name] = value
	}
	for name, value := range req.Headers {
		merged.Headers[http.CanonicalHeaderKey(strings.TrimSpace(name))] = strings.TrimSpace(value)
	}
	if merged.Cookies == "" && run.Options.Cookies != "" && run.Options.Cookies != "[redacted]" {
		merged.Cookies = run.Options.Cookies
	}
	merged = normalizeRequestHeaders(merged)
	if err := validateRequestHeaders(merged); err != nil {
		return ValidationOutcome{}, err
	}
	if len(req.Note) > 1000 {
		return ValidationOutcome{}, fmt.Errorf("%w: note is too long", ErrInvalidRun)
	}
	if req.WaitMS < 0 || req.WaitMS > 10000 {
		return ValidationOutcome{}, fmt.Errorf("%w: wait_ms must be between 0 and 10000", ErrInvalidRun)
	}

	targetURL := strings.TrimSpace(req.URL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(finding.MatchedAtOrTarget())
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return ValidationOutcome{}, fmt.Errorf("%w: unsupported validation method %q", ErrInvalidRun, method)
	}
	if req.Body != "" && (method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions) {
		return ValidationOutcome{}, fmt.Errorf("%w: a request body requires POST, PUT, PATCH or DELETE", ErrInvalidRun)
	}
	if len(req.Body) > maxValidationBody {
		return ValidationOutcome{}, fmt.Errorf("%w: validation body exceeds %d bytes", ErrInvalidRun, maxValidationBody)
	}
	if strings.ContainsRune(req.Body, '\x00') {
		return ValidationOutcome{}, fmt.Errorf("%w: validation body contains a NUL character", ErrInvalidRun)
	}
	if len(req.BodyContains) > maxValidationContains || len(req.BodyNotContains) > maxValidationContains {
		return ValidationOutcome{}, fmt.Errorf("%w: at most %d contains/not_contains checks are allowed", ErrInvalidRun, maxValidationContains)
	}
	for _, value := range append(append([]string{}, req.BodyContains...), req.BodyNotContains...) {
		if value == "" || len(value) > 512 {
			return ValidationOutcome{}, fmt.Errorf("%w: contains checks must be 1-512 bytes", ErrInvalidRun)
		}
	}
	if len(req.ExpectStatus) > 8 {
		return ValidationOutcome{}, fmt.Errorf("%w: at most 8 expected status codes are allowed", ErrInvalidRun)
	}
	for _, code := range req.ExpectStatus {
		if code < 100 || code > 599 {
			return ValidationOutcome{}, fmt.Errorf("%w: invalid expected status %d", ErrInvalidRun, code)
		}
	}
	var matchRegex *regexp.Regexp
	if raw := strings.TrimSpace(req.Regex); raw != "" {
		if len(raw) > 512 {
			return ValidationOutcome{}, fmt.Errorf("%w: regex is too long", ErrInvalidRun)
		}
		compiled, compileErr := regexp.Compile(raw)
		if compileErr != nil {
			return ValidationOutcome{}, fmt.Errorf("%w: invalid regex: %v", ErrInvalidRun, compileErr)
		}
		matchRegex = compiled
	}
	if kind == "oob" && !req.OOB {
		req.OOB = true
	}
	if strings.TrimSpace(targetURL) == "" {
		return ValidationOutcome{}, fmt.Errorf("%w: finding has no matched location; set url explicitly", ErrInvalidRun)
	}
	start := s.runner.Now().UTC()
	validation, err := s.performValidation(ctx, kind, req, method, targetURL, merged, matchRegex, finding, run, scope)
	if err != nil {
		return ValidationOutcome{}, err
	}
	validation.At = s.runner.Now().UTC()
	validation.DurationMS = validation.At.Sub(start).Milliseconds()
	if validation.DurationMS < 0 {
		validation.DurationMS = 0
	}
	record, err := s.recordValidation(run, finding, key, validation)
	if err != nil {
		return ValidationOutcome{}, err
	}
	updatedRun, err := s.store.LoadRun(run.ID)
	if err != nil {
		return ValidationOutcome{}, err
	}
	findingStatus := finding.Status
	for _, item := range updatedRun.Findings {
		if item.ID == finding.ID {
			findingStatus = item.Status
			break
		}
	}
	return ValidationOutcome{
		RunID: run.ID, FindingID: finding.ID, Key: key,
		FindingStatus: findingStatus, Triage: record, Validation: validation,
	}, nil
}

type validationExchange struct {
	status      int
	headers     http.Header
	body        []byte
	url         string
	requestText string
	response    string
	err         error
}

func (s *Service) performValidation(
	ctx context.Context, kind string, req ValidateRequest, method, targetURL string,
	merged Request, matchRegex *regexp.Regexp, finding Finding, run Run, scope Scope,
) (Validation, error) {
	validation := Validation{Kind: kind, ID: "V-" + ShortHash(fmt.Sprintf("%s|%s|%s|%d", run.ID, finding.ID, kind, s.runner.Now().UnixNano()), 10)}
	cfg, cfgErr := s.store.LoadIntegrations()
	if cfgErr != nil {
		return Validation{}, cfgErr
	}
	var oob *oobSession
	var token string
	if req.OOB {
		session, startErr := startOOBSession(cfg.OOB)
		if startErr != nil {
			return Validation{}, startErr
		}
		oob = session
		defer func() { _ = oob.Close() }()
		token = oob.NewToken()
		replacer := strings.NewReplacer(
			"{{CallbackURL}}", oob.CallbackURL(token),
			"{{CallbackHost}}", oob.CallbackHost(token),
		)
		targetURL = replacer.Replace(targetURL)
		req.Body = replacer.Replace(req.Body)
		for name, value := range req.Headers {
			req.Headers[name] = replacer.Replace(value)
		}
		if merged.Cookies != "" {
			merged.Cookies = replacer.Replace(merged.Cookies)
		}
		// Header values were replaced after validation; re-validate so
		// placeholder expansion cannot smuggle control characters.
		if err := validateRequestHeaders(normalizeRequestHeaders(merged)); err != nil {
			return Validation{}, err
		}
	}
	parsed, parseErr := url.Parse(targetURL)
	if parseErr != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return Validation{}, fmt.Errorf("%w: validation URL must be an absolute http or https URL", ErrInvalidRun)
	}
	if parsed.User != nil {
		return Validation{}, fmt.Errorf("%w: credentials are not allowed in validation URLs", ErrInvalidRun)
	}
	if parsed.Fragment != "" {
		parsed.Fragment = ""
		targetURL = parsed.String()
	}
	if err := scope.Check(targetURL); err != nil {
		return Validation{}, err
	}

	hasExpectations := len(req.BodyContains) > 0 || len(req.BodyNotContains) > 0 || matchRegex != nil || len(req.ExpectStatus) > 0
	useTemplateMatcher := (kind == "auto" || kind == "replay") && strings.TrimSpace(req.URL) == "" && strings.TrimSpace(req.Method) == "" && !hasExpectations && strings.HasPrefix(finding.Template, "template:")
	var tpl *compiledTemplate
	if useTemplateMatcher {
		id := strings.TrimPrefix(finding.Template, "template:")
		if selected, selectErr := selectTemplates(s.root, Request{Templates: []string{id}}); selectErr == nil && len(selected) == 1 {
			tpl = &selected[0]
		}
	}
	exchange, err := s.sendValidationRequest(ctx, method, targetURL, req.Body, merged)
	if err != nil {
		validation.Status = ValidationInconclusive
		validation.Summary = "Validation request failed: " + RedactSecrets(err.Error())
		validation.Request = method + " " + targetURL
		validation.Response = validation.Summary
		if req.Note != "" {
			validation.Summary += " — " + truncateText(RedactSecrets(req.Note), 300)
		}
		return s.attachValidationEvidence(validation, finding, method, targetURL, req.Body, merged), nil
	}
	validation.Request = exchange.requestText
	validation.Response = exchange.response
	matcherSummary := ""
	switch {
	case oob != nil:
		hits := oob.WaitFor(ctx, token, validationWaitMS(req, cfg.OOB))
		if len(hits) > 0 {
			hit := hits[0]
			validation.Status = ValidationConfirmed
			matcherSummary = "out-of-band callback received: " + hit.summary()
			validation.Summary = "Out-of-band callback confirmed for " + targetURL + " (" + hit.methodSummary() + ")"
			validation.Response += "\ncallback: " + hit.summary()
		} else {
			validation.Status = ValidationInconclusive
			validation.Summary = fmt.Sprintf("No out-of-band callback received within %dms for %s", validationWaitMS(req, cfg.OOB).Milliseconds(), targetURL)
		}
	case tpl != nil:
		matched := false
		for _, tplReq := range tpl.requests {
			resp := templateResponse{status: exchange.status, headers: exchange.headers, body: exchange.body, url: targetURL}
			if ok, summary := matchTemplateRequest(tplReq, resp, nil); ok {
				matched = true
				matcherSummary = summary
				break
			}
		}
		if matched {
			validation.Status = ValidationConfirmed
			validation.Summary = "Native template matcher still matches " + targetURL
			if matcherSummary != "" {
				validation.Summary += " (" + truncateText(matcherSummary, 160) + ")"
			}
		} else {
			validation.Status = ValidationRefuted
			validation.Summary = fmt.Sprintf("Native template matcher no longer matches %s (HTTP %d)", targetURL, exchange.status)
		}
	case hasExpectations:
		if failures := evaluateValidationExpectations(req, exchange, matchRegex); len(failures) > 0 {
			validation.Status = ValidationRefuted
			validation.Summary = "Expectations failed: " + strings.Join(failures, "; ")
		} else {
			validation.Status = ValidationConfirmed
			validation.Summary = fmt.Sprintf("All expectations matched %s (HTTP %d)", targetURL, exchange.status)
		}
	default:
		switch {
		case exchange.status == http.StatusNotFound || exchange.status == http.StatusGone:
			validation.Status = ValidationRefuted
			validation.Summary = fmt.Sprintf("Replay returned HTTP %d; the observed resource is no longer present", exchange.status)
		default:
			validation.Status = ValidationInconclusive
			validation.Summary = fmt.Sprintf("Replay returned HTTP %d (%d bytes); add body_contains, regex, expect_status or oob for a deterministic verdict", exchange.status, len(exchange.body))
		}
	}
	if req.Note != "" {
		validation.Summary += " — " + truncateText(RedactSecrets(req.Note), 300)
	}
	return s.attachValidationEvidence(validation, finding, method, targetURL, req.Body, merged), nil
}

func (h OOBHit) methodSummary() string {
	return h.Method + " " + h.Path
}

func evaluateValidationExpectations(req ValidateRequest, exchange validationExchange, matchRegex *regexp.Regexp) []string {
	var failures []string
	if len(req.ExpectStatus) > 0 {
		found := false
		for _, code := range req.ExpectStatus {
			if exchange.status == code {
				found = true
				break
			}
		}
		if !found {
			failures = append(failures, fmt.Sprintf("status %d not in %v", exchange.status, req.ExpectStatus))
		}
	}
	body := string(exchange.body)
	for _, needle := range req.BodyContains {
		if !strings.Contains(body, needle) {
			failures = append(failures, fmt.Sprintf("body does not contain %q", needle))
		}
	}
	for _, needle := range req.BodyNotContains {
		if strings.Contains(body, needle) {
			failures = append(failures, fmt.Sprintf("body contains forbidden %q", needle))
		}
	}
	if matchRegex != nil && !matchRegex.MatchString(body) {
		failures = append(failures, fmt.Sprintf("body does not match /%s/", matchRegex.String()))
	}
	return failures
}

func (s *Service) sendValidationRequest(ctx context.Context, method, targetURL, body string, merged Request) (validationExchange, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, reader)
	if err != nil {
		return validationExchange{}, err
	}
	httpReq.Header.Set("User-Agent", webUserAgent)
	httpReq.Header.Set("Accept", "*/*")
	if body != "" {
		httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	applyRequestHeaders(httpReq, merged)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	client := &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(httpReq)
	requestText := formatValidationRequest(httpReq, body)
	if err != nil {
		return validationExchange{requestText: requestText, err: err}, err
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxWebBodyBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		return validationExchange{requestText: requestText, err: readErr}, readErr
	}
	exchange := validationExchange{
		status: resp.StatusCode, headers: resp.Header.Clone(), body: data, url: targetURL,
		requestText: requestText,
		response:    fmt.Sprintf("HTTP %d\n%s\n%s", resp.StatusCode, RedactHeaders(resp.Header), truncateText(string(data), maxValidationExcerpt)),
	}
	return exchange, nil
}

func formatValidationRequest(req *http.Request, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", req.Method, req.URL.String())
	for name, values := range req.Header {
		value := strings.Join(values, ", ")
		if isSensitiveHeaderName(name) {
			value = "[redacted]"
		} else {
			value = RedactSecrets(value)
		}
		fmt.Fprintf(&b, "%s: %s\n", name, value)
	}
	if body != "" {
		b.WriteString("\n" + truncateText(RedactSecrets(body), 1000))
	}
	return b.String()
}

func (s *Service) attachValidationEvidence(
	validation Validation, finding Finding, method, targetURL, body string, merged Request,
) Validation {
	if validation.Request == "" {
		validation.Request = method + " " + targetURL
	}
	excerpt := fmt.Sprintf("validation: %s\nstatus: %s\nfinding: %s (%s)\ntarget: %s\n\nrequest:\n%s\n", validation.Kind, validation.Status, finding.Title, finding.ID, targetURL, validation.Request)
	if validation.Response != "" {
		excerpt += "\nresponse:\n" + truncateText(RedactSecrets(validation.Response), 2500)
	}
	if len(merged.Headers) > 0 {
		headerView := http.Header{}
		for name, value := range merged.Headers {
			headerView.Set(name, value)
		}
		excerpt += "\nrequest headers: " + truncateText(RedactHeaders(headerView), 500)
	}
	if body != "" {
		excerpt += "\nrequest body: " + truncateText(RedactSecrets(body), 500)
	}
	ev := newEvidence("validation:"+validation.Kind, "validate", validation.Summary, excerpt)
	validation.EvidenceID = ev.ID
	validation.Excerpt = ev.Excerpt
	validation.SHA256 = ev.SHA256
	validation.evidence = &ev
	return validation
}

// recordValidation persists the validation on the triage record, updates the
// finding status and appends the validation evidence to the run.
func (s *Service) recordValidation(run Run, finding Finding, key string, validation Validation) (TriageRecord, error) {
	records, err := s.store.LoadTriage()
	if err != nil {
		return TriageRecord{}, err
	}
	now := s.runner.Now().UTC()
	record, exists := records[key]
	if !exists {
		record = TriageRecord{
			Key: key, Status: TriageUnconfirmed,
			FirstSeenAt: run.StartedAt, FirstSeenRunID: run.ID,
		}
		if record.FirstSeenAt.IsZero() {
			record.FirstSeenAt = now
		}
	}
	record.RunID = run.ID
	record.FindingID = finding.ID
	record.Target = run.Target
	record.Title = finding.Title
	record.Tool = finding.Tool
	record.Template = finding.Template
	if record.Severity == "" {
		record.Severity = finding.Severity
	}
	if len(record.CWE) == 0 {
		record.CWE = append([]string(nil), finding.CWE...)
	}
	record.LastSeenAt = run.StartedAt
	record.LastSeenRunID = run.ID
	previousStatus := record.Status
	if previousStatus == "" {
		previousStatus = TriageUnconfirmed
	}
	switch validation.Status {
	case ValidationConfirmed:
		record.Status = TriageConfirmed
	case ValidationRefuted:
		record.Status = TriageRejected
	}
	record.Validations = append(record.Validations, validation)
	if len(record.Validations) > 20 {
		record.Validations = record.Validations[len(record.Validations)-20:]
	}
	record.UpdatedAt = now
	record.Key = key
	outcome, credit := playbookOutcomeForTransition(&record, previousStatus, key, PlaybookResultRefuted, "validation "+validation.Status)
	records[key] = record
	if err := s.store.SaveTriage(records); err != nil {
		return TriageRecord{}, err
	}
	if credit {
		if _, outcomeErr := s.store.RecordPlaybookOutcome(outcome); outcomeErr != nil {
			return TriageRecord{}, outcomeErr
		}
	}
	_ = s.store.AppendAudit(AuditEvent{
		Event: "validation", Target: finding.MatchedAtOrTarget(), FindingKey: key, Status: validation.Status,
		Detail: fmt.Sprintf("kind=%s evidence=%s %s", validation.Kind, validation.EvidenceID, validation.Summary),
	})
	findingStatus := findingStatusForTriage(record.Status)
	evidenceID := validation.EvidenceID
	rawEvidence := validation.evidence
	if _, err := s.store.UpdateRun(run.ID, func(r *Run) {
		if rawEvidence != nil && rawEvidence.ID != "" {
			known := false
			for _, existing := range r.Evidence {
				if existing.ID == rawEvidence.ID {
					known = true
					break
				}
			}
			if !known {
				r.Evidence = append(r.Evidence, *rawEvidence)
			}
		}
		for i := range r.Findings {
			if r.Findings[i].ID != finding.ID {
				continue
			}
			r.Findings[i].Status = findingStatus
			if evidenceID != "" {
				known := false
				for _, existing := range r.Findings[i].EvidenceIDs {
					if existing == evidenceID {
						known = true
						break
					}
				}
				if !known {
					r.Findings[i].EvidenceIDs = append(r.Findings[i].EvidenceIDs, evidenceID)
				}
			}
		}
	}); err != nil {
		return TriageRecord{}, err
	}
	return record, nil
}
