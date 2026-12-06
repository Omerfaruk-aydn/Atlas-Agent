package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/runoutput"
	"github.com/stretchr/testify/require"
)

func initCLIProofRepo(t *testing.T) string {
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
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.go"), []byte("package app\n\nfunc One() int { return 1 }\n"), 0o644))
	runGit("add", ".")
	runGit("commit", "-m", "init")
	return dir
}

func requireExitCode(t *testing.T, err error, want int) {
	t.Helper()
	if want == 0 {
		require.NoError(t, err)
		return
	}
	require.Error(t, err)
	var exitErr *runoutput.ExitError
	require.True(t, errors.As(err, &exitErr), "expected *runoutput.ExitError, got %T (%v)", err, err)
	require.Equal(t, want, exitErr.Code)
}

func TestProofCLICommandsAndExitCodes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initCLIProofRepo(t)
	keyDir := filepath.Join(t.TempDir(), "keys")

	// Key before init -> ExitUsage.
	var keyBuf bytes.Buffer
	err := executeProofKey(&keyBuf, keyDir, false, false)
	requireExitCode(t, err, proof.ExitUsage)

	// Key with --init --pem -> succeeds and prints fingerprint + PEM.
	keyBuf.Reset()
	err = executeProofKey(&keyBuf, keyDir, true, true)
	require.NoError(t, err)
	require.Contains(t, keyBuf.String(), "Fingerprint:")
	require.Contains(t, keyBuf.String(), "BEGIN PUBLIC KEY")

	// Change a file and build certificate.
	require.NoError(t, os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc One() int { return 1 }\nfunc Two() int { return 2 }\n"), 0o644))
	var buildBuf bytes.Buffer
	err = executeProofBuild(ctx, &buildBuf, proof.Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner: func(_ context.Context, _, _ string) (int, string, error) {
			return 0, "ok\n", nil
		},
	}, false, keyDir, false, false)
	require.NoError(t, err)
	certPath := proof.CertificatePath(repo, "")
	require.FileExists(t, certPath)

	// Show markdown.
	var showBuf bytes.Buffer
	err = executeProofShow(&showBuf, certPath, false, true)
	require.NoError(t, err)
	require.Contains(t, showBuf.String(), "## Proof-Carrying Change Summary")

	// Verify -> ExitPass (0).
	var verifyBuf bytes.Buffer
	err = executeProofVerify(ctx, &verifyBuf, proof.VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	}, false, false)
	requireExitCode(t, err, proof.ExitPass)

	// Missing certificate -> ExitUsage (4).
	verifyBuf.Reset()
	err = executeProofVerify(ctx, &verifyBuf, proof.VerifyOptions{
		Root:            repo,
		CertificatePath: filepath.Join(repo, "does-not-exist.json"),
	}, false, false)
	requireExitCode(t, err, proof.ExitUsage)

	// Edit a file -> ExitStale (2).
	require.NoError(t, os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc One() int { return 10 }\nfunc Two() int { return 2 }\n"), 0o644))
	verifyBuf.Reset()
	err = executeProofVerify(ctx, &verifyBuf, proof.VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	}, false, false)
	requireExitCode(t, err, proof.ExitStale)

	// Restore file and tamper with certificate -> ExitInvalidSig (3).
	require.NoError(t, os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc One() int { return 1 }\nfunc Two() int { return 2 }\n"), 0o644))
	raw, err := os.ReadFile(certPath)
	require.NoError(t, err)
	tampered := strings.Replace(string(raw), "exits 0 on the certified tree", "exits 0 tampered", 1)
	require.NoError(t, os.WriteFile(certPath, []byte(tampered), 0o644))
	verifyBuf.Reset()
	err = executeProofVerify(ctx, &verifyBuf, proof.VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	}, false, false)
	requireExitCode(t, err, proof.ExitInvalidSig)

	// Build with a failing command -> ExitFail (1).
	buildBuf.Reset()
	err = executeProofBuild(ctx, &buildBuf, proof.Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner: func(_ context.Context, _, _ string) (int, string, error) {
			return 1, "FAIL\n", nil
		},
	}, false, keyDir, false, false)
	require.NoError(t, err)
	verifyBuf.Reset()
	err = executeProofVerify(ctx, &verifyBuf, proof.VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	}, false, false)
	requireExitCode(t, err, proof.ExitFail)
}

func TestProofFlagErrorsAreUsageErrors(t *testing.T) {
	t.Parallel()
	fn := proofVerifyCmd.FlagErrorFunc()
	requireExitCode(t, fn(proofVerifyCmd, errors.New("unknown flag: --bogus")), proof.ExitUsage)
}
