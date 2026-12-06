package proof

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/outcome"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
)

// Options configure Build. Root is required; everything else is optional.
type Options struct {
	// Root is any directory inside the repository.
	Root string
	// Base is the revision the change is measured against. Empty means
	// HEAD: the uncommitted change in the working tree.
	Base string
	// NoMergeBase measures against Base itself instead of its merge base
	// with HEAD.
	NoMergeBase bool
	// Output is where the certificate will be written, relative to the
	// repository root or absolute. It is excluded from the certified tree.
	// Empty means DefaultFile.
	Output string
	// Commands are test commands to run against the tree. The work plan's
	// contract checks, the verify commands of done features and the tests
	// named in Trace are added automatically.
	Commands []string
	// Trace declares requirements and the files and tests that satisfy
	// them. Entries whose id matches a work plan feature refine it.
	Trace []TraceInput
	// SessionID selects the session's red-to-green records.
	SessionID string
	// Outcome is the session's outcome report, when the certificate is
	// built at completion.
	Outcome *outcome.Report
	// Mutation enables changed-line mutation testing when non-nil.
	Mutation *MutationOptions
	// Invariants selects an invariant forge run: "" uses the newest run
	// that covers changed files, "none" skips, anything else is a run id.
	Invariants string
	// SecurityReport is the security audit report: "" uses
	// .atlas/security/report.json when present, "none" skips.
	SecurityReport string
	// SkipAPIDiff and SkipSecretScan turn off the derived claims.
	SkipAPIDiff    bool
	SkipSecretScan bool
	// Runner executes commands. Nil means ShellRunner.
	Runner Runner
	// CommandTimeout bounds each test command. Zero means 10 minutes.
	CommandTimeout time.Duration
	// Key signs the certificate. Nil builds an unsigned certificate.
	Key ed25519.PrivateKey
	// Now overrides the clock (tests).
	Now func() time.Time
}

// TraceInput declares one requirement.
type TraceInput struct {
	ID          string   `json:"id"`
	Description string   `json:"description,omitempty"`
	Files       []string `json:"files,omitempty"`
	Tests       []string `json:"tests,omitempty"`
}

// MutationOptions configure changed-line mutation testing.
type MutationOptions struct {
	// Max bounds the mutants. Zero means 8.
	Max int
	// Command runs the tests. Empty means "go test -p 1 -count=1 ./...".
	Command string
	// Timeout bounds the whole mutation run. Zero means 5 minutes.
	Timeout time.Duration
}

// snapshot is the repository state a certificate is about.
type snapshot struct {
	root    string
	base    string
	tree    string
	exclude []string
	files   []File
}

// Build collects evidence for the change in the working tree and returns a
// signed (or, without a key, unsigned) certificate. It refuses to certify
// when the working tree changes while evidence is being collected.
func Build(ctx context.Context, opts Options) (*Certificate, error) {
	if opts.Root == "" {
		return nil, errors.New("proof: Root is required")
	}
	root, err := Toplevel(ctx, opts.Root)
	if err != nil {
		return nil, err
	}
	if opts.Runner == nil {
		opts.Runner = ShellRunner
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	exclude := []string{AtlasDir}
	if rel, ok := certificateRel(root, opts.Output); ok && rel != AtlasDir && !strings.HasPrefix(rel, AtlasDir+"/") {
		exclude = append(exclude, rel)
	}
	base, err := ResolveBase(ctx, root, opts.Base, !opts.NoMergeBase)
	if err != nil {
		return nil, err
	}
	tree, err := WorkingTree(ctx, root, exclude)
	if err != nil {
		return nil, fmt.Errorf("record working tree: %w", err)
	}
	files, err := ChangedFiles(ctx, root, base, tree, exclude)
	if err != nil {
		return nil, err
	}
	snap := snapshot{root: root, base: base, tree: tree, exclude: exclude, files: files}

	c := &collector{ctx: ctx, snap: snap, opts: &opts}
	if err := c.collect(); err != nil {
		return nil, err
	}

	after, err := WorkingTree(ctx, root, exclude)
	if err != nil {
		return nil, fmt.Errorf("record working tree: %w", err)
	}
	if after != tree {
		drifted, _ := ChangedFiles(ctx, root, tree, after, exclude)
		paths := make([]string, 0, len(drifted))
		for _, f := range drifted {
			paths = append(paths, f.Path)
		}
		return nil, fmt.Errorf("the working tree changed while evidence was collected (%s); add generated files to .gitignore or stop concurrent edits, then build again", strings.Join(firstN(paths, 10), ", "))
	}

	baseRef := opts.Base
	if baseRef == "" {
		baseRef = "HEAD"
	}
	cert := &Certificate{
		Schema:    Schema,
		Version:   SchemaVersion,
		CreatedAt: now().UTC().Truncate(time.Second),
		Generator: Generator{Name: version.BinaryName(), Version: version.Version},
		Subject: Subject{
			Tree: tree, Base: base, BaseRef: baseRef,
			ObjectFormat: objectFormat(ctx, root),
			Exclude:      exclude,
			Files:        nonNil(files),
		},
		Claims: nonNil(c.claims),
		Notes:  c.notes,
	}
	cert.Summary = summarize(cert.Claims)
	if len(files) == 0 {
		cert.Notes = append(cert.Notes, "The working tree has no changes relative to the base commit.")
	}
	if err := Sign(cert, opts.Key); err != nil {
		return nil, err
	}
	return cert, nil
}

// CertificatePath resolves the certificate location for a repository root.
func CertificatePath(root, output string) string {
	if output == "" {
		output = DefaultFile
	}
	if filepath.IsAbs(output) {
		return filepath.Clean(output)
	}
	return filepath.Join(root, filepath.FromSlash(output))
}

// certificateRel returns the certificate path relative to root in slash
// form, and false when it lies outside the repository.
func certificateRel(root, output string) (string, bool) {
	rel, err := filepath.Rel(root, CertificatePath(root, output))
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

func joinRoot(root, dir string) string {
	if dir == "" || dir == "." {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(dir))
}

// collector gathers claims for one snapshot.
type collector struct {
	ctx    context.Context
	snap   snapshot
	opts   *Options
	claims []Claim
	notes  []string
}

func (c *collector) collect() error {
	if err := c.collectContract(); err != nil {
		return err
	}
	if !c.opts.SkipAPIDiff {
		if err := c.collectAPIDiff(); err != nil {
			return err
		}
	}
	if !c.opts.SkipSecretScan {
		if err := c.collectSecrets(); err != nil {
			return err
		}
	}
	if err := c.collectSecurity(); err != nil {
		return err
	}
	if err := c.collectInvariants(); err != nil {
		return err
	}
	if c.opts.Mutation != nil {
		c.collectMutation()
	}
	return nil
}

func (c *collector) add(claim Claim) {
	if claim.Evidence == nil {
		claim.Evidence = []Evidence{}
	}
	c.claims = append(c.claims, claim)
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		// Claim data are plain structs of strings, integers and slices; a
		// marshal failure is a programming error.
		panic(fmt.Sprintf("proof: marshal claim data: %v", err))
	}
	return data
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func firstN(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(slices.Clone(s[:n]), fmt.Sprintf("and %d more", len(s)-n))
}

// present returns the changed files that exist in the certified tree.
func (s snapshot) present() []File {
	var out []File
	for _, f := range s.files {
		if f.Blob != "" {
			out = append(out, f)
		}
	}
	return out
}
