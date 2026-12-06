package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
)

// Proof configures proof-carrying change certificates (.atlas-proof.json).
type Proof struct {
	// AutoBuildOnComplete automatically builds a proof certificate when the
	// agent finishes a coding task. Defaults to false (opt-in).
	AutoBuildOnComplete bool `json:"auto_build_on_complete,omitempty" jsonschema:"description=Automatically build a proof certificate when a coding task completes.,default=false"`
	// AutoCommit controls whether the certificate file is staged or committed
	// automatically. Defaults to false so .atlas-proof.json is never silently
	// added to git history.
	AutoCommit bool `json:"auto_commit,omitempty" jsonschema:"description=Automatically stage/commit the proof certificate file (default false).,default=false"`
	// Sign controls whether certificates are signed with the user's ed25519
	// key. Defaults to true when nil.
	Sign *bool `json:"sign,omitempty" jsonschema:"description=Sign built certificates with the user's ed25519 signing key.,default=true"`
	// KeyDir overrides the directory where the ed25519 signing key is stored.
	// Empty uses <global-config-dir>/proof.
	KeyDir string `json:"key_dir,omitempty" jsonschema:"description=Override the directory storing the ed25519 signing key. Defaults to the user's Atlas config directory."`
	// Output sets the certificate file path relative to the repository root.
	// Empty uses ".atlas-proof.json".
	Output string `json:"output,omitempty" jsonschema:"description=Certificate output path relative to the repository root.,default=.atlas-proof.json"`
	// TrustedKeys lists accepted ed25519 public key fingerprints
	// ("sha256:<hex>") for verification.
	TrustedKeys []string `json:"trusted_keys,omitempty" jsonschema:"description=Trusted ed25519 public key fingerprints for proof verification."`
	// Mutation enables changed-line mutation testing during proof build.
	// Defaults to false because mutation runs execute tests multiple times.
	Mutation bool `json:"mutation,omitempty" jsonschema:"description=Run changed-line mutation testing when building proof certificates.,default=false"`
	// CommandTimeoutSeconds bounds each test command run during build or
	// verify --rerun. Zero uses the default (600 seconds).
	CommandTimeoutSeconds int `json:"command_timeout_seconds,omitempty" jsonschema:"description=Per-command timeout in seconds during proof build or verify --rerun.,default=600"`
}

// ShouldSign reports whether certificates should be signed. Defaults to true.
func (p *Proof) ShouldSign() bool {
	if p == nil || p.Sign == nil {
		return true
	}
	return *p.Sign
}

// OutputPath returns the configured certificate path or proof.DefaultFile.
func (p *Proof) OutputPath() string {
	if p == nil || strings.TrimSpace(p.Output) == "" {
		return proof.DefaultFile
	}
	return strings.TrimSpace(p.Output)
}

// ResolvedKeyDir returns the configured key directory or the default inside
// the user's global Atlas config directory.
func (p *Proof) ResolvedKeyDir() string {
	if p != nil && strings.TrimSpace(p.KeyDir) != "" {
		return strings.TrimSpace(p.KeyDir)
	}
	return proof.KeyDir(filepath.Dir(GlobalConfig()))
}

// Validate checks Proof configuration values for obvious errors.
func (p *Proof) Validate() error {
	if p == nil {
		return nil
	}
	if p.CommandTimeoutSeconds < 0 {
		return fmt.Errorf("proof.command_timeout_seconds must be non-negative, got %d", p.CommandTimeoutSeconds)
	}
	for i, fp := range p.TrustedKeys {
		norm := proof.NormalizeFingerprint(fp)
		hexPart := strings.TrimPrefix(norm, "sha256:")
		if len(hexPart) != 64 {
			return fmt.Errorf("proof.trusted_keys[%d] must be a 64-hex-character sha256 fingerprint, got %q", i, fp)
		}
		for _, r := range hexPart {
			if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
				return fmt.Errorf("proof.trusted_keys[%d] contains non-hex character %q", i, r)
			}
		}
	}
	return nil
}
