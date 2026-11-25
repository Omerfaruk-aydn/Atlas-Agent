package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/browser"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestNavigableURLOpensLocalFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	page := filepath.Join(dir, "index.html")
	require.NoError(t, os.WriteFile(page, []byte("<p>hi</p>"), 0o644))

	for _, raw := range []string{page, "file://" + filepath.ToSlash(page), "file:///" + strings.TrimPrefix(filepath.ToSlash(page), "/")} {
		got, err := navigableURL(raw, dir)
		require.NoError(t, err, raw)
		require.True(t, strings.HasPrefix(got, "file:///"), got)
		again, err := navigableURL(got, dir)
		require.NoError(t, err)
		require.Equal(t, got, again, "normalizing twice changes nothing")
	}

	got, err := navigableURL("https://example.com/a", dir)
	require.NoError(t, err)
	require.Equal(t, "https://example.com/a", got)

	_, err = navigableURL(filepath.Join(dir, "missing.html"), dir)
	require.ErrorContains(t, err, "not found")
	_, err = navigableURL(dir, dir)
	require.ErrorContains(t, err, "directory")
	_, err = navigableURL("index.html", dir)
	require.Error(t, err)
	_, err = navigableURL("ftp://example.com", dir)
	require.Error(t, err)

	other := t.TempDir()
	outside := filepath.Join(other, "secret.html")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o644))
	_, err = navigableURL(outside, dir)
	require.ErrorContains(t, err, "project folder")
	_, err = navigableURL(page, "")
	require.Error(t, err, "no project root opens nothing local")
}

func TestBashDescriptionIsOptional(t *testing.T) {
	t.Parallel()
	require.Equal(t, "go test ./...", defaultBashDescription(BashParams{Command: "go   test\n./..."}))
	require.Equal(t, "git status", defaultBashDescription(BashParams{Argv: []string{"git", "status"}}))
	long := defaultBashDescription(BashParams{Command: strings.Repeat("x", 100)})
	require.Len(t, []rune(long), 41)
}

func TestEvalTimeoutCoversADeliberateWait(t *testing.T) {
	t.Parallel()
	require.Equal(t, 10*time.Second, evalTimeout(BrowserParams{Script: "document.title"}))
	require.Equal(t, 15*time.Second, evalTimeout(BrowserParams{Script: "new Promise(r=>setTimeout(r,12000))"}))
	require.Equal(t, 30*time.Second, evalTimeout(BrowserParams{Script: "new Promise(r => setTimeout(() => r(1), 60000))"}))
	require.Equal(t, 10*time.Second, evalTimeout(BrowserParams{Script: "setTimeout(f, 500)"}))
	require.Equal(t, 2*time.Second, evalTimeout(BrowserParams{Script: "setTimeout(f, 12000)", Advanced: browser.Request{TimeoutMS: 2000}}))
}

func TestWaitForWithoutConditionIsNotRejected(t *testing.T) {
	t.Parallel()
	for _, advanced := range []browser.Request{{TimeoutMS: 8000}, {Selector: "#app", TimeoutMS: 100}} {
		response, err := runAdvancedBrowser(t.Context(), &fakeBrowserSession{}, "wait_for", BrowserParams{Advanced: advanced}, t.TempDir())
		require.NoError(t, err)
		require.NotContains(t, response.Content, "unsupported condition")
	}
}

func TestBuildingWindowsDoNotLoadTheDesktop(t *testing.T) {
	t.Parallel()
	got := IntentTools("Gece binaların pencereleri yansın; sayfayı tarayıcıda açıp doğrula.")
	require.NotContains(t, got, "computer")
	require.Contains(t, got, "browser")
	require.Contains(t, IntentTools("Not Defteri penceresini aç ve pencereyi kapat"), "computer")
	require.Contains(t, IntentTools("masaüstünde hesap makinesini aç"), "computer")
}

// A page script that threw was delivered: it must not count as an
// unobserved effect that blocks completion. One that did not parse never ran.
func TestEvalScriptExceptionIsDelivered(t *testing.T) {
	t.Parallel()
	threw := fantasy.NewTextErrorResponse(`eval failed: exception "Uncaught" (0:119): ReferenceError: world is not defined`)
	code, _ := browserErrorCode(threw.Content)
	require.Equal(t, "script_exception", code)
	require.Equal(t, "sent", dispatchState("eval", threw, code))

	syntax := fantasy.NewTextErrorResponse(`eval failed: exception "Uncaught SyntaxError: Unexpected token ')'"`)
	code, _ = browserErrorCode(syntax.Content)
	require.Equal(t, "script_syntax_error", code)
	require.Equal(t, "none", dispatchState("eval", syntax, code))
}
