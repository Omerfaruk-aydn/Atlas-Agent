package cmd

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/runoutput"
	"github.com/spf13/cobra"
)

var proofCmd = &cobra.Command{
	Use:   "proof",
	Short: "Build, inspect, and verify proof-carrying change certificates",
	Long: "Build, inspect, and independently verify signed .atlas-proof.json " +
		"certificates bound to the exact git working tree. Verification is " +
		"offline by default and exits with CI-friendly status codes.",
}

var proofBuildCmd = &cobra.Command{
	Use:   "build",
	Short: "Build a signed .atlas-proof.json certificate for the current change",
	Example: `  atlas-agent proof build --base main --cmd "go test ./..."
  atlas-agent proof build --unsigned --output .atlas-proof.json
  atlas-agent proof build --base main --mutation --markdown`,
	Args: cobra.NoArgs,
	RunE: runProofBuildCLI,
}

var proofVerifyCmd = &cobra.Command{
	Use:   "verify [certificate]",
	Short: "Verify a proof certificate against the repository",
	Long: "Independently verify a proof certificate's signature, git tree " +
		"binding, changed-file blobs, derived claims, and artifact digests. " +
		"Exit codes: 0 pass, 1 failed claims, 2 stale, 3 invalid/untrusted " +
		"signature, 4 usage or operational error.",
	Example: `  atlas-agent proof verify
  atlas-agent proof verify .atlas-proof.json --trust sha256:<fingerprint>
  atlas-agent proof verify --rerun --trust sha256:<fingerprint>
  atlas-agent proof verify --allow-unsigned --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProofVerifyCLI,
}

var proofShowCmd = &cobra.Command{
	Use:   "show [certificate]",
	Short: "Display a proof certificate as text, PR markdown card, or JSON",
	Example: `  atlas-agent proof show
  atlas-agent proof show --markdown
  atlas-agent proof show .atlas-proof.json --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProofShowCLI,
}

var proofKeyCmd = &cobra.Command{
	Use:   "key",
	Short: "Show the local ed25519 proof signing key fingerprint",
	Example: `  atlas-agent proof key
  atlas-agent proof key --init --pem`,
	Args: cobra.NoArgs,
	RunE: runProofKeyCLI,
}

func init() {
	proofBuildCmd.Flags().String("base", "", "git revision to compare against (default: HEAD)")
	proofBuildCmd.Flags().Bool("no-merge-base", false, "compare against --base directly instead of merge-base(base, HEAD)")
	proofBuildCmd.Flags().StringP("output", "o", "", "certificate output path (default: .atlas-proof.json)")
	proofBuildCmd.Flags().StringArray("cmd", nil, "test command to run and record as evidence (repeatable)")
	proofBuildCmd.Flags().Bool("unsigned", false, "emit an unsigned certificate (algorithm: none)")
	proofBuildCmd.Flags().String("key-dir", "", "override ed25519 signing key directory")
	proofBuildCmd.Flags().Bool("mutation", false, "run changed-line mutation testing")
	proofBuildCmd.Flags().String("mutation-cmd", "", "test command for mutation testing")
	proofBuildCmd.Flags().Int("mutation-max", 0, "maximum mutants to evaluate (default: 8)")
	proofBuildCmd.Flags().String("invariants", "", "invariant forge run ID, empty for auto-detect, or 'none' to skip")
	proofBuildCmd.Flags().String("security-report", "", "security audit report path, empty for default, or 'none' to skip")
	proofBuildCmd.Flags().Bool("skip-api-diff", false, "skip exported Go API diff claim")
	proofBuildCmd.Flags().Bool("skip-secret-scan", false, "skip credential scan claim")
	proofBuildCmd.Flags().Int("timeout", 0, "per-command timeout in seconds (default: 600)")
	proofBuildCmd.Flags().Bool("json", false, "print the certificate JSON to stdout")
	proofBuildCmd.Flags().Bool("markdown", false, "print a PR markdown summary card to stdout")

	proofVerifyCmd.Flags().StringArray("trust", nil, "trusted ed25519 key fingerprint (repeatable)")
	proofVerifyCmd.Flags().Bool("allow-unsigned", false, "accept unsigned certificates")
	proofVerifyCmd.Flags().Bool("rerun", false, "re-run recorded test and mutation commands")
	proofVerifyCmd.Flags().Bool("rerun-untrusted", false, "allow --rerun even when the signing key is not pinned with --trust")
	proofVerifyCmd.Flags().Bool("strict", false, "treat recorded warnings as failures")
	proofVerifyCmd.Flags().Int("timeout", 0, "per-command timeout in seconds for --rerun (default: 600)")
	proofVerifyCmd.Flags().Bool("json", false, "output verification report as JSON")
	proofVerifyCmd.Flags().Bool("markdown", false, "output PR markdown summary card with verification status")

	proofShowCmd.Flags().Bool("json", false, "output raw certificate JSON")
	proofShowCmd.Flags().Bool("markdown", false, "output PR markdown summary card")

	proofKeyCmd.Flags().String("key-dir", "", "override ed25519 signing key directory")
	proofKeyCmd.Flags().Bool("init", false, "generate a signing key if one does not exist yet")
	proofKeyCmd.Flags().Bool("pem", false, "also print the public key in PEM format")

	// Bad flags and arguments are usage errors for CI, not generic failures.
	proofCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	})
	proofCmd.AddCommand(proofBuildCmd, proofVerifyCmd, proofShowCmd, proofKeyCmd)
	rootCmd.AddCommand(proofCmd)
}

func resolveProofCwd(cmd *cobra.Command) (string, error) {
	if cwd, err := cmd.Flags().GetString("cwd"); err == nil && strings.TrimSpace(cwd) != "" {
		return filepath.Abs(strings.TrimSpace(cwd))
	}
	return os.Getwd()
}

func resolveProofKeyDir(flagVal string) string {
	if strings.TrimSpace(flagVal) != "" {
		return strings.TrimSpace(flagVal)
	}
	return proof.KeyDir(filepath.Dir(config.GlobalConfig()))
}

func runProofBuildCLI(cmd *cobra.Command, _ []string) error {
	cwd, err := resolveProofCwd(cmd)
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	base, _ := cmd.Flags().GetString("base")
	noMergeBase, _ := cmd.Flags().GetBool("no-merge-base")
	output, _ := cmd.Flags().GetString("output")
	commands, _ := cmd.Flags().GetStringArray("cmd")
	unsigned, _ := cmd.Flags().GetBool("unsigned")
	keyDirFlag, _ := cmd.Flags().GetString("key-dir")
	mutation, _ := cmd.Flags().GetBool("mutation")
	mutationCmd, _ := cmd.Flags().GetString("mutation-cmd")
	mutationMax, _ := cmd.Flags().GetInt("mutation-max")
	invariants, _ := cmd.Flags().GetString("invariants")
	securityReport, _ := cmd.Flags().GetString("security-report")
	skipAPIDiff, _ := cmd.Flags().GetBool("skip-api-diff")
	skipSecretScan, _ := cmd.Flags().GetBool("skip-secret-scan")
	timeoutSec, _ := cmd.Flags().GetInt("timeout")
	asJSON, _ := cmd.Flags().GetBool("json")
	asMarkdown, _ := cmd.Flags().GetBool("markdown")

	if timeoutSec < 0 {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: errors.New("--timeout must be non-negative")}
	}
	if asJSON && asMarkdown {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: errors.New("--json and --markdown are mutually exclusive")}
	}

	opts := proof.Options{
		Root:           cwd,
		Base:           base,
		NoMergeBase:    noMergeBase,
		Output:         output,
		Commands:       commands,
		Invariants:     invariants,
		SecurityReport: securityReport,
		SkipAPIDiff:    skipAPIDiff,
		SkipSecretScan: skipSecretScan,
	}
	if timeoutSec > 0 {
		opts.CommandTimeout = time.Duration(timeoutSec) * time.Second
	}
	if mutation {
		opts.Mutation = &proof.MutationOptions{
			Max:     mutationMax,
			Command: mutationCmd,
		}
	}
	return executeProofBuild(cmd.Context(), cmd.OutOrStdout(), opts, unsigned, resolveProofKeyDir(keyDirFlag), asJSON, asMarkdown)
}

func executeProofBuild(ctx context.Context, w io.Writer, opts proof.Options, unsigned bool, keyDir string, asJSON, asMarkdown bool) error {
	root, err := proof.Toplevel(ctx, opts.Root)
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	opts.Root = root
	var key ed25519.PrivateKey
	if !unsigned {
		key, _, err = proof.LoadOrCreateKey(keyDir)
		if err != nil {
			return &runoutput.ExitError{Code: proof.ExitUsage, Err: fmt.Errorf("load signing key: %w", err)}
		}
		opts.Key = key
	}
	cert, err := proof.Build(ctx, opts)
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	outPath := proof.CertificatePath(root, opts.Output)
	if err := proof.Write(outPath, cert); err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: fmt.Errorf("write certificate: %w", err)}
	}
	switch {
	case asJSON:
		data, err := proof.Marshal(cert)
		if err != nil {
			return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
		}
		_, _ = w.Write(data)
	case asMarkdown:
		_, _ = io.WriteString(w, proof.RenderSummaryMarkdown(cert, nil))
	default:
		fmt.Fprintf(w, "Wrote %s\n\n%s", outPath, proof.FormatCertificate(cert))
	}
	return nil
}

func runProofVerifyCLI(cmd *cobra.Command, args []string) error {
	cwd, err := resolveProofCwd(cmd)
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	trusted, _ := cmd.Flags().GetStringArray("trust")
	allowUnsigned, _ := cmd.Flags().GetBool("allow-unsigned")
	rerun, _ := cmd.Flags().GetBool("rerun")
	rerunUntrusted, _ := cmd.Flags().GetBool("rerun-untrusted")
	strict, _ := cmd.Flags().GetBool("strict")
	timeoutSec, _ := cmd.Flags().GetInt("timeout")
	asJSON, _ := cmd.Flags().GetBool("json")
	asMarkdown, _ := cmd.Flags().GetBool("markdown")

	if timeoutSec < 0 {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: errors.New("--timeout must be non-negative")}
	}
	if asJSON && asMarkdown {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: errors.New("--json and --markdown are mutually exclusive")}
	}

	certArg := ""
	if len(args) == 1 {
		certArg = args[0]
	}
	certPath := resolveProofCertPath(cmd.Context(), cwd, certArg)
	opts := proof.VerifyOptions{
		Root:            cwd,
		CertificatePath: certPath,
		Trusted:         trusted,
		AllowUnsigned:   allowUnsigned,
		Rerun:           rerun,
		RerunUntrusted:  rerunUntrusted,
		Strict:          strict,
	}
	if timeoutSec > 0 {
		opts.CommandTimeout = time.Duration(timeoutSec) * time.Second
	}
	return executeProofVerify(cmd.Context(), cmd.OutOrStdout(), opts, asJSON, asMarkdown)
}

func executeProofVerify(ctx context.Context, w io.Writer, opts proof.VerifyOptions, asJSON, asMarkdown bool) error {
	rep, err := proof.Verify(ctx, opts)
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	switch {
	case asJSON:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
		}
	case asMarkdown:
		loaded, loadErr := proof.Load(opts.CertificatePath)
		if loadErr == nil {
			_, _ = io.WriteString(w, proof.RenderSummaryMarkdown(loaded.Certificate, rep))
		} else {
			_, _ = io.WriteString(w, proof.FormatVerifyReport(rep))
		}
	default:
		_, _ = io.WriteString(w, proof.FormatVerifyReport(rep))
	}
	if rep.ExitCode != proof.ExitPass {
		return &runoutput.ExitError{
			Code: rep.ExitCode,
			Err:  fmt.Errorf("proof verification %s (exit %d)", strings.ToLower(string(rep.Verdict)), rep.ExitCode),
		}
	}
	return nil
}

func runProofShowCLI(cmd *cobra.Command, args []string) error {
	cwd, err := resolveProofCwd(cmd)
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	asJSON, _ := cmd.Flags().GetBool("json")
	asMarkdown, _ := cmd.Flags().GetBool("markdown")
	if asJSON && asMarkdown {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: errors.New("--json and --markdown are mutually exclusive")}
	}
	certArg := ""
	if len(args) == 1 {
		certArg = args[0]
	}
	certPath := resolveProofCertPath(cmd.Context(), cwd, certArg)
	return executeProofShow(cmd.OutOrStdout(), certPath, asJSON, asMarkdown)
}

func executeProofShow(w io.Writer, certPath string, asJSON, asMarkdown bool) error {
	loaded, err := proof.Load(certPath)
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	switch {
	case asJSON:
		data, err := proof.Marshal(loaded.Certificate)
		if err != nil {
			return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
		}
		_, _ = w.Write(data)
	case asMarkdown:
		_, _ = io.WriteString(w, proof.RenderSummaryMarkdown(loaded.Certificate, nil))
	default:
		_, _ = io.WriteString(w, proof.FormatCertificate(loaded.Certificate))
	}
	return nil
}

func runProofKeyCLI(cmd *cobra.Command, _ []string) error {
	keyDirFlag, _ := cmd.Flags().GetString("key-dir")
	initKey, _ := cmd.Flags().GetBool("init")
	showPEM, _ := cmd.Flags().GetBool("pem")
	return executeProofKey(cmd.OutOrStdout(), resolveProofKeyDir(keyDirFlag), initKey, showPEM)
}

func executeProofKey(w io.Writer, keyDir string, initKey, showPEM bool) error {
	var (
		key     ed25519.PrivateKey
		created bool
		err     error
	)
	if initKey {
		key, created, err = proof.LoadOrCreateKey(keyDir)
	} else {
		key, err = proof.LoadKey(keyDir)
		if errors.Is(err, fs.ErrNotExist) {
			return &runoutput.ExitError{
				Code: proof.ExitUsage,
				Err:  fmt.Errorf("no signing key found in %s; run `atlas-agent proof key --init` or build a certificate to generate one", keyDir),
			}
		}
	}
	if err != nil {
		return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
	}
	pub := key.Public().(ed25519.PublicKey)
	if created {
		fmt.Fprintf(w, "Generated signing key in %s\n", keyDir)
	}
	fmt.Fprintf(w, "Key directory: %s\n", keyDir)
	fmt.Fprintf(w, "Fingerprint:   %s\n", proof.Fingerprint(pub))
	if showPEM {
		pemStr, err := proof.PublicKeyPEM(pub)
		if err != nil {
			return &runoutput.ExitError{Code: proof.ExitUsage, Err: err}
		}
		fmt.Fprintf(w, "\n%s", pemStr)
	}
	return nil
}

func resolveProofCertPath(ctx context.Context, cwd, arg string) string {
	if arg != "" {
		if filepath.IsAbs(arg) {
			return filepath.Clean(arg)
		}
		return filepath.Join(cwd, filepath.FromSlash(arg))
	}
	if top, err := proof.Toplevel(ctx, cwd); err == nil {
		return proof.CertificatePath(top, "")
	}
	return proof.CertificatePath(cwd, "")
}
