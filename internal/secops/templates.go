package secops

import (
	"context"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	yaml "go.yaml.in/yaml/v4"
)

const (
	maxTemplateFileBytes      = 256 << 10
	maxWorkspaceTemplates     = 100
	maxTemplateRequests       = 200
	maxTemplateRequestsPerTpl = 64
	maxTemplatePathsPerReq    = 8
	maxTemplateMatchers       = 12
	maxTemplateExtractors     = 16
	maxTemplateRedirects      = 3
	maxTemplateBodyBytes      = 16 << 10
	maxTemplatePayloadKeys    = 8
	maxTemplatePayloadValues  = 32
	maxTemplatePayloadCombos  = 64
	maxTemplateHeadlessBlocks = 4
	maxTemplateHeadlessSteps  = 8
	maxTemplateHeadlessWaitMS = 5000
	maxTemplateHeadlessCode   = 4096
	maxTemplateHeadlessHTML   = 256 << 10
)

var (
	remainingPlaceholderPattern = regexp.MustCompile(`\{\{[A-Za-z0-9_]+\}\}`)
	templateMethods             = map[string]bool{
		http.MethodGet: true, http.MethodHead: true, http.MethodOptions: true,
		http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true,
	}
	templateBodyMethods = map[string]bool{
		http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true,
	}
)

//go:embed templates/*.yaml
var builtinTemplatesFS embed.FS

// yamlStringList decodes a YAML scalar or sequence into a string slice.
type yamlStringList []string

// UnmarshalYAML accepts either a single scalar value or a sequence.
func (s *yamlStringList) UnmarshalYAML(node *yaml.Node) error {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.ScalarNode:
		var single string
		if err := node.Decode(&single); err != nil {
			return err
		}
		if strings.TrimSpace(single) != "" {
			*s = []string{single}
		}
		return nil
	case yaml.SequenceNode:
		var items []string
		if err := node.Decode(&items); err != nil {
			return err
		}
		*s = items
		return nil
	default:
		return fmt.Errorf("expected a string or a list of strings")
	}
}

type templateInfo struct {
	Name           string `yaml:"name"`
	Severity       string `yaml:"severity"`
	Description    string `yaml:"description"`
	Remediation    string `yaml:"remediation"`
	Tags           yamlStringList
	Reference      yamlStringList
	CWE            yamlStringList
	CVE            yamlStringList
	Classification struct {
		CWEID yamlStringList `yaml:"cwe-id"`
		CVEID yamlStringList `yaml:"cve-id"`
	} `yaml:"classification"`
}

type templateMatcherYAML struct {
	Type            string   `yaml:"type"`
	Status          []int    `yaml:"status"`
	Words           []string `yaml:"words"`
	Regex           []string `yaml:"regex"`
	Size            []int    `yaml:"size"`
	DSL             []string `yaml:"dsl"`
	Part            string   `yaml:"part"`
	Condition       string   `yaml:"condition"`
	Negative        bool     `yaml:"negative"`
	CaseInsensitive bool     `yaml:"case-insensitive"`
}

type templateExtractorYAML struct {
	Type     string   `yaml:"type"`
	Name     string   `yaml:"name"`
	Part     string   `yaml:"part"`
	Regex    []string `yaml:"regex"`
	Group    int      `yaml:"group"`
	Kval     []string `yaml:"kval"`
	JSON     []string `yaml:"json"`
	Internal bool     `yaml:"internal"`
}

type templateHTTPYAML struct {
	Method            string                    `yaml:"method"`
	Path              yamlStringList            `yaml:"path"`
	Raw               yamlStringList            `yaml:"raw"`
	Body              string                    `yaml:"body"`
	Headers           map[string]string         `yaml:"headers"`
	MatchersCondition string                    `yaml:"matchers-condition"`
	Matchers          []templateMatcherYAML     `yaml:"matchers"`
	Extractors        []templateExtractorYAML   `yaml:"extractors"`
	Redirects         bool                      `yaml:"redirects"`
	CookieReuse       bool                      `yaml:"cookie-reuse"`
	Payloads          map[string]yamlStringList `yaml:"payloads"`
	Attack            string                    `yaml:"attack"`
}

type templateHeadlessStepYAML struct {
	Action string `yaml:"action"`
	URL    string `yaml:"url"`
	MS     int    `yaml:"ms"`
	Code   string `yaml:"code"`
}

type templateHeadlessYAML struct {
	Steps             []templateHeadlessStepYAML `yaml:"steps"`
	MatchersCondition string                     `yaml:"matchers-condition"`
	Matchers          []templateMatcherYAML      `yaml:"matchers"`
}

type templateYAML struct {
	ID               string                 `yaml:"id"`
	Info             templateInfo           `yaml:"info"`
	HTTP             []templateHTTPYAML     `yaml:"http"`
	Requests         []templateHTTPYAML     `yaml:"requests"`
	Headless         []templateHeadlessYAML `yaml:"headless"`
	StopAtFirstMatch bool                   `yaml:"stop-at-first-match"`
}

type compiledMatcher struct {
	typ             string
	status          []int
	words           []string
	regex           []*regexp.Regexp
	regexRaw        []string
	size            []int
	dsl             []string
	part            string
	condition       string
	negative        bool
	caseInsensitive bool
}

type compiledExtractor struct {
	typ   string
	name  string
	part  string
	regex []*regexp.Regexp
	group int
	kval  []string
	json  []string
}

type compiledTemplateRequest struct {
	method      string
	paths       []string
	body        string
	headers     map[string]string
	condition   string
	matchers    []compiledMatcher
	extractors  []compiledExtractor
	redirects   bool
	cookieReuse bool
	payloads    map[string][]string
	attack      string
}

type compiledHeadlessStep struct {
	action string
	url    string
	ms     int
	code   string
}

type compiledHeadlessBlock struct {
	steps     []compiledHeadlessStep
	condition string
	matchers  []compiledMatcher
}

func bodyUsesCallback(body string) bool {
	return strings.Contains(body, "{{CallbackURL}}") || strings.Contains(body, "{{CallbackHost}}")
}

// usesCallback reports whether any path, body, header or headless step
// references the OOB callback variables.
func (r compiledTemplateRequest) usesCallback() bool {
	if bodyUsesCallback(r.body) {
		return true
	}
	for _, p := range r.paths {
		if bodyUsesCallback(p) {
			return true
		}
	}
	for _, value := range r.headers {
		if bodyUsesCallback(value) {
			return true
		}
	}
	return false
}

func (b compiledHeadlessBlock) usesCallback() bool {
	for _, step := range b.steps {
		if bodyUsesCallback(step.url) || bodyUsesCallback(step.code) {
			return true
		}
	}
	return false
}

func (t compiledTemplate) usesCallback() bool {
	for _, req := range t.requests {
		if req.usesCallback() {
			return true
		}
	}
	for _, block := range t.headless {
		if block.usesCallback() {
			return true
		}
	}
	return false
}

type compiledTemplate struct {
	id               string
	name             string
	severity         Severity
	description      string
	remediation      string
	tags             []string
	references       []string
	cwe              []string
	cve              []string
	source           string
	path             string
	requests         []compiledTemplateRequest
	headless         []compiledHeadlessBlock
	stopAtFirstMatch bool
}

// TemplateInfo is the compact description of one native template.
type TemplateInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Severity     string   `json:"severity"`
	Description  string   `json:"description,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Source       string   `json:"source"`
	Path         string   `json:"path,omitempty"`
	RequestCount int      `json:"request_count"`
	UsesCallback bool     `json:"uses_callback,omitempty"`
	Headless     bool     `json:"headless,omitempty"`
}

func (t compiledTemplate) info() TemplateInfo {
	requests := 0
	for _, req := range t.requests {
		requests += len(req.paths)
	}
	requests += len(t.headless)
	return TemplateInfo{
		ID:           t.id,
		Name:         t.name,
		Severity:     string(t.severity),
		Description:  t.description,
		Tags:         append([]string(nil), t.tags...),
		Source:       t.source,
		Path:         t.path,
		RequestCount: requests,
		UsesCallback: t.usesCallback(),
		Headless:     len(t.headless) > 0,
	}
}

var templateIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

func parseTemplateDocument(data []byte, source, path string) (compiledTemplate, error) {
	if len(data) > maxTemplateFileBytes {
		return compiledTemplate{}, fmt.Errorf("template %s exceeds %d bytes", path, maxTemplateFileBytes)
	}
	var doc templateYAML
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return compiledTemplate{}, fmt.Errorf("parsing template %s: %w", path, err)
	}
	id := strings.ToLower(strings.TrimSpace(doc.ID))
	if !templateIDPattern.MatchString(id) {
		return compiledTemplate{}, fmt.Errorf("template %s has an invalid id %q (use lowercase letters, digits, dots, dashes or underscores)", path, doc.ID)
	}
	name := strings.TrimSpace(doc.Info.Name)
	if name == "" {
		return compiledTemplate{}, fmt.Errorf("template %s is missing info.name", path)
	}
	severityRaw := strings.ToLower(strings.TrimSpace(doc.Info.Severity))
	if severityRaw == "" {
		severityRaw = string(SeverityInfo)
	}
	severity, err := ParseSeverity(severityRaw)
	if err != nil {
		return compiledTemplate{}, fmt.Errorf("template %s: %w", path, err)
	}
	rawRequests := append([]templateHTTPYAML{}, doc.HTTP...)
	rawRequests = append(rawRequests, doc.Requests...)
	requests, err := compileTemplateRequests(rawRequests, path)
	if err != nil {
		return compiledTemplate{}, err
	}
	headless, err := compileTemplateHeadless(doc.Headless, path)
	if err != nil {
		return compiledTemplate{}, err
	}
	if len(requests) == 0 && len(headless) == 0 {
		return compiledTemplate{}, fmt.Errorf("template %s has no http/requests or headless entries", path)
	}
	info := doc.Info
	tags := normalizedTags(info.Tags)
	refs := cleanStrings(info.Reference)
	cwe := cleanStrings(append(append([]string{}, info.CWE...), info.Classification.CWEID...))
	cve := cleanStrings(append(append([]string{}, info.CVE...), info.Classification.CVEID...))
	// Uppercase CWE/CVE identifiers for consistent reporting.
	for i, v := range cwe {
		cwe[i] = strings.ToUpper(v)
	}
	for i, v := range cve {
		cve[i] = strings.ToUpper(v)
	}
	return compiledTemplate{
		id:               id,
		name:             name,
		severity:         severity,
		description:      strings.TrimSpace(info.Description),
		remediation:      strings.TrimSpace(info.Remediation),
		tags:             tags,
		references:       refs,
		cwe:              cwe,
		cve:              cve,
		source:           source,
		path:             path,
		requests:         requests,
		headless:         headless,
		stopAtFirstMatch: doc.StopAtFirstMatch,
	}, nil
}

func normalizedTags(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			tag := strings.ToLower(strings.TrimSpace(part))
			if tag == "" || seen[tag] {
				continue
			}
			seen[tag] = true
			out = append(out, tag)
		}
	}
	return out
}

func cleanStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func compileMatcher(raw templateMatcherYAML) (compiledMatcher, error) {
	typ := strings.ToLower(strings.TrimSpace(raw.Type))
	m := compiledMatcher{
		typ: typ, part: strings.ToLower(strings.TrimSpace(raw.Part)), condition: strings.ToLower(strings.TrimSpace(raw.Condition)),
		negative: raw.Negative, caseInsensitive: raw.CaseInsensitive, status: raw.Status, words: raw.Words,
		size: raw.Size, dsl: cleanStrings(raw.DSL), regexRaw: raw.Regex,
	}
	if m.part == "" {
		m.part = "body"
	}
	switch m.part {
	case "body", "header", "all", "response":
	default:
		return compiledMatcher{}, fmt.Errorf("unsupported matcher part %q", raw.Part)
	}
	if m.condition == "" {
		m.condition = "or"
	}
	if m.condition != "and" && m.condition != "or" {
		return compiledMatcher{}, fmt.Errorf("unsupported matcher condition %q", raw.Condition)
	}
	switch typ {
	case "status":
		if len(m.status) == 0 || len(m.status) > 20 {
			return compiledMatcher{}, fmt.Errorf("status matcher needs 1-20 status codes")
		}
		for _, code := range m.status {
			if code < 100 || code > 599 {
				return compiledMatcher{}, fmt.Errorf("invalid status code %d", code)
			}
		}
	case "word":
		if len(m.words) == 0 || len(m.words) > 50 {
			return compiledMatcher{}, fmt.Errorf("word matcher needs 1-50 words")
		}
	case "regex":
		if len(m.regexRaw) == 0 || len(m.regexRaw) > 20 {
			return compiledMatcher{}, fmt.Errorf("regex matcher needs 1-20 expressions")
		}
		for _, expr := range m.regexRaw {
			compiled, err := regexp.Compile(expr)
			if err != nil {
				return compiledMatcher{}, fmt.Errorf("invalid regex %q: %w", expr, err)
			}
			m.regex = append(m.regex, compiled)
		}
	case "size":
		if len(m.size) == 0 || len(m.size) > 20 {
			return compiledMatcher{}, fmt.Errorf("size matcher needs 1-20 sizes")
		}
	case "dsl":
		if len(m.dsl) == 0 || len(m.dsl) > 10 {
			return compiledMatcher{}, fmt.Errorf("dsl matcher needs 1-10 expressions")
		}
		for _, expr := range m.dsl {
			if _, err := evalDSL(expr, templateResponse{status: http.StatusOK, headers: http.Header{}}); err != nil {
				return compiledMatcher{}, fmt.Errorf("unsupported dsl expression %q: %w", expr, err)
			}
		}
	case "oob", "callback":
		m.typ = "oob"
	default:
		return compiledMatcher{}, fmt.Errorf("unsupported matcher type %q (use status, word, regex, size, dsl or oob)", raw.Type)
	}
	return m, nil
}

// loadAllTemplates loads embedded built-ins followed by workspace templates.
func loadAllTemplates(root string) ([]compiledTemplate, error) {
	var out []compiledTemplate
	seen := map[string]string{}
	entries, err := fs.ReadDir(builtinTemplatesFS, "templates")
	if err != nil {
		return nil, fmt.Errorf("reading built-in templates: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || (!strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml")) {
			continue
		}
		data, readErr := builtinTemplatesFS.ReadFile("templates/" + entry.Name())
		if readErr != nil {
			return nil, readErr
		}
		tpl, parseErr := parseTemplateDocument(data, "builtin", entry.Name())
		if parseErr != nil {
			return nil, fmt.Errorf("built-in template: %w", parseErr)
		}
		if prev, exists := seen[tpl.id]; exists {
			return nil, fmt.Errorf("duplicate template id %q (%s and %s)", tpl.id, prev, tpl.path)
		}
		seen[tpl.id] = "builtin/" + tpl.path
		out = append(out, tpl)
	}
	workspaceDir := filepath.Join(StateDirFor(root), "templates")
	wsEntries, err := os.ReadDir(workspaceDir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, fmt.Errorf("reading workspace templates: %w", err)
	}
	count := 0
	for _, entry := range wsEntries {
		if entry.IsDir() || (!strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml")) {
			continue
		}
		count++
		if count > maxWorkspaceTemplates {
			return nil, fmt.Errorf("workspace has more than %d template files in %s", maxWorkspaceTemplates, filepath.Join(StateDir, "templates"))
		}
		path := filepath.Join(workspaceDir, entry.Name())
		tpl, loadErr := loadTemplateFile(path, root, "workspace")
		if loadErr != nil {
			return nil, loadErr
		}
		if prev, exists := seen[tpl.id]; exists {
			return nil, fmt.Errorf("duplicate template id %q (%s and workspace/%s)", tpl.id, prev, entry.Name())
		}
		seen[tpl.id] = "workspace/" + tpl.path
		out = append(out, tpl)
	}
	return out, nil
}

func loadTemplateFile(path, root, source string) (compiledTemplate, error) {
	resolved, rel, err := resolveWorkspaceTemplatePath(root, path)
	if err != nil {
		return compiledTemplate{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return compiledTemplate{}, fmt.Errorf("template not found: %s", path)
	}
	if info.IsDir() {
		return compiledTemplate{}, fmt.Errorf("template path is a directory: %s", path)
	}
	ext := strings.ToLower(filepath.Ext(resolved))
	if ext != ".yaml" && ext != ".yml" {
		return compiledTemplate{}, fmt.Errorf("template must be a .yaml or .yml file: %s", path)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return compiledTemplate{}, fmt.Errorf("reading template %s: %w", path, err)
	}
	return parseTemplateDocument(data, source, filepath.ToSlash(rel))
}

func resolveWorkspaceTemplatePath(root, input string) (resolved, rel string, err error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", fmt.Errorf("template path is empty")
	}
	path := input
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, filepath.FromSlash(path))
	}
	relPath, relErr := filepath.Rel(root, path)
	if relErr != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("template must live inside the workspace: %s", input)
	}
	return path, relPath, nil
}

func selectTemplates(root string, req Request) ([]compiledTemplate, error) {
	all, err := loadAllTemplates(root)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]compiledTemplate, len(all))
	for _, tpl := range all {
		byID[tpl.id] = tpl
	}
	selected := make([]compiledTemplate, 0, len(all))
	seen := map[string]bool{}
	if len(req.Templates) > 0 {
		for _, selector := range req.Templates {
			selector = strings.TrimSpace(selector)
			if selector == "" {
				continue
			}
			if tpl, ok := byID[strings.ToLower(selector)]; ok {
				if !seen[tpl.id] {
					seen[tpl.id] = true
					selected = append(selected, tpl)
				}
				continue
			}
			if strings.HasSuffix(strings.ToLower(selector), ".yaml") || strings.HasSuffix(strings.ToLower(selector), ".yml") || strings.ContainsAny(selector, `/\`) {
				tpl, loadErr := loadTemplateFile(selector, root, "workspace")
				if loadErr != nil {
					return nil, loadErr
				}
				if !seen[tpl.id] {
					seen[tpl.id] = true
					selected = append(selected, tpl)
				}
				continue
			}
			return nil, fmt.Errorf("unknown template %q (use an id from security templates or a workspace .yaml path)", selector)
		}
	} else {
		for _, tpl := range all {
			if !seen[tpl.id] {
				seen[tpl.id] = true
				selected = append(selected, tpl)
			}
		}
	}
	severities := map[string]bool{}
	for _, v := range req.Severity {
		for _, part := range strings.Split(v, ",") {
			if sev := strings.ToLower(strings.TrimSpace(part)); sev != "" {
				severities[sev] = true
			}
		}
	}
	tags := map[string]bool{}
	for _, tag := range req.Tags {
		if tag = strings.ToLower(strings.TrimSpace(tag)); tag != "" {
			tags[tag] = true
		}
	}
	filtered := make([]compiledTemplate, 0, len(selected))
	for _, tpl := range selected {
		if len(severities) > 0 && !severities[string(tpl.severity)] {
			continue
		}
		if len(tags) > 0 {
			matched := false
			for _, tag := range tpl.tags {
				if tags[tag] {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		filtered = append(filtered, tpl)
	}
	if len(filtered) == 0 {
		return nil, fmt.Errorf("no templates match the requested ids, tags or severities")
	}
	return filtered, nil
}

type templatesAdapter struct {
	root   string
	client *http.Client
}

func (templatesAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "templates",
		Name:        "Atlas Template Checks",
		Description: "Built-in native HTTP exposure checks using simple Nuclei-style YAML templates. Works without external binaries and loads custom templates from .atlas/security/templates.",
		Category:    "web",
		Binary:      "built-in",
		Active:      true,
		Native:      true,
	}
}

// SupportsRequestHeaders reports that templates applies custom headers and cookies.
func (templatesAdapter) SupportsRequestHeaders() bool { return true }

func (templatesAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }

func (templatesAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, fmt.Errorf("templates is a built-in adapter and does not accept command output")
}

type templateResponse struct {
	status  int
	headers http.Header
	body    []byte
	url     string
}

func (r templateResponse) headerText() string {
	keys := make([]string, 0, len(r.headers))
	for key := range r.headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, key := range keys {
		for _, value := range r.headers[key] {
			b.WriteString(key + ": " + value + "\r\n")
		}
	}
	return b.String()
}

func (r templateResponse) part(name string) string {
	switch name {
	case "header":
		return r.headerText()
	case "all", "response":
		return r.headerText() + "\r\n" + string(r.body)
	default:
		return string(r.body)
	}
}

func (a templatesAdapter) Execute(ctx context.Context, req Request, authorize func(string) error) (Result, error) {
	templates, err := selectTemplates(a.root, req)
	if err != nil {
		return Result{}, err
	}
	start, err := webStartURL(req.Target)
	if err != nil {
		return Result{}, err
	}
	scheme := strings.ToLower(start.Scheme)
	hostname := strings.ToLower(start.Hostname())
	port := start.Port()
	if port == "" {
		if scheme == "http" {
			port = "80"
		} else {
			port = "443"
		}
	}
	baseURL := scheme + "://" + start.Host
	hostnameValue := start.Host
	baseVars := map[string]string{
		"BaseURL": baseURL, "RootURL": baseURL, "Hostname": hostnameValue,
		"Host": hostname, "Port": port, "Scheme": scheme,
	}
	client := a.client
	if client == nil {
		client = webHTTPClient(nil, false)
	}
	exec := &templateExecutor{ctx: ctx, authorize: authorize, secReq: req, rate: req.RateLimit}
	var browser *headlessBrowser
	defer func() {
		if browser != nil {
			browser.Close()
		}
	}()
	needsOOB := false
	for _, tpl := range templates {
		if tpl.usesCallback() {
			needsOOB = true
			break
		}
	}
	var oob *oobSession
	if needsOOB {
		cfg, cfgErr := NewStore(a.root).LoadIntegrations()
		if cfgErr != nil {
			return Result{}, cfgErr
		}
		oob, err = startOOBSession(cfg.OOB)
		if err != nil {
			return Result{}, err
		}
		defer func() { _ = oob.Close() }()
	}
	var result Result
	totalRequests := 0
	anySuccess := false
	var lastErr error
	stop := false
	type pendingMatch struct {
		req  compiledTemplateRequest
		resp templateResponse
	}
	emitFinding := func(tpl compiledTemplate, tplReq compiledTemplateRequest, resp templateResponse, matchedSummary string, hit *OOBHit) {
		bodyPreview := truncateText(string(resp.body), 2000)
		excerpt := fmt.Sprintf("template: %s\nrequest: %s %s\nstatus: %d\n%smatched: %s\nbody:\n%s",
			tpl.id, tplReq.method, resp.url, resp.status, RedactHeaders(resp.headers), matchedSummary, bodyPreview)
		summary := fmt.Sprintf("Template %s matched %s (HTTP %d)", tpl.id, resp.url, resp.status)
		if hit != nil {
			excerpt += "\ncallback: " + hit.summary()
			summary = fmt.Sprintf("Template %s matched %s (callback received)", tpl.id, resp.url)
		}
		ev := newEvidence("template:"+tpl.id, "templates", summary, excerpt)
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       tpl.name,
			Severity:    tpl.severity,
			Status:      StatusUnconfirmed,
			Category:    "template",
			Tool:        "templates",
			Template:    "template:" + tpl.id,
			Target:      req.Target,
			MatchedAt:   resp.url,
			Description: tpl.description,
			Remediation: tpl.remediation,
			CWE:         append([]string(nil), tpl.cwe...),
			CVE:         append([]string(nil), tpl.cve...),
			References:  append([]string(nil), tpl.references...),
			Tags:        append([]string(nil), tpl.tags...),
			EvidenceIDs: []string{ev.ID},
		})
	}

	for _, tpl := range templates {
		token := ""
		callbackURL, callbackHost := "", ""
		if tpl.usesCallback() && oob != nil {
			token = oob.NewToken()
			callbackURL = oob.CallbackURL(token)
			callbackHost = oob.CallbackHost(token)
		}
		extracted := map[string]string{}
		var pending []pendingMatch
		tplClient := client
		if tpl.usesCookieJar() {
			tplClient = templateClientWithJar(client)
		}
		tplRequests := 0
		tplStop := false
		baseProbeVars := func(combo map[string]string) map[string]string {
			probeVars := make(map[string]string, len(baseVars)+len(req.Vars)+len(extracted)+len(combo)+4)
			for key, value := range baseVars {
				probeVars[key] = value
			}
			for key, value := range req.Vars {
				probeVars[key] = value
			}
			for key, value := range extracted {
				probeVars[key] = value
			}
			for key, value := range combo {
				probeVars[key] = value
			}
			if token != "" {
				probeVars["CallbackURL"] = callbackURL
				probeVars["CallbackHost"] = callbackHost
			}
			probeVars["randstr"] = randomHexToken(6)
			probeVars["timestamp"] = strconv.FormatInt(time.Now().Unix(), 10)
			return probeVars
		}
		for _, tplReq := range tpl.requests {
			if tplStop || stop {
				break
			}
			for _, combo := range tplReq.payloadCombinations() {
				if tplStop || stop {
					break
				}
				for _, rawPath := range tplReq.paths {
					if totalRequests >= maxTemplateRequests {
						stop = true
						break
					}
					if tplRequests >= maxTemplateRequestsPerTpl {
						tplStop = true
						break
					}
					if ctx.Err() != nil {
						return Result{}, ctx.Err()
					}
					probeVars := baseProbeVars(combo)
					rendered := renderTemplateValue(rawPath, probeVars)
					if remainingPlaceholderPattern.MatchString(rendered) {
						lastErr = fmt.Errorf("unresolved template variable in path")
						continue
					}
					targetURL, urlErr := templateTargetURL(baseURL, rendered)
					if urlErr != nil {
						lastErr = urlErr
						continue
					}
					renderedBody := ""
					if tplReq.body != "" {
						renderedBody = renderTemplateValue(tplReq.body, probeVars)
						if remainingPlaceholderPattern.MatchString(renderedBody) {
							lastErr = fmt.Errorf("unresolved template variable in body")
							continue
						}
					}
					renderedHeaders, headersOK := renderTemplateHeaders(tplReq.headers, probeVars)
					if !headersOK {
						lastErr = fmt.Errorf("unresolved template variable in headers")
						continue
					}
					totalRequests++
					tplRequests++
					resp, fetchErr := exec.fetch(tplClient, tpl, tplReq, targetURL, renderedBody, renderedHeaders)
					if len(exec.outOfScope) > 0 {
						for _, record := range exec.outOfScope {
							result.Evidence = append(result.Evidence, record.evidence)
							result.Findings = append(result.Findings, record.finding)
						}
						exec.outOfScope = exec.outOfScope[:0]
						anySuccess = true
					}
					if fetchErr != nil {
						if ctx.Err() != nil {
							return Result{}, ctx.Err()
						}
						if resp == nil {
							lastErr = fetchErr
						}
						continue
					}
					if resp == nil {
						continue
					}
					anySuccess = true
					if len(tplReq.extractors) > 0 {
						for key, value := range applyTemplateExtractors(tplReq.extractors, *resp) {
							extracted[key] = value
						}
					}
					if len(tplReq.matchers) == 0 {
						continue
					}
					if token != "" {
						pending = append(pending, pendingMatch{req: tplReq, resp: *resp})
						continue
					}
					matched, matchedSummary := matchTemplateRequest(tplReq, *resp, nil)
					if !matched {
						continue
					}
					emitFinding(tpl, tplReq, *resp, matchedSummary, nil)
					if tpl.stopAtFirstMatch {
						tplStop = true
						break
					}
					if len(result.Findings) >= MaxFindingsPerRun {
						stop = true
						break
					}
				}
				if tplStop || stop {
					break
				}
			}
			if tplStop || stop {
				break
			}
		}
		if token != "" && !stop && !tplStop && len(pending) > 0 {
			hits := oob.Wait(ctx, token)
			var hit *OOBHit
			if len(hits) > 0 {
				first := hits[0]
				hit = &first
			}
			for _, entry := range pending {
				matched, matchedSummary := matchTemplateRequest(entry.req, entry.resp, hit)
				if !matched {
					continue
				}
				emitFinding(tpl, entry.req, entry.resp, matchedSummary, hit)
				if tpl.stopAtFirstMatch {
					tplStop = true
					break
				}
				if len(result.Findings) >= MaxFindingsPerRun {
					stop = true
					break
				}
			}
		}
		// Headless blocks render JavaScript-heavy pages in the scope-proxied
		// headless browser and evaluate matchers against the rendered DOM.
		if !stop && !tplStop {
			for _, block := range tpl.headless {
				if totalRequests >= maxTemplateRequests {
					stop = true
					break
				}
				if tplRequests >= maxTemplateRequestsPerTpl {
					tplStop = true
					break
				}
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				totalRequests++
				tplRequests++
				resp, hit, headErr := executeHeadlessBlock(ctx, a.root, authorize, &browser, block, baseURL, baseProbeVars(nil), token, oob)
				if headErr != nil {
					if ctx.Err() != nil {
						return Result{}, ctx.Err()
					}
					lastErr = headErr
					continue
				}
				anySuccess = true
				matchReq := compiledTemplateRequest{condition: block.condition, matchers: block.matchers}
				matched, matchedSummary := matchTemplateRequest(matchReq, resp, hit)
				if !matched {
					continue
				}
				emitFinding(tpl, matchReq, resp, matchedSummary, hit)
				if tpl.stopAtFirstMatch {
					tplStop = true
					break
				}
				if len(result.Findings) >= MaxFindingsPerRun {
					stop = true
					break
				}
			}
		}
		if stop {
			break
		}
	}
	if totalRequests > 0 && !anySuccess && lastErr != nil {
		return Result{}, fmt.Errorf("template checks could not complete any request: %s", RedactSecrets(lastErr.Error()))
	}
	return result, nil
}

func templateTargetURL(baseURL, rendered string) (string, error) {
	rendered = strings.TrimSpace(rendered)
	if rendered == "" {
		return "", fmt.Errorf("template path is empty")
	}
	var raw string
	switch {
	case strings.HasPrefix(rendered, "http://") || strings.HasPrefix(rendered, "https://"):
		raw = rendered
	case strings.HasPrefix(rendered, "/"):
		raw = baseURL + rendered
	default:
		raw = baseURL + "/" + rendered
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("invalid template target URL")
	}
	u.Fragment = ""
	return u.String(), nil
}

type templateExecutor struct {
	ctx        context.Context
	authorize  func(string) error
	secReq     Request
	rate       int
	lastReq    time.Time
	outOfScope []outOfScopeRecord
}

func (e *templateExecutor) waitRate() error {
	if e.rate <= 0 {
		return nil
	}
	interval := time.Second / time.Duration(e.rate)
	if !e.lastReq.IsZero() {
		delay := e.lastReq.Add(interval).Sub(time.Now())
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-e.ctx.Done():
				return e.ctx.Err()
			case <-timer.C:
			}
		}
	}
	e.lastReq = time.Now()
	return nil
}

func (e *templateExecutor) fetch(client *http.Client, tpl compiledTemplate, tplReq compiledTemplateRequest, targetURL, body string, headers map[string]string) (*templateResponse, error) {
	current := targetURL
	for hop := 0; hop <= maxTemplateRedirects; hop++ {
		if e.authorize != nil {
			if err := e.authorize(current); err != nil {
				if hop == 0 {
					return nil, fmt.Errorf("template target refused by scope: %w", err)
				}
				// A redirect left the authorized scope; record it and do not follow.
				return nil, e.recordOutOfScopeRedirect(current, err, tpl)
			}
		}
		if err := e.waitRate(); err != nil {
			return nil, err
		}
		var bodyReader io.Reader
		if hop == 0 && body != "" {
			bodyReader = strings.NewReader(body)
		}
		httpReq, err := http.NewRequestWithContext(e.ctx, tplReq.method, current, bodyReader)
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("User-Agent", webUserAgent)
		httpReq.Header.Set("Accept", "*/*")
		for name, value := range headers {
			httpReq.Header.Set(name, value)
		}
		applyRequestHeaders(httpReq, e.secReq)
		resp, err := client.Do(httpReq)
		if err != nil {
			return nil, fmt.Errorf("request %s: %w", RedactSecrets(current), err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxWebBodyBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("reading %s: %w", RedactSecrets(current), readErr)
		}
		respData := &templateResponse{status: resp.StatusCode, headers: resp.Header.Clone(), body: body, url: current}
		if !tplReq.redirects || resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return respData, nil
		}
		location := strings.TrimSpace(resp.Header.Get("Location"))
		if location == "" {
			return respData, nil
		}
		base, parseErr := url.Parse(current)
		if parseErr != nil {
			return respData, nil
		}
		next, parseErr := base.Parse(location)
		if parseErr != nil {
			return respData, nil
		}
		next.Fragment = ""
		nextURL := next.String()
		if e.authorize != nil {
			if authErr := e.authorize(nextURL); authErr != nil {
				return respData, e.recordOutOfScopeRedirect(nextURL, authErr, tpl)
			}
		}
		if hop == maxTemplateRedirects {
			return respData, nil
		}
		current = nextURL
	}
	return nil, fmt.Errorf("template redirect limit reached")
}

func (e *templateExecutor) recordOutOfScopeRedirect(targetURL string, authErr error, tpl compiledTemplate) error {
	ev := newEvidence("template-redirect", "templates", "Template redirect left authorized scope", "url="+targetURL+"\ntemplate="+tpl.id+"\nreason="+authErr.Error())
	finding := Finding{
		Title: "Template redirect leaves authorized scope (not followed)", Severity: SeverityMedium, Category: "redirect",
		Tool: "templates", Template: "template:redirect-out-of-scope", Target: e.secReq.Target, MatchedAt: targetURL,
		Description: "Template " + tpl.id + " redirected to " + targetURL + ", which is outside the authorized scope, so it was not requested.",
		Remediation: "Remove redirects to destinations outside the authorized scope.", Tags: []string{"redirect", "scope"},
		EvidenceIDs: []string{ev.ID}, Status: StatusUnconfirmed,
	}
	e.outOfScope = append(e.outOfScope, outOfScopeRecord{finding: finding, evidence: ev})
	return fmt.Errorf("template redirect left authorized scope")
}

type outOfScopeRecord struct {
	finding  Finding
	evidence Evidence
}

func templateMatchText(m compiledMatcher, resp templateResponse) string {
	switch m.typ {
	case "size":
		return resp.part("body")
	default:
		return resp.part(m.part)
	}
}

func matchTemplateRequest(req compiledTemplateRequest, resp templateResponse, oobHit *OOBHit) (bool, string) {
	if len(req.matchers) == 0 {
		return false, ""
	}
	matched := make([]bool, len(req.matchers))
	for i, matcher := range req.matchers {
		matched[i] = matchTemplateMatcher(matcher, resp, oobHit)
	}
	if req.condition == "and" {
		for _, ok := range matched {
			if !ok {
				return false, ""
			}
		}
		return true, fmt.Sprintf("all %d matchers satisfied", len(req.matchers))
	}
	for _, ok := range matched {
		if ok {
			return true, "matcher satisfied"
		}
	}
	return false, ""
}

func matchTemplateMatcher(m compiledMatcher, resp templateResponse, oobHit *OOBHit) bool {
	ok := false
	switch m.typ {
	case "oob":
		ok = oobHit != nil
	case "status":
		for _, code := range m.status {
			if resp.status == code {
				ok = true
				break
			}
		}
	case "size":
		for _, size := range m.size {
			if len(resp.body) == size {
				ok = true
				break
			}
		}
	case "word":
		text := templateMatchText(m, resp)
		if m.caseInsensitive {
			text = strings.ToLower(text)
		}
		if m.condition == "and" {
			ok = true
			for _, word := range m.words {
				needle := word
				if m.caseInsensitive {
					needle = strings.ToLower(needle)
				}
				if !strings.Contains(text, needle) {
					ok = false
					break
				}
			}
		} else {
			for _, word := range m.words {
				needle := word
				if m.caseInsensitive {
					needle = strings.ToLower(needle)
				}
				if strings.Contains(text, needle) {
					ok = true
					break
				}
			}
		}
	case "regex":
		text := templateMatchText(m, resp)
		if m.condition == "and" {
			ok = true
			for _, expr := range m.regex {
				if !expr.MatchString(text) {
					ok = false
					break
				}
			}
		} else {
			for _, expr := range m.regex {
				if expr.MatchString(text) {
					ok = true
					break
				}
			}
		}
	case "dsl":
		if m.condition == "and" {
			ok = true
			for _, expr := range m.dsl {
				value, err := evalDSL(expr, resp)
				if err != nil || !value {
					ok = false
					break
				}
			}
		} else {
			for _, expr := range m.dsl {
				if value, err := evalDSL(expr, resp); err == nil && value {
					ok = true
					break
				}
			}
		}
	}
	if m.negative {
		return !ok
	}
	return ok
}

// evalDSL evaluates the small expression subset used by native template
// matchers: boolean &&/||/!, contains(part, 'text'), icontains, regex, and
// numeric comparisons on status_code and len(body).
func evalDSL(expr string, resp templateResponse) (bool, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return false, fmt.Errorf("empty expression")
	}
	if inner, ok := stripMatchingOuterParens(expr); ok {
		return evalDSL(inner, resp)
	}
	if parts := splitDSLTopLevel(expr, "||"); len(parts) > 1 {
		for _, part := range parts {
			ok, err := evalDSL(part, resp)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	}
	if parts := splitDSLTopLevel(expr, "&&"); len(parts) > 1 {
		for _, part := range parts {
			ok, err := evalDSL(part, resp)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		return true, nil
	}
	if strings.HasPrefix(expr, "!") {
		ok, err := evalDSL(strings.TrimSpace(expr[1:]), resp)
		if err != nil {
			return false, err
		}
		return !ok, nil
	}
	lower := strings.ToLower(expr)
	if lower == "true" {
		return true, nil
	}
	if lower == "false" {
		return false, nil
	}
	if atom, ok := parseDSLContains(lower, expr, resp); ok {
		return atom, nil
	}
	comparePattern := regexp.MustCompile(`^(status_code|len\(body\))\s*(==|!=|>=|<=|>|<)\s*(\d+)$`)
	if match := comparePattern.FindStringSubmatch(lower); len(match) == 4 {
		left := resp.status
		if strings.HasPrefix(match[1], "len") {
			left = len(resp.body)
		}
		right, err := strconv.Atoi(match[3])
		if err != nil {
			return false, err
		}
		switch match[2] {
		case "==":
			return left == right, nil
		case "!=":
			return left != right, nil
		case ">=":
			return left >= right, nil
		case "<=":
			return left <= right, nil
		case ">":
			return left > right, nil
		case "<":
			return left < right, nil
		}
	}
	return false, fmt.Errorf("unsupported expression")
}

func parseDSLContains(lower, original string, resp templateResponse) (bool, bool) {
	for _, fn := range []string{"contains", "icontains", "regex"} {
		prefix := fn + "("
		if !strings.HasPrefix(lower, prefix) || !strings.HasSuffix(original, ")") {
			continue
		}
		inner := original[len(prefix) : len(original)-1]
		args, ok := splitDSLArgs(inner)
		if !ok || len(args) != 2 {
			continue
		}
		first := strings.TrimSpace(args[0])
		second := strings.TrimSpace(args[1])
		if fn == "regex" {
			pattern, ok := unquoteDSLArg(first)
			if !ok {
				return false, false
			}
			part := strings.ToLower(strings.TrimSpace(second))
			if unquoted, quoted := unquoteDSLArg(part); quoted {
				part = strings.ToLower(unquoted)
			}
			compiled, err := regexp.Compile(pattern)
			if err != nil {
				return false, false
			}
			return compiled.MatchString(resp.part(part)), true
		}
		part := strings.ToLower(strings.TrimSpace(first))
		switch part {
		case "body", "header", "all", "response":
		default:
			return false, false
		}
		text, ok := unquoteDSLArg(second)
		if !ok {
			return false, false
		}
		haystack := resp.part(part)
		if fn == "icontains" {
			return strings.Contains(strings.ToLower(haystack), strings.ToLower(text)), true
		}
		return strings.Contains(haystack, text), true
	}
	return false, false
}

func unquoteDSLArg(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 2 {
		return "", false
	}
	quote := raw[0]
	if (quote != '\'' && quote != '"') || raw[len(raw)-1] != quote {
		return "", false
	}
	inner := raw[1 : len(raw)-1]
	if quote == '"' {
		if unquoted, err := strconv.Unquote(raw); err == nil {
			return unquoted, true
		}
	}
	inner = strings.ReplaceAll(inner, `\`+string(quote), string(quote))
	return inner, true
}

func splitDSLArgs(inner string) ([]string, bool) {
	var args []string
	start := 0
	quote := byte(0)
	escaped := false
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case ',':
			args = append(args, inner[start:i])
			start = i + 1
		}
	}
	if quote != 0 {
		return nil, false
	}
	args = append(args, inner[start:])
	return args, true
}

func splitDSLTopLevel(expr, sep string) []string {
	var parts []string
	start := 0
	quote := byte(0)
	escaped := false
	depth := 0
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && i+len(sep) <= len(expr) && expr[i:i+len(sep)] == sep {
				parts = append(parts, expr[start:i])
				start = i + len(sep)
				i += len(sep) - 1
			}
		}
	}
	parts = append(parts, expr[start:])
	return parts
}

func stripMatchingOuterParens(expr string) (string, bool) {
	if len(expr) < 2 || expr[0] != '(' || expr[len(expr)-1] != ')' {
		return expr, false
	}
	quote := byte(0)
	escaped := false
	depth := 0
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i != len(expr)-1 {
				return expr, false
			}
		}
	}
	if depth != 0 {
		return expr, false
	}
	return strings.TrimSpace(expr[1 : len(expr)-1]), true
}

// Templates lists built-in and workspace templates available to the native
// template adapter.
func (s *Service) Templates() ([]TemplateInfo, error) {
	templates, err := loadAllTemplates(s.root)
	if err != nil {
		return nil, err
	}
	out := make([]TemplateInfo, 0, len(templates))
	for _, tpl := range templates {
		out = append(out, tpl.info())
	}
	return out, nil
}
