package agent

import (
	"context"
	"crypto/ed25519"
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
)

//go:embed templates/proof_tool.md
var proofToolDescription string

// ProofToolName is the name of the proof-carrying PR tool.
const ProofToolName = "proof"

// ProofTraceParam declares one requirement trace entry for proof build.
type ProofTraceParam struct {
	ID          string   `json:"id" description:"Requirement or feature identifier."`
	Description string   `json:"description,omitempty" description:"One-sentence description of the requirement."`
	Files       []string `json:"files,omitempty" description:"Repository-relative paths changed to satisfy this requirement."`
	Tests       []string `json:"tests,omitempty" description:"Test commands that verify this requirement."`
}

// ProofToolParams is the input schema for the proof tool.
type ProofToolParams struct {
	Action          string            `json:"action" enum:"build,show,verify" description:"build: collect evidence and write a signed .atlas-proof.json certificate. show: render an existing certificate. verify: independently check signature, tree binding, blobs, and optionally re-run commands."`
	Path            string            `json:"path,omitempty" description:"Certificate path relative to the repository root or absolute. Defaults to .atlas-proof.json."`
	Base            string            `json:"base,omitempty" description:"Git revision to compare against (build). Default HEAD."`
	NoMergeBase     bool              `json:"no_merge_base,omitempty" description:"Compare against base directly instead of merge-base(base, HEAD) (build)."`
	Commands        []string          `json:"commands,omitempty" description:"Test commands to execute and record as reproducible evidence (build)."`
	Trace           []ProofTraceParam `json:"trace,omitempty" description:"Requirement-to-file/test trace entries (build)."`
	Unsigned        bool              `json:"unsigned,omitempty" description:"Build an unsigned certificate (algorithm: none) instead of signing with the user's ed25519 key (build)."`
	Mutation        bool              `json:"mutation,omitempty" description:"Run changed-line mutation testing and include a mutation claim (build)."`
	MutationCommand string            `json:"mutation_command,omitempty" description:"Test command for mutation testing (build). Default: go test -p 1 -count=1 ./..."`
	MutationMax     int               `json:"mutation_max,omitempty" description:"Maximum mutants to evaluate (build). Default 8."`
	Invariants      string            `json:"invariants,omitempty" description:"Invariant forge run ID, empty for auto-detect, or 'none' to skip (build)."`
	SecurityReport  string            `json:"security_report,omitempty" description:"Security audit report path, empty for default, or 'none' to skip (build)."`
	SkipAPIDiff     bool              `json:"skip_api_diff,omitempty" description:"Skip exported Go API diff derivation (build)."`
	SkipSecretScan  bool              `json:"skip_secret_scan,omitempty" description:"Skip credential scan of changed files (build)."`
	Format          string            `json:"format,omitempty" enum:"text,markdown,json" description:"Output format for show: text (default), markdown (PR summary card), or json."`
	Trusted         []string          `json:"trusted,omitempty" description:"Trusted ed25519 public key fingerprints (sha256:<hex>) for verify."`
	AllowUnsigned   bool              `json:"allow_unsigned,omitempty" description:"Accept unsigned certificates during verify."`
	Rerun           bool              `json:"rerun,omitempty" description:"Re-run recorded test/mutation commands during verify."`
	RerunUntrusted  bool              `json:"rerun_untrusted,omitempty" description:"Allow --rerun even when the certificate key is not pinned in trusted (verify)."`
	Strict          bool              `json:"strict,omitempty" description:"Treat recorded warnings as failures during verify."`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty" description:"Per-command timeout in seconds for build or verify --rerun (default 600)."`
}

// ProofToolMetadata accompanies the proof tool response.
type ProofToolMetadata struct {
	Action          string              `json:"action"`
	Path            string              `json:"path"`
	Certificate     *proof.Certificate  `json:"certificate,omitempty"`
	VerifyReport    *proof.VerifyReport `json:"verify_report,omitempty"`
	SummaryMarkdown string              `json:"summary_markdown,omitempty"`
}

type proofToolDeps struct {
	workingDir  string
	keyDir      string
	permissions permission.Service
	runner      proof.Runner
	now         func() time.Time
}

// newProofTools returns the proof tool slice to register on the coder agent.
func newProofTools(workingDir string, permissions permission.Service) []fantasy.AgentTool {
	return []fantasy.AgentTool{NewProofTool(workingDir, permissions)}
}

// NewProofTool constructs the proof agent tool for a repository root.
// permissions may be nil (no confirmation prompt).
func NewProofTool(workingDir string, permissions permission.Service) fantasy.AgentTool {
	return newProofToolWithDeps(proofToolDeps{
		workingDir:  workingDir,
		keyDir:      proof.KeyDir(filepath.Dir(config.GlobalConfig())),
		permissions: permissions,
	})
}

func newProofToolWithDeps(deps proofToolDeps) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		ProofToolName,
		proofToolDescription,
		func(ctx context.Context, p ProofToolParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return runProofTool(ctx, deps, p, call)
		},
	)
}

func runProofTool(ctx context.Context, deps proofToolDeps, p ProofToolParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	action := strings.ToLower(strings.TrimSpace(p.Action))
	switch action {
	case "build":
		return runProofBuild(ctx, deps, p, call)
	case "show":
		return runProofShow(ctx, deps, p)
	case "verify":
		return runProofVerify(ctx, deps, p, call)
	default:
		return fantasy.NewTextErrorResponse("action must be one of build, show, or verify."), nil
	}
}

func runProofBuild(ctx context.Context, deps proofToolDeps, p ProofToolParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	root, err := proof.Toplevel(ctx, deps.workingDir)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if deps.permissions != nil {
		desc := "Build a proof certificate by running test commands against the working tree"
		if p.Mutation {
			desc = "Build a proof certificate with test commands and changed-line mutation testing"
		}
		ok, perr := deps.permissions.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   tools.GetSessionFromContext(ctx),
			ToolCallID:  call.ID,
			ToolName:    ProofToolName,
			Action:      "build",
			Description: desc,
			Params:      p,
			Path:        root,
		})
		if perr != nil {
			return fantasy.NewTextErrorResponse("Building proof certificate requires permission: " + perr.Error()), nil
		}
		if !ok {
			return fantasy.NewTextErrorResponse("The user denied building the proof certificate."), nil
		}
	}

	if _, err := confineProofPath(root, p.Path); err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if report := strings.TrimSpace(p.SecurityReport); report != "" && report != "none" {
		full := report
		if !filepath.IsAbs(full) {
			full = filepath.Join(root, filepath.FromSlash(full))
		}
		if rel, err := filepath.Rel(root, full); err != nil || rel == ".." || strings.HasPrefix(filepath.ToSlash(rel), "../") {
			return fantasy.NewTextErrorResponse("the security report path must be inside the repository"), nil
		}
	}
	var key ed25519.PrivateKey
	var keyCreated bool
	if !p.Unsigned {
		key, keyCreated, err = proof.LoadOrCreateKey(deps.keyDir)
		if err != nil {
			return fantasy.NewTextErrorResponse("Failed to load signing key: " + err.Error()), nil
		}
	}

	opts := proof.Options{
		Root:           root,
		Base:           strings.TrimSpace(p.Base),
		NoMergeBase:    p.NoMergeBase,
		Output:         strings.TrimSpace(p.Path),
		Commands:       p.Commands,
		SessionID:      tools.GetSessionFromContext(ctx),
		Invariants:     strings.TrimSpace(p.Invariants),
		SecurityReport: strings.TrimSpace(p.SecurityReport),
		SkipAPIDiff:    p.SkipAPIDiff,
		SkipSecretScan: p.SkipSecretScan,
		Runner:         deps.runner,
		Key:            key,
		Now:            deps.now,
	}
	if p.TimeoutSeconds > 0 {
		opts.CommandTimeout = time.Duration(min(p.TimeoutSeconds, 3600)) * time.Second
	}
	for _, tr := range p.Trace {
		opts.Trace = append(opts.Trace, proof.TraceInput{
			ID:          tr.ID,
			Description: tr.Description,
			Files:       tr.Files,
			Tests:       tr.Tests,
		})
	}
	if p.Mutation {
		opts.Mutation = &proof.MutationOptions{
			Max:     p.MutationMax,
			Command: strings.TrimSpace(p.MutationCommand),
		}
	}

	cert, err := proof.Build(ctx, opts)
	if err != nil {
		if ctx.Err() != nil {
			return fantasy.ToolResponse{}, ctx.Err()
		}
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	outPath := proof.CertificatePath(root, opts.Output)
	if err := proof.Write(outPath, cert); err != nil {
		return fantasy.NewTextErrorResponse("Failed to write certificate: " + err.Error()), nil
	}

	relPath := proofRelPath(root, outPath)
	var b strings.Builder
	fmt.Fprintf(&b, "Wrote proof certificate to %s (not auto-committed).\n", relPath)
	if keyCreated {
		fmt.Fprintf(&b, "Generated new ed25519 signing key in %s (fingerprint %s).\n", deps.keyDir, cert.Signature.KeyFingerprint)
	}
	b.WriteByte('\n')
	b.WriteString(proof.FormatCertificate(cert))

	meta := ProofToolMetadata{
		Action:          "build",
		Path:            relPath,
		Certificate:     cert,
		SummaryMarkdown: proof.RenderSummaryMarkdown(cert, nil),
	}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(b.String()), meta), nil
}

func runProofShow(ctx context.Context, deps proofToolDeps, p ProofToolParams) (fantasy.ToolResponse, error) {
	root := deps.workingDir
	if top, err := proof.Toplevel(ctx, deps.workingDir); err == nil {
		root = top
	}
	certPath := proof.CertificatePath(root, strings.TrimSpace(p.Path))
	loaded, err := proof.Load(certPath)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	cert := loaded.Certificate
	format := strings.ToLower(strings.TrimSpace(p.Format))
	if format == "" {
		format = "text"
	}

	var text string
	switch format {
	case "text":
		text = proof.FormatCertificate(cert)
	case "markdown":
		text = proof.RenderSummaryMarkdown(cert, nil)
	case "json":
		data, err := proof.Marshal(cert)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		text = string(data)
	default:
		return fantasy.NewTextErrorResponse("format must be one of text, markdown, or json."), nil
	}

	meta := ProofToolMetadata{
		Action:          "show",
		Path:            proofRelPath(root, certPath),
		Certificate:     cert,
		SummaryMarkdown: proof.RenderSummaryMarkdown(cert, nil),
	}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(text), meta), nil
}

func runProofVerify(ctx context.Context, deps proofToolDeps, p ProofToolParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	root, err := proof.Toplevel(ctx, deps.workingDir)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if deps.permissions != nil && p.Rerun {
		ok, perr := deps.permissions.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   tools.GetSessionFromContext(ctx),
			ToolCallID:  call.ID,
			ToolName:    ProofToolName,
			Action:      "verify",
			Description: "Re-run recorded test commands while verifying the proof certificate",
			Params:      p,
			Path:        root,
		})
		if perr != nil {
			return fantasy.NewTextErrorResponse("Re-running proof commands requires permission: " + perr.Error()), nil
		}
		if !ok {
			return fantasy.NewTextErrorResponse("The user denied re-running proof commands."), nil
		}
	}

	certPath := proof.CertificatePath(root, strings.TrimSpace(p.Path))
	opts := proof.VerifyOptions{
		Root:            root,
		CertificatePath: certPath,
		Trusted:         p.Trusted,
		AllowUnsigned:   p.AllowUnsigned,
		Rerun:           p.Rerun,
		RerunUntrusted:  p.RerunUntrusted,
		Strict:          p.Strict,
		Runner:          deps.runner,
	}
	if p.TimeoutSeconds > 0 {
		opts.CommandTimeout = time.Duration(min(p.TimeoutSeconds, 3600)) * time.Second
	}

	rep, err := proof.Verify(ctx, opts)
	if err != nil {
		if ctx.Err() != nil {
			return fantasy.ToolResponse{}, ctx.Err()
		}
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	meta := ProofToolMetadata{
		Action:       "verify",
		Path:         proofRelPath(root, certPath),
		VerifyReport: rep,
	}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(proof.FormatVerifyReport(rep)), meta), nil
}

// confineProofPath resolves where a certificate would be written and refuses
// paths outside the repository or inside .git, so a model-supplied path
// cannot overwrite an arbitrary file.
func confineProofPath(root, path string) (string, error) {
	full := proof.CertificatePath(root, strings.TrimSpace(path))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(filepath.ToSlash(rel), "../") {
		return "", fmt.Errorf("the certificate path must be inside the repository")
	}
	first := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	if strings.EqualFold(first, ".git") {
		return "", fmt.Errorf("the certificate path must not be inside .git")
	}
	return full, nil
}

func proofRelPath(root, p string) string {
	if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(p)
}
