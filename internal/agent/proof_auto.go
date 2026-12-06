package agent

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/outcome"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
)

// proofAutoTimeout bounds one automatic certificate build.
const proofAutoTimeout = 30 * time.Minute

// proofAutoRuns keeps one automatic build per repository at a time.
var proofAutoRuns sync.Map // repository root -> struct{}

// autoBuildProof builds and writes a proof certificate for the finished
// change when options.proof.auto_build_on_complete is on. It runs in the
// background, so a slow check never delays the end of the turn, and it never
// stages or commits the certificate. Every failure is only logged.
func (a *sessionAgent) autoBuildProof(ctx context.Context, sessionID string, reqs []outcome.Requirement) {
	if a.isSubAgent || a.taskContextConfig == nil || a.workingDir == "" {
		return
	}
	cfg := a.taskContextConfig.Config()
	if cfg == nil || cfg.Options == nil {
		return
	}
	proofCfg := cfg.Options.Proof
	if proofCfg == nil || !proofCfg.AutoBuildOnComplete {
		return
	}
	report := outcome.Summarize(reqs)
	opts := proof.Options{
		Root:           a.workingDir,
		Output:         proofCfg.OutputPath(),
		SessionID:      sessionID,
		Outcome:        &report,
		CommandTimeout: time.Duration(proofCfg.CommandTimeoutSeconds) * time.Second,
	}
	if proofCfg.Mutation {
		opts.Mutation = &proof.MutationOptions{}
	}
	if proofCfg.ShouldSign() {
		key, _, err := proof.LoadOrCreateKey(proofCfg.ResolvedKeyDir())
		if err != nil {
			slog.Warn("Proof certificate skipped: the signing key is unavailable", "error", err)
			return
		}
		opts.Key = key
	}
	go buildProofCertificate(context.WithoutCancel(ctx), opts)
}

// buildProofCertificate writes the certificate for opts unless the tree has
// no change or the existing certificate already covers it.
func buildProofCertificate(ctx context.Context, opts proof.Options) {
	ctx, cancel := context.WithTimeout(ctx, proofAutoTimeout)
	defer cancel()
	root, err := proof.Toplevel(ctx, opts.Root)
	if err != nil {
		return
	}
	if _, running := proofAutoRuns.LoadOrStore(root, struct{}{}); running {
		return
	}
	defer proofAutoRuns.Delete(root)

	exclude := []string{proof.AtlasDir}
	certPath := proof.CertificatePath(root, opts.Output)
	if rel, err := filepath.Rel(root, certPath); err == nil && !strings.HasPrefix(rel, "..") {
		exclude = append(exclude, filepath.ToSlash(rel))
	}
	base, err := proof.ResolveBase(ctx, root, opts.Base, !opts.NoMergeBase)
	if err != nil {
		return
	}
	tree, err := proof.WorkingTree(ctx, root, exclude)
	if err != nil {
		return
	}
	if changed, err := proof.ChangedFiles(ctx, root, base, tree, exclude); err != nil || len(changed) == 0 {
		return
	}
	if existing, err := proof.Load(certPath); err == nil && existing.Certificate.Subject.Tree == tree {
		return
	}
	opts.Root = root
	cert, err := proof.Build(ctx, opts)
	if err != nil {
		slog.Warn("Proof certificate could not be built", "error", err)
		return
	}
	if err := proof.Write(certPath, cert); err != nil {
		slog.Warn("Proof certificate could not be written", "path", certPath, "error", err)
	}
}
