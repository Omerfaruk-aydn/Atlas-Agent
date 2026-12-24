package secops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const (
	browserMaxTrafficEvidence  = 80
	browserMaxEndpointFindings = 40
	browserMaxFormFindings     = 20
	browserMaxConsoleEntries   = 30
)

type browserAdapter struct{ root string }

func (browserAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "browser",
		Name:        "Atlas Browser",
		Description: "Built-in headless Chromium/Edge automation through a scope-enforcing recording proxy: renders JavaScript-heavy pages, records XHR/fetch and form traffic, collects forms, links, scripts and console errors, evaluates a JavaScript proof script and saves a screenshot artifact. Supports headers and cookies for authenticated testing.",
		Category:    "web",
		Binary:      "built-in",
		Active:      true,
		Native:      true,
	}
}

// SupportsRequestHeaders reports that browser applies headers and cookies.
func (browserAdapter) SupportsRequestHeaders() bool { return true }

func (browserAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }

func (browserAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, fmt.Errorf("browser is a built-in adapter and does not accept command output")
}

type browserSnapshot struct {
	Title              string        `json:"title"`
	URL                string        `json:"url"`
	ReadyState         string        `json:"readyState"`
	Text               string        `json:"text"`
	Forms              []browserForm `json:"forms"`
	Links              []string      `json:"links"`
	Scripts            []string      `json:"scripts"`
	Iframes            []string      `json:"iframes"`
	CookieNames        []string      `json:"cookieNames"`
	LocalStorageKeys   []string      `json:"localStorageKeys"`
	SessionStorageKeys []string      `json:"sessionStorageKeys"`
}

type browserForm struct {
	Action string         `json:"action"`
	Method string         `json:"method"`
	Fields []browserField `json:"fields"`
}

type browserField struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Autocomplete string `json:"autocomplete"`
}

const browserSnapshotScript = `(() => {
  const abs = (v) => { try { return new URL(v, location.href).href } catch (e) { return String(v) } };
  const forms = Array.from(document.querySelectorAll('form')).slice(0, 30).map(f => ({
    action: abs(f.getAttribute('action') || location.href),
    method: (f.getAttribute('method') || 'GET').toUpperCase(),
    fields: Array.from(f.querySelectorAll('input,select,textarea,button')).slice(0, 40).map(el => ({
      name: el.getAttribute('name') || '',
      type: (el.getAttribute('type') || el.tagName.toLowerCase()),
      autocomplete: el.getAttribute('autocomplete') || ''
    })).filter(x => x.name)
  }));
  const links = Array.from(document.querySelectorAll('a[href]')).slice(0, 120).map(a => abs(a.getAttribute('href')));
  const scripts = Array.from(document.querySelectorAll('script[src]')).slice(0, 80).map(s => abs(s.getAttribute('src')));
  const iframes = Array.from(document.querySelectorAll('iframe[src]')).slice(0, 30).map(f => abs(f.getAttribute('src')));
  const cookieNames = document.cookie ? document.cookie.split(';').map(c => c.split('=')[0].trim()).filter(Boolean).slice(0, 30) : [];
  const ls = []; try { for (let i = 0; i < Math.min(localStorage.length, 30); i++) ls.push(localStorage.key(i)); } catch (e) {}
  const ss = []; try { for (let i = 0; i < Math.min(sessionStorage.length, 30); i++) ss.push(sessionStorage.key(i)); } catch (e) {}
  return JSON.stringify({
    title: document.title || '',
    url: location.href,
    readyState: document.readyState || '',
    text: (document.body ? (document.body.innerText || '') : '').slice(0, 2000),
    forms, links, scripts, iframes, cookieNames,
    localStorageKeys: ls, sessionStorageKeys: ss
  });
})()`

type browserConsoleEntry struct {
	Type string
	Text string
}

// parseCookieHeader parses a request Cookie header value into name/value pairs.
func parseCookieHeader(raw string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" || strings.ContainsAny(name, "\r\n\x00") || strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("invalid cookie in request")
		}
		out[name] = strings.TrimSpace(value)
	}
	return out, nil
}

func (b browserAdapter) Execute(ctx context.Context, req Request, authorize func(string) error) (Result, error) {
	start, err := webStartURL(req.Target)
	if err != nil {
		return Result{}, err
	}
	if err := authorize(start.String()); err != nil {
		return Result{}, err
	}
	browser, err := startHeadlessBrowser(ctx, b.root, authorize, ProxyOptions{
		CaptureBodies: true, MaxRecords: 250, MaxBodyBytes: defaultProxyBodyBytes,
	})
	if err != nil {
		return Result{}, err
	}
	defer browser.Close()

	scriptSource := ""
	if strings.TrimSpace(req.BrowserScript) != "" {
		scriptSource, err = resolveBrowserScriptSource(b.root, req.BrowserScript)
		if err != nil {
			return Result{}, err
		}
	}
	waitMS := req.WaitMS
	if waitMS <= 0 {
		waitMS = defaultWaitMS
	}
	if waitMS > maxWaitMS {
		waitMS = maxWaitMS
	}

	var (
		consoleMu sync.Mutex
		console   []browserConsoleEntry
	)
	handleEvent := func(event any) {
		consoleMu.Lock()
		defer consoleMu.Unlock()
		if len(console) >= browserMaxConsoleEntries {
			return
		}
		switch ev := event.(type) {
		case *runtime.EventConsoleAPICalled:
			console = append(console, browserConsoleEntry{Type: string(ev.Type), Text: browserConsoleText(ev.Args)})
		case *runtime.EventExceptionThrown:
			text := "uncaught exception"
			if ev.ExceptionDetails != nil {
				text = ev.ExceptionDetails.Error()
			}
			console = append(console, browserConsoleEntry{Type: "exception", Text: text})
		}
	}

	actions := []chromedp.Action{
		chromedp.ActionFunc(func(ctx context.Context) error {
			chromedp.ListenTarget(ctx, handleEvent)
			return nil
		}),
		runtime.Enable(),
		network.Enable(),
	}
	if len(req.Headers) > 0 {
		headers := network.Headers{}
		for name, value := range req.Headers {
			headers[name] = value
		}
		actions = append(actions, network.SetExtraHTTPHeaders(headers))
	}
	if strings.TrimSpace(req.Cookies) != "" {
		cookies, parseErr := parseCookieHeader(req.Cookies)
		if parseErr != nil {
			return Result{}, parseErr
		}
		actions = append(actions, chromedp.ActionFunc(func(ctx context.Context) error {
			for name, value := range cookies {
				_ = network.SetCookie(name, value).WithURL(start.String()).Do(ctx)
			}
			return nil
		}))
	}
	actions = append(actions, chromedp.Navigate(start.String()))
	if waitMS > 0 {
		actions = append(actions, chromedp.Sleep(time.Duration(waitMS)*time.Millisecond))
	}
	var snapshotRaw string
	snapshotErr := chromedp.Run(browser.ctx,
		append(actions, chromedp.ActionFunc(func(ctx context.Context) error {
			if evalErr := chromedp.Evaluate(browserSnapshotScript, &snapshotRaw).Do(ctx); evalErr != nil {
				return evalErr
			}
			return nil
		}))...,
	)
	if snapshotErr != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, fmt.Errorf("browser navigation failed: %s", RedactSecrets(snapshotErr.Error()))
	}
	var snapshot browserSnapshot
	if snapshotRaw != "" {
		_ = json.Unmarshal([]byte(snapshotRaw), &snapshot)
	}

	scriptRan := false
	scriptResult := ""
	scriptFailed := ""
	if scriptSource != "" {
		var raw json.RawMessage
		evalErr := chromedp.Run(browser.ctx, chromedp.Evaluate(scriptSource, &raw, func(params *runtime.EvaluateParams) *runtime.EvaluateParams {
			return params.WithAwaitPromise(true)
		}))
		if evalErr != nil {
			if errors.Is(evalErr, chromedp.ErrJSUndefined) || errors.Is(evalErr, chromedp.ErrJSNull) {
				scriptRan = true
			} else {
				scriptFailed = RedactSecrets(evalErr.Error())
			}
		} else {
			scriptRan = true
			scriptResult = strings.TrimSpace(string(raw))
			if scriptResult == "null" {
				scriptResult = ""
			}
		}
	}
	var screenshot []byte
	if shotErr := chromedp.Run(browser.ctx, chromedp.CaptureScreenshot(&screenshot)); shotErr != nil {
		screenshot = nil
	}
	cookies := []*network.Cookie{}
	if cookieErr := chromedp.Run(browser.ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		list, listErr := network.GetCookies().WithURLs([]string{start.String()}).Do(ctx)
		if listErr == nil {
			cookies = list
		}
		return nil
	})); cookieErr != nil {
		cookies = nil
	}

	// Stop the browser before reading the final traffic snapshot.
	browser.Close()
	traffic := browser.TrafficLog()

	var result Result
	pageURL := start.String()
	if snapshot.URL != "" && !strings.HasPrefix(snapshot.URL, "chrome-error://") {
		pageURL = snapshot.URL
	}
	pageEvidenceExcerpt := fmt.Sprintf("title: %s\nurl: %s\nreadyState: %s\n\ntext:\n%s\n\nlinks:\n%s\n\nscripts:\n%s\n\niframes:\n%s\n\ncookie names: %s\nlocalStorage keys: %s\nsessionStorage keys: %s\n",
		snapshot.Title, RedactSecrets(pageURL), snapshot.ReadyState, truncateText(snapshot.Text, 1800),
		strings.Join(snapshot.Links, "\n"), strings.Join(snapshot.Scripts, "\n"), strings.Join(snapshot.Iframes, "\n"),
		strings.Join(snapshot.CookieNames, ", "), strings.Join(snapshot.LocalStorageKeys, ", "), strings.Join(snapshot.SessionStorageKeys, ", "))
	pageEvidence := newEvidence("browser:page", "browser", fmt.Sprintf("Rendered page %s (%s)", RedactSecrets(pageURL), snapshot.Title), pageEvidenceExcerpt)
	result.Evidence = append(result.Evidence, pageEvidence)

	if len(screenshot) > 0 && len(screenshot) <= maxArtifactBytes {
		result.Artifacts = append(result.Artifacts, ArtifactData{
			Kind: "screenshot", Name: "page.png", Summary: "Headless viewport screenshot of " + RedactSecrets(pageURL), Data: screenshot,
		})
	}

	// Traffic evidence and endpoint findings from the recording proxy.
	trafficEvidenceID := map[string]string{}
	blockedEvidence := []string{}
	blockedHosts := []string{}
	seenEndpoint := map[string]bool{}
	blockedSeen := map[string]bool{}
	recordCount := 0
	for _, record := range traffic.Records {
		if recordCount >= browserMaxTrafficEvidence {
			break
		}
		ev := record.Evidence()
		result.Evidence = append(result.Evidence, ev)
		trafficEvidenceID[record.ID] = ev.ID
		recordCount++
		if record.Blocked {
			blockedEvidence = append(blockedEvidence, ev.ID)
			host := hostFromURL(record.URL)
			if host != "" && !blockedSeen[host] {
				blockedSeen[host] = true
				blockedHosts = append(blockedHosts, host)
			}
			continue
		}
		if record.Method == http.MethodConnect || record.Method == http.MethodOptions || strings.HasPrefix(record.URL, "data:") {
			continue
		}
		if len(result.Findings) >= browserMaxEndpointFindings {
			continue
		}
		parsed, parseErr := url.Parse(record.URL)
		if parseErr != nil || parsed.Host == "" {
			continue
		}
		path := parsed.Path
		if path == "" {
			path = "/"
		}
		ext := strings.ToLower(pathExt(path))
		if staticAssetExtensions[ext] {
			continue
		}
		contentType := ""
		if record.RespHeaders != nil {
			contentType = strings.ToLower(record.RespHeaders.Get("Content-Type"))
		}
		if (record.Method == http.MethodGet || record.Method == http.MethodHead) && strings.Contains(contentType, "text/html") {
			continue
		}
		key := record.Method + " " + record.URL
		if seenEndpoint[key] {
			continue
		}
		seenEndpoint[key] = true
		result.Findings = append(result.Findings, Finding{
			Title:       fmt.Sprintf("Endpoint observed: %s %s", record.Method, path),
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "browser",
			Tool:        "browser",
			Template:    "browser:endpoint",
			Target:      req.Target,
			MatchedAt:   record.URL,
			Description: fmt.Sprintf("The browser observed %s %s during page rendering (HTTP %d). It may be an API endpoint or form submission target worth testing.", record.Method, RedactSecrets(record.URL), record.Status),
			Tags:        []string{"browser", "endpoint", "traffic"},
			EvidenceIDs: []string{ev.ID},
		})
	}
	if len(blockedEvidence) > 0 {
		result.Findings = append(result.Findings, Finding{
			Title:       "Browser requested resources outside the authorized scope (blocked)",
			Severity:    SeverityLow,
			Status:      StatusUnconfirmed,
			Category:    "browser",
			Tool:        "browser",
			Template:    "browser:scope-block",
			Target:      req.Target,
			MatchedAt:   RedactSecrets(start.String()),
			Description: fmt.Sprintf("The page or its scripts tried to reach out-of-scope hosts that the recording proxy blocked: %s. This is scope enforcement working as intended; review whether the page loads unexpected third-party dependencies.", strings.Join(blockedHosts, ", ")),
			Tags:        []string{"browser", "scope"},
			EvidenceIDs: blockedEvidence,
		})
	}

	// Forms discovered in the rendered DOM.
	for i, form := range snapshot.Forms {
		if i >= browserMaxFormFindings {
			break
		}
		fields := make([]string, 0, len(form.Fields))
		for _, field := range form.Fields {
			fields = append(fields, field.Name+":"+field.Type)
		}
		action := RedactSecrets(form.Action)
		ev := newEvidence("browser:form", "browser", fmt.Sprintf("Form %s %s", form.Method, action),
			fmt.Sprintf("action: %s\nmethod: %s\nfields: %s", action, form.Method, strings.Join(fields, ", ")))
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       fmt.Sprintf("Form discovered: %s %s", form.Method, action),
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "browser",
			Tool:        "browser",
			Template:    "browser:form",
			Target:      req.Target,
			MatchedAt:   action,
			Description: fmt.Sprintf("Rendered form submits %s to %s with fields: %s", form.Method, action, strings.Join(fields, ", ")),
			Tags:        []string{"browser", "form"},
			EvidenceIDs: []string{ev.ID},
		})
	}

	// Console errors and uncaught exceptions.
	consoleMu.Lock()
	consoleCopy := append([]browserConsoleEntry(nil), console...)
	consoleMu.Unlock()
	consoleAdded := 0
	var consoleExcerpt strings.Builder
	for _, entry := range consoleCopy {
		fmt.Fprintf(&consoleExcerpt, "[%s] %s\n", entry.Type, truncateText(RedactSecrets(entry.Text), 500))
		if entry.Type != "error" && entry.Type != "exception" && entry.Type != "assert" {
			continue
		}
		if consoleAdded >= 10 {
			continue
		}
		consoleAdded++
		ev := newEvidence("browser:console", "browser", fmt.Sprintf("Browser console %s", entry.Type), truncateText(RedactSecrets(entry.Text), 2000))
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       fmt.Sprintf("Browser console %s: %s", entry.Type, truncateText(RedactSecrets(entry.Text), 100)),
			Severity:    SeverityLow,
			Status:      StatusUnconfirmed,
			Category:    "browser",
			Tool:        "browser",
			Template:    "browser:console",
			Target:      req.Target,
			MatchedAt:   RedactSecrets(pageURL),
			Description: "The page logged an error or threw an uncaught exception while rendering: " + truncateText(RedactSecrets(entry.Text), 800),
			Tags:        []string{"browser", "console"},
			EvidenceIDs: []string{ev.ID},
		})
	}
	if consoleExcerpt.Len() > 0 {
		ev := newEvidence("browser:console-log", "browser", "Browser console output", consoleExcerpt.String())
		result.Evidence = append(result.Evidence, ev)
	}

	// Cookie flag checks from the browser cookie jar (values are omitted).
	for i, cookie := range cookies {
		if i >= 20 {
			break
		}
		var issues []string
		if !cookie.Secure {
			issues = append(issues, "missing Secure flag")
		}
		if !cookie.HTTPOnly {
			issues = append(issues, "missing HttpOnly flag")
		}
		if len(issues) == 0 {
			continue
		}
		ev := newEvidence("browser:cookie", "browser", "Cookie attribute issue: "+cookie.Name,
			fmt.Sprintf("name: %s\ndomain: %s\npath: %s\nsecure: %t\nhttpOnly: %t\nsameSite: %s\nsession: %t",
				cookie.Name, cookie.Domain, cookie.Path, cookie.Secure, cookie.HTTPOnly, cookie.SameSite, cookie.Session))
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       fmt.Sprintf("Browser cookie %s: %s", cookie.Name, strings.Join(issues, ", ")),
			Severity:    SeverityLow,
			Status:      StatusUnconfirmed,
			Category:    "browser",
			Tool:        "browser",
			Template:    "browser:cookie",
			Target:      req.Target,
			MatchedAt:   RedactSecrets(pageURL),
			Description: fmt.Sprintf("Cookie %q (domain %s, path %s) was visible to the browser with: %s.", cookie.Name, cookie.Domain, cookie.Path, strings.Join(issues, ", ")),
			Remediation: "Set Secure and HttpOnly on session cookies and choose an explicit SameSite policy.",
			Tags:        []string{"browser", "cookie"},
			EvidenceIDs: []string{ev.ID},
		})
	}

	// JavaScript proof script result.
	if scriptSource != "" {
		status := "undefined"
		if !scriptRan && scriptFailed != "" {
			status = "error: " + truncateText(scriptFailed, 400)
		} else if scriptResult != "" {
			status = scriptResult
		}
		ev := newEvidence("browser:script", "browser", "Browser script result", fmt.Sprintf("script:\n%s\n\nresult (%s):\n%s", truncateText(scriptSource, 1500), status, truncateText(RedactSecrets(scriptResult), 4000)))
		result.Evidence = append(result.Evidence, ev)
		description := "The browser_script was evaluated in the rendered page."
		if scriptFailed != "" {
			description = "The browser_script failed to evaluate: " + truncateText(scriptFailed, 500)
		} else if scriptResult != "" {
			description = "The browser_script returned: " + truncateText(RedactSecrets(scriptResult), 800)
		}
		result.Findings = append(result.Findings, Finding{
			Title:       "Browser script evaluation",
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "browser",
			Tool:        "browser",
			Template:    "browser:script",
			Target:      req.Target,
			MatchedAt:   RedactSecrets(pageURL),
			Description: description,
			Tags:        []string{"browser", "script", "proof"},
			EvidenceIDs: []string{ev.ID},
		})
	}
	if len(result.Evidence) > 160 {
		result.Evidence = result.Evidence[:160]
	}
	if len(result.Findings) > 100 {
		result.Findings = result.Findings[:100]
	}
	return result, nil
}

func browserConsoleText(args []*runtime.RemoteObject) string {
	parts := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == nil {
			continue
		}
		switch {
		case len(arg.Value) > 0:
			parts = append(parts, strings.Trim(string(arg.Value), `"`))
		case arg.Description != "":
			parts = append(parts, arg.Description)
		case arg.ClassName != "":
			parts = append(parts, arg.ClassName)
		}
	}
	return strings.Join(parts, " ")
}

func pathExt(path string) string {
	if idx := strings.LastIndexByte(path, '.'); idx >= 0 {
		return path[idx:]
	}
	return ""
}

var staticAssetExtensions = map[string]bool{
	".css": true, ".js": true, ".mjs": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".svg": true, ".ico": true, ".woff": true, ".woff2": true, ".ttf": true, ".eot": true, ".map": true,
	".webp": true, ".avif": true, ".mp4": true, ".webm": true,
}
