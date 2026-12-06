package proof

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/invariantforge"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/securityaudit"
	"github.com/stretchr/testify/require"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init")
	gitRun(t, dir, "config", "user.name", "Atlas Test")
	gitRun(t, dir, "config", "user.email", "atlas-test@example.com")
	gitRun(t, dir, "config", "commit.gpgsign", "false")

	writeRepoFile(t, dir, "go.mod", "module example.com/demo\n\ngo 1.24\n")
	writeRepoFile(t, dir, "calc.go", "package demo\n\n// Add returns a + b.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-m", "initial commit")
	return dir
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"LC_ALL=C",
		"LANG=C",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
	return strings.TrimSpace(string(out))
}

func writeRepoFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
}

func fakeRunner(exit int, output string) Runner {
	return func(_ context.Context, _, _ string) (int, string, error) {
		return exit, output, nil
	}
}

func TestBuildAndVerifyRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)
	fp := Fingerprint(key.Public().(ed25519.PublicKey))

	// Make a working-tree change: add an exported function and a test file.
	writeRepoFile(t, repo, "calc.go", "package demo\n\n// Add returns a + b.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n\n// Sub returns a - b.\nfunc Sub(a, b int) int {\n\treturn a - b\n}\n")
	writeRepoFile(t, repo, "calc_test.go", "package demo\n\nimport \"testing\"\n\nfunc TestSub(t *testing.T) {\n\tif Sub(5, 2) != 3 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n")

	fixedTime := time.Date(2026, 6, 1, 10, 30, 0, 0, time.UTC)
	cert, err := Build(ctx, Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Trace: []TraceInput{{
			ID:          "req-sub",
			Description: "Add Sub function",
			Files:       []string{"calc.go", "calc_test.go"},
			Tests:       []string{"go test ./..."},
		}},
		Runner: fakeRunner(0, "ok example.com/demo 0.01s\n"),
		Key:    key,
		Now:    func() time.Time { return fixedTime },
	})
	require.NoError(t, err)
	require.Equal(t, Schema, cert.Schema)
	require.Equal(t, SchemaVersion, cert.Version)
	require.Equal(t, fixedTime, cert.CreatedAt)
	require.NotEmpty(t, cert.Subject.Tree)
	require.NotEmpty(t, cert.Subject.Base)
	require.Len(t, cert.Subject.Files, 2)
	for _, f := range cert.Subject.Files {
		require.NotEmpty(t, f.Blob)
	}

	// Claims should include test:1, requirement:req-sub, api-diff, secret-scan.
	_, hasTest := cert.Claim("test:1")
	require.True(t, hasTest)
	_, hasReq := cert.Claim("requirement:req-sub")
	require.True(t, hasReq)
	apiClaim, hasAPI := cert.Claim("api-diff")
	require.True(t, hasAPI)
	require.Equal(t, ResultPass, apiClaim.Result)
	_, hasSecrets := cert.Claim("secret-scan")
	require.True(t, hasSecrets)
	require.Equal(t, 0, cert.Summary.Fail)

	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))

	// Offline verify with pinned trusted key.
	rep, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
		Trusted:         []string{fp},
	})
	require.NoError(t, err)
	require.Equal(t, StatusPass, rep.Verdict)
	require.Equal(t, ExitPass, rep.ExitCode)
	require.Equal(t, SignatureValid, rep.Signature.Status)
	require.True(t, rep.Signature.Trusted)
	require.True(t, rep.Tree.Bound)
	require.True(t, rep.Tree.FilesMatch)
	require.Equal(t, 0, rep.Fail)
	require.Equal(t, 0, rep.Stale)
	require.Equal(t, len(cert.Claims), rep.Pass)
}

func TestVerifyDetectsFileEditAsStale(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)

	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b }\nfunc Mul(a, b int) int { return a * b }\n")
	cert, err := Build(ctx, Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner:   fakeRunner(0, "ok\n"),
		Key:      key,
	})
	require.NoError(t, err)
	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))

	// Edit a file after certifying.
	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b + 1 }\nfunc Mul(a, b int) int { return a * b }\n")

	rep, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	})
	require.NoError(t, err)
	require.Equal(t, StatusStale, rep.Verdict)
	require.Equal(t, ExitStale, rep.ExitCode)
	require.False(t, rep.Tree.Bound)
	require.Greater(t, rep.Stale, 0)
	require.NotEmpty(t, rep.Tree.Drift)
	require.Equal(t, "calc.go", rep.Tree.Drift[0].Path)
}

func TestVerifyDetectsTamperedClaimAsInvalidSig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)

	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b }\n// Comment.\n")
	cert, err := Build(ctx, Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner:   fakeRunner(0, "ok\n"),
		Key:      key,
	})
	require.NoError(t, err)
	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))

	// Tamper with the claim statement in .atlas-proof.json.
	raw, err := os.ReadFile(certPath)
	require.NoError(t, err)
	tampered := strings.Replace(string(raw), "exits 0 on the certified tree", "exits 0 (tampered)", 1)
	require.NotEqual(t, string(raw), tampered)
	require.NoError(t, os.WriteFile(certPath, []byte(tampered), 0o644))

	rep, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	})
	require.NoError(t, err)
	require.Equal(t, StatusFail, rep.Verdict)
	require.Equal(t, ExitInvalidSig, rep.ExitCode)
	require.Equal(t, SignatureInvalid, rep.Signature.Status)
}

func TestVerifyFailedTestClaim(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)

	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a - b }\n")
	cert, err := Build(ctx, Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner:   fakeRunner(1, "FAIL example.com/demo\n"),
		Key:      key,
	})
	require.NoError(t, err)
	require.Equal(t, 1, cert.Summary.Fail)

	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))

	rep, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	})
	require.NoError(t, err)
	require.Equal(t, StatusFail, rep.Verdict)
	require.Equal(t, ExitFail, rep.ExitCode)
	require.Equal(t, 1, rep.Fail)
}

func TestVerifyRerunWithFakeRunner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)
	fp := Fingerprint(key.Public().(ed25519.PublicKey))

	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b }\nfunc Id(x int) int { return x }\n")
	cert, err := Build(ctx, Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner:   fakeRunner(0, "PASS\n"),
		Key:      key,
	})
	require.NoError(t, err)
	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))

	// Re-run without --trust or --rerun-untrusted is refused.
	refused, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
		Rerun:           true,
		Runner:          fakeRunner(0, "PASS\n"),
	})
	require.NoError(t, err)
	require.Equal(t, StatusFail, refused.Verdict)
	require.Equal(t, ExitFail, refused.ExitCode)
	require.NotEmpty(t, refused.Problems)

	// Re-run with pinned trusted key and matching fake runner passes.
	ranCount := 0
	passRep, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
		Trusted:         []string{fp},
		Rerun:           true,
		Runner: func(_ context.Context, _, cmd string) (int, string, error) {
			ranCount++
			require.Equal(t, "go test ./...", cmd)
			return 0, "PASS\n", nil
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, ranCount)
	require.Equal(t, StatusPass, passRep.Verdict)
	require.Equal(t, ExitPass, passRep.ExitCode)
	var sawReran bool
	for _, cl := range passRep.Claims {
		if cl.ID == "test:1" {
			sawReran = cl.Reran
		}
	}
	require.True(t, sawReran)

	// Re-run with differing exit code fails.
	failRep, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
		Trusted:         []string{fp},
		Rerun:           true,
		Runner:          fakeRunner(1, "FAIL\n"),
	})
	require.NoError(t, err)
	require.Equal(t, StatusFail, failRep.Verdict)
	require.Equal(t, ExitFail, failRep.ExitCode)
	require.Equal(t, 1, failRep.Fail)
}

func TestBuildCollectsSecurityAndInvariantReports(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)

	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b }\n// Updated.\n")

	// Write a clean security audit report under .atlas/security/report.json.
	secReport := securityaudit.Report{
		Scope:       "demo",
		GeneratedAt: time.Now().UTC().Add(time.Minute),
		Findings: []securityaudit.Finding{{
			ID:       "SEC-1",
			Title:    "Fixed issue",
			Severity: securityaudit.SeverityMedium,
			CWE:      "CWE-20",
			File:     "calc.go",
			Line:     3,
			Status:   securityaudit.StatusFixed,
		}},
	}
	secBytes, err := json.MarshalIndent(secReport, "", "  ")
	require.NoError(t, err)
	writeRepoFile(t, repo, ".atlas/security/report.json", string(secBytes))

	// Write an invariant forge report under .atlas/invariants/20260601-103000-ab12/report.json.
	const runID = "20260601-103000-ab12"
	invReport := invariantforge.Report{
		SchemaVersion: 1,
		ID:            runID,
		Status:        "validated",
		StartedAt:     time.Now().UTC().Add(time.Minute),
		DurationMS:    120,
		Functions: []invariantforge.FunctionResult{{
			Function:     "Add",
			File:         "calc.go",
			MutantsTotal: 4,
			KilledBefore: 2,
			KilledAfter:  4,
		}},
		Summary: invariantforge.Summary{
			Functions:    1,
			Invariants:   2,
			TestsAdded:   1,
			MutantsTotal: 4,
			KilledBefore: 2,
			KilledAfter:  4,
		},
	}
	invBytes, err := json.MarshalIndent(invReport, "", "  ")
	require.NoError(t, err)
	writeRepoFile(t, repo, ".atlas/invariants/"+runID+"/report.json", string(invBytes))

	cert, err := Build(ctx, Options{
		Root:   repo,
		Runner: fakeRunner(0, "ok\n"),
		Key:    key,
	})
	require.NoError(t, err)

	secClaim, ok := cert.Claim("security-audit")
	require.True(t, ok)
	require.Equal(t, ResultPass, secClaim.Result)

	invClaim, ok := cert.Claim("invariants:" + runID)
	require.True(t, ok)
	require.Equal(t, ResultPass, invClaim.Result)

	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))
	rep, err := Verify(ctx, VerifyOptions{Root: repo, CertificatePath: certPath})
	require.NoError(t, err)
	require.Equal(t, StatusPass, rep.Verdict)
}

func TestRenderSummaryMarkdownAndFormatters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)

	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b }\nfunc Neg(a int) int { return -a }\n")
	cert, err := Build(ctx, Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner:   fakeRunner(0, "ok\n"),
		Key:      key,
	})
	require.NoError(t, err)
	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))
	rep, err := Verify(ctx, VerifyOptions{Root: repo, CertificatePath: certPath})
	require.NoError(t, err)

	md := RenderSummaryMarkdown(cert, rep)
	require.Contains(t, md, "## Proof-Carrying Change Summary")
	require.Contains(t, md, "`PASS`")
	require.Contains(t, md, "`test:1`")
	require.Contains(t, md, "`api-diff`")
	require.Contains(t, md, "atlas-agent proof verify")

	text := FormatCertificate(cert)
	require.Contains(t, text, "Certificate: atlas-proof v1")
	require.Contains(t, text, "test:1")

	repText := FormatVerifyReport(rep)
	require.Contains(t, repText, "Verdict:     PASS (exit 0)")
	require.Contains(t, repText, "BOUND")
}

func TestVerifyUnrelatedNewFileMakesDerivedClaimsStaleNotFailed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)

	writeRepoFile(t, repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b }\nfunc Mul(a, b int) int { return a * b }\n")
	cert, err := Build(ctx, Options{Root: repo, Commands: []string{"go test ./..."}, Runner: fakeRunner(0, "ok\n"), Key: key})
	require.NoError(t, err)
	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))

	// A new file the certificate does not know changes the recomputed
	// changed-file set, and with it the derived claims.
	writeRepoFile(t, repo, "extra.txt", "more\n")

	rep, err := Verify(ctx, VerifyOptions{Root: repo, CertificatePath: certPath})
	require.NoError(t, err)
	require.Zero(t, rep.Fail, "a drifted tree must not turn derived claims into failures: %+v", rep.Claims)
	require.Equal(t, StatusStale, rep.Verdict)
	require.Equal(t, ExitStale, rep.ExitCode)
}

func TestLoadOrCreateKeyIsStableAndPrivate(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "keys")
	first, created, err := LoadOrCreateKey(dir)
	require.NoError(t, err)
	require.True(t, created)
	second, created, err := LoadOrCreateKey(dir)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, first, second)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, PrivateKeyFile))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestWorkingTreeWithGitignoredExcludedPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)

	// Commit a .gitignore that ignores both excluded proof paths and an
	// unrelated ignored pattern.
	writeRepoFile(t, repo, ".gitignore", ".atlas/\n.atlas-proof.json\n*.tmp\n")
	gitRun(t, repo, "add", ".gitignore")
	gitRun(t, repo, "commit", "-m", "add gitignore")

	// Create ignored excluded files, ignored non-excluded files, a modified
	// tracked file, and a new untracked non-ignored file.
	writeRepoFile(t, repo, ".atlas/state.json", `{"ok":true}`)
	writeRepoFile(t, repo, ".atlas-proof.json", `{"stale":true}`)
	writeRepoFile(t, repo, "scratch.tmp", "ignored content\n")
	writeRepoFile(t, repo, "calc.go", "package demo\n\n// Add returns a + b.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n\n// Clamp bounds x.\nfunc Clamp(x, lo, hi int) int {\n\tif x < lo {\n\t\treturn lo\n\t}\n\tif x > hi {\n\t\treturn hi\n\t}\n\treturn x\n}\n")
	writeRepoFile(t, repo, "untracked.go", "package demo\n\n// Extra is untracked.\nfunc Extra() int { return 1 }\n")

	indexBefore, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	require.NoError(t, err)

	cert, err := Build(ctx, Options{
		Root:     repo,
		Commands: []string{"go test ./..."},
		Runner:   fakeRunner(0, "ok\n"),
		Key:      key,
	})
	require.NoError(t, err)

	// Real git index must remain untouched.
	indexAfter, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	require.NoError(t, err)
	require.Equal(t, indexBefore, indexAfter)

	var paths []string
	for _, f := range cert.Subject.Files {
		paths = append(paths, f.Path)
	}
	require.ElementsMatch(t, []string{"calc.go", "untracked.go"}, paths)

	certPath := CertificatePath(repo, "")
	require.NoError(t, Write(certPath, cert))

	// Modifying ignored/excluded files must not drift the tree.
	writeRepoFile(t, repo, ".atlas/state.json", `{"ok":false,"more":123}`)
	writeRepoFile(t, repo, "scratch.tmp", "different ignored content\n")

	rep, err := Verify(ctx, VerifyOptions{
		Root:            repo,
		CertificatePath: certPath,
	})
	require.NoError(t, err)
	require.Equal(t, StatusPass, rep.Verdict)
	require.Equal(t, ExitPass, rep.ExitCode)
	require.True(t, rep.Tree.Bound)
}
