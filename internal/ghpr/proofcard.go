package ghpr

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proof"
)

// proofCardTimeout bounds reading and re-checking a certificate. Verifying
// without re-running commands only reads git objects, so this is generous.
const proofCardTimeout = 30 * time.Second

// proofCardMarker is the card's first line, used to keep a body from
// receiving the card twice.
const proofCardMarker = "## Proof-Carrying Change Summary"

// ProofCard returns the markdown summary card of the repository's proof
// certificate, checked against the current tree, or "" when there is no
// certificate or anything about it cannot be read or built. The card is an
// addition to a pull request body: a failure here must never get in its way,
// so every error only skips the card.
func ProofCard(ctx context.Context, repoRoot string) (card string) {
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("Proof card skipped", "panic", r)
			card = ""
		}
	}()
	if strings.TrimSpace(repoRoot) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, proofCardTimeout)
	defer cancel()
	root, err := proof.Toplevel(ctx, repoRoot)
	if err != nil {
		return ""
	}
	certPath := proof.CertificatePath(root, proof.DefaultFile)
	loaded, err := proof.Load(certPath)
	if err != nil {
		return ""
	}
	// A failed check still yields a card: it shows the certificate as
	// recorded, without a verification column.
	rep, err := proof.Verify(ctx, proof.VerifyOptions{Root: root, CertificatePath: certPath, AllowUnsigned: true})
	if err != nil {
		slog.Debug("Proof certificate could not be verified for the PR card", "error", err)
		rep = nil
	}
	return strings.TrimSpace(proof.RenderSummaryMarkdown(loaded.Certificate, rep))
}

// AppendProofCard appends the proof card to a pull request body. The body is
// returned unchanged when there is no card or it is already present.
func AppendProofCard(ctx context.Context, repoRoot, body string) string {
	card := ProofCard(ctx, repoRoot)
	if card == "" || strings.Contains(body, proofCardMarker) {
		return body
	}
	body = strings.TrimRight(body, "\n")
	if body == "" {
		return card + "\n"
	}
	return body + "\n\n" + card + "\n"
}
