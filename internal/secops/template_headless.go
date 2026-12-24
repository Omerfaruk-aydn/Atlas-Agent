package secops

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const headlessDocumentScript = `(() => { const doc = document.documentElement; return doc ? doc.outerHTML.slice(0, 262144) : '' })()`

// randomHexToken returns n random bytes hex-encoded for template randstr.
func randomHexToken(n int) string {
	if n <= 0 {
		n = 6
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// executeHeadlessBlock runs one bounded headless template block (navigate,
// wait, script steps) in a scope-proxied headless browser and returns a
// synthetic templateResponse whose body is the rendered DOM plus script
// outputs.
func executeHeadlessBlock(
	ctx context.Context, root string, authorize func(string) error, holder **headlessBrowser,
	block compiledHeadlessBlock, baseURL string, vars map[string]string, token string, oob *oobSession,
) (templateResponse, *OOBHit, error) {
	if *holder == nil {
		browser, err := startHeadlessBrowser(ctx, root, authorize, ProxyOptions{CaptureBodies: false, MaxRecords: 64})
		if err != nil {
			return templateResponse{}, nil, err
		}
		*holder = browser
	}
	browser := *holder
	actions := make([]chromedp.Action, 0, len(block.steps)+1)
	scriptOutputs := make([]string, 0, 2)
	finalURL := baseURL
	for _, step := range block.steps {
		switch step.action {
		case "navigate":
			renderedURL := renderTemplateValue(step.url, vars)
			if remainingPlaceholderPattern.MatchString(renderedURL) {
				return templateResponse{}, nil, fmt.Errorf("unresolved template variable in headless navigate url")
			}
			targetURL, err := templateTargetURL(baseURL, renderedURL)
			if err != nil {
				return templateResponse{}, nil, err
			}
			if authorize != nil {
				if err := authorize(targetURL); err != nil {
					return templateResponse{}, nil, fmt.Errorf("headless target refused by scope: %w", err)
				}
			}
			finalURL = targetURL
			actions = append(actions, chromedp.Navigate(targetURL))
		case "wait":
			if step.ms > 0 {
				actions = append(actions, chromedp.Sleep(time.Duration(step.ms)*time.Millisecond))
			}
		case "script":
			code := renderTemplateValue(step.code, vars)
			if remainingPlaceholderPattern.MatchString(code) {
				return templateResponse{}, nil, fmt.Errorf("unresolved template variable in headless script")
			}
			wrapped := "(async () => {\n" + code + "\n})()"
			actions = append(actions, chromedp.ActionFunc(func(c context.Context) error {
				var out json.RawMessage
				err := chromedp.Evaluate(wrapped, &out, func(params *runtime.EvaluateParams) *runtime.EvaluateParams {
					return params.WithAwaitPromise(true)
				}).Do(c)
				if err != nil {
					if errors.Is(err, chromedp.ErrJSUndefined) || errors.Is(err, chromedp.ErrJSNull) {
						return nil
					}
					return err
				}
				if len(out) > 0 && string(out) != "null" {
					scriptOutputs = append(scriptOutputs, string(out))
				}
				return nil
			}))
		}
	}
	var html string
	actions = append(actions, chromedp.ActionFunc(func(c context.Context) error {
		return chromedp.Evaluate(headlessDocumentScript, &html).Do(c)
	}))
	if err := chromedp.Run(browser.ctx, actions...); err != nil {
		if ctx.Err() != nil {
			return templateResponse{}, nil, ctx.Err()
		}
		return templateResponse{}, nil, fmt.Errorf("headless template step failed: %s", RedactSecrets(err.Error()))
	}
	body := html
	if len(scriptOutputs) > 0 {
		body += "\n" + strings.Join(scriptOutputs, "\n")
	}
	if len(body) > maxTemplateHeadlessHTML+8192 {
		body = body[:maxTemplateHeadlessHTML]
	}
	resp := templateResponse{
		status:  http.StatusOK,
		headers: http.Header{"Content-Type": []string{"text/html"}},
		body:    []byte(body),
		url:     finalURL,
	}
	var hit *OOBHit
	if token != "" && block.usesCallback() && oob != nil {
		if hits := oob.Wait(ctx, token); len(hits) > 0 {
			first := hits[0]
			hit = &first
		}
	}
	return resp, hit, nil
}
