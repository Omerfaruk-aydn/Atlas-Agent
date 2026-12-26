package securityaudit

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHTMLCSSUseBrowserOrDOMProofs(t *testing.T) {
	t.Parallel()
	htmlLang, ok := DetectProofLanguage("web/index.html")
	require.True(t, ok)
	require.Equal(t, ProofLangHTML, htmlLang)
	require.ErrorContains(t, validateProofIdentity(ProofLangHTML, "web/index.html", "V1 traversal"), "browser or DOM test")

	cssLang, ok := DetectProofLanguage("web/styles.css")
	require.True(t, ok)
	require.Equal(t, ProofLangCSS, cssLang)
	require.ErrorContains(t, validateProofIdentity(ProofLangCSS, "web/styles.css", "V1 traversal"), "browser or DOM test")

	require.True(t, jsTestFileName("securityproof_v1.cy.ts"))
	require.NoError(t, validateProofIdentity(ProofLangTypeScript, "test/securityproof_v1.cy.ts", "V1 traversal"))
	require.NoError(t, validateProofIdentity(ProofLangTypeScript, "test/securityproof_v1.spec.ts", "V1 traversal"))
	require.Contains(t, SupportedProofLanguages(), "HTML/CSS")

	f := Finding{
		ID: "V1", Title: "DOM XSS", CWE: "CWE-79", Severity: SeverityHigh,
		Proof: &Proof{File: "web/index.html", Test: "V1 traversal"},
	}
	Verifier{Root: t.TempDir()}.Verify(t.Context(), &f)
	require.Equal(t, StatusUnconfirmed, f.Status)
	require.Contains(t, f.Reason, "browser or DOM test")
}

func TestPlaywrightProofCommands(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	abs := writeRootFile(t, root, "tests/securityproof_v1.spec.ts", `import { test, expect } from '@playwright/test';
test('V1 traversal', async ({ page }) => {
  await page.goto('fixture.html');
  if ((await page.locator('#out').innerText()) === '/etc/passwd') {
    throw new Error('[V1] traversal');
  }
});
`)
	content := `import { test, expect } from '@playwright/test';
test('V1 traversal', async ({ page }) => {
  await page.goto('fixture.html');
  if ((await page.locator('#out').innerText()) === '/etc/passwd') {
    throw new Error('[V1] traversal');
  }
});
`
	require.NoError(t, checkLanguageProofStatic(ProofLangTypeScript, content, "V1 traversal"))
	require.ErrorContains(t, checkLanguageProofStatic(ProofLangTypeScript, `import { test } from '@playwright/test';
test('V1 traversal', async ({ page }) => {
  throw new Error('[V1] always');
});
`, "V1 traversal"), "unconditionally")

	_, err := buildProofCommands(ProofLangTypeScript, root, abs, "V1 traversal")
	require.ErrorContains(t, err, "Playwright")
	writeRootFile(t, root, "node_modules/@playwright/test/cli.js", "// fake cli\n")
	specs, err := buildProofCommands(ProofLangTypeScript, root, abs, "V1 traversal")
	require.NoError(t, err)
	require.Len(t, specs, 1)
	require.Equal(t, "node", specs[0].Path)
	require.Contains(t, specs[0].Args[0], "@playwright")
	require.Contains(t, specs[0].Args, "test")
	require.Contains(t, specs[0].Args, "tests/securityproof_v1.spec.ts")
	require.Contains(t, specs[0].Args, "--grep")
	require.Contains(t, specs[0].Args, "V1 traversal")

	configRoot := t.TempDir()
	configAbs := writeRootFile(t, configRoot, "tests/securityproof_v1.spec.ts", `test('V1 traversal', async ({ page }) => {
  await page.goto('fixture.html');
});
`)
	writeRootFile(t, configRoot, "playwright.config.ts", "export default {};\n")
	writeRootFile(t, configRoot, "node_modules/@playwright/test/cli.js", "// fake cli\n")
	specs, err = buildProofCommands(ProofLangTypeScript, configRoot, configAbs, "V1 traversal")
	require.NoError(t, err)
	require.Contains(t, specs[0].Args, "--grep")
}

func TestCypressProofCommands(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	abs := writeRootFile(t, root, "cypress/e2e/securityproof_v1.cy.ts", `describe('paths', () => {
  it('V1 traversal', () => {
    cy.visit('/');
    if (bad()) {
      throw new Error('[V1] traversal');
    }
  });
});
`)
	require.NoError(t, checkLanguageProofStatic(ProofLangTypeScript, `describe('paths', () => {
  it('V1 traversal', () => {
    cy.visit('/');
    if (bad()) {
      throw new Error('[V1] traversal');
    }
  });
});
`, "V1 traversal"))
	_, err := buildProofCommands(ProofLangTypeScript, root, abs, "V1 traversal")
	require.ErrorContains(t, err, "Cypress")
	writeRootFile(t, root, "node_modules/cypress/bin/cypress", "// fake cli\n")
	specs, err := buildProofCommands(ProofLangTypeScript, root, abs, "V1 traversal")
	require.NoError(t, err)
	require.Len(t, specs, 1)
	require.Equal(t, "node", specs[0].Path)
	require.Contains(t, specs[0].Args, "run")
	require.Contains(t, specs[0].Args, "--spec")
	require.Contains(t, specs[0].Args, "cypress/e2e/securityproof_v1.cy.ts")
	require.Contains(t, specs[0].Args, "--config")
	require.Contains(t, specs[0].Args, "video=false")
}

func TestPlaywrightAndCypressMissingOutputIsMissing(t *testing.T) {
	t.Parallel()
	marker := "[V1]"
	o, _ := classifyProofResult(ProofLangTypeScript, CommandResult{ExitCode: 1, Output: "Error: No tests found"}, marker)
	require.Equal(t, outcomeMissing, o)
	o, _ = classifyProofResult(ProofLangTypeScript, CommandResult{ExitCode: 1, Output: "No spec files were found."}, marker)
	require.Equal(t, outcomeMissing, o)
}

func TestBuildThreatModelHTMLCSS(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRootFile(t, root, "web/index.html", `<!doctype html>
<html>
  <body>
    <form><input name="q" /></form>
    <div id="out"></div>
    <script>out.innerHTML = location.hash;</script>
    <a href="javascript:alert(1)">x</a>
  </body>
</html>
`)
	writeRootFile(t, root, "web/styles.css", `@import url("https://evil.example/x.css");
.x { background: url(javascript:alert(1)); }
`)
	writeRootFile(t, root, "web/app.test.html", `<div id="fixture"></div>`)

	model, err := BuildThreatModel(t.Context(), root, "")
	require.NoError(t, err)
	require.Equal(t, 2, model.Languages["html"])
	require.Equal(t, 1, model.Languages["css"])
	kinds := map[string]bool{}
	for _, sig := range model.Sinks {
		kinds[sig.Kind] = true
	}
	for _, sig := range model.EntryPoints {
		kinds[sig.Kind] = true
	}
	require.True(t, kinds["html-template"])
	require.True(t, kinds["dynamic-eval"])
	require.True(t, kinds["outbound-request"])
	require.True(t, kinds["client-input"])
}
