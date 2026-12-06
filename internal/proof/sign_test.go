package proof

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoadOrCreateKeyGenerationAndPermissions(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "proof-keys")
	key1, created1, err := LoadOrCreateKey(dir)
	require.NoError(t, err)
	require.True(t, created1)
	require.Len(t, key1, ed25519.PrivateKeySize)

	privPath := filepath.Join(dir, PrivateKeyFile)
	pubPath := filepath.Join(dir, PublicKeyFile)
	privInfo, err := os.Stat(privPath)
	require.NoError(t, err)
	_, err = os.Stat(pubPath)
	require.NoError(t, err)

	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0o600), privInfo.Mode().Perm())
		dirInfo, err := os.Stat(dir)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())
	}

	// Second call loads the exact same key without recreating it.
	key2, created2, err := LoadOrCreateKey(dir)
	require.NoError(t, err)
	require.False(t, created2)
	require.Equal(t, key1, key2)

	// Deleting the public key file regenerates it on LoadKey.
	require.NoError(t, os.Remove(pubPath))
	key3, err := LoadKey(dir)
	require.NoError(t, err)
	require.Equal(t, key1, key3)
	_, err = os.Stat(pubPath)
	require.NoError(t, err)

	pemStr, err := PublicKeyPEM(key1.Public().(ed25519.PublicKey))
	require.NoError(t, err)
	require.Contains(t, pemStr, "BEGIN PUBLIC KEY")
}

func TestSignVerifyAndTamperDetection(t *testing.T) {
	t.Parallel()

	key, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "keys"))
	require.NoError(t, err)
	fp := Fingerprint(key.Public().(ed25519.PublicKey))

	cert := &Certificate{
		Schema:    Schema,
		Version:   SchemaVersion,
		CreatedAt: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
		Generator: Generator{Name: "atlas-agent", Version: "test"},
		Subject: Subject{
			Tree:         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Base:         "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			ObjectFormat: "sha1",
			Exclude:      []string{AtlasDir, DefaultFile},
			Files:        []File{{Path: "main.go", Status: "modified", Blob: "cccccccccccccccccccccccccccccccccccccccc"}},
		},
		Claims: []Claim{{
			ID:        "test:1",
			Kind:      KindTest,
			Statement: "`go test ./...` exits 0",
			Result:    ResultPass,
			Evidence:  []Evidence{{Type: EvidenceCommand, Command: "go test ./..."}},
		}},
		Summary: Summary{Claims: 1, Pass: 1},
	}

	require.NoError(t, Sign(cert, key))
	require.False(t, cert.Unsigned())
	require.Equal(t, AlgorithmEd25519, cert.Signature.Algorithm)
	require.Equal(t, fp, cert.Signature.KeyFingerprint)

	raw, err := Marshal(cert)
	require.NoError(t, err)

	// Valid signature without pinned trust.
	check := CheckSignature(raw, cert.Signature, nil)
	require.Equal(t, SignatureValid, check.Status)
	require.True(t, check.DigestMatches)
	require.Equal(t, fp, check.Fingerprint)
	require.False(t, check.Pinned)
	require.False(t, check.Trusted)

	// Valid signature with pinned trusted key (case-insensitive / without prefix).
	hexOnly := strings.ToUpper(strings.TrimPrefix(fp, "sha256:"))
	check = CheckSignature(raw, cert.Signature, []string{hexOnly})
	require.Equal(t, SignatureValid, check.Status)
	require.True(t, check.Pinned)
	require.True(t, check.Trusted)

	// Valid signature with a different pinned key -> untrusted.
	otherKey, _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "other-keys"))
	require.NoError(t, err)
	otherFP := Fingerprint(otherKey.Public().(ed25519.PublicKey))
	check = CheckSignature(raw, cert.Signature, []string{otherFP})
	require.Equal(t, SignatureValid, check.Status)
	require.True(t, check.Pinned)
	require.False(t, check.Trusted)

	// Tampering with a claim invalidates the signature.
	tampered := strings.Replace(string(raw), `"exits 0"`, `"exits 1"`, 1)
	if tampered == string(raw) {
		tampered = strings.Replace(string(raw), "exits 0", "exits 1", 1)
	}
	require.NotEqual(t, string(raw), tampered)
	loaded, err := Parse([]byte(tampered))
	require.NoError(t, err)
	check = CheckSignature(loaded.Raw, loaded.Certificate.Signature, []string{fp})
	require.Equal(t, SignatureInvalid, check.Status)
	require.False(t, check.DigestMatches)
}

func TestUnsignedCertificate(t *testing.T) {
	t.Parallel()

	cert := &Certificate{
		Schema:    Schema,
		Version:   SchemaVersion,
		CreatedAt: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
		Generator: Generator{Name: "atlas-agent", Version: "test"},
		Subject: Subject{
			Tree:         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Base:         "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			ObjectFormat: "sha1",
			Exclude:      []string{AtlasDir, DefaultFile},
			Files:        []File{},
		},
		Claims:  []Claim{},
		Summary: Summary{},
	}

	require.NoError(t, Sign(cert, nil))
	require.True(t, cert.Unsigned())
	require.Equal(t, AlgorithmNone, cert.Signature.Algorithm)
	require.NotEmpty(t, cert.Signature.Digest)
	require.Empty(t, cert.Signature.Value)

	raw, err := Marshal(cert)
	require.NoError(t, err)
	check := CheckSignature(raw, cert.Signature, nil)
	require.Equal(t, SignatureUnsigned, check.Status)
	require.True(t, check.DigestMatches)

	// Editing an unsigned certificate still fails the digest check.
	tampered := strings.Replace(string(raw), `"test"`, `"tampered"`, 1)
	loaded, err := Parse([]byte(tampered))
	require.NoError(t, err)
	check = CheckSignature(loaded.Raw, loaded.Certificate.Signature, nil)
	require.Equal(t, SignatureInvalid, check.Status)
	require.False(t, check.DigestMatches)
}
