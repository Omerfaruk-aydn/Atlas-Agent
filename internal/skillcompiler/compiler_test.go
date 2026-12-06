package skillcompiler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workflows"
	"github.com/stretchr/testify/require"
)

func TestCompileFixtureNoiseKeystrokesParamsSecretsAndAssertions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store, err := NewStore(root, "", "", "")
	require.NoError(t, err)

	protectedSecret := "top-secret-vault-value-9988"
	require.NoError(t, vault.Register("test-compile-sess", protectedSecret))

	baseTime := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	rec := Recording{
		ID:        "rec-checkout-01",
		Name:      "Invoice Checkout",
		Source:    SourceBrowser,
		StartedAt: baseTime,
		StoppedAt: baseTime.Add(45 * time.Second),
		Events: []RecordedEvent{
			{Seq: 1, Timestamp: baseTime, Source: SourceBrowser, Kind: EventNavigate, URL: "https://billing.example.com/invoices/new", Title: "New Invoice"},
			// Duplicate navigation and noise events should be stripped.
			{Seq: 2, Timestamp: baseTime.Add(1 * time.Second), Source: SourceBrowser, Kind: EventNavigate, URL: "https://billing.example.com/invoices/new", Title: "New Invoice"},
			{Seq: 3, Timestamp: baseTime.Add(2 * time.Second), Source: SourceBrowser, Kind: EventHover, URL: "https://billing.example.com/invoices/new"},
			{Seq: 4, Timestamp: baseTime.Add(3 * time.Second), Source: SourceBrowser, Kind: EventMouseMove, URL: "https://billing.example.com/invoices/new"},
			{Seq: 5, Timestamp: baseTime.Add(4 * time.Second), Source: SourceBrowser, Kind: EventScroll, URL: "https://billing.example.com/invoices/new"},
			{Seq: 6, Timestamp: baseTime.Add(5 * time.Second), Source: SourceBrowser, Kind: EventFocus, URL: "https://billing.example.com/invoices/new"},
			// Redundant click on email input followed by incremental typing.
			{Seq: 7, Timestamp: baseTime.Add(6 * time.Second), Source: SourceBrowser, Kind: EventClick, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "customer-email", Role: "textbox", AccessibleName: "Customer Email", Tag: "input", InputType: "email"}},
			{Seq: 8, Timestamp: baseTime.Add(7 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "customer-email", Role: "textbox", AccessibleName: "Customer Email", Tag: "input", InputType: "email"}, Value: "ali"},
			{Seq: 9, Timestamp: baseTime.Add(8 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "customer-email", Role: "textbox", AccessibleName: "Customer Email", Tag: "input", InputType: "email"}, Value: "alice@example.com"},
			// Keydown sequence with Backspace merged into integer fill.
			{Seq: 10, Timestamp: baseTime.Add(9 * time.Second), Source: SourceBrowser, Kind: EventKeydown, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "qty", Role: "spinbutton", AccessibleName: "Quantity", Tag: "input", InputType: "number"}, Key: "4"},
			{Seq: 11, Timestamp: baseTime.Add(10 * time.Second), Source: SourceBrowser, Kind: EventKeydown, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "qty", Role: "spinbutton", AccessibleName: "Quantity", Tag: "input", InputType: "number"}, Key: "9"},
			{Seq: 12, Timestamp: baseTime.Add(11 * time.Second), Source: SourceBrowser, Kind: EventKeydown, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "qty", Role: "spinbutton", AccessibleName: "Quantity", Tag: "input", InputType: "number"}, Key: "Backspace"},
			{Seq: 13, Timestamp: baseTime.Add(12 * time.Second), Source: SourceBrowser, Kind: EventKeydown, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "qty", Role: "spinbutton", AccessibleName: "Quantity", Tag: "input", InputType: "number"}, Key: "2"},
			// Date, currency amount, and order ID fields.
			{Seq: 14, Timestamp: baseTime.Add(13 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "due-date", AccessibleName: "Due Date", Tag: "input"}, Value: "2026-12-31"},
			{Seq: 15, Timestamp: baseTime.Add(14 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "total-amount", AccessibleName: "Amount", Tag: "input"}, Value: "$199.50"},
			{Seq: 16, Timestamp: baseTime.Add(15 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "order-ref", AccessibleName: "Order ID", Tag: "input"}, Value: "ORD-88421"},
			// Password field and API-key-looking value + vault-protected value MUST become vault refs.
			{Seq: 17, Timestamp: baseTime.Add(16 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "acct-pass", AccessibleName: "Account Password", Tag: "input", InputType: "password"}, Value: "SuperSecretPass!123"},
			{Seq: 18, Timestamp: baseTime.Add(17 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "webhook-note", AccessibleName: "Webhook Header", Tag: "input"}, Value: "sk-live-abcdef1234567890"},
			{Seq: 19, Timestamp: baseTime.Add(18 * time.Second), Source: SourceBrowser, Kind: EventInput, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "extra-note", AccessibleName: "Extra Note", Tag: "input"}, Value: protectedSecret},
			// Submit + navigation change.
			{Seq: 20, Timestamp: baseTime.Add(19 * time.Second), Source: SourceBrowser, Kind: EventSubmit, URL: "https://billing.example.com/invoices/new", Selector: SelectorChain{TestID: "invoice-form", Tag: "form"}},
			{Seq: 21, Timestamp: baseTime.Add(20 * time.Second), Source: SourceBrowser, Kind: EventNavigate, URL: "https://billing.example.com/invoices/done", Title: "Invoice Created"},
		},
	}

	res, err := CompileAndSave(store, rec, CompileOptions{
		WorkflowID: "invoice-checkout",
		Name:       "Invoice Checkout",
		Now:        func() time.Time { return baseTime },
	})
	require.NoError(t, err)

	wf := res.Workflow
	require.Equal(t, "invoice-checkout", wf.ID)
	require.Equal(t, 1, wf.Version)
	require.Equal(t, SourceBrowser, wf.Source)

	// Verify noise removed and assertions inserted.
	var actions []string
	var assertKinds []string
	for _, st := range wf.Steps {
		actions = append(actions, st.Action)
		if st.Assert != nil {
			assertKinds = append(assertKinds, st.Assert.Kind)
		}
	}
	require.Contains(t, actions, "navigate")
	require.Contains(t, actions, "wait")
	require.Contains(t, actions, "assert")
	require.Contains(t, actions, "fill")
	require.Contains(t, actions, "vault_fill")
	require.Contains(t, actions, "submit")
	require.Contains(t, assertKinds, "url_contains")
	require.Contains(t, assertKinds, "title_contains")
	require.Contains(t, assertKinds, "element_visible")

	// Verify inferred parameters and types (quantity must be integer 42).
	paramMap := map[string]workflows.Parameter{}
	for _, p := range wf.Parameters {
		paramMap[p.Name] = p
	}
	require.Equal(t, "string", paramMap["customer_email"].Type)
	require.Equal(t, `"alice@example.com"`, string(paramMap["customer_email"].Default))
	require.Equal(t, "integer", paramMap["quantity"].Type)
	require.Equal(t, "42", string(paramMap["quantity"].Default))
	require.Equal(t, "string", paramMap["due_date"].Type)
	require.Equal(t, "string", paramMap["amount"].Type)
	require.Equal(t, "string", paramMap["order_id"].Type)

	// Verify 3 vault references created and zero raw secrets leaked to any file.
	require.Len(t, wf.VaultRefs, 3)
	for _, path := range []string{res.WorkflowAt, res.RecipeAt, res.SkillAt} {
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		text := string(data)
		require.NotContains(t, text, "SuperSecretPass!123")
		require.NotContains(t, text, "sk-live-abcdef1234567890")
		require.NotContains(t, text, protectedSecret)
	}

	// Verify workflows.Load can load the generated workflows.Recipe directly.
	loadedRecipes, err := workflows.Load(context.Background(), []string{res.RecipeAt})
	require.NoError(t, err)
	foundRecipe := false
	for _, r := range loadedRecipes {
		if r.ID == "invoice-checkout" {
			foundRecipe = true
		}
	}
	require.True(t, foundRecipe, "generated recipe must load via internal/workflows.Load")

	// Verify generated SKILL.md parses back via internal/skills.
	skillBytes, err := os.ReadFile(res.SkillAt)
	require.NoError(t, err)
	parsedSkill, err := skills.ParseContent(skillBytes)
	require.NoError(t, err)
	require.Equal(t, "invoice-checkout", parsedSkill.Name)
	require.True(t, parsedSkill.UserInvocable)
	require.Equal(t, "true", parsedSkill.Metadata["zero_llm_replay"])
	require.Contains(t, parsedSkill.Instructions, `"action": "replay"`)
}

type fakeBrowserDriver struct {
	url       string
	title     string
	dom       string
	shot      []byte
	clicks    []SelectorChain
	fills     map[string]string
	failOnID  string
	navs      []string
	submitted bool
}

func (f *fakeBrowserDriver) Navigate(_ context.Context, targetURL string) error {
	f.url = targetURL
	f.navs = append(f.navs, targetURL)
	return nil
}

func (f *fakeBrowserDriver) Click(_ context.Context, sel SelectorChain) error {
	if f.failOnID != "" && sel.TestID == f.failOnID {
		return errors.New("selector_not_found")
	}
	f.clicks = append(f.clicks, sel)
	return nil
}

func (f *fakeBrowserDriver) Fill(_ context.Context, sel SelectorChain, value string) error {
	if f.failOnID != "" && sel.TestID == f.failOnID {
		return errors.New("selector_not_found")
	}
	if f.fills == nil {
		f.fills = map[string]string{}
	}
	f.fills[sel.PrimaryLabel()] = value
	return nil
}

func (f *fakeBrowserDriver) Select(_ context.Context, sel SelectorChain, value string) error {
	return f.Fill(context.Background(), sel, value)
}

func (f *fakeBrowserDriver) Submit(_ context.Context, sel SelectorChain) error {
	if f.failOnID != "" && sel.TestID == f.failOnID {
		return errors.New("selector_not_found")
	}
	f.submitted = true
	return nil
}

func (f *fakeBrowserDriver) PressKey(_ context.Context, _ SelectorChain, _ string) error {
	return nil
}

func (f *fakeBrowserDriver) WaitVisible(_ context.Context, sel SelectorChain, _ time.Duration) error {
	if f.failOnID != "" && sel.TestID == f.failOnID {
		return errors.New("selector_not_visible")
	}
	return nil
}

func (f *fakeBrowserDriver) CurrentURL(_ context.Context) (string, error) {
	return f.url, nil
}

func (f *fakeBrowserDriver) CurrentTitle(_ context.Context) (string, error) {
	return f.title, nil
}

func (f *fakeBrowserDriver) Diagnostics(_ context.Context, includeScreenshot bool) BrowserDiagnostics {
	d := BrowserDiagnostics{
		URL:        f.url,
		Title:      f.title,
		DOMExcerpt: f.dom,
	}
	if includeScreenshot {
		d.Screenshot = f.shot
	}
	return d
}

type fakeVaultProvider struct {
	secrets map[string]string
	called  []string
}

func (v *fakeVaultProvider) FillSecret(_ context.Context, ref VaultRef, _ string, inject func(string) error) error {
	v.called = append(v.called, ref.CredentialID)
	sec, ok := v.secrets[ref.CredentialID]
	if !ok {
		return errors.New("vault item not found")
	}
	return inject(sec)
}

func TestReplayDeterministicZeroLLMTokens(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store, err := NewStore(root, "", "", "")
	require.NoError(t, err)

	rec := Recording{
		ID:     "rec-login",
		Source: SourceBrowser,
		Events: []RecordedEvent{
			{Seq: 1, Source: SourceBrowser, Kind: EventNavigate, URL: "https://app.example.com/login", Title: "Sign In"},
			{Seq: 2, Source: SourceBrowser, Kind: EventInput, URL: "https://app.example.com/login", Selector: SelectorChain{TestID: "email-input", AccessibleName: "Email", Tag: "input"}, Value: "alice@example.com"},
			{Seq: 3, Source: SourceBrowser, Kind: EventInput, URL: "https://app.example.com/login", Selector: SelectorChain{TestID: "pass-input", AccessibleName: "Password", Tag: "input", InputType: "password"}, Value: "raw-secret"},
			{Seq: 4, Source: SourceBrowser, Kind: EventClick, URL: "https://app.example.com/login", Selector: SelectorChain{TestID: "login-btn", Role: "button", AccessibleName: "Sign In", Tag: "button"}},
		},
	}

	compiled, err := CompileAndSave(store, rec, CompileOptions{WorkflowID: "app-login"})
	require.NoError(t, err)
	require.Len(t, compiled.Workflow.VaultRefs, 1)

	drv := &fakeBrowserDriver{title: "Sign In"}
	vp := &fakeVaultProvider{
		secrets: map[string]string{
			compiled.Workflow.VaultRefs[0].CredentialID: "vault-injected-pw",
		},
	}

	replayer := NewReplayer(store)
	report, err := replayer.Replay(context.Background(), "app-login", ReplayOptions{
		Params:  map[string]string{"email": "bob@example.com"},
		Browser: drv,
		Vault:   vp,
		Repair: RepairAgentFunc(func(_ context.Context, _ DriftContext) (RepairResult, error) {
			t.Fatal("repair agent must not be called during deterministic replay")
			return RepairResult{}, nil
		}),
	})
	require.NoError(t, err)
	require.True(t, report.Success)
	require.Equal(t, 0, report.LLMRepairCalls)
	require.Equal(t, 1, report.InitialVersion)
	require.Equal(t, 1, report.FinalVersion)
	require.Equal(t, "bob@example.com", drv.fills["Email"])
	require.Equal(t, "vault-injected-pw", drv.fills["Password"])
	require.Equal(t, []string{compiled.Workflow.VaultRefs[0].CredentialID}, vp.called)
}

func TestReplayDriftRepairedVersionBumpAndNextRunDeterministic(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store, err := NewStore(root, "", "", "")
	require.NoError(t, err)

	rec := Recording{
		ID:     "rec-drift",
		Source: SourceBrowser,
		Events: []RecordedEvent{
			{Seq: 1, Source: SourceBrowser, Kind: EventNavigate, URL: "https://app.example.com/form", Title: "Form"},
			{Seq: 2, Source: SourceBrowser, Kind: EventClick, URL: "https://app.example.com/form", Selector: SelectorChain{TestID: "submit-old", Role: "button", AccessibleName: "Submit", Tag: "button"}},
		},
	}
	_, err = CompileAndSave(store, rec, CompileOptions{WorkflowID: "drift-flow"})
	require.NoError(t, err)

	drv := &fakeBrowserDriver{
		title:    "Form",
		dom:      `<button data-testid="submit-new">Save Changes</button>`,
		shot:     []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a},
		failOnID: "submit-old",
	}

	var capturedDrifts []DriftContext
	replayer := NewReplayer(store)
	report, err := replayer.Replay(context.Background(), "drift-flow", ReplayOptions{
		SessionID: "drift-test-session",
		Browser:   drv,
		Repair: RepairAgentFunc(func(_ context.Context, drift DriftContext) (RepairResult, error) {
			capturedDrifts = append(capturedDrifts, drift)
			return RepairResult{
				Selector: &SelectorChain{
					TestID:         "submit-new",
					Role:           "button",
					AccessibleName: "Save Changes",
					Tag:            "button",
				},
				Reason: "Button data-testid renamed from submit-old to submit-new",
			}, nil
		}),
	})
	require.NoError(t, err)
	require.True(t, report.Success)
	require.GreaterOrEqual(t, report.LLMRepairCalls, 1)
	require.Equal(t, 1, report.InitialVersion)
	require.Equal(t, 2, report.FinalVersion)
	require.NotEmpty(t, report.DiffPath)

	// Verify DriftContext carried intent, screenshot, and DOM excerpt.
	require.NotEmpty(t, capturedDrifts)
	require.Contains(t, capturedDrifts[0].DOMExcerpt, "submit-new")
	require.NotEmpty(t, capturedDrifts[0].ScreenshotPath)
	require.NotEmpty(t, capturedDrifts[0].Intent)

	// Verify version diff and version snapshots persisted.
	diffBytes, err := os.ReadFile(report.DiffPath)
	require.NoError(t, err)
	var diff VersionDiff
	require.NoError(t, json.Unmarshal(diffBytes, &diff))
	require.Equal(t, 1, diff.FromVersion)
	require.Equal(t, 2, diff.ToVersion)
	require.NotEmpty(t, diff.Changes)

	v1Path, err := store.VersionSnapshotPath("drift-flow", 1)
	require.NoError(t, err)
	v2Path, err := store.VersionSnapshotPath("drift-flow", 2)
	require.NoError(t, err)
	require.FileExists(t, v1Path)
	require.FileExists(t, v2Path)

	// Second replay must be 100% deterministic with ZERO LLM repair calls.
	report2, err := replayer.Replay(context.Background(), "drift-flow", ReplayOptions{
		Browser: drv,
		Repair:  nil,
	})
	require.NoError(t, err)
	require.True(t, report2.Success)
	require.Equal(t, 0, report2.LLMRepairCalls)
	require.Equal(t, 2, report2.InitialVersion)
	require.Equal(t, 2, report2.FinalVersion)
}

func TestStorePathSafety(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	_, err := NewStore(root, "../escape", "", "")
	require.ErrorIs(t, err, ErrPathEscape)

	_, err = NewStore(root, "", filepath.Join(root, "abs"), "")
	require.ErrorIs(t, err, ErrPathEscape)

	store, err := NewStore(root, "", "", "")
	require.NoError(t, err)

	for _, bad := range []string{"", "../evil", "a/b", `a\b`, ".hidden", "has space", strings.Repeat("a", 65)} {
		_, err := store.RecordingPath(bad)
		require.ErrorIs(t, err, ErrInvalidID, "id=%q should fail", bad)
		_, err = store.WorkflowPath(bad)
		require.ErrorIs(t, err, ErrInvalidID, "id=%q should fail", bad)
	}

	// Symlink read rejection (skip if OS disallows unprivileged symlinks).
	if runtime.GOOS != "windows" {
		require.NoError(t, os.MkdirAll(store.RecordingsDir(), 0o755))
		target := filepath.Join(root, "outside.json")
		require.NoError(t, os.WriteFile(target, []byte(`{"id":"sym"}`), 0o644))
		link := filepath.Join(store.RecordingsDir(), "sym.json")
		if os.Symlink(target, link) == nil {
			_, err := store.LoadRecording("sym")
			require.Error(t, err)
			require.Contains(t, err.Error(), "symlink")
		}
	}
}

type fakeDesktopBackend struct {
	inspectResp string
	calls       []computer.AutomationRequest
}

func (b *fakeDesktopBackend) Automation(_ context.Context, req computer.AutomationRequest) (json.RawMessage, error) {
	b.calls = append(b.calls, req)
	if req.Action == "inspect" {
		return json.RawMessage(b.inspectResp), nil
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (b *fakeDesktopBackend) Origin() computer.Point {
	return computer.Point{}
}

func TestRecorderDesktopUIAAndRedaction(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store, err := NewStore(root, "", "", "")
	require.NoError(t, err)

	backend := &fakeDesktopBackend{
		inspectResp: `{"window_id":"win-1","focused_element":{"element_id":"el-1","name":"Master Password","role":"edit","automation_id":"PasswordBox","password":true,"value":"SecretDesktopPw"}}`,
	}

	rm := NewRecorderManager(store, nil)
	status, err := rm.Start(context.Background(), StartOptions{
		ID:             "desktop-rec",
		Source:         SourceDesktop,
		DesktopBackend: backend,
		WindowID:       "win-1",
		Application:    "KeePass",
	})
	require.NoError(t, err)
	require.True(t, status.Active)
	require.Equal(t, 1, status.EventCount)

	rec, path, err := rm.Stop(context.Background(), "desktop-rec")
	require.NoError(t, err)
	require.FileExists(t, path)
	require.Len(t, rec.Events, 1)
	require.True(t, rec.Events[0].Sensitive)
	require.NotEqual(t, "SecretDesktopPw", rec.Events[0].Value)
	require.Equal(t, "PasswordBox", rec.Events[0].Desktop.AutomationID)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "SecretDesktopPw")
}
