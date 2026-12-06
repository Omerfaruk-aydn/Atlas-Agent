package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
	"github.com/stretchr/testify/require"
)

func initProofToolRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "LANG=C")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
	}
	runGit("init")
	runGit("config", "user.name", "Atlas Test")
	runGit("config", "user.email", "atlas-test@example.com")
	runGit("config", "commit.gpgsign", "false")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644))
	runGit("add", ".")
	runGit("commit", "-m", "init")
	return dir
}

func callProofTool(t *testing.T, tool fantasy.AgentTool, params ProofToolParams) fantasy.ToolResponse {
	t.Helper()
	raw, err := json.Marshal(params)
	require.NoError(t, err)
	resp, err := tool.Run(context.Background(), fantasy.ToolCall{
		ID:    "call-1",
		Name:  ProofToolName,
		Input: string(raw),
	})
	require.NoError(t, err)
	return resp
}

func TestProofToolBuildShowVerify(t *testing.T) {
	t.Parallel()

	repo := initProofToolRepo(t)
	keyDir := filepath.Join(t.TempDir(), "proof-keys")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\n// Hello returns greeting.\nfunc Hello() string { return \"hi\" }\nfunc main() {}\n"), 0o644))

	tool := newProofToolWithDeps(proofToolDeps{
		workingDir: repo,
		keyDir:     keyDir,
		runner: func(_ context.Context, _, _ string) (int, string, error) {
			return 0, "ok\n", nil
		},
	})

	// Build certificate.
	buildResp := callProofTool(t, tool, ProofToolParams{
		Action:   "build",
		Commands: []string{"go test ./..."},
	})
	require.False(t, buildResp.IsError, buildResp.Content)
	require.Contains(t, buildResp.Content, "Wrote proof certificate to .atlas-proof.json")
	require.FileExists(t, filepath.Join(repo, proof.DefaultFile))

	// Show as markdown.
	showMD := callProofTool(t, tool, ProofToolParams{
		Action: "show",
		Format: "markdown",
	})
	require.False(t, showMD.IsError, showMD.Content)
	require.Contains(t, showMD.Content, "## Proof-Carrying Change Summary")

	// Show as JSON.
	showJSON := callProofTool(t, tool, ProofToolParams{
		Action: "show",
		Format: "json",
	})
	require.False(t, showJSON.IsError, showJSON.Content)
	require.True(t, json.Valid([]byte(showJSON.Content)))

	// Verify passes on untouched tree.
	verifyOK := callProofTool(t, tool, ProofToolParams{
		Action: "verify",
	})
	require.False(t, verifyOK.IsError, verifyOK.Content)
	require.Contains(t, verifyOK.Content, "Verdict:     PASS (exit 0)")

	// Edit a file after certifying -> verify reports STALE.
	require.NoError(t, os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nfunc Hello() string { return \"changed\" }\nfunc main() {}\n"), 0o644))
	verifyStale := callProofTool(t, tool, ProofToolParams{
		Action: "verify",
	})
	require.False(t, verifyStale.IsError, verifyStale.Content)
	require.Contains(t, verifyStale.Content, "Verdict:     STALE (exit 2)")

	// Invalid action returns an error response.
	bad := callProofTool(t, tool, ProofToolParams{Action: "unknown"})
	require.True(t, bad.IsError)
	require.Contains(t, strings.ToLower(bad.Content), "action must be one of")
}

func TestProofToolRefusesCertificatePathsOutsideTheRepository(t *testing.T) {
	t.Parallel()
	repo := initProofToolRepo(t)
	tool := newProofToolWithDeps(proofToolDeps{workingDir: repo, keyDir: filepath.Join(t.TempDir(), "keys")})
	for _, path := range []string{"../escape.json", filepath.Join(t.TempDir(), "abs.json"), ".git/hooks/pre-commit"} {
		resp := callProofTool(t, tool, ProofToolParams{Action: "build", Path: path, Unsigned: true})
		require.True(t, resp.IsError, path)
		require.Contains(t, resp.Content, "certificate path")
	}
}

func TestBuildProofCertificateWritesOnlyForAChange(t *testing.T) {
	t.Parallel()
	repo := initProofToolRepo(t)
	opts := proof.Options{
		Root:   repo,
		Runner: func(context.Context, string, string) (int, string, error) { return 0, "ok\n", nil },
	}
	certPath := proof.CertificatePath(repo, "")

	buildProofCertificate(context.Background(), opts)
	require.NoFileExists(t, certPath, "an unchanged tree gets no certificate")

	require.NoError(t, os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nfunc main() { println(1) }\n"), 0o644))
	buildProofCertificate(context.Background(), opts)
	loaded, err := proof.Load(certPath)
	require.NoError(t, err)
	require.NotEmpty(t, loaded.Certificate.Subject.Files)

	before, err := os.Stat(certPath)
	require.NoError(t, err)
	buildProofCertificate(context.Background(), opts)
	after, err := os.Stat(certPath)
	require.NoError(t, err)
	require.Equal(t, before.ModTime(), after.ModTime(), "a certificate that already covers the tree is kept")
}
