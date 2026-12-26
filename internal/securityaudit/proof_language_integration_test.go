package securityaudit

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestVerifyPythonProofWithRealToolchain drives the real Python interpreter
// (or Windows py launcher) against a throwaway project when one is present.
func TestVerifyPythonProofWithRealToolchain(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("runs a real Python process")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		if _, pyErr := exec.LookPath("python"); pyErr != nil {
			if _, winErr := exec.LookPath("py"); winErr != nil {
				t.Skip("no Python interpreter on PATH")
			}
		}
	}
	root := t.TempDir()
	writeRootFile(t, root, "app/lib.py", "def join(base, rel):\n    return base + rel\n")
	writeRootFile(t, root, "app/securityproof_V1_test.py", `import lib

def test_securityproof_V1():
    got = lib.join("/base", "/../etc/passwd")
    if got.endswith("/etc/passwd"):
        assert False, "[V1] traversal escaped the base directory: %s" % got
`)
	f := Finding{
		ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
		Proof: &Proof{File: "app/securityproof_V1_test.py", Test: "test_securityproof_V1"},
	}
	Verifier{Root: root}.Verify(t.Context(), &f)
	require.Equal(t, StatusConfirmed, f.Status, f.Reason)
	require.Equal(t, "python", f.Proof.Language)
	require.Contains(t, f.Evidence, "[V1] traversal escaped")
}

// TestVerifyNodeProofWithRealToolchain drives Node's built-in test runner
// against a throwaway project when Node is installed.
func TestVerifyNodeProofWithRealToolchain(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("runs a real Node process")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	root := t.TempDir()
	writeRootFile(t, root, "app/lib.mjs", "export function join(base, rel) { return base + rel; }\n")
	writeRootFile(t, root, "app/securityproof_V1.test.mjs", `import test from 'node:test';
import assert from 'node:assert';
import { join } from './lib.mjs';

test('V1 traversal', () => {
  const got = join('/base', '/../etc/passwd');
  assert.ok(!got.endsWith('/etc/passwd'), '[V1] traversal escaped the base directory: ' + got);
});
`)
	f := Finding{
		ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
		Proof: &Proof{File: "app/securityproof_V1.test.mjs", Test: "V1 traversal"},
	}
	Verifier{Root: root}.Verify(t.Context(), &f)
	require.Equal(t, StatusConfirmed, f.Status, f.Reason)
	require.Equal(t, "javascript", f.Proof.Language)
	require.Contains(t, f.Evidence, "[V1] traversal escaped")
}

// TestVerifyPythonProofPassesAfterFixWithRealToolchain checks a corrected
// implementation makes the same proof pass and stay unconfirmed.
func TestVerifyPythonProofPassesAfterFixWithRealToolchain(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("runs a real Python process")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		if _, pyErr := exec.LookPath("python"); pyErr != nil {
			if _, winErr := exec.LookPath("py"); winErr != nil {
				t.Skip("no Python interpreter on PATH")
			}
		}
	}
	root := t.TempDir()
	writeRootFile(t, root, "app/lib.py", "def join(base, rel):\n    return base\n")
	writeRootFile(t, root, "app/securityproof_V1_test.py", `import lib

def test_securityproof_V1():
    got = lib.join("/base", "/../etc/passwd")
    if ".." in got:
        assert False, "[V1] traversal escaped the base directory: %s" % got
`)
	f := Finding{
		ID: "V1", Title: "Path traversal", CWE: "CWE-22", Severity: SeverityHigh,
		Proof: &Proof{File: "app/securityproof_V1_test.py", Test: "test_securityproof_V1"},
	}
	Verifier{Root: root}.Verify(t.Context(), &f)
	require.Equal(t, StatusUnconfirmed, f.Status)
	require.Contains(t, f.Reason, "passes")
}
