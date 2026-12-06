package skillcompiler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/browser"
	"github.com/stretchr/testify/require"
)

const testFormHTML = `<!doctype html>
<html>
<head><title>Atlas Skill Compiler Test</title></head>
<body>
  <form id="order-form">
    <label for="email">Customer Email</label>
    <input id="email" name="email" type="email" data-testid="email-field" />

    <label for="qty">Quantity</label>
    <input id="qty" name="qty" type="number" data-testid="qty-field" />

    <label for="plan">Plan</label>
    <select id="plan" name="plan" data-testid="plan-select">
      <option value="starter">Starter</option>
      <option value="pro">Pro</option>
    </select>

    <label for="secret">API Password</label>
    <input id="secret" name="secret" type="password" data-testid="secret-field" />

    <button id="submit-btn" type="submit" data-testid="{{BTN_ID}}">{{BTN_TEXT}}</button>
  </form>
  <div id="result" data-testid="result"></div>
  <script>
    document.getElementById('order-form').addEventListener('submit', function(e) {
      e.preventDefault();
      var email = document.getElementById('email').value;
      var qty = document.getElementById('qty').value;
      var plan = document.getElementById('plan').value;
      var hasSecret = document.getElementById('secret').value.length > 0 ? 'yes' : 'no';
      document.getElementById('result').textContent = email + '|' + qty + '|' + plan + '|secret=' + hasSecret;
    });
  </script>
</body>
</html>`

func TestBrowserRecordCompileReplayAndDriftRepair(t *testing.T) {
	if testing.Short() {
		t.Skip("Real browser excluded in short mode")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/form", func(w http.ResponseWriter, r *http.Request) {
		btnID := "submit-order"
		btnText := "Place Order"
		if r.URL.Query().Get("drift") == "1" {
			btnID = "submit-order-v2"
			btnText = "Confirm Purchase"
		}
		html := strings.ReplaceAll(testFormHTML, "{{BTN_ID}}", btnID)
		html = strings.ReplaceAll(html, "{{BTN_TEXT}}", btnText)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	mgr := browser.GetManager(browser.Options{
		Headless:        true,
		UserDataDir:     t.TempDir(),
		OverlayDisabled: true,
		ActionTimeout:   15 * time.Second,
	})
	sess, err := mgr.Session("skill-compiler-live-" + t.Name())
	if err != nil {
		if os.Getenv("ATLAS_REQUIRE_BROWSER") != "" {
			t.Fatalf("ATLAS_REQUIRE_BROWSER is set but browser failed to start: %v", err)
		}
		t.Skipf("Headless browser unavailable: %v", err)
	}
	t.Cleanup(func() { mgr.Close("skill-compiler-live-" + t.Name()) })

	root := t.TempDir()
	store, err := NewStore(root, "", "", "")
	require.NoError(t, err)
	recorder := NewRecorderManager(store, nil)

	// 1. Navigate and start recording.
	require.NoError(t, sess.Navigate(srv.URL+"/form"))
	status, err := recorder.Start(context.Background(), StartOptions{
		ID:             "live-order-rec",
		Name:           "Live Order",
		Source:         SourceBrowser,
		BrowserSession: sess,
	})
	require.NoError(t, err)
	require.True(t, status.Active)

	// 2. Simulate user interactions on the live page.
	_, err = sess.Eval(`(function() {
		var set = function(id, val) {
			var el = document.getElementById(id);
			el.focus();
			el.value = val;
			el.dispatchEvent(new Event('input', {bubbles: true}));
			el.dispatchEvent(new Event('change', {bubbles: true}));
		};
		set('email', 'user@example.com');
		set('qty', '3');
		set('plan', 'pro');
		set('secret', 'LiveSuperSecret99');
		document.getElementById('submit-btn').click();
		return 'done';
	})()`)
	require.NoError(t, err)

	// 3. Stop recording and verify secret was NEVER captured raw.
	rec, recPath, err := recorder.Stop(context.Background(), "live-order-rec")
	require.NoError(t, err)
	require.NotEmpty(t, rec.Events)
	recBytes, err := os.ReadFile(recPath)
	require.NoError(t, err)
	require.NotContains(t, string(recBytes), "LiveSuperSecret99")

	// 4. Compile into deterministic workflow + recipe + SKILL.md.
	compiled, err := CompileAndSave(store, rec, CompileOptions{WorkflowID: "live-order"})
	require.NoError(t, err)
	require.Len(t, compiled.Workflow.VaultRefs, 1)

	// 5. Replay deterministically with new parameters (ZERO LLM tokens).
	drv := NewBrowserDriver(sess)
	vp := &fakeVaultProvider{
		secrets: map[string]string{
			compiled.Workflow.VaultRefs[0].CredentialID: "VaultInjectedSecret!",
		},
	}
	replayer := NewReplayer(store)
	report, err := replayer.Replay(context.Background(), "live-order", ReplayOptions{
		Params: map[string]string{
			"customer_email": "replayed@acme.test",
			"quantity":       "7",
			"plan":           "starter",
		},
		Browser: drv,
		Vault:   vp,
	})
	require.NoError(t, err)
	require.True(t, report.Success)
	require.Equal(t, 0, report.LLMRepairCalls)

	resultText, err := sess.Text("#result")
	require.NoError(t, err)
	require.Equal(t, "replayed@acme.test|7|starter|secret=yes", strings.TrimSpace(resultText))

	// 6. Simulate UI drift on the submit button (?drift=1) and repair via fake agent.
	wf, err := store.LoadWorkflow("live-order")
	require.NoError(t, err)
	// Point navigate step to ?drift=1 and clear CSS/ID fallback on click step so drift triggers cleanly.
	for i := range wf.Steps {
		if wf.Steps[i].Action == "navigate" {
			wf.Steps[i].URL = srv.URL + "/form?drift=1"
		}
		if wf.Steps[i].Action == "click" && wf.Steps[i].Selector.TestID == "submit-order" {
			wf.Steps[i].Selector = SelectorChain{
				TestID:         "submit-order",
				Role:           "button",
				AccessibleName: "Place Order",
				Tag:            "button",
			}
		}
	}
	_, err = store.SaveWorkflow(wf)
	require.NoError(t, err)

	driftReport, err := replayer.Replay(context.Background(), "live-order", ReplayOptions{
		SessionID: "browser-live-drift-session",
		Params: map[string]string{
			"customer_email": "healed@acme.test",
			"quantity":       "9",
			"plan":           "pro",
		},
		Browser: drv,
		Vault:   vp,
		Repair: RepairAgentFunc(func(_ context.Context, drift DriftContext) (RepairResult, error) {
			require.Contains(t, drift.DOMExcerpt, "submit-order-v2")
			require.NotEmpty(t, drift.ScreenshotPNG)
			return RepairResult{
				Selector: &SelectorChain{
					TestID:         "submit-order-v2",
					Role:           "button",
					AccessibleName: "Confirm Purchase",
					Tag:            "button",
				},
				Reason: "Updated submit button data-testid to submit-order-v2",
			}, nil
		}),
	})
	require.NoError(t, err)
	require.True(t, driftReport.Success)
	require.Equal(t, 1, driftReport.LLMRepairCalls)
	require.Equal(t, 2, driftReport.FinalVersion)

	resultText, err = sess.Text("#result")
	require.NoError(t, err)
	require.Equal(t, "healed@acme.test|9|pro|secret=yes", strings.TrimSpace(resultText))

	// 7. Re-run on drifted page with NO repair agent: must be deterministic again (0 LLM calls).
	recheckReport, err := replayer.Replay(context.Background(), "live-order", ReplayOptions{
		Params: map[string]string{
			"customer_email": "zero-llm@acme.test",
			"quantity":       "11",
			"plan":           "starter",
		},
		Browser: drv,
		Vault:   vp,
		Repair:  nil,
	})
	require.NoError(t, err)
	require.True(t, recheckReport.Success)
	require.Equal(t, 0, recheckReport.LLMRepairCalls)
	require.Equal(t, 2, recheckReport.FinalVersion)
}
