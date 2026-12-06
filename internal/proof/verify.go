package proof

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
)

// Status is a verifier's judgement of one claim.
type Status string

const (
	// StatusPass means the claim's evidence checks out for this tree.
	StatusPass Status = "PASS"
	// StatusFail means the claim was recorded as failing, its evidence is
	// inconsistent, or a re-run contradicted it.
	StatusFail Status = "FAIL"
	// StatusStale means files the claim covers changed after certifying,
	// or an artifact it names changed since.
	StatusStale Status = "STALE"
)

// Exit codes of "proof verify", for CI.
const (
	// ExitPass means the certificate is valid, bound to the tree, and all
	// claims passed.
	ExitPass = 0
	// ExitFail means one or more claims failed or the certificate has a
	// non-signature integrity problem.
	ExitFail = 1
	// ExitStale means files or artifacts covered by the certificate changed
	// after it was built.
	ExitStale = 2
	// ExitInvalidSig means the signature is invalid, the certificate was
	// tampered with, the certificate is unsigned without --allow-unsigned,
	// or the signing key is not in the trusted set.
	ExitInvalidSig = 3
	// ExitUsage means the command could not run verification (invalid flags,
	// missing or unreadable certificate, not a git repository, or missing
	// base commit).
	ExitUsage = 4
)

// VerifyOptions configure Verify.
type VerifyOptions struct {
	// Root is any directory inside the repository. Empty means the
	// certificate's directory.
	Root string
	// CertificatePath is the certificate file. Required.
	CertificatePath string
	// Trusted lists accepted key fingerprints. When set, a certificate
	// signed by any other key fails.
	Trusted []string
	// AllowUnsigned accepts a certificate without a signature.
	AllowUnsigned bool
	// Rerun re-runs recorded commands (tests, mutation). Commands come from
	// the certificate, so they only run when the signature is valid and the
	// key is trusted, unless RerunUntrusted is set.
	Rerun          bool
	RerunUntrusted bool
	// Strict treats a recorded warning as a failure.
	Strict bool
	// Runner executes re-runs. Nil means ShellRunner.
	Runner Runner
	// CommandTimeout bounds each re-run. Zero means 10 minutes.
	CommandTimeout time.Duration
}

// FileDrift is a path whose content differs from the certified one.
type FileDrift struct {
	Path string `json:"path"`
	// Certified and Current are blob ids; empty means absent (or unchanged
	// from the base when the path is not in the certified file list).
	Certified string `json:"certified,omitempty"`
	Current   string `json:"current,omitempty"`
}

// TreeCheck is the binding between the certificate and the repository.
type TreeCheck struct {
	Certified string `json:"certified"`
	Current   string `json:"current"`
	Base      string `json:"base"`
	// Bound reports that the current tree is exactly the certified one.
	Bound bool `json:"bound"`
	// FilesMatch reports that the certificate's changed-file list equals
	// the one recomputed from git.
	FilesMatch bool        `json:"files_match"`
	Drift      []FileDrift `json:"drift,omitempty"`
}

// ClaimCheck is the verdict for one claim.
type ClaimCheck struct {
	ID        string    `json:"id"`
	Kind      ClaimKind `json:"kind"`
	Statement string    `json:"statement"`
	Recorded  Result    `json:"recorded"`
	Status    Status    `json:"status"`
	Reran     bool      `json:"reran,omitempty"`
	Notes     []string  `json:"notes,omitempty"`
}

// VerifyReport is the result of verifying a certificate.
type VerifyReport struct {
	Certificate string         `json:"certificate"`
	Verdict     Status         `json:"verdict"`
	ExitCode    int            `json:"exit_code"`
	Signature   SignatureCheck `json:"signature"`
	Tree        TreeCheck      `json:"tree"`
	Claims      []ClaimCheck   `json:"claims"`
	// Problems are certificate-level failures (signature, trust, exclusion
	// list, file list).
	Problems []string `json:"problems,omitempty"`
	Pass     int      `json:"pass"`
	Fail     int      `json:"fail"`
	Stale    int      `json:"stale"`
}

// Verify checks a certificate against the repository it sits in. It returns
// an error only when verification could not be carried out (unreadable
// certificate, no git repository, base commit missing); every finding about
// the certificate itself is in the report.
func Verify(ctx context.Context, opts VerifyOptions) (*VerifyReport, error) {
	if opts.CertificatePath == "" {
		return nil, errors.New("proof: CertificatePath is required")
	}
	loaded, err := Load(opts.CertificatePath)
	if err != nil {
		return nil, err
	}
	cert := loaded.Certificate
	start := opts.Root
	if start == "" {
		start = filepath.Dir(opts.CertificatePath)
	}
	root, err := Toplevel(ctx, start)
	if err != nil {
		return nil, err
	}
	if opts.Runner == nil {
		opts.Runner = ShellRunner
	}
	rep := &VerifyReport{Certificate: opts.CertificatePath, Claims: []ClaimCheck{}}

	rep.Signature = CheckSignature(loaded.Raw, cert.Signature, opts.Trusted)
	switch rep.Signature.Status {
	case SignatureInvalid:
		rep.Problems = append(rep.Problems, "signature: "+rep.Signature.Detail)
	case SignatureUnsigned:
		if !opts.AllowUnsigned {
			rep.Problems = append(rep.Problems, "the certificate is unsigned; pass --allow-unsigned to accept it")
		}
	case SignatureValid:
		if rep.Signature.Pinned && !rep.Signature.Trusted {
			rep.Problems = append(rep.Problems, "the certificate is signed by "+rep.Signature.Fingerprint+", which is not a trusted key")
		}
	}

	if problem := checkExclude(root, opts.CertificatePath, cert.Subject.Exclude); problem != "" {
		rep.Problems = append(rep.Problems, problem)
	}
	if format := objectFormat(ctx, root); cert.Subject.ObjectFormat != "" && format != cert.Subject.ObjectFormat {
		return nil, fmt.Errorf("the certificate uses %s object ids but this repository uses %s", cert.Subject.ObjectFormat, format)
	}
	if !commitExists(ctx, root, cert.Subject.Base) {
		return nil, fmt.Errorf("base commit %s is not in this clone; fetch full history (for GitHub Actions: actions/checkout with fetch-depth: 0)", cert.Subject.Base)
	}
	current, err := WorkingTree(ctx, root, cert.Subject.Exclude)
	if err != nil {
		return nil, fmt.Errorf("record working tree: %w", err)
	}
	files, err := ChangedFiles(ctx, root, cert.Subject.Base, current, cert.Subject.Exclude)
	if err != nil {
		return nil, err
	}
	rep.Tree = TreeCheck{Certified: cert.Subject.Tree, Current: current, Base: cert.Subject.Base, Bound: current == cert.Subject.Tree}
	rep.Tree.Drift = fileDrift(cert.Subject.Files, files)
	rep.Tree.FilesMatch = len(rep.Tree.Drift) == 0
	if rep.Tree.Bound && !rep.Tree.FilesMatch {
		rep.Problems = append(rep.Problems, "the certificate's changed-file list does not match the certified tree")
	}
	if !rep.Tree.Bound && rep.Tree.FilesMatch {
		// Same changed blobs but a different tree means a mode or another
		// path outside the list changed; treat the whole tree as drifted.
		rep.Tree.Drift = []FileDrift{{Path: "(tree)", Certified: cert.Subject.Tree, Current: current}}
	}
	drifted := map[string]bool{}
	for _, d := range rep.Tree.Drift {
		drifted[d.Path] = true
	}

	rerunAllowed := rep.Signature.Status == SignatureValid && (rep.Signature.Trusted || opts.RerunUntrusted) ||
		rep.Signature.Status == SignatureUnsigned && opts.RerunUntrusted
	if opts.Rerun && !rerunAllowed {
		rep.Problems = append(rep.Problems, "re-run refused: recorded commands only run from a validly signed certificate whose key is trusted (pin it with --trust, or accept the risk with --rerun-untrusted)")
	}
	v := verifier{
		ctx: ctx, opts: opts, cert: cert, rep: rep, drifted: drifted,
		snap:  snapshot{root: root, base: cert.Subject.Base, tree: current, exclude: cert.Subject.Exclude, files: files},
		rerun: opts.Rerun && rerunAllowed && rep.Tree.Bound,
	}
	for _, claim := range cert.Claims {
		check := v.check(claim)
		rep.Claims = append(rep.Claims, check)
		switch check.Status {
		case StatusPass:
			rep.Pass++
		case StatusFail:
			rep.Fail++
		case StatusStale:
			rep.Stale++
		}
	}
	sigFailed := rep.Signature.Status == SignatureInvalid ||
		(rep.Signature.Status == SignatureUnsigned && !opts.AllowUnsigned) ||
		(rep.Signature.Status == SignatureValid && rep.Signature.Pinned && !rep.Signature.Trusted)
	switch {
	case sigFailed:
		rep.Verdict, rep.ExitCode = StatusFail, ExitInvalidSig
	case len(rep.Problems) > 0 || rep.Fail > 0:
		rep.Verdict, rep.ExitCode = StatusFail, ExitFail
	case !rep.Tree.Bound || rep.Stale > 0:
		rep.Verdict, rep.ExitCode = StatusStale, ExitStale
	default:
		rep.Verdict, rep.ExitCode = StatusPass, ExitPass
	}
	return rep, nil
}

// checkExclude allows only the Atlas directory and the certificate's own
// path to be left out of the tree, so an edited exclusion list cannot hide
// changed files from the binding.
func checkExclude(root, certPath string, exclude []string) string {
	allowed := []string{AtlasDir, DefaultFile}
	if abs, err := filepath.Abs(certPath); err == nil {
		if rel, ok := certificateRel(root, abs); ok {
			allowed = append(allowed, rel)
		}
	}
	for _, path := range exclude {
		if !slices.Contains(allowed, path) {
			return fmt.Sprintf("the certificate excludes %q from the tree; only %s and the certificate file may be excluded", path, AtlasDir)
		}
	}
	return ""
}

// fileDrift compares the certified changed files with the current ones.
// Both lists are relative to the same base commit, so any difference is a
// file that changed after certifying.
func fileDrift(certified, current []File) []FileDrift {
	before := map[string]File{}
	for _, f := range certified {
		before[f.Path] = f
	}
	now := map[string]File{}
	for _, f := range current {
		now[f.Path] = f
	}
	var drift []FileDrift
	for p, f := range before {
		g, ok := now[p]
		if !ok || g.Blob != f.Blob || g.BaseBlob != f.BaseBlob || g.Mode != f.Mode || g.Status != f.Status {
			drift = append(drift, FileDrift{Path: p, Certified: f.Blob, Current: g.Blob})
		}
	}
	for p, g := range now {
		if _, ok := before[p]; !ok {
			drift = append(drift, FileDrift{Path: p, Certified: g.BaseBlob, Current: g.Blob})
		}
	}
	slices.SortFunc(drift, func(a, b FileDrift) int { return strings.Compare(a.Path, b.Path) })
	return drift
}

type verifier struct {
	ctx     context.Context
	opts    VerifyOptions
	cert    *Certificate
	rep     *VerifyReport
	snap    snapshot
	drifted map[string]bool
	rerun   bool
}

func (v *verifier) stale(claim Claim) bool {
	if v.rep.Tree.Bound {
		return false
	}
	if len(claim.Subjects) == 0 {
		return true
	}
	if v.drifted["(tree)"] {
		return true
	}
	return slices.ContainsFunc(claim.Subjects, func(s string) bool { return v.drifted[s] })
}

func (v *verifier) check(claim Claim) ClaimCheck {
	check := ClaimCheck{ID: claim.ID, Kind: claim.Kind, Statement: claim.Statement, Recorded: claim.Result, Status: StatusPass}
	fail := func(note string) {
		check.Status = StatusFail
		check.Notes = append(check.Notes, note)
	}
	switch claim.Result {
	case ResultFail:
		fail("recorded result is fail")
	case ResultWarn:
		if v.opts.Strict {
			fail("recorded result is warn (strict mode)")
		} else {
			check.Notes = append(check.Notes, "recorded result is warn")
		}
	case ResultPass:
	default:
		fail(fmt.Sprintf("unknown recorded result %q", claim.Result))
	}
	if len(claim.Evidence) == 0 {
		fail("the claim carries no evidence")
	}
	if v.stale(claim) {
		if check.Status != StatusFail {
			check.Status = StatusStale
		}
		check.Notes = append(check.Notes, "files this claim covers changed after certifying")
		return check
	}
	for _, ev := range claim.Evidence {
		switch ev.Type {
		case EvidenceCommand:
			v.checkCommand(claim, ev, &check, fail)
		case EvidenceDerived:
			v.checkDerived(claim, ev, &check, fail)
		case EvidenceArtifact:
			v.checkArtifact(ev, &check)
		default:
			fail(fmt.Sprintf("unknown evidence type %q", ev.Type))
		}
	}
	return check
}

func (v *verifier) checkCommand(claim Claim, ev Evidence, check *ClaimCheck, fail func(string)) {
	if ev.ExitCode == nil {
		fail(fmt.Sprintf("`%s` did not finish when it was certified", ev.Command))
		return
	}
	if claim.Kind == KindTest && claim.Result == ResultPass && *ev.ExitCode != 0 {
		fail(fmt.Sprintf("recorded pass contradicts exit code %d", *ev.ExitCode))
		return
	}
	if !v.rerun {
		return
	}
	if check.Reran && slices.Contains(check.Notes, "re-ran `"+ev.Command+"`") {
		return
	}
	got, err := runCommand(v.ctx, v.opts.Runner, v.snap.root, ev.Dir, ev.Command, v.opts.CommandTimeout)
	check.Reran = true
	if err != nil {
		fail("re-run failed to complete: " + err.Error())
		return
	}
	check.Notes = append(check.Notes, "re-ran `"+ev.Command+"`")
	if *got.ExitCode != *ev.ExitCode {
		fail(fmt.Sprintf("re-run of `%s` exited %d, certified %d", ev.Command, *got.ExitCode, *ev.ExitCode))
		return
	}
	if got.OutputDigest == ev.OutputDigest {
		check.Notes = append(check.Notes, "re-run output is byte-identical")
	} else {
		check.Notes = append(check.Notes, "re-run exit code matches; output differs (timings and paths usually do)")
	}
}

func (v *verifier) checkDerived(claim Claim, ev Evidence, check *ClaimCheck, fail func(string)) {
	var recordedDigest string
	if len(claim.Data) > 0 {
		digest, err := ContentDigestOfValue(claim.Data)
		if err != nil {
			fail("claim data cannot be canonicalized: " + err.Error())
			return
		}
		recordedDigest = digest
	}
	if ev.Method != MethodMutation && recordedDigest != ev.Digest {
		fail("claim data does not match its evidence digest")
		return
	}
	var recomputed any
	var err error
	switch ev.Method {
	case MethodAPISurface:
		var data *APIDiffData
		data, err = computeAPIDiff(v.ctx, v.snap)
		recomputed = data
	case MethodSecretScan:
		recomputed, err = computeSecretScan(v.ctx, v.snap)
	case MethodMutation:
		v.checkMutation(claim, check, fail)
		return
	default:
		if v.cert.Generator.Version != version.Version {
			check.Status = worse(check.Status, StatusStale)
			check.Notes = append(check.Notes, fmt.Sprintf("method %s is unknown to this version; certified by %s", ev.Method, v.cert.Generator.Version))
			return
		}
		fail(fmt.Sprintf("unknown derivation method %q", ev.Method))
		return
	}
	if err != nil {
		fail("could not recompute " + ev.Method + ": " + err.Error())
		return
	}
	digest, err := DigestValue(recomputed)
	if err != nil {
		fail(err.Error())
		return
	}
	if digest == ev.Digest {
		check.Notes = append(check.Notes, "recomputed from git objects: identical")
		return
	}
	if !v.rep.Tree.Bound {
		// The derivation reads the current changed-file set, so a tree that
		// drifted explains a different result: the claim is stale, not
		// contradicted.
		check.Status = worse(check.Status, StatusStale)
		check.Notes = append(check.Notes, "recomputed result differs because the tree changed after certifying")
		return
	}
	if v.cert.Generator.Version != version.Version {
		check.Status = worse(check.Status, StatusStale)
		check.Notes = append(check.Notes, fmt.Sprintf("recomputed result differs; certified by %s %s, verified by %s", v.cert.Generator.Name, v.cert.Generator.Version, version.Version))
		return
	}
	fail("recomputed result differs from the certified one")
}

func (v *verifier) checkMutation(claim Claim, check *ClaimCheck, fail func(string)) {
	var recorded MutationData
	if err := json.Unmarshal(claim.Data, &recorded); err != nil {
		fail("mutation data is unreadable: " + err.Error())
		return
	}
	if claim.Result == ResultPass && (recorded.Survived > 0 || recorded.Error != "") {
		fail("recorded pass contradicts the mutation counts")
		return
	}
	if !v.rerun {
		return
	}
	again := MutationData{Command: recorded.Command, Max: recorded.Max, TimeoutSeconds: recorded.TimeoutSeconds}
	check.Reran = true
	if err := runMutation(v.ctx, v.snap, v.opts.Runner, &again); err != nil {
		fail("mutation re-run did not complete: " + err.Error())
		return
	}
	if again.Generated != recorded.Generated || again.Killed != recorded.Killed || again.Survived != recorded.Survived || again.Invalid != recorded.Invalid {
		fail(fmt.Sprintf("mutation re-run found %d killed, %d survived of %d; certified %d killed, %d survived of %d",
			again.Killed, again.Survived, again.Generated, recorded.Killed, recorded.Survived, recorded.Generated))
		return
	}
	check.Notes = append(check.Notes, "mutation re-run reproduced the certified counts")
}

func (v *verifier) checkArtifact(ev Evidence, check *ClaimCheck) {
	label := ev.Source
	if label == "" {
		label = "artifact"
	}
	if ev.Path == "" {
		check.Notes = append(check.Notes, label+": embedded record, covered by the certificate digest")
		return
	}
	data, err := os.ReadFile(filepath.Join(v.snap.root, filepath.FromSlash(ev.Path)))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		check.Notes = append(check.Notes, label+" ("+ev.Path+") is not present here; covered by the certificate digest only")
	case err != nil:
		check.Notes = append(check.Notes, label+" could not be read: "+err.Error())
	case DigestBytes(data) != ev.Digest:
		check.Status = worse(check.Status, StatusStale)
		check.Notes = append(check.Notes, label+" ("+ev.Path+") changed after certifying")
	default:
		check.Notes = append(check.Notes, label+" digest matches")
	}
}

// worse returns the more severe status: FAIL over STALE over PASS.
func worse(a, b Status) Status {
	rank := map[Status]int{StatusPass: 0, StatusStale: 1, StatusFail: 2}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// ContentDigestOfValue returns the digest of a JSON value's canonical form.
func ContentDigestOfValue(raw json.RawMessage) (string, error) {
	data, err := Canonical(raw)
	if err != nil {
		return "", err
	}
	return DigestBytes(data), nil
}
