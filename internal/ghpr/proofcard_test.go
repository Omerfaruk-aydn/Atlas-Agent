package ghpr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
)

func proofRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}
	run("init")
	run("config", "user.name", "Atlas Test")
	run("config", "user.email", "atlas-test@example.com")
	run("config", "commit.gpgsign", "false")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644))
	run("add", ".")
	run("commit", "-m", "init")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644))
	return dir
}

func TestAppendProofCardAddsTheCard(t *testing.T) {
	t.Parallel()
	dir := proofRepo(t)
	cert, err := proof.Build(context.Background(), proof.Options{Root: dir, SkipAPIDiff: true, SkipSecretScan: true})
	require.NoError(t, err)
	require.NoError(t, proof.Write(proof.CertificatePath(dir, ""), cert))

	body := AppendProofCard(context.Background(), dir, "Fixes A.\n")
	require.Contains(t, body, "Fixes A.")
	require.Contains(t, body, "## Proof-Carrying Change Summary")
	require.Equal(t, body, AppendProofCard(context.Background(), dir, body), "the card is added once")
}

func TestAppendProofCardSkipsWithoutAUsableCertificate(t *testing.T) {
	t.Parallel()
	dir := proofRepo(t)
	require.Equal(t, "body", AppendProofCard(context.Background(), dir, "body"), "no certificate")

	require.NoError(t, os.WriteFile(proof.CertificatePath(dir, ""), []byte("{not json"), 0o644))
	require.Equal(t, "body", AppendProofCard(context.Background(), dir, "body"), "unreadable certificate")

	require.Equal(t, "body", AppendProofCard(context.Background(), t.TempDir(), "body"), "not a repository")
	require.Equal(t, "body", AppendProofCard(context.Background(), "", "body"), "no directory")
}
