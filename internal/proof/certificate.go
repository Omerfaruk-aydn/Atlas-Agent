// Package proof builds and verifies proof-carrying change certificates.
//
// A certificate (.atlas-proof.json) is a signed, machine-verifiable record
// of the evidence behind a code change. Its subject is the exact git tree
// of the working tree after the change, the base commit it was compared
// with and every changed file with its blob id. Its claims (tests that ran,
// requirement trace, acceptance contract, exported API diff, secret scan,
// security audit, mutation and invariant results) each carry evidence that
// can be reproduced (a command with its exit code and output digest), that
// is recomputed from git objects, or that names an artifact by digest.
//
// The certificate is hashed as RFC 8785 canonical JSON and signed with an
// ed25519 key kept in the user's Atlas configuration directory. Verify
// re-checks the signature, recomputes the tree from git, compares the
// changed files and, on request, re-runs the recorded commands. Nothing
// here contacts a network service.
package proof

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	// Schema identifies the certificate format.
	Schema = "atlas-proof"
	// SchemaVersion is bumped only for breaking changes to field names or
	// meaning. Verifiers refuse versions they do not know.
	SchemaVersion = 1
	// DefaultFile is the certificate's default name at the repository root.
	DefaultFile = ".atlas-proof.json"
	// AtlasDir is Atlas's per-project bookkeeping directory. It is excluded
	// from the certified tree: it holds the agent's own state, not the
	// change.
	AtlasDir = ".atlas"
	// maxCertificateBytes bounds what Load reads.
	maxCertificateBytes = 16 << 20
)

// Result is what was observed when a claim's evidence was collected.
type Result string

const (
	// ResultPass means the evidence supports the claim.
	ResultPass Result = "pass"
	// ResultWarn means the claim holds with a caveat worth a reviewer's
	// attention (for example a breaking API change or an open requirement).
	ResultWarn Result = "warn"
	// ResultFail means the evidence contradicts the claim.
	ResultFail Result = "fail"
)

// ClaimKind names a family of claims.
type ClaimKind string

const (
	KindTest        ClaimKind = "test"
	KindRequirement ClaimKind = "requirement"
	KindAcceptance  ClaimKind = "acceptance"
	KindAPIDiff     ClaimKind = "api_diff"
	KindSecrets     ClaimKind = "secret_scan"
	KindSecurity    ClaimKind = "security_audit"
	KindMutation    ClaimKind = "mutation"
	KindInvariants  ClaimKind = "invariants"
)

// EvidenceType says how a piece of evidence can be checked.
type EvidenceType string

const (
	// EvidenceCommand is a command that ran against the certified tree. It
	// can be re-run.
	EvidenceCommand EvidenceType = "command"
	// EvidenceDerived is recomputed from git objects of the base commit
	// and the certified tree by a named method.
	EvidenceDerived EvidenceType = "derived"
	// EvidenceArtifact names a file (or embedded record) by digest.
	EvidenceArtifact EvidenceType = "artifact"
)

// Certificate is the content of .atlas-proof.json.
type Certificate struct {
	Schema    string     `json:"schema"`
	Version   int        `json:"version"`
	CreatedAt time.Time  `json:"created_at"`
	Generator Generator  `json:"generator"`
	Subject   Subject    `json:"subject"`
	Claims    []Claim    `json:"claims"`
	Summary   Summary    `json:"summary"`
	Notes     []string   `json:"notes,omitempty"`
	Signature *Signature `json:"signature,omitempty"`
}

// Generator records the program that built the certificate.
type Generator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Subject binds the certificate to one exact state of the repository.
type Subject struct {
	// Tree is the git tree id of the working tree, tracked and untracked
	// files alike (ignored files and Exclude are left out).
	Tree string `json:"tree"`
	// Base is the commit the change is measured against.
	Base string `json:"base"`
	// BaseRef is the revision the user named, for display only.
	BaseRef string `json:"base_ref,omitempty"`
	// ObjectFormat is git's object hash ("sha1" or "sha256").
	ObjectFormat string `json:"object_format"`
	// Exclude lists the repository paths left out of Tree.
	Exclude []string `json:"exclude"`
	// Files are the paths that differ between Base and Tree.
	Files []File `json:"files"`
}

// File is one changed path.
type File struct {
	Path string `json:"path"`
	// Status is "added", "modified", "deleted" or "type_changed".
	Status string `json:"status"`
	// Blob is the object id in Tree; empty for a deleted file.
	Blob string `json:"blob,omitempty"`
	// BaseBlob is the object id in Base; empty for an added file.
	BaseBlob string `json:"base_blob,omitempty"`
	Mode     string `json:"mode,omitempty"`
}

// Claim is one statement about the change with its evidence.
type Claim struct {
	ID        string    `json:"id"`
	Kind      ClaimKind `json:"kind"`
	Statement string    `json:"statement"`
	Result    Result    `json:"result"`
	// Subjects are the changed files the claim is about. Empty means the
	// whole tree: any change after certifying makes the claim stale.
	Subjects []string        `json:"subjects,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
	Evidence []Evidence      `json:"evidence"`
	Notes    []string        `json:"notes,omitempty"`
}

// Evidence is one reproducible observation or artifact reference.
type Evidence struct {
	Type EvidenceType `json:"type"`

	// Command evidence.
	Command    string `json:"command,omitempty"`
	Dir        string `json:"dir,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	// OutputDigest is "sha256:<hex>" of the combined stdout and stderr.
	OutputDigest string `json:"output_digest,omitempty"`
	// OutputTail is the end of the output, with lines that look like
	// credentials removed.
	OutputTail string `json:"output_tail,omitempty"`

	// Derived evidence.
	Method string `json:"method,omitempty"`

	// Artifact evidence. Path is relative to the repository root; empty
	// when the artifact is a record embedded in the claim data.
	Path   string `json:"path,omitempty"`
	Source string `json:"source,omitempty"`

	// Digest is the artifact digest, or for derived evidence the digest of
	// the canonical JSON of the claim data the method produced.
	Digest string `json:"digest,omitempty"`
}

// Summary counts claim results.
type Summary struct {
	Claims int `json:"claims"`
	Pass   int `json:"pass"`
	Warn   int `json:"warn"`
	Fail   int `json:"fail"`
}

// Signature authenticates the canonical certificate content.
type Signature struct {
	// Algorithm is "ed25519", or "none" for an unsigned certificate.
	Algorithm string `json:"algorithm"`
	// Digest is "sha256:<hex>" over the canonical JSON of the certificate
	// without its signature member.
	Digest string `json:"digest"`
	// PublicKey is the raw ed25519 public key, base64 (standard alphabet).
	PublicKey string `json:"public_key,omitempty"`
	// KeyFingerprint is "sha256:<hex>" of the raw public key.
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	// Value is the base64 ed25519 signature of SigningMessage(Digest).
	Value string `json:"value,omitempty"`
}

// Unsigned reports whether the certificate carries no cryptographic
// signature.
func (c *Certificate) Unsigned() bool {
	return c.Signature == nil || c.Signature.Algorithm != AlgorithmEd25519
}

// Claim returns the claim with id.
func (c *Certificate) Claim(id string) (Claim, bool) {
	for _, claim := range c.Claims {
		if claim.ID == id {
			return claim, true
		}
	}
	return Claim{}, false
}

func summarize(claims []Claim) Summary {
	s := Summary{Claims: len(claims)}
	for _, claim := range claims {
		switch claim.Result {
		case ResultPass:
			s.Pass++
		case ResultWarn:
			s.Warn++
		case ResultFail:
			s.Fail++
		}
	}
	return s
}

// Marshal returns the certificate as indented JSON with a trailing newline.
// The file form is for people; signatures cover the canonical form.
func Marshal(c *Certificate) ([]byte, error) {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Write stores the certificate at path through a temporary file, so a
// reader never sees a partial certificate.
func Write(path string, c *Certificate) error {
	data, err := Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".atlas-proof-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// Loaded is a certificate together with the exact bytes it was read from,
// which the digest is computed over.
type Loaded struct {
	Certificate *Certificate
	Raw         []byte
}

// Load reads and decodes a certificate file.
func Load(path string) (*Loaded, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCertificateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCertificateBytes {
		return nil, fmt.Errorf("certificate exceeds %d MiB", maxCertificateBytes>>20)
	}
	return Parse(data)
}

// Parse decodes certificate bytes and checks the schema.
func Parse(data []byte) (*Loaded, error) {
	var c Certificate
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("certificate is not valid JSON: %w", err)
	}
	if c.Schema != Schema {
		return nil, fmt.Errorf("not an Atlas proof certificate (schema %q)", c.Schema)
	}
	if c.Version != SchemaVersion {
		return nil, fmt.Errorf("unsupported certificate version %d (this build understands %d)", c.Version, SchemaVersion)
	}
	return &Loaded{Certificate: &c, Raw: data}, nil
}

// ContentDigest returns the digest of a certificate document: the canonical
// JSON of the top-level object with its "signature" member removed. Every
// other member counts, including ones this version does not know, so no
// field can be added or changed without changing the digest.
func ContentDigest(raw []byte) (string, error) {
	value, err := decodeGeneric(raw)
	if err != nil {
		return "", err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return "", errors.New("certificate is not a JSON object")
	}
	delete(object, "signature")
	data, err := json.Marshal(object)
	if err != nil {
		return "", err
	}
	canonical, err := Canonical(data)
	if err != nil {
		return "", err
	}
	return DigestBytes(canonical), nil
}

// certificateDigest computes ContentDigest for an in-memory certificate.
func certificateDigest(c *Certificate) (string, error) {
	clone := *c
	clone.Signature = nil
	data, err := json.Marshal(&clone)
	if err != nil {
		return "", err
	}
	return ContentDigest(data)
}
