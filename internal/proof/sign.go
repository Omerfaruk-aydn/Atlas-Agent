package proof

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// AlgorithmEd25519 is the only signature algorithm.
	AlgorithmEd25519 = "ed25519"
	// AlgorithmNone marks an unsigned certificate. Its digest still detects
	// accidental edits, but anyone can recompute it: it proves nothing about
	// who built the certificate.
	AlgorithmNone = "none"
	// PrivateKeyFile and PublicKeyFile are the key files inside the key
	// directory.
	PrivateKeyFile = "signing_ed25519.pem"
	PublicKeyFile  = "signing_ed25519.pub.pem"
	// signingContext separates certificate signatures from any other use
	// of the same key.
	signingContext = "atlas-proof-v1\x00"
)

// SigningMessage is the exact byte string a certificate signature covers.
func SigningMessage(digest string) []byte {
	return []byte(signingContext + digest)
}

// Fingerprint returns "sha256:<hex>" of a raw ed25519 public key.
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// NormalizeFingerprint accepts a fingerprint with or without the "sha256:"
// prefix, in any case, and returns the canonical form.
func NormalizeFingerprint(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "sha256:")
	return "sha256:" + s
}

// KeyDir returns the proof signing key directory inside an Atlas user
// configuration directory.
func KeyDir(configDir string) string {
	if strings.TrimSpace(configDir) == "" {
		return ""
	}
	return filepath.Join(configDir, "proof")
}

// LoadOrCreateKey returns the signing key stored in dir, generating one on
// first use. The private key file is created exclusively with mode 0o600
// (and the directory with 0o700), so two concurrent first uses cannot
// overwrite each other's key.
func LoadOrCreateKey(dir string) (ed25519.PrivateKey, bool, error) {
	if dir == "" {
		return nil, false, errors.New("no key directory configured")
	}
	key, err := LoadKey(dir)
	if err == nil {
		return key, false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, fmt.Errorf("create key directory: %w", err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, false, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, PrivateKeyFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		// Another process created the key first; use theirs.
		key, err := LoadKey(dir)
		return key, false, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("create signing key: %w", err)
	}
	writeErr := pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(path)
		return nil, false, fmt.Errorf("write signing key: %w", err)
	}
	if err := writePublicKey(dir, pub); err != nil {
		return nil, false, err
	}
	return priv, true, nil
}

// LoadKey reads the private key from dir. A missing key returns an error
// matching fs.ErrNotExist.
func LoadKey(dir string) (ed25519.PrivateKey, error) {
	path := filepath.Join(dir, PrivateKeyFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("%s is not a PEM private key", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s is not an ed25519 key", path)
	}
	if _, err := os.Stat(filepath.Join(dir, PublicKeyFile)); errors.Is(err, fs.ErrNotExist) {
		if err := writePublicKey(dir, key.Public().(ed25519.PublicKey)); err != nil {
			return nil, err
		}
	}
	return key, nil
}

func writePublicKey(dir string, pub ed25519.PublicKey) error {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	if err := os.WriteFile(filepath.Join(dir, PublicKeyFile), data, 0o644); err != nil {
		return fmt.Errorf("write public key: %w", err)
	}
	return nil
}

// PublicKeyPEM renders a public key as PEM.
func PublicKeyPEM(pub ed25519.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

// Sign computes the certificate digest and attaches a signature. A nil key
// produces an unsigned certificate whose signature block only carries the
// digest and algorithm "none".
func Sign(c *Certificate, key ed25519.PrivateKey) error {
	c.Signature = nil
	digest, err := certificateDigest(c)
	if err != nil {
		return err
	}
	if key == nil {
		c.Signature = &Signature{Algorithm: AlgorithmNone, Digest: digest}
		return nil
	}
	if len(key) != ed25519.PrivateKeySize {
		return errors.New("invalid ed25519 private key")
	}
	pub := key.Public().(ed25519.PublicKey)
	c.Signature = &Signature{
		Algorithm:      AlgorithmEd25519,
		Digest:         digest,
		PublicKey:      base64.StdEncoding.EncodeToString(pub),
		KeyFingerprint: Fingerprint(pub),
		Value:          base64.StdEncoding.EncodeToString(ed25519.Sign(key, SigningMessage(digest))),
	}
	return nil
}

// SignatureStatus is the outcome of checking a certificate's signature.
type SignatureStatus string

const (
	SignatureValid    SignatureStatus = "valid"
	SignatureInvalid  SignatureStatus = "invalid"
	SignatureUnsigned SignatureStatus = "unsigned"
)

// SignatureCheck reports what CheckSignature found.
type SignatureCheck struct {
	Status SignatureStatus `json:"status"`
	// Digest is the digest recomputed from the certificate bytes.
	Digest string `json:"digest"`
	// DigestMatches reports whether the recorded digest equals Digest.
	DigestMatches bool   `json:"digest_matches"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	// Trusted reports whether Fingerprint is in the trusted set. It is
	// false when no trusted set was given.
	Trusted bool   `json:"trusted"`
	Pinned  bool   `json:"pinned"`
	Detail  string `json:"detail,omitempty"`
}

// CheckSignature recomputes the digest of raw certificate bytes and checks
// the signature against the embedded public key. trusted, when non-empty,
// is the set of accepted key fingerprints.
func CheckSignature(raw []byte, sig *Signature, trusted []string) SignatureCheck {
	check := SignatureCheck{Pinned: len(trusted) > 0}
	digest, err := ContentDigest(raw)
	if err != nil {
		check.Status, check.Detail = SignatureInvalid, "certificate cannot be canonicalized: "+err.Error()
		return check
	}
	check.Digest = digest
	if sig == nil {
		check.Status, check.Detail = SignatureUnsigned, "certificate has no signature block"
		return check
	}
	check.DigestMatches = sig.Digest == digest
	switch sig.Algorithm {
	case AlgorithmNone:
		check.Status = SignatureUnsigned
		if !check.DigestMatches {
			check.Status, check.Detail = SignatureInvalid, "content digest mismatch: the certificate was modified after it was built"
			return check
		}
		check.Detail = "unsigned certificate: the digest detects accidental edits only"
		return check
	case AlgorithmEd25519:
	default:
		check.Status, check.Detail = SignatureInvalid, fmt.Sprintf("unknown signature algorithm %q", sig.Algorithm)
		return check
	}
	pub, err := base64.StdEncoding.DecodeString(sig.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		check.Status, check.Detail = SignatureInvalid, "public key is not a base64 ed25519 key"
		return check
	}
	check.Fingerprint = Fingerprint(pub)
	if sig.KeyFingerprint != "" && NormalizeFingerprint(sig.KeyFingerprint) != check.Fingerprint {
		check.Status, check.Detail = SignatureInvalid, "recorded key fingerprint does not match the public key"
		return check
	}
	for _, fp := range trusted {
		if NormalizeFingerprint(fp) == check.Fingerprint {
			check.Trusted = true
		}
	}
	if !check.DigestMatches {
		check.Status, check.Detail = SignatureInvalid, "content digest mismatch: the certificate was modified after it was signed"
		return check
	}
	value, err := base64.StdEncoding.DecodeString(sig.Value)
	if err != nil || !ed25519.Verify(pub, SigningMessage(digest), value) {
		check.Status, check.Detail = SignatureInvalid, "ed25519 signature does not verify"
		return check
	}
	check.Status = SignatureValid
	switch {
	case check.Pinned && !check.Trusted:
		check.Detail = "signature is valid but the key is not in the trusted set"
	case !check.Pinned:
		check.Detail = "signature is valid; no trusted key was pinned, so this proves integrity, not authorship"
	}
	return check
}
