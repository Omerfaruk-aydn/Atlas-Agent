package secops

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"sort"
	"strings"

	"github.com/tidwall/gjson"
)

// usesCookieJar reports whether any request in the template enables
// cookie-reuse. Such templates get a per-template cookie jar so extracted or
// issued cookies flow into later steps.
func (t compiledTemplate) usesCookieJar() bool {
	for _, req := range t.requests {
		if req.cookieReuse {
			return true
		}
	}
	return false
}

func templateClientWithJar(base *http.Client) *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return base
	}
	cloned := *base
	cloned.Jar = jar
	return &cloned
}

var extractorNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)

func compileTemplateRequests(rawRequests []templateHTTPYAML, path string) ([]compiledTemplateRequest, error) {
	if len(rawRequests) > 16 {
		return nil, fmt.Errorf("template %s has too many requests (max 16)", path)
	}
	requests := make([]compiledTemplateRequest, 0, len(rawRequests))
	totalProbes := 0
	for i, raw := range rawRequests {
		condition := strings.ToLower(strings.TrimSpace(raw.MatchersCondition))
		if condition == "" {
			condition = "or"
		}
		if condition != "and" && condition != "or" {
			return nil, fmt.Errorf("template %s request %d has invalid matchers-condition %q", path, i+1, raw.MatchersCondition)
		}
		if len(raw.Matchers) > maxTemplateMatchers {
			return nil, fmt.Errorf("template %s request %d has more than %d matchers", path, i+1, maxTemplateMatchers)
		}
		matchers := make([]compiledMatcher, 0, len(raw.Matchers))
		for j, rawMatcher := range raw.Matchers {
			compiled, err := compileMatcher(rawMatcher)
			if err != nil {
				return nil, fmt.Errorf("template %s request %d matcher %d: %w", path, i+1, j+1, err)
			}
			matchers = append(matchers, compiled)
		}
		if len(raw.Extractors) > maxTemplateExtractors {
			return nil, fmt.Errorf("template %s request %d has more than %d extractors", path, i+1, maxTemplateExtractors)
		}
		extractors := make([]compiledExtractor, 0, len(raw.Extractors))
		for j, rawExtractor := range raw.Extractors {
			compiled, err := compileExtractor(rawExtractor)
			if err != nil {
				return nil, fmt.Errorf("template %s request %d extractor %d: %w", path, i+1, j+1, err)
			}
			extractors = append(extractors, compiled)
		}
		if len(matchers) == 0 && len(extractors) == 0 {
			return nil, fmt.Errorf("template %s request %d must define at least one matcher or extractor", path, i+1)
		}
		payloads, attack, err := compileTemplatePayloads(raw.Payloads, raw.Attack, path, i+1)
		if err != nil {
			return nil, err
		}
		for _, extractor := range extractors {
			if _, conflict := payloads[extractor.name]; conflict {
				return nil, fmt.Errorf("template %s request %d extractor name %q conflicts with a payload variable", path, i+1, extractor.name)
			}
		}
		entryProbes := 0
		if len(raw.Raw) > 0 {
			if len(raw.Path) > 0 || strings.TrimSpace(raw.Body) != "" || len(raw.Headers) > 0 {
				return nil, fmt.Errorf("template %s request %d mixes raw with path, body or headers; raw requests define everything inline", path, i+1)
			}
			if len(raw.Raw) > maxTemplatePathsPerReq {
				return nil, fmt.Errorf("template %s request %d has more than %d raw entries", path, i+1, maxTemplatePathsPerReq)
			}
			for j, rawText := range raw.Raw {
				method, requestPath, headers, body, parseErr := parseRawTemplateRequest(rawText, path, i+1, j+1)
				if parseErr != nil {
					return nil, parseErr
				}
				req := compiledTemplateRequest{
					method: method, paths: []string{requestPath}, body: body, headers: headers,
					condition: condition, matchers: matchers, extractors: extractors, redirects: raw.Redirects,
					cookieReuse: raw.CookieReuse, payloads: payloads, attack: attack,
				}
				probes := len(req.payloadCombinations())
				entryProbes += probes
				if probes > maxTemplatePayloadCombos {
					return nil, fmt.Errorf("template %s request %d expands to too many probes", path, i+1)
				}
				requests = append(requests, req)
			}
		} else {
			method := strings.ToUpper(strings.TrimSpace(raw.Method))
			if method == "" {
				method = http.MethodGet
			}
			if !templateMethods[method] {
				return nil, fmt.Errorf("template %s request %d uses unsupported method %s (use GET, HEAD, OPTIONS, POST, PUT, PATCH or DELETE)", path, i+1, method)
			}
			body := raw.Body
			if len(body) > maxTemplateBodyBytes {
				return nil, fmt.Errorf("template %s request %d body exceeds %d bytes", path, i+1, maxTemplateBodyBytes)
			}
			if strings.ContainsRune(body, '\x00') {
				return nil, fmt.Errorf("template %s request %d body contains a NUL character", path, i+1)
			}
			if body != "" && !templateBodyMethods[method] {
				return nil, fmt.Errorf("template %s request %d defines a body but uses %s (bodies require POST, PUT, PATCH or DELETE)", path, i+1, method)
			}
			paths := make([]string, 0, len(raw.Path))
			for _, p := range raw.Path {
				p = strings.TrimSpace(p)
				if p == "" || strings.ContainsAny(p, "\x00\r\n") || len(p) > 2048 {
					return nil, fmt.Errorf("template %s request %d has an invalid path", path, i+1)
				}
				paths = append(paths, p)
			}
			if len(paths) == 0 {
				return nil, fmt.Errorf("template %s request %d has no paths or raw entries", path, i+1)
			}
			if len(paths) > maxTemplatePathsPerReq {
				return nil, fmt.Errorf("template %s request %d has more than %d paths", path, i+1, maxTemplatePathsPerReq)
			}
			headers, headerErr := parseTemplateHeaderMap(raw.Headers, path, i+1)
			if headerErr != nil {
				return nil, headerErr
			}
			req := compiledTemplateRequest{
				method: method, paths: paths, body: body, headers: headers, condition: condition,
				matchers: matchers, extractors: extractors, redirects: raw.Redirects,
				cookieReuse: raw.CookieReuse, payloads: payloads, attack: attack,
			}
			entryProbes = len(paths) * len(req.payloadCombinations())
			requests = append(requests, req)
		}
		if entryProbes > 64 {
			return nil, fmt.Errorf("template %s request %d expands to %d probes (max 64 per request)", path, i+1, entryProbes)
		}
		totalProbes += entryProbes
		if totalProbes > maxTemplateRequests {
			return nil, fmt.Errorf("template %s expands to too many probes (max %d)", path, maxTemplateRequests)
		}
	}
	return requests, nil
}

func parseTemplateHeaderMap(rawHeaders map[string]string, path string, index int) (map[string]string, error) {
	headers := map[string]string{}
	for rawName, value := range rawHeaders {
		hName := strings.TrimSpace(rawName)
		if hName == "" || len(hName) > 128 || !headerNamePattern.MatchString(hName) {
			return nil, fmt.Errorf("template %s request %d has an invalid header name", path, index)
		}
		canonical := http.CanonicalHeaderKey(hName)
		if forbiddenHeaders[strings.ToLower(canonical)] {
			return nil, fmt.Errorf("template %s request %d cannot override header %s", path, index, canonical)
		}
		if strings.ContainsAny(value, "\x00\r\n") || len(value) > 4096 {
			return nil, fmt.Errorf("template %s request %d has an invalid value for header %s", path, index, canonical)
		}
		headers[canonical] = strings.TrimSpace(value)
	}
	return headers, nil
}

// parseRawTemplateRequest parses one raw HTTP request block:
//
//	METHOD /path HTTP/1.1
//	Header: value
//
//	body
//
// Host and Content-Length headers are ignored because the executor derives
// them from the target and body.
func parseRawTemplateRequest(raw, path string, index, rawIndex int) (method, requestPath string, headers map[string]string, body string, err error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if strings.ContainsRune(normalized, '\x00') {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d contains a NUL character", path, index, rawIndex)
	}
	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d is empty", path, index, rawIndex)
	}
	first := strings.TrimSpace(lines[0])
	parts := strings.Fields(first)
	if len(parts) < 2 || len(parts) > 3 {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d must start with \"METHOD /path HTTP/1.1\"", path, index, rawIndex)
	}
	method = strings.ToUpper(parts[0])
	if !templateMethods[method] {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d uses unsupported method %s", path, index, rawIndex, parts[0])
	}
	requestPath = strings.TrimSpace(parts[1])
	if requestPath == "" || len(requestPath) > 2048 || strings.ContainsAny(requestPath, "\x00\r\n") {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d has an invalid path", path, index, rawIndex)
	}
	if len(parts) == 3 && !strings.HasPrefix(strings.ToUpper(parts[2]), "HTTP/") {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d has an invalid request line", path, index, rawIndex)
	}
	headerEnd := len(lines)
	bodyStart := len(lines)
	for i := 1; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		if strings.TrimSpace(line) == "" {
			headerEnd = i
			bodyStart = i + 1
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d has an invalid header line", path, index, rawIndex)
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" || len(name) > 128 || !headerNamePattern.MatchString(name) {
			return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d has an invalid header name", path, index, rawIndex)
		}
		canonical := http.CanonicalHeaderKey(name)
		lower := strings.ToLower(canonical)
		if lower == "host" || lower == "content-length" {
			continue
		}
		if forbiddenHeaders[lower] {
			return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d cannot override header %s", path, index, rawIndex, canonical)
		}
		if strings.ContainsAny(value, "\x00\r\n") || len(value) > 4096 {
			return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d has an invalid value for header %s", path, index, rawIndex, canonical)
		}
		if headers == nil {
			headers = map[string]string{}
		}
		headers[canonical] = value
	}
	_ = headerEnd
	if bodyStart < len(lines) {
		body = strings.TrimRight(strings.Join(lines[bodyStart:], "\n"), "\n")
	}
	if len(body) > maxTemplateBodyBytes {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d body exceeds %d bytes", path, index, rawIndex, maxTemplateBodyBytes)
	}
	if strings.TrimSpace(body) != "" && !templateBodyMethods[method] {
		return "", "", nil, "", fmt.Errorf("template %s request %d raw entry %d defines a body but uses %s", path, index, rawIndex, method)
	}
	if headers == nil {
		headers = map[string]string{}
	}
	return method, requestPath, headers, body, nil
}

func compileTemplatePayloads(raw map[string]yamlStringList, attack, path string, index int) (map[string][]string, string, error) {
	attack = strings.ToLower(strings.TrimSpace(attack))
	if len(raw) == 0 {
		if attack != "" {
			return nil, "", fmt.Errorf("template %s request %d sets attack %q without payloads", path, index, attack)
		}
		return nil, "", nil
	}
	if len(raw) > maxTemplatePayloadKeys {
		return nil, "", fmt.Errorf("template %s request %d has more than %d payload variables", path, index, maxTemplatePayloadKeys)
	}
	payloads := make(map[string][]string, len(raw))
	for name, values := range raw {
		if !extractorNamePattern.MatchString(name) {
			return nil, "", fmt.Errorf("template %s request %d has invalid payload variable name %q", path, index, name)
		}
		if reservedTemplateVars[name] {
			return nil, "", fmt.Errorf("template %s request %d payload variable %q is reserved", path, index, name)
		}
		if len(values) == 0 || len(values) > maxTemplatePayloadValues {
			return nil, "", fmt.Errorf("template %s request %d payload %q needs 1-%d values", path, index, name, maxTemplatePayloadValues)
		}
		clean := make([]string, 0, len(values))
		for _, value := range values {
			if len(value) > 512 || strings.ContainsAny(value, "\x00\r\n") {
				return nil, "", fmt.Errorf("template %s request %d payload %q has an invalid value", path, index, name)
			}
			clean = append(clean, value)
		}
		payloads[name] = clean
	}
	if attack == "" {
		attack = "batteringram"
	}
	switch attack {
	case "batteringram":
		if len(payloads) != 1 {
			return nil, "", fmt.Errorf("template %s request %d: batteringram attack needs exactly one payload variable (use pitchfork or clusterbomb for several)", path, index)
		}
	case "pitchfork":
		expected := -1
		for _, values := range payloads {
			if expected == -1 {
				expected = len(values)
			} else if len(values) != expected {
				return nil, "", fmt.Errorf("template %s request %d: pitchfork attack needs payload lists of equal length", path, index)
			}
		}
	case "clusterbomb":
		total := 1
		for _, values := range payloads {
			total *= len(values)
			if total > maxTemplatePayloadCombos {
				return nil, "", fmt.Errorf("template %s request %d: clusterbomb attack exceeds %d combinations", path, index, maxTemplatePayloadCombos)
			}
		}
	default:
		return nil, "", fmt.Errorf("template %s request %d has unknown attack %q (use batteringram, pitchfork or clusterbomb)", path, index, attack)
	}
	return payloads, attack, nil
}

func (r compiledTemplateRequest) payloadCombinations() []map[string]string {
	if len(r.payloads) == 0 {
		return []map[string]string{{}}
	}
	keys := make([]string, 0, len(r.payloads))
	for key := range r.payloads {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	switch r.attack {
	case "pitchfork":
		count := len(r.payloads[keys[0]])
		out := make([]map[string]string, 0, count)
		for i := 0; i < count; i++ {
			combo := make(map[string]string, len(keys))
			for _, key := range keys {
				combo[key] = r.payloads[key][i]
			}
			out = append(out, combo)
		}
		return out
	case "clusterbomb":
		out := []map[string]string{{}}
		for _, key := range keys {
			next := make([]map[string]string, 0, len(out)*len(r.payloads[key]))
			for _, existing := range out {
				for _, value := range r.payloads[key] {
					combo := make(map[string]string, len(existing)+1)
					for k, v := range existing {
						combo[k] = v
					}
					combo[key] = value
					next = append(next, combo)
				}
			}
			out = next
		}
		return out
	default: // batteringram
		values := r.payloads[keys[0]]
		out := make([]map[string]string, 0, len(values))
		for _, value := range values {
			out = append(out, map[string]string{keys[0]: value})
		}
		return out
	}
}

func compileExtractor(raw templateExtractorYAML) (compiledExtractor, error) {
	typ := strings.ToLower(strings.TrimSpace(raw.Type))
	name := strings.TrimSpace(raw.Name)
	if !extractorNamePattern.MatchString(name) {
		return compiledExtractor{}, fmt.Errorf("extractor needs a valid name")
	}
	if reservedTemplateVars[name] {
		return compiledExtractor{}, fmt.Errorf("extractor name %q is reserved", name)
	}
	part := strings.ToLower(strings.TrimSpace(raw.Part))
	if part == "" {
		part = "body"
	}
	switch part {
	case "body", "header", "all", "response":
	default:
		return compiledExtractor{}, fmt.Errorf("unsupported extractor part %q", raw.Part)
	}
	extractor := compiledExtractor{typ: typ, name: name, part: part}
	switch typ {
	case "regex":
		if len(raw.Regex) == 0 || len(raw.Regex) > 20 {
			return compiledExtractor{}, fmt.Errorf("regex extractor needs 1-20 expressions")
		}
		if raw.Group < 0 || raw.Group > 9 {
			return compiledExtractor{}, fmt.Errorf("regex extractor group must be between 0 and 9")
		}
		extractor.group = raw.Group
		for _, expr := range raw.Regex {
			compiled, err := regexp.Compile(expr)
			if err != nil {
				return compiledExtractor{}, fmt.Errorf("invalid extractor regex %q: %w", expr, err)
			}
			extractor.regex = append(extractor.regex, compiled)
		}
	case "kval":
		if len(raw.Kval) == 0 || len(raw.Kval) > 20 {
			return compiledExtractor{}, fmt.Errorf("kval extractor needs 1-20 header names")
		}
		for _, key := range raw.Kval {
			key = strings.TrimSpace(key)
			if key == "" || len(key) > 128 {
				return compiledExtractor{}, fmt.Errorf("kval extractor has an invalid header name")
			}
			extractor.kval = append(extractor.kval, key)
		}
	case "json":
		if len(raw.JSON) == 0 || len(raw.JSON) > 20 {
			return compiledExtractor{}, fmt.Errorf("json extractor needs 1-20 gjson paths")
		}
		for _, path := range raw.JSON {
			path = strings.TrimSpace(path)
			if path == "" || len(path) > 256 {
				return compiledExtractor{}, fmt.Errorf("json extractor has an invalid path")
			}
			extractor.json = append(extractor.json, path)
		}
	default:
		return compiledExtractor{}, fmt.Errorf("unsupported extractor type %q (use regex, kval or json)", raw.Type)
	}
	return extractor, nil
}

func compileTemplateHeadless(rawBlocks []templateHeadlessYAML, path string) ([]compiledHeadlessBlock, error) {
	if len(rawBlocks) > maxTemplateHeadlessBlocks {
		return nil, fmt.Errorf("template %s has more than %d headless blocks", path, maxTemplateHeadlessBlocks)
	}
	blocks := make([]compiledHeadlessBlock, 0, len(rawBlocks))
	for i, raw := range rawBlocks {
		if len(raw.Steps) == 0 || len(raw.Steps) > maxTemplateHeadlessSteps {
			return nil, fmt.Errorf("template %s headless %d needs 1-%d steps", path, i+1, maxTemplateHeadlessSteps)
		}
		steps := make([]compiledHeadlessStep, 0, len(raw.Steps))
		navigations := 0
		for j, rawStep := range raw.Steps {
			action := strings.ToLower(strings.TrimSpace(rawStep.Action))
			step := compiledHeadlessStep{action: action}
			switch action {
			case "navigate":
				url := strings.TrimSpace(rawStep.URL)
				if url == "" || len(url) > 2048 || strings.ContainsAny(url, "\x00\r\n") {
					return nil, fmt.Errorf("template %s headless %d step %d needs a valid url", path, i+1, j+1)
				}
				step.url = url
				navigations++
			case "wait":
				if rawStep.MS < 0 || rawStep.MS > maxTemplateHeadlessWaitMS {
					return nil, fmt.Errorf("template %s headless %d step %d ms must be between 0 and %d", path, i+1, j+1, maxTemplateHeadlessWaitMS)
				}
				step.ms = rawStep.MS
			case "script":
				code := strings.TrimSpace(rawStep.Code)
				if code == "" || len(code) > maxTemplateHeadlessCode || strings.ContainsRune(code, '\x00') {
					return nil, fmt.Errorf("template %s headless %d step %d needs 1-%d bytes of script code", path, i+1, j+1, maxTemplateHeadlessCode)
				}
				step.code = code
			default:
				return nil, fmt.Errorf("template %s headless %d step %d has unknown action %q (use navigate, wait or script)", path, i+1, j+1, rawStep.Action)
			}
			steps = append(steps, step)
		}
		if navigations == 0 {
			return nil, fmt.Errorf("template %s headless %d needs at least one navigate step", path, i+1)
		}
		if len(raw.Matchers) == 0 || len(raw.Matchers) > maxTemplateMatchers {
			return nil, fmt.Errorf("template %s headless %d must define 1-%d matchers", path, i+1, maxTemplateMatchers)
		}
		condition := strings.ToLower(strings.TrimSpace(raw.MatchersCondition))
		if condition == "" {
			condition = "or"
		}
		if condition != "and" && condition != "or" {
			return nil, fmt.Errorf("template %s headless %d has invalid matchers-condition %q", path, i+1, raw.MatchersCondition)
		}
		matchers := make([]compiledMatcher, 0, len(raw.Matchers))
		for j, rawMatcher := range raw.Matchers {
			compiled, err := compileMatcher(rawMatcher)
			if err != nil {
				return nil, fmt.Errorf("template %s headless %d matcher %d: %w", path, i+1, j+1, err)
			}
			matchers = append(matchers, compiled)
		}
		blocks = append(blocks, compiledHeadlessBlock{steps: steps, condition: condition, matchers: matchers})
	}
	return blocks, nil
}

// applyTemplateExtractors runs the compiled extractors against a response and
// returns the variables they extracted.
func applyTemplateExtractors(extractors []compiledExtractor, resp templateResponse) map[string]string {
	out := map[string]string{}
	for _, extractor := range extractors {
		part := resp.part(extractor.part)
		switch extractor.typ {
		case "regex":
			for _, expr := range extractor.regex {
				matches := expr.FindStringSubmatch(part)
				if matches == nil {
					continue
				}
				value := matches[0]
				if extractor.group > 0 && extractor.group < len(matches) {
					value = matches[extractor.group]
				} else if extractor.group >= len(matches) {
					continue
				}
				out[extractor.name] = truncateText(value, 2048)
				break
			}
		case "kval":
			for _, key := range extractor.kval {
				value := resp.headers.Get(key)
				if value == "" {
					continue
				}
				out[extractor.name] = truncateText(value, 2048)
				break
			}
		case "json":
			for _, path := range extractor.json {
				result := gjson.GetBytes(resp.body, path)
				if !result.Exists() {
					continue
				}
				out[extractor.name] = truncateText(result.String(), 2048)
				break
			}
		}
	}
	return out
}

func renderTemplateValue(value string, vars map[string]string) string {
	if !strings.Contains(value, "{{") {
		return value
	}
	keys := make([]string, 0, len(vars))
	for key := range vars {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value = strings.ReplaceAll(value, "{{"+key+"}}", vars[key])
	}
	return value
}

func renderTemplateHeaders(headers map[string]string, vars map[string]string) (map[string]string, bool) {
	if len(headers) == 0 {
		return nil, true
	}
	rendered := make(map[string]string, len(headers))
	for name, value := range headers {
		out := renderTemplateValue(value, vars)
		if remainingPlaceholderPattern.MatchString(out) {
			return nil, false
		}
		rendered[name] = out
	}
	return rendered, true
}
