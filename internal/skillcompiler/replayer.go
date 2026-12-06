package skillcompiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/browser"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workflows"
)

// DriftContext carries everything an agent needs to repair a single drifted
// step when deterministic replay fails.
type DriftContext struct {
	WorkflowID     string         `json:"workflow_id"`
	Version        int            `json:"version"`
	StepID         string         `json:"step_id"`
	StepIndex      int            `json:"step_index"`
	Action         string         `json:"action"`
	Intent         string         `json:"intent"`
	FailedSelector SelectorChain  `json:"failed_selector,omitempty"`
	FailedDesktop  *DesktopTarget `json:"failed_desktop,omitempty"`
	Error          string         `json:"error"`
	URL            string         `json:"url,omitempty"`
	Title          string         `json:"title,omitempty"`
	DOMExcerpt     string         `json:"dom_excerpt,omitempty"`
	ScreenshotPath string         `json:"screenshot_path,omitempty"`
	ScreenshotPNG  []byte         `json:"-"`
}

// RepairResult is returned by a RepairAgent with updated locator or assertion
// information so the step can be retried and persisted back to the workflow.
type RepairResult struct {
	Selector       *SelectorChain `json:"selector,omitempty"`
	Desktop        *DesktopTarget `json:"desktop,omitempty"`
	AssertExpected string         `json:"assert_expected,omitempty"`
	Reason         string         `json:"reason,omitempty"`
}

// RepairAgent is invoked ONLY when deterministic replay encounters UI drift on
// a step. Normal replays never call it (zero LLM tokens).
type RepairAgent interface {
	RepairStep(ctx context.Context, drift DriftContext) (RepairResult, error)
}

// RepairAgentFunc adapts a function to the RepairAgent interface.
type RepairAgentFunc func(ctx context.Context, drift DriftContext) (RepairResult, error)

// RepairStep calls f(ctx, drift).
func (f RepairAgentFunc) RepairStep(ctx context.Context, drift DriftContext) (RepairResult, error) {
	return f(ctx, drift)
}

// BrowserDiagnostics holds current page state captured on a step failure.
type BrowserDiagnostics struct {
	URL        string
	Title      string
	DOMExcerpt string
	Screenshot []byte
}

// BrowserDriver executes deterministic browser steps without an LLM.
type BrowserDriver interface {
	Navigate(ctx context.Context, url string) error
	Click(ctx context.Context, sel SelectorChain) error
	Fill(ctx context.Context, sel SelectorChain, value string) error
	Select(ctx context.Context, sel SelectorChain, value string) error
	Submit(ctx context.Context, sel SelectorChain) error
	PressKey(ctx context.Context, sel SelectorChain, key string) error
	WaitVisible(ctx context.Context, sel SelectorChain, timeout time.Duration) error
	CurrentURL(ctx context.Context) (string, error)
	CurrentTitle(ctx context.Context) (string, error)
	Diagnostics(ctx context.Context, includeScreenshot bool) BrowserDiagnostics
}

// DesktopDriver executes deterministic Windows UIA desktop steps.
type DesktopDriver interface {
	Invoke(ctx context.Context, target DesktopTarget) error
	SetValue(ctx context.Context, target DesktopTarget, value string) error
}

// TerminalDriver executes deterministic terminal steps when enabled.
type TerminalDriver interface {
	RunCommand(ctx context.Context, command string) error
}

// VaultProvider resolves a VaultRef and passes the secret directly to inject
// without exposing the raw secret to callers or logs.
type VaultProvider interface {
	FillSecret(ctx context.Context, ref VaultRef, sessionID string, inject func(secret string) error) error
}

// StoreVaultProvider adapts *vault.Store to VaultProvider.
type StoreVaultProvider struct {
	Store *vault.Store
}

// FillSecret retrieves the origin-bound secret from *vault.Store and invokes
// inject directly.
func (p StoreVaultProvider) FillSecret(ctx context.Context, ref VaultRef, sessionID string, inject func(secret string) error) error {
	if p.Store == nil {
		return errors.New("vault store is not configured")
	}
	return p.Store.Fill(ctx, ref.CredentialID, ref.Origin, sessionID, func(_ string, password string) error {
		return inject(password)
	})
}

// ReplayOptions configures a deterministic replay run.
type ReplayOptions struct {
	Params    map[string]string
	SessionID string
	Browser   BrowserDriver
	Desktop   DesktopDriver
	Terminal  TerminalDriver
	Vault     VaultProvider
	Repair    RepairAgent
	Now       func() time.Time
}

// StepResult records the outcome of a single replayed step.
type StepResult struct {
	StepID   string `json:"step_id"`
	Action   string `json:"action"`
	OK       bool   `json:"ok"`
	Repaired bool   `json:"repaired,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ReplayReport summarizes a replay run, including whether any drift repair was
// needed and the resulting workflow version.
type ReplayReport struct {
	WorkflowID     string       `json:"workflow_id"`
	InitialVersion int          `json:"initial_version"`
	FinalVersion   int          `json:"final_version"`
	Success        bool         `json:"success"`
	LLMRepairCalls int          `json:"llm_repair_calls"`
	RepairedSteps  []string     `json:"repaired_steps,omitempty"`
	DiffPath       string       `json:"diff_path,omitempty"`
	Steps          []StepResult `json:"steps"`
}

// Replayer executes compiled workflows deterministically and persists
// versioned self-healing repairs when UI drift occurs.
type Replayer struct {
	store *Store
}

// NewReplayer creates a Replayer backed by store.
func NewReplayer(store *Store) *Replayer {
	return &Replayer{store: store}
}

var rePlaceholder = regexp.MustCompile(`\$\{([a-zA-Z0-9_]+)\}`)

// Replay loads the compiled workflow by ID, validates parameters using
// internal/workflows.ParseParameters, and runs every step deterministically.
func (r *Replayer) Replay(ctx context.Context, workflowID string, opts ReplayOptions) (ReplayReport, error) {
	wf, err := r.store.LoadWorkflow(workflowID)
	if err != nil {
		return ReplayReport{}, err
	}
	return r.ReplayWorkflow(ctx, wf, opts)
}

// ReplayWorkflow executes wf deterministically and persists any self-healing
// repairs back to the store.
func (r *Replayer) ReplayWorkflow(ctx context.Context, wf CompiledWorkflow, opts ReplayOptions) (ReplayReport, error) {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	resolvedParams, err := resolveWorkflowParams(wf, opts.Params)
	if err != nil {
		return ReplayReport{}, err
	}

	report := ReplayReport{
		WorkflowID:     wf.ID,
		InitialVersion: wf.Version,
		FinalVersion:   wf.Version,
		Steps:          make([]StepResult, 0, len(wf.Steps)),
	}

	var changes []StepChange

	for i := range wf.Steps {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		step := &wf.Steps[i]
		err := executeStep(ctx, *step, resolvedParams, opts)
		if err == nil {
			report.Steps = append(report.Steps, StepResult{
				StepID: step.ID,
				Action: step.Action,
				OK:     true,
			})
			continue
		}

		// Step failed: attempt self-healing repair if a RepairAgent is provided.
		if opts.Repair == nil {
			report.Steps = append(report.Steps, StepResult{
				StepID: step.ID,
				Action: step.Action,
				OK:     false,
				Error:  err.Error(),
			})
			return report, fmt.Errorf("step %s (%s) failed: %w", step.ID, step.Action, err)
		}

		drift := r.buildDriftContext(ctx, wf, i, *step, err, opts)
		report.LLMRepairCalls++
		repaired, repairErr := opts.Repair.RepairStep(ctx, drift)
		if repairErr != nil {
			report.Steps = append(report.Steps, StepResult{
				StepID: step.ID,
				Action: step.Action,
				OK:     false,
				Error:  fmt.Sprintf("step failed (%v); repair failed: %v", err, repairErr),
			})
			return report, fmt.Errorf("repair step %s failed: %w", step.ID, repairErr)
		}

		stepChanges := applyRepair(step, repaired)
		if len(stepChanges) == 0 {
			report.Steps = append(report.Steps, StepResult{
				StepID: step.ID,
				Action: step.Action,
				OK:     false,
				Error:  fmt.Sprintf("repair returned no changes after failure: %v", err),
			})
			return report, fmt.Errorf("repair for step %s returned no changes", step.ID)
		}

		if retryErr := executeStep(ctx, *step, resolvedParams, opts); retryErr != nil {
			report.Steps = append(report.Steps, StepResult{
				StepID: step.ID,
				Action: step.Action,
				OK:     false,
				Error:  fmt.Sprintf("repaired step still failed: %v", retryErr),
			})
			return report, fmt.Errorf("repaired step %s still failed: %w", step.ID, retryErr)
		}

		changes = append(changes, stepChanges...)
		report.RepairedSteps = append(report.RepairedSteps, step.ID)
		report.Steps = append(report.Steps, StepResult{
			StepID:   step.ID,
			Action:   step.Action,
			OK:       true,
			Repaired: true,
		})
	}

	if len(changes) > 0 && r.store != nil {
		fromVersion := wf.Version
		if fromVersion < 1 {
			fromVersion = 1
		}
		wf.Version = fromVersion + 1
		wf.UpdatedAt = nowFn().UTC()

		diff := VersionDiff{
			WorkflowID:  wf.ID,
			FromVersion: fromVersion,
			ToVersion:   wf.Version,
			RepairedAt:  wf.UpdatedAt,
			Changes:     changes,
		}
		diffPath, err := r.store.SaveVersionDiff(diff)
		if err != nil {
			return report, err
		}
		report.DiffPath = diffPath

		if recipe, err := BuildWorkflowRecipe(wf); err == nil {
			if recipePath, err := r.store.RecipePath(wf.ID); err == nil {
				_ = writeJSONAtomic(recipePath, recipe)
				wf.RecipePath = recipePath
			}
		}
		if skillPath, err := GenerateSkill(r.store.SkillsDir(), wf); err == nil {
			wf.SkillPath = skillPath
		}
		if _, err := r.store.SaveWorkflow(wf); err != nil {
			return report, err
		}
		report.FinalVersion = wf.Version
	}

	report.Success = true
	return report, nil
}

func (r *Replayer) buildDriftContext(
	ctx context.Context,
	wf CompiledWorkflow,
	index int,
	step WorkflowStep,
	stepErr error,
	opts ReplayOptions,
) DriftContext {
	drift := DriftContext{
		WorkflowID:     wf.ID,
		Version:        wf.Version,
		StepID:         step.ID,
		StepIndex:      index,
		Action:         step.Action,
		Intent:         step.Intent,
		FailedSelector: step.Selector,
		FailedDesktop:  step.Desktop,
		Error:          stepErr.Error(),
	}
	if opts.Browser != nil {
		includeShot := !vault.Sensitive(opts.SessionID)
		diag := opts.Browser.Diagnostics(ctx, includeShot)
		drift.URL = vault.Redact(opts.SessionID, diag.URL)
		drift.Title = vault.Redact(opts.SessionID, diag.Title)
		drift.DOMExcerpt = vault.Redact(opts.SessionID, diag.DOMExcerpt)
		if includeShot && len(diag.Screenshot) > 0 {
			drift.ScreenshotPNG = diag.Screenshot
			if r.store != nil {
				if p, err := r.store.SaveRepairScreenshot(wf.ID, step.ID, diag.Screenshot); err == nil {
					drift.ScreenshotPath = p
				}
			}
		}
	}
	return drift
}

func applyRepair(step *WorkflowStep, rep RepairResult) []StepChange {
	var changes []StepChange
	if rep.Selector != nil && !rep.Selector.IsEmpty() {
		before := step.Selector
		step.Selector = *rep.Selector
		if step.Assert != nil && step.Assert.Kind == "element_visible" {
			step.Assert.Selector = *rep.Selector
		}
		changes = append(changes, StepChange{
			StepID: step.ID,
			Field:  "selector",
			Before: before,
			After:  *rep.Selector,
			Reason: rep.Reason,
		})
	}
	if rep.Desktop != nil && !rep.Desktop.IsEmpty() {
		before := step.Desktop
		cp := *rep.Desktop
		step.Desktop = &cp
		changes = append(changes, StepChange{
			StepID: step.ID,
			Field:  "desktop",
			Before: before,
			After:  cp,
			Reason: rep.Reason,
		})
	}
	if rep.AssertExpected != "" && step.Assert != nil {
		before := step.Assert.Expected
		step.Assert.Expected = rep.AssertExpected
		changes = append(changes, StepChange{
			StepID: step.ID,
			Field:  "assert.expected",
			Before: before,
			After:  rep.AssertExpected,
			Reason: rep.Reason,
		})
	}
	return changes
}

func resolveWorkflowParams(wf CompiledWorkflow, supplied map[string]string) (map[string]string, error) {
	recipeStub := workflows.Recipe{
		ID:         wf.ID,
		Version:    1,
		Parameters: wf.Parameters,
	}
	parsed, err := workflows.ParseParameters(recipeStub, supplied)
	if err != nil {
		return nil, fmt.Errorf("parse workflow parameters: %w", err)
	}
	resolved := make(map[string]string, len(wf.Parameters))
	for _, p := range wf.Parameters {
		raw, ok := parsed[p.Name]
		if !ok {
			raw = p.Default
		}
		if len(raw) == 0 {
			if p.Required {
				return nil, fmt.Errorf("missing required parameter %q", p.Name)
			}
			continue
		}
		switch p.Type {
		case "string":
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, fmt.Errorf("parameter %q: %w", p.Name, err)
			}
			resolved[p.Name] = s
		case "integer":
			var n int64
			if err := json.Unmarshal(raw, &n); err != nil {
				return nil, fmt.Errorf("parameter %q: %w", p.Name, err)
			}
			resolved[p.Name] = strconv.FormatInt(n, 10)
		case "boolean":
			var b bool
			if err := json.Unmarshal(raw, &b); err != nil {
				return nil, fmt.Errorf("parameter %q: %w", p.Name, err)
			}
			resolved[p.Name] = strconv.FormatBool(b)
		default:
			return nil, fmt.Errorf("unsupported parameter type %q", p.Type)
		}
	}
	return resolved, nil
}

func expandStepValue(text string, params map[string]string) (string, error) {
	if !strings.Contains(text, "${") {
		return text, nil
	}
	var missing string
	out := rePlaceholder.ReplaceAllStringFunc(text, func(tok string) string {
		name := rePlaceholder.FindStringSubmatch(tok)[1]
		val, ok := params[name]
		if !ok {
			missing = name
			return ""
		}
		return val
	})
	if missing != "" {
		return "", fmt.Errorf("missing parameter %q", missing)
	}
	return out, nil
}

func executeStep(ctx context.Context, step WorkflowStep, params map[string]string, opts ReplayOptions) error {
	timeout := time.Duration(step.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	switch step.Action {
	case "navigate":
		if opts.Browser == nil {
			return errors.New("browser driver is required for navigate step")
		}
		targetURL, err := expandStepValue(step.URL, params)
		if err != nil {
			return err
		}
		return opts.Browser.Navigate(ctx, targetURL)

	case "click":
		if opts.Browser == nil {
			return errors.New("browser driver is required for click step")
		}
		return opts.Browser.Click(ctx, step.Selector)

	case "fill":
		if opts.Browser == nil {
			return errors.New("browser driver is required for fill step")
		}
		val, err := expandStepValue(step.Value, params)
		if err != nil {
			return err
		}
		return opts.Browser.Fill(ctx, step.Selector, val)

	case "select":
		if opts.Browser == nil {
			return errors.New("browser driver is required for select step")
		}
		val, err := expandStepValue(step.Value, params)
		if err != nil {
			return err
		}
		return opts.Browser.Select(ctx, step.Selector, val)

	case "submit":
		if opts.Browser == nil {
			return errors.New("browser driver is required for submit step")
		}
		return opts.Browser.Submit(ctx, step.Selector)

	case "press_key":
		if opts.Browser == nil {
			return errors.New("browser driver is required for press_key step")
		}
		return opts.Browser.PressKey(ctx, step.Selector, step.Key)

	case "vault_fill":
		if step.VaultRef == nil {
			return errors.New("vault_fill step missing vault_ref")
		}
		if opts.Vault == nil {
			return errors.New("vault provider is required for vault_fill step")
		}
		ref := *step.VaultRef
		if ref.ParamName != "" {
			if override, ok := params[ref.ParamName]; ok && override != "" {
				ref.CredentialID = override
			}
		}
		return opts.Vault.FillSecret(ctx, ref, opts.SessionID, func(secret string) error {
			if step.Source == SourceDesktop && step.Desktop != nil {
				if opts.Desktop == nil {
					return errors.New("desktop driver is required for desktop vault_fill")
				}
				return opts.Desktop.SetValue(ctx, *step.Desktop, secret)
			}
			if opts.Browser == nil {
				return errors.New("browser driver is required for browser vault_fill")
			}
			return opts.Browser.Fill(ctx, step.Selector, secret)
		})

	case "wait":
		if step.Assert != nil && step.Assert.Kind == "element_visible" {
			if opts.Browser == nil {
				return errors.New("browser driver is required for wait step")
			}
			sel := step.Assert.Selector
			if sel.IsEmpty() {
				sel = step.Selector
			}
			return opts.Browser.WaitVisible(ctx, sel, timeout)
		}
		return nil

	case "assert":
		if step.Assert == nil {
			return nil
		}
		return executeAssertion(ctx, *step.Assert, opts, timeout)

	case "desktop_invoke", "desktop_click":
		if opts.Desktop == nil {
			return errors.New("desktop driver is required for desktop_invoke")
		}
		if step.Desktop == nil {
			return errors.New("desktop step missing target")
		}
		return opts.Desktop.Invoke(ctx, *step.Desktop)

	case "desktop_set_value":
		if opts.Desktop == nil {
			return errors.New("desktop driver is required for desktop_set_value")
		}
		if step.Desktop == nil {
			return errors.New("desktop step missing target")
		}
		val, err := expandStepValue(step.Value, params)
		if err != nil {
			return err
		}
		return opts.Desktop.SetValue(ctx, *step.Desktop, val)

	case "terminal_command":
		if opts.Terminal == nil {
			return errors.New("terminal driver is required for terminal_command")
		}
		cmd, err := expandStepValue(step.Command, params)
		if err != nil {
			return err
		}
		return opts.Terminal.RunCommand(ctx, cmd)

	default:
		return fmt.Errorf("unsupported workflow step action %q", step.Action)
	}
}

func executeAssertion(ctx context.Context, a Assertion, opts ReplayOptions, timeout time.Duration) error {
	switch a.Kind {
	case "url_contains":
		if opts.Browser == nil {
			return errors.New("browser driver is required for url_contains assertion")
		}
		deadline := time.Now().Add(timeout)
		var lastURL string
		for {
			u, err := opts.Browser.CurrentURL(ctx)
			if err == nil {
				lastURL = u
				if strings.Contains(u, a.Expected) {
					return nil
				}
			}
			if time.Now().After(deadline) || ctx.Err() != nil {
				return fmt.Errorf("url assertion failed: expected %q in %q", a.Expected, lastURL)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}

	case "url_equals":
		if opts.Browser == nil {
			return errors.New("browser driver is required for url_equals assertion")
		}
		u, err := opts.Browser.CurrentURL(ctx)
		if err != nil {
			return err
		}
		if u != a.Expected {
			return fmt.Errorf("url assertion failed: got %q, want %q", u, a.Expected)
		}
		return nil

	case "title_contains":
		if opts.Browser == nil {
			return errors.New("browser driver is required for title_contains assertion")
		}
		title, err := opts.Browser.CurrentTitle(ctx)
		if err != nil {
			return err
		}
		if !strings.Contains(title, a.Expected) {
			return fmt.Errorf("title assertion failed: expected %q in %q", a.Expected, title)
		}
		return nil

	case "element_visible":
		if opts.Browser == nil {
			return errors.New("browser driver is required for element_visible assertion")
		}
		return opts.Browser.WaitVisible(ctx, a.Selector, timeout)

	default:
		return fmt.Errorf("unsupported assertion kind %q", a.Kind)
	}
}

// SessionBrowserDriver adapts internal/browser.Session to BrowserDriver.
type SessionBrowserDriver struct {
	Session browser.Session
}

// NewBrowserDriver wraps a browser.Session as a deterministic BrowserDriver.
func NewBrowserDriver(sess browser.Session) *SessionBrowserDriver {
	return &SessionBrowserDriver{Session: sess}
}

func (d *SessionBrowserDriver) Navigate(_ context.Context, targetURL string) error {
	return d.Session.Navigate(targetURL)
}

func (d *SessionBrowserDriver) CurrentURL(_ context.Context) (string, error) {
	return d.Session.URL()
}

func (d *SessionBrowserDriver) CurrentTitle(_ context.Context) (string, error) {
	raw, err := d.Session.Eval(`document.title || ""`)
	if err != nil {
		return "", err
	}
	var title string
	if err := json.Unmarshal([]byte(raw), &title); err != nil {
		return strings.Trim(raw, `"`), nil
	}
	return title, nil
}

func (d *SessionBrowserDriver) WaitVisible(ctx context.Context, sel SelectorChain, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		found, err := d.resolveElement(sel, false)
		if err == nil && found {
			return nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("selector not visible: %s", sel.PrimaryLabel())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (d *SessionBrowserDriver) Click(_ context.Context, sel SelectorChain) error {
	return d.runElementAction(sel, "click", "")
}

func (d *SessionBrowserDriver) Fill(_ context.Context, sel SelectorChain, value string) error {
	return d.runElementAction(sel, "fill", value)
}

func (d *SessionBrowserDriver) Select(_ context.Context, sel SelectorChain, value string) error {
	return d.runElementAction(sel, "select", value)
}

func (d *SessionBrowserDriver) Submit(_ context.Context, sel SelectorChain) error {
	return d.runElementAction(sel, "submit", "")
}

func (d *SessionBrowserDriver) PressKey(_ context.Context, sel SelectorChain, key string) error {
	if !sel.IsEmpty() {
		_ = d.runElementAction(sel, "focus", "")
	}
	return d.Session.PressKey(key)
}

func (d *SessionBrowserDriver) Diagnostics(_ context.Context, includeScreenshot bool) BrowserDiagnostics {
	var diag BrowserDiagnostics
	diag.URL, _ = d.Session.URL()
	diag.Title, _ = d.CurrentTitle(context.Background())
	if html, err := d.Session.HTML("body"); err == nil {
		if len(html) > 8192 {
			html = html[:8192]
		}
		diag.DOMExcerpt = html
	}
	if includeScreenshot {
		if shot, err := d.Session.Screenshot(false); err == nil {
			diag.Screenshot = shot
		}
	}
	return diag
}

func (d *SessionBrowserDriver) resolveElement(sel SelectorChain, _ bool) (bool, error) {
	payload, err := json.Marshal(map[string]any{"selector": sel, "action": "check"})
	if err != nil {
		return false, err
	}
	raw, err := d.Session.Eval(fmt.Sprintf(replayActionJS, string(payload)))
	if err != nil {
		return false, err
	}
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	var encoded string
	if json.Unmarshal([]byte(raw), &encoded) == nil {
		_ = json.Unmarshal([]byte(encoded), &out)
	} else {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if !out.OK {
		return false, errors.New(out.Error)
	}
	return true, nil
}

func (d *SessionBrowserDriver) runElementAction(sel SelectorChain, action, value string) error {
	payload, err := json.Marshal(map[string]any{
		"selector": sel,
		"action":   action,
		"value":    value,
	})
	if err != nil {
		return err
	}
	raw, err := d.Session.Eval(fmt.Sprintf(replayActionJS, string(payload)))
	if err != nil {
		return err
	}
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	var encoded string
	if json.Unmarshal([]byte(raw), &encoded) == nil {
		_ = json.Unmarshal([]byte(encoded), &out)
	} else {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if !out.OK {
		if out.Error == "" {
			out.Error = "element not found"
		}
		return fmt.Errorf("%s failed for %q: %s", action, sel.PrimaryLabel(), out.Error)
	}
	return nil
}

// replayActionJS resolves a SelectorChain in priority order:
// 1. data-testid, 2. role + accessible name, 3. aria-label, 4. id, 5. name,
// 6. visible text, 7. CSS fallback.
const replayActionJS = `(function(cfg) {
  var s = cfg.selector || {};
  var norm = function(v) { return String(v || '').replace(/\s+/g, ' ').trim(); };
  var cssEsc = function(v) { return (window.CSS && CSS.escape) ? CSS.escape(v) : String(v).replace(/([^\w-])/g, '\\$1'); };
  var visible = function(el) {
    if (!el || !el.isConnected) return false;
    var st = window.getComputedStyle(el);
    if (st.display === 'none' || st.visibility === 'hidden') return false;
    var r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  var roleOf = function(el) {
    var role = el.getAttribute('role');
    if (role) return role.split(/\s+/)[0];
    var tag = el.tagName.toLowerCase();
    if (tag === 'a') return 'link';
    if (tag === 'select') return 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (tag === 'button' || tag === 'summary') return 'button';
    if (tag === 'input') {
      var t = (el.getAttribute('type') || 'text').toLowerCase();
      if (t === 'checkbox' || t === 'radio') return t;
      if (t === 'submit' || t === 'button' || t === 'reset') return 'button';
      return 'textbox';
    }
    return tag;
  };
  var nameOf = function(el) {
    var n = el.getAttribute('aria-label') || '';
    if (!n && el.labels && el.labels.length) n = Array.from(el.labels).map(function(l) { return l.textContent || ''; }).join(' ');
    if (!n) n = el.getAttribute('placeholder') || el.getAttribute('title') || el.innerText || el.value || '';
    return norm(n);
  };
  var find = function() {
    var el = null;
    if (s.test_id) {
      el = document.querySelector('[data-testid="' + cssEsc(s.test_id) + '"], [data-test-id="' + cssEsc(s.test_id) + '"]');
      if (visible(el)) return el;
    }
    if (s.role && s.accessible_name) {
      var all = document.querySelectorAll('a[href], button, input, textarea, select, [role]');
      for (var i = 0; i < all.length; i++) {
        if (visible(all[i]) && roleOf(all[i]) === s.role && nameOf(all[i]) === norm(s.accessible_name)) return all[i];
      }
    }
    if (s.aria_label) {
      el = document.querySelector('[aria-label="' + cssEsc(s.aria_label) + '"]');
      if (visible(el)) return el;
    }
    if (s.id) {
      el = document.getElementById(s.id);
      if (visible(el)) return el;
    }
    if (s.name) {
      el = document.querySelector('[name="' + cssEsc(s.name) + '"]');
      if (visible(el)) return el;
    }
    if (s.text) {
      var want = norm(s.text);
      var nodes = document.querySelectorAll('a, button, summary, [role="button"], [role="link"], label');
      for (var j = 0; j < nodes.length; j++) {
        if (visible(nodes[j]) && norm(nodes[j].innerText || nodes[j].textContent) === want) return nodes[j];
      }
    }
    if (s.css) {
      try {
        el = document.querySelector(s.css);
        if (visible(el)) return el;
      } catch (e) {}
    }
    return null;
  };
  var el = find();
  if (!el) return JSON.stringify({ok: false, error: 'selector_not_found'});
  if (cfg.action === 'check') return JSON.stringify({ok: true});
  if (cfg.action === 'focus') { el.focus(); return JSON.stringify({ok: true}); }
  if (cfg.action === 'click') { el.scrollIntoView({block: 'center'}); el.click(); return JSON.stringify({ok: true}); }
  if (cfg.action === 'fill') {
    el.focus();
    el.value = cfg.value || '';
    el.dispatchEvent(new Event('input', {bubbles: true}));
    el.dispatchEvent(new Event('change', {bubbles: true}));
    return JSON.stringify({ok: true});
  }
  if (cfg.action === 'select') {
    el.focus();
    el.value = cfg.value || '';
    el.dispatchEvent(new Event('change', {bubbles: true}));
    return JSON.stringify({ok: true});
  }
  if (cfg.action === 'submit') {
    var form = el.tagName.toLowerCase() === 'form' ? el : (el.form || (el.closest && el.closest('form')));
    if (form && typeof form.requestSubmit === 'function') { form.requestSubmit(); return JSON.stringify({ok: true}); }
    if (form) { form.submit(); return JSON.stringify({ok: true}); }
    el.click();
    return JSON.stringify({ok: true});
  }
  return JSON.stringify({ok: false, error: 'unknown_action'});
})(%s)`

// AutomationDesktopDriver adapts computer.AutomationBackend to DesktopDriver.
type AutomationDesktopDriver struct {
	Backend  computer.AutomationBackend
	WindowID string
}

// NewDesktopDriver wraps a computer.AutomationBackend as a DesktopDriver.
func NewDesktopDriver(backend computer.AutomationBackend, windowID string) *AutomationDesktopDriver {
	return &AutomationDesktopDriver{Backend: backend, WindowID: windowID}
}

func (d *AutomationDesktopDriver) Invoke(ctx context.Context, target DesktopTarget) error {
	if d.Backend == nil {
		return errors.New("desktop automation backend is unavailable")
	}
	req := computer.AutomationRequest{
		Action:    "invoke",
		WindowID:  d.WindowID,
		ElementID: target.AutomationID,
		Name:      target.Name,
		Role:      target.Role,
	}
	_, err := d.Backend.Automation(ctx, req)
	return err
}

func (d *AutomationDesktopDriver) SetValue(ctx context.Context, target DesktopTarget, value string) error {
	if d.Backend == nil {
		return errors.New("desktop automation backend is unavailable")
	}
	req := computer.AutomationRequest{
		Action:    "set_value",
		WindowID:  d.WindowID,
		ElementID: target.AutomationID,
		Name:      target.Name,
		Role:      target.Role,
		Text:      value,
	}
	_, err := d.Backend.Automation(ctx, req)
	return err
}
