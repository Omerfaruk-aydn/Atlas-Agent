package skillcompiler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workflows"
)

// CompileOptions configures how a Recording is compiled into a workflow.
type CompileOptions struct {
	WorkflowID  string
	Name        string
	Description string
	Now         func() time.Time
}

// CompileResult holds the compiled workflow, its shareable workflows.Recipe,
// and the file paths written when saved via CompileAndSave.
type CompileResult struct {
	Workflow   CompiledWorkflow `json:"workflow"`
	Recipe     workflows.Recipe `json:"recipe"`
	WorkflowAt string           `json:"workflow_path,omitempty"`
	RecipeAt   string           `json:"recipe_path,omitempty"`
	SkillAt    string           `json:"skill_path,omitempty"`
}

var (
	reEmail       = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)
	reISODate     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	reSlashDate   = regexp.MustCompile(`^\d{1,2}[/.-]\d{1,2}[/.-]\d{2,4}$`)
	reInteger     = regexp.MustCompile(`^-?[1-9]\d{0,11}$|^0$`)
	reCurrency    = regexp.MustCompile(`^[$€£₺]?\s?\d[\d,]*(\.\d{1,2})$`)
	rePrefixedID  = regexp.MustCompile(`^[A-Z]{2,8}-\d{2,}[A-Z0-9-]*$`)
	reUUID        = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reHashID      = regexp.MustCompile(`^#\d{2,}$`)
	reSecretField = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|api[_-]?key|apikey|access[_-]?key|private[_-]?key|token|bearer|cvv|cvc|ssn|pin_?code)`)
	reSecretVal   = regexp.MustCompile(`(?i)(^sk-[a-z0-9_-]{12,}|^ghp_[a-z0-9]{20,}|^github_pat_[a-z0-9_]{20,}|^AKIA[0-9A-Z]{16}|^xox[baprs]-[a-z0-9-]{10,}|^eyJ[a-zA-Z0-9_-]{10,}\.[a-zA-Z0-9_-]{10,}|^Bearer\s+\S{12,}|-----BEGIN [A-Z ]*PRIVATE KEY-----)`)
	reNonIdent    = regexp.MustCompile(`[^a-zA-Z0-9]+`)
)

// Compile transforms a raw Recording into a parametric, deterministic
// CompiledWorkflow and a valid internal/workflows.Recipe.
func Compile(rec Recording, opts CompileOptions) (CompileResult, error) {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()

	wfID := strings.TrimSpace(opts.WorkflowID)
	if wfID == "" {
		wfID = sanitizeWorkflowID(opts.Name)
	}
	if wfID == "" {
		wfID = sanitizeWorkflowID(rec.Name)
	}
	if wfID == "" {
		wfID = sanitizeWorkflowID(rec.ID)
	}
	if err := ValidateID(wfID); err != nil {
		return CompileResult{}, err
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = rec.Name
	}
	if name == "" {
		name = wfID
	}

	filtered := filterAndMergeEvents(rec.Events)
	if len(filtered) == 0 {
		return CompileResult{}, errors.New("recording contains no actionable events after noise removal")
	}

	var (
		steps      []WorkflowStep
		params     []workflows.Parameter
		vaultRefs  []VaultRef
		usedParams = map[string]bool{}
		sources    = map[SourceKind]bool{}
		stepNum    = 0
	)

	nextStepID := func(prefix string) string {
		stepNum++
		return fmt.Sprintf("step_%02d_%s", stepNum, prefix)
	}

	addParam := func(baseName, paramType string, defaultVal any) string {
		if len(params) >= 32 {
			return ""
		}
		pName := uniqueParamName(baseName, usedParams)
		usedParams[pName] = true
		var raw json.RawMessage
		if defaultVal != nil {
			if data, err := json.Marshal(defaultVal); err == nil {
				raw = data
			}
		}
		params = append(params, workflows.Parameter{
			Name:     pName,
			Type:     paramType,
			Required: defaultVal == nil,
			Default:  raw,
		})
		return pName
	}

	lastNavURL := ""
	needVisibleWait := false

	for i, ev := range filtered {
		if ev.Source != "" {
			sources[ev.Source] = true
		}
		switch ev.Kind {
		case EventNavigate:
			if ev.URL == "" || ev.URL == lastNavURL {
				continue
			}
			lastNavURL = ev.URL
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("navigate"),
				Source:    SourceBrowser,
				Action:    "navigate",
				Intent:    fmt.Sprintf("Navigate to %s", ev.URL),
				URL:       ev.URL,
				TimeoutMS: 15000,
			})
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("assert_url"),
				Source:    SourceBrowser,
				Action:    "assert",
				Intent:    fmt.Sprintf("Verify page loaded at %s", urlMatchPattern(ev.URL)),
				TimeoutMS: 10000,
				Assert: &Assertion{
					Kind:      "url_contains",
					Expected:  urlMatchPattern(ev.URL),
					TimeoutMS: 10000,
				},
			})
			if strings.TrimSpace(ev.Title) != "" {
				steps = append(steps, WorkflowStep{
					ID:        nextStepID("assert_title"),
					Source:    SourceBrowser,
					Action:    "assert",
					Intent:    fmt.Sprintf("Verify page title contains %q", ev.Title),
					TimeoutMS: 5000,
					Assert: &Assertion{
						Kind:      "title_contains",
						Expected:  ev.Title,
						TimeoutMS: 5000,
					},
				})
			}
			needVisibleWait = true

		case EventInput:
			if needVisibleWait && !ev.Selector.IsEmpty() {
				steps = append(steps, makeVisibleWaitStep(nextStepID("wait"), ev.Selector))
				needVisibleWait = false
			}
			if ev.Sensitive || isSensitiveEvent(ev) {
				ref := buildVaultRef(wfID, ev.URL, ev.Selector.PrimaryLabel(), usedParams, addParam)
				vaultRefs = append(vaultRefs, ref)
				steps = append(steps, WorkflowStep{
					ID:        nextStepID("vault_fill"),
					Source:    SourceBrowser,
					Action:    "vault_fill",
					Intent:    fmt.Sprintf("Fill secret field %q from Atlas vault", ev.Selector.PrimaryLabel()),
					Selector:  ev.Selector,
					VaultRef:  &ref,
					TimeoutMS: 10000,
				})
				continue
			}
			valExpr := ev.Value
			if inferredName, inferredType, parsedDefault, ok := inferParameter(ev.Selector.PrimaryLabel(), ev.Value); ok {
				if pName := addParam(inferredName, inferredType, parsedDefault); pName != "" {
					valExpr = "${" + pName + "}"
				}
			}
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("fill"),
				Source:    SourceBrowser,
				Action:    "fill",
				Intent:    fmt.Sprintf("Fill %q", ev.Selector.PrimaryLabel()),
				Selector:  ev.Selector,
				Value:     valExpr,
				TimeoutMS: 10000,
			})

		case EventSelect:
			if needVisibleWait && !ev.Selector.IsEmpty() {
				steps = append(steps, makeVisibleWaitStep(nextStepID("wait"), ev.Selector))
				needVisibleWait = false
			}
			valExpr := ev.Value
			if inferredName, inferredType, parsedDefault, ok := inferParameter(ev.Selector.PrimaryLabel(), ev.Value); ok {
				if pName := addParam(inferredName, inferredType, parsedDefault); pName != "" {
					valExpr = "${" + pName + "}"
				}
			}
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("select"),
				Source:    SourceBrowser,
				Action:    "select",
				Intent:    fmt.Sprintf("Select option in %q", ev.Selector.PrimaryLabel()),
				Selector:  ev.Selector,
				Value:     valExpr,
				TimeoutMS: 10000,
			})

		case EventClick:
			if needVisibleWait && !ev.Selector.IsEmpty() {
				steps = append(steps, makeVisibleWaitStep(nextStepID("wait"), ev.Selector))
				needVisibleWait = false
			}
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("click"),
				Source:    SourceBrowser,
				Action:    "click",
				Intent:    fmt.Sprintf("Click %q", ev.Selector.PrimaryLabel()),
				Selector:  ev.Selector,
				TimeoutMS: 10000,
			})
			if i+1 < len(filtered) && filtered[i+1].URL != "" && ev.URL != "" && filtered[i+1].URL != ev.URL {
				nextURL := filtered[i+1].URL
				lastNavURL = nextURL
				steps = append(steps, WorkflowStep{
					ID:        nextStepID("assert_url"),
					Source:    SourceBrowser,
					Action:    "assert",
					Intent:    fmt.Sprintf("Verify navigation to %s", urlMatchPattern(nextURL)),
					TimeoutMS: 10000,
					Assert: &Assertion{
						Kind:      "url_contains",
						Expected:  urlMatchPattern(nextURL),
						TimeoutMS: 10000,
					},
				})
				needVisibleWait = true
			}

		case EventSubmit:
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("submit"),
				Source:    SourceBrowser,
				Action:    "submit",
				Intent:    fmt.Sprintf("Submit form %q", ev.Selector.PrimaryLabel()),
				Selector:  ev.Selector,
				TimeoutMS: 15000,
			})
			if i+1 < len(filtered) && filtered[i+1].URL != "" && filtered[i+1].URL != ev.URL {
				nextURL := filtered[i+1].URL
				lastNavURL = nextURL
				steps = append(steps, WorkflowStep{
					ID:        nextStepID("assert_url"),
					Source:    SourceBrowser,
					Action:    "assert",
					Intent:    fmt.Sprintf("Verify post-submit URL %s", urlMatchPattern(nextURL)),
					TimeoutMS: 10000,
					Assert: &Assertion{
						Kind:      "url_contains",
						Expected:  urlMatchPattern(nextURL),
						TimeoutMS: 10000,
					},
				})
				needVisibleWait = true
			}

		case EventKeydown:
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("key"),
				Source:    SourceBrowser,
				Action:    "press_key",
				Intent:    fmt.Sprintf("Press key %s", ev.Key),
				Selector:  ev.Selector,
				Key:       ev.Key,
				TimeoutMS: 5000,
			})

		case EventDesktopClick, EventDesktopInvoke:
			target := ev.Desktop
			label := desktopTargetLabel(target)
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("desktop_invoke"),
				Source:    SourceDesktop,
				Action:    "desktop_invoke",
				Intent:    fmt.Sprintf("Invoke desktop element %q", label),
				Desktop:   target,
				TimeoutMS: 10000,
			})

		case EventDesktopSetValue:
			target := ev.Desktop
			label := desktopTargetLabel(target)
			if ev.Sensitive || isSensitiveEvent(ev) {
				ref := buildVaultRef(wfID, "", label, usedParams, addParam)
				vaultRefs = append(vaultRefs, ref)
				steps = append(steps, WorkflowStep{
					ID:        nextStepID("desktop_vault_fill"),
					Source:    SourceDesktop,
					Action:    "vault_fill",
					Intent:    fmt.Sprintf("Fill secret desktop field %q from Atlas vault", label),
					Desktop:   target,
					VaultRef:  &ref,
					TimeoutMS: 10000,
				})
				continue
			}
			valExpr := ev.Value
			if inferredName, inferredType, parsedDefault, ok := inferParameter(label, ev.Value); ok {
				if pName := addParam(inferredName, inferredType, parsedDefault); pName != "" {
					valExpr = "${" + pName + "}"
				}
			}
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("desktop_set_value"),
				Source:    SourceDesktop,
				Action:    "desktop_set_value",
				Intent:    fmt.Sprintf("Set desktop field %q", label),
				Desktop:   target,
				Value:     valExpr,
				TimeoutMS: 10000,
			})

		case EventTerminalCommand:
			if strings.TrimSpace(ev.Command) == "" {
				continue
			}
			if ev.Sensitive || isSensitiveEvent(ev) {
				continue
			}
			steps = append(steps, WorkflowStep{
				ID:        nextStepID("terminal"),
				Source:    SourceTerminal,
				Action:    "terminal_command",
				Intent:    fmt.Sprintf("Run terminal command %q", ev.Command),
				Command:   ev.Command,
				TimeoutMS: 30000,
			})
		}
	}

	if len(steps) == 0 {
		return CompileResult{}, errors.New("compilation produced no executable steps")
	}

	source := rec.Source
	if len(sources) > 1 {
		source = SourceMixed
	} else if len(sources) == 1 {
		for k := range sources {
			source = k
		}
	}

	desc := strings.TrimSpace(opts.Description)
	if desc == "" {
		desc = fmt.Sprintf("Deterministic %s workflow compiled from recording %s (%d steps).", source, rec.ID, len(steps))
	}

	wf := CompiledWorkflow{
		ID:          wfID,
		Name:        name,
		Description: desc,
		Version:     1,
		Source:      source,
		RecordingID: rec.ID,
		CreatedAt:   now,
		UpdatedAt:   now,
		Parameters:  params,
		VaultRefs:   vaultRefs,
		Steps:       steps,
	}

	recipe, err := BuildWorkflowRecipe(wf)
	if err != nil {
		return CompileResult{}, fmt.Errorf("build workflows.Recipe: %w", err)
	}

	return CompileResult{
		Workflow: wf,
		Recipe:   recipe,
	}, nil
}

// CompileAndSave compiles a Recording and persists the compiled workflow,
// shareable workflows.Recipe, and discoverable SKILL.md via internal/skills.
func CompileAndSave(store *Store, rec Recording, opts CompileOptions) (CompileResult, error) {
	res, err := Compile(rec, opts)
	if err != nil {
		return CompileResult{}, err
	}

	recipePath, err := store.RecipePath(res.Workflow.ID)
	if err != nil {
		return CompileResult{}, err
	}
	if err := writeJSONAtomic(recipePath, res.Recipe); err != nil {
		return CompileResult{}, fmt.Errorf("save workflows.Recipe: %w", err)
	}
	res.RecipeAt = recipePath
	res.Workflow.RecipePath = recipePath

	skillPath, err := GenerateSkill(store.SkillsDir(), res.Workflow)
	if err != nil {
		return CompileResult{}, fmt.Errorf("generate SKILL.md: %w", err)
	}
	res.SkillAt = skillPath
	res.Workflow.SkillPath = skillPath

	wfPath, err := store.SaveWorkflow(res.Workflow)
	if err != nil {
		return CompileResult{}, err
	}
	res.WorkflowAt = wfPath

	return res, nil
}

// BuildWorkflowRecipe converts a CompiledWorkflow into a valid
// internal/workflows.Recipe so it passes workflows.Decode and workflows.Load.
func BuildWorkflowRecipe(wf CompiledWorkflow) (workflows.Recipe, error) {
	if err := ValidateID(wf.ID); err != nil {
		return workflows.Recipe{}, err
	}
	maxSteps := len(wf.Steps)
	if maxSteps > 64 {
		maxSteps = 64
	}
	recipeSteps := make([]workflows.Step, 0, maxSteps)
	stepIDs := make([]string, 0, maxSteps)
	for i := 0; i < maxSteps; i++ {
		st := wf.Steps[i]
		prompt := fmt.Sprintf("Replay step %s (%s): %s", st.ID, st.Action, st.Intent)
		if st.URL != "" {
			prompt += " [url=" + st.URL + "]"
		}
		if st.Value != "" {
			prompt += " [value=" + st.Value + "]"
		}
		if st.VaultRef != nil {
			prompt += " [vault=" + st.VaultRef.Reference + "]"
		}
		var deps []string
		if i > 0 {
			deps = []string{wf.Steps[i-1].ID}
		}
		criterion := fmt.Sprintf("Step %s (%s) completes deterministically", st.ID, st.Action)
		if st.Assert != nil {
			criterion = fmt.Sprintf("Assertion %s holds (%s)", st.Assert.Kind, st.Assert.Expected)
		}
		recipeSteps = append(recipeSteps, workflows.Step{
			ID:         st.ID,
			Role:       "coder",
			Prompt:     prompt,
			DependsOn:  deps,
			OwnedPaths: []string{DefaultBaseRelDir},
			Criteria:   []string{criterion},
		})
		stepIDs = append(stepIDs, st.ID)
	}

	var reqs []workflows.Requirement
	const chunkSize = 32
	for start := 0; start < len(stepIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(stepIDs) {
			end = len(stepIDs)
		}
		reqID := fmt.Sprintf("req_%d", len(reqs)+1)
		reqs = append(reqs, workflows.Requirement{
			ID:          reqID,
			Description: wf.Description,
			StepIDs:     stepIDs[start:end],
		})
	}

	recipe := workflows.Recipe{
		ID:           wf.ID,
		Version:      1,
		Parameters:   wf.Parameters,
		Steps:        recipeSteps,
		Requirements: reqs,
	}

	raw, err := json.Marshal(recipe)
	if err != nil {
		return workflows.Recipe{}, err
	}
	decoded, err := workflows.Decode(raw)
	if err != nil {
		return workflows.Recipe{}, err
	}
	return decoded, nil
}

func filterAndMergeEvents(events []RecordedEvent) []RecordedEvent {
	// Pass 1: drop noise events and sanitize any secrets.
	cleaned := make([]RecordedEvent, 0, len(events))
	for _, ev := range events {
		switch ev.Kind {
		case EventHover, EventMouseMove, EventMouseOver, EventScroll, EventFocus, EventBlur:
			continue
		}
		cleaned = append(cleaned, sanitizeRecordedEvent(ev))
	}

	// Pass 2: merge consecutive keystrokes / inputs on the same element and
	// collapse duplicate navigations.
	merged := make([]RecordedEvent, 0, len(cleaned))
	for _, ev := range cleaned {
		if ev.Kind == EventNavigate && len(merged) > 0 && merged[len(merged)-1].Kind == EventNavigate && merged[len(merged)-1].URL == ev.URL {
			if ev.Title != "" && merged[len(merged)-1].Title == "" {
				merged[len(merged)-1].Title = ev.Title
			}
			continue
		}

		// Merge consecutive DOM input events on the same element.
		if ev.Kind == EventInput && len(merged) > 0 {
			prev := &merged[len(merged)-1]
			if prev.Kind == EventInput && sameSelector(prev.Selector, ev.Selector) {
				if ev.Sensitive || prev.Sensitive {
					prev.Sensitive = true
					prev.Value = "[REDACTED_SECRET]"
				} else {
					prev.Value = ev.Value
				}
				prev.Timestamp = ev.Timestamp
				continue
			}
		}

		// Merge printable character keydowns into an EventInput fill.
		if ev.Kind == EventKeydown && isEditableKey(ev.Key) {
			if len(merged) > 0 && merged[len(merged)-1].Kind == EventInput && sameSelector(merged[len(merged)-1].Selector, ev.Selector) {
				prev := &merged[len(merged)-1]
				if !prev.Sensitive {
					prev.Value = applyKeystroke(prev.Value, ev.Key)
				}
				prev.Timestamp = ev.Timestamp
				continue
			}
			inputEv := ev
			inputEv.Kind = EventInput
			inputEv.Key = ""
			if !inputEv.Sensitive {
				inputEv.Value = applyKeystroke("", ev.Key)
			}
			merged = append(merged, inputEv)
			continue
		}

		// Drop a click on an input immediately followed by typing into the
		// exact same input.
		if ev.Kind == EventInput && len(merged) > 0 && merged[len(merged)-1].Kind == EventClick && sameSelector(merged[len(merged)-1].Selector, ev.Selector) {
			merged[len(merged)-1] = ev
			continue
		}

		// Drop redundant Enter keydown immediately before form submit.
		if ev.Kind == EventSubmit && len(merged) > 0 && merged[len(merged)-1].Kind == EventKeydown && merged[len(merged)-1].Key == "Enter" {
			merged[len(merged)-1] = ev
			continue
		}

		merged = append(merged, ev)
	}

	return merged
}

func isEditableKey(key string) bool {
	return len(key) == 1 || key == "Backspace"
}

func applyKeystroke(current, key string) string {
	if key == "Backspace" {
		runes := []rune(current)
		if len(runes) == 0 {
			return ""
		}
		return string(runes[:len(runes)-1])
	}
	return current + key
}

func sameSelector(a, b SelectorChain) bool {
	if a.TestID != "" && b.TestID != "" {
		return a.TestID == b.TestID
	}
	if a.ID != "" && b.ID != "" {
		return a.ID == b.ID
	}
	if a.Name != "" && b.Name != "" && a.Tag == b.Tag {
		return a.Name == b.Name
	}
	if a.CSS != "" && b.CSS != "" {
		return a.CSS == b.CSS
	}
	return a.Role != "" && a.Role == b.Role && a.AccessibleName != "" && a.AccessibleName == b.AccessibleName
}

func isSensitiveEvent(ev RecordedEvent) bool {
	if ev.Sensitive {
		return true
	}
	if strings.EqualFold(ev.Selector.InputType, "password") {
		return true
	}
	hint := strings.Join([]string{
		ev.Selector.Name,
		ev.Selector.ID,
		ev.Selector.TestID,
		ev.Selector.AriaLabel,
		ev.Selector.AccessibleName,
		ev.Selector.Placeholder,
	}, " ")
	if ev.Desktop != nil {
		hint += " " + ev.Desktop.Name + " " + ev.Desktop.AutomationID
	}
	if reSecretField.MatchString(hint) {
		return true
	}
	if ev.Value != "" && (reSecretVal.MatchString(strings.TrimSpace(ev.Value)) || vault.IsProtectedValue(ev.Value)) {
		return true
	}
	if ev.Command != "" && reSecretVal.MatchString(ev.Command) {
		return true
	}
	return false
}

func inferParameter(fieldLabel, rawValue string) (name, paramType string, defaultVal any, ok bool) {
	val := strings.TrimSpace(rawValue)
	if val == "" || strings.HasPrefix(val, "${") {
		return "", "", nil, false
	}

	base := sanitizeParamName(fieldLabel)

	switch {
	case reEmail.MatchString(val):
		if base == "" || base == "input" || base == "textbox" {
			base = "email"
		}
		return base, "string", val, true
	case reISODate.MatchString(val) || reSlashDate.MatchString(val):
		if base == "" || base == "input" {
			base = "date"
		}
		return base, "string", val, true
	case reUUID.MatchString(val) || rePrefixedID.MatchString(val) || reHashID.MatchString(val):
		if base == "" || base == "input" {
			base = "record_id"
		}
		return base, "string", val, true
	case reCurrency.MatchString(val):
		if base == "" || base == "input" {
			base = "amount"
		}
		return base, "string", val, true
	case reInteger.MatchString(val):
		n, err := strconv.ParseInt(val, 10, 64)
		if err == nil {
			if base == "" || base == "input" {
				base = "quantity"
			}
			return base, "integer", n, true
		}
	}

	// Any other user-supplied text (names, titles, search terms, select options)
	// becomes a string parameter named after the field label.
	if len(val) >= 1 && len(val) <= 256 {
		if base == "" {
			base = "value"
		}
		return base, "string", val, true
	}
	return "", "", nil, false
}

func buildVaultRef(
	wfID, rawURL, fieldLabel string,
	usedParams map[string]bool,
	addParam func(baseName, paramType string, defaultVal any) string,
) VaultRef {
	origin := ""
	host := "local"
	if parsed, err := url.Parse(rawURL); err == nil && parsed.Host != "" {
		host = strings.ToLower(parsed.Host)
		origin = "https://" + strings.TrimSuffix(host, ":443")
	}
	fieldSlug := sanitizeParamName(fieldLabel)
	if fieldSlug == "" {
		fieldSlug = "password"
	}
	credID := sanitizeWorkflowID(wfID + "-" + strings.ReplaceAll(fieldSlug, "_", "-"))
	ref := fmt.Sprintf("vault://%s/%s", host, credID)
	paramName := addParam("vault_"+fieldSlug, "string", credID)
	return VaultRef{
		Reference:    ref,
		CredentialID: credID,
		Origin:       origin,
		FieldHint:    fieldLabel,
		ParamName:    paramName,
	}
}

func makeVisibleWaitStep(id string, sel SelectorChain) WorkflowStep {
	return WorkflowStep{
		ID:        id,
		Source:    SourceBrowser,
		Action:    "wait",
		Intent:    fmt.Sprintf("Wait for %q to be visible", sel.PrimaryLabel()),
		Selector:  sel,
		TimeoutMS: 10000,
		Assert: &Assertion{
			Kind:      "element_visible",
			Selector:  sel,
			TimeoutMS: 10000,
		},
	}
}

func urlMatchPattern(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	if u.Path == "" || u.Path == "/" {
		return u.Host
	}
	return u.Host + u.Path
}

func desktopTargetLabel(t *DesktopTarget) string {
	if t == nil {
		return "element"
	}
	for _, s := range []string{t.Name, t.AutomationID, t.ElementPath, t.Role} {
		if s != "" {
			return s
		}
	}
	return "element"
}

func sanitizeWorkflowID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = reNonIdent.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-_")
	}
	if s == "" || !safeIDPattern.MatchString(s) {
		return ""
	}
	return s
}

func sanitizeParamName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = reNonIdent.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "_")
	}
	if s == "" {
		return ""
	}
	if s[0] < 'a' || s[0] > 'z' {
		s = "p_" + s
	}
	return s
}

func uniqueParamName(base string, used map[string]bool) string {
	if base == "" {
		base = "param"
	}
	if !used[base] {
		return base
	}
	for i := 2; i < 100; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if !used[cand] {
			return cand
		}
	}
	return fmt.Sprintf("%s_%d", base, len(used)+1)
}
