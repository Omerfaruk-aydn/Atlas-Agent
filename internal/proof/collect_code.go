package proof

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codeintel"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secrets"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/verification"
)

// Methods name the derivations a verifier recomputes. A method is bumped
// when its output for the same input changes.
const (
	MethodAPISurface = "go-api-surface/1"
	MethodSecretScan = "secret-scan/1"
	MethodMutation   = "changed-line-mutation/1"
)

const (
	// maxScanBlob bounds the files the secret scan reads.
	maxScanBlob = 1 << 20
	// defaultMutationMax and defaultMutationTimeout are the mutation bounds
	// when none are given.
	defaultMutationMax     = 8
	defaultMutationTimeout = 5 * time.Minute
	defaultMutationCommand = "go test -p 1 -count=1 ./..."
)

// APIDiffData is the exported Go API change between base and tree.
type APIDiffData struct {
	Packages []string `json:"packages"`
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Changed  []string `json:"changed"`
}

// Breaking reports whether existing callers may break.
func (d APIDiffData) Breaking() bool { return len(d.Removed)+len(d.Changed) > 0 }

func isGoSource(p string) bool {
	return strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go")
}

// computeAPIDiff compares the exported surface of every Go package directory
// with a changed non-test Go file, reading both versions from git objects.
// It returns nil when no Go source changed.
func computeAPIDiff(ctx context.Context, snap snapshot) (*APIDiffData, error) {
	dirs := map[string]bool{}
	for _, f := range snap.files {
		if isGoSource(f.Path) {
			dirs[path.Dir(f.Path)] = true
		}
	}
	if len(dirs) == 0 {
		return nil, nil
	}
	data := &APIDiffData{Packages: sortedKeys(dirs), Added: []string{}, Removed: []string{}, Changed: []string{}}
	for _, dir := range data.Packages {
		before, err := packageSurface(ctx, snap.root, snap.base, dir)
		if err != nil {
			return nil, err
		}
		after, err := packageSurface(ctx, snap.root, snap.tree, dir)
		if err != nil {
			return nil, err
		}
		for key, sig := range after {
			old, ok := before[key]
			switch {
			case !ok:
				data.Added = append(data.Added, dir+": "+sig)
			case old != sig:
				data.Changed = append(data.Changed, dir+": "+old+"  ->  "+sig)
			}
		}
		for key, sig := range before {
			if _, ok := after[key]; !ok {
				data.Removed = append(data.Removed, dir+": "+sig)
			}
		}
	}
	slices.Sort(data.Added)
	slices.Sort(data.Removed)
	slices.Sort(data.Changed)
	return data, nil
}

// packageSurface maps "kind|recv|name" to the declaration for the Go files
// directly inside dir of a tree-ish.
func packageSurface(ctx context.Context, root, treeish, dir string) (map[string]string, error) {
	blobs, err := treeDirBlobs(ctx, root, treeish, dir)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	tmp, err := os.MkdirTemp("", "atlas-proof-api-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	wrote := false
	for name, blob := range blobs {
		if !isGoSource(name) {
			continue
		}
		content, err := blobContent(ctx, root, blob)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(tmp, name), content, 0o600); err != nil {
			return nil, err
		}
		wrote = true
	}
	if !wrote {
		return out, nil
	}
	result, err := codeintel.APISurface(tmp, false)
	if err != nil {
		return nil, err
	}
	for _, pkg := range result.Packages {
		if filepath.Clean(pkg.Dir) != filepath.Clean(tmp) {
			continue
		}
		for _, s := range pkg.Symbols {
			out[s.Kind+"|"+s.Recv+"|"+s.Name] = s.Signature
		}
	}
	return out, nil
}

func (c *collector) collectAPIDiff() error {
	data, err := computeAPIDiff(c.ctx, c.snap)
	if err != nil {
		return fmt.Errorf("compute API diff: %w", err)
	}
	if data == nil {
		return nil
	}
	digest, err := DigestValue(data)
	if err != nil {
		return err
	}
	result := ResultPass
	var notes []string
	if data.Breaking() {
		result = ResultWarn
		notes = append(notes, "exported declarations were removed or changed; callers may break")
	}
	var subjects []string
	for _, f := range c.snap.files {
		if isGoSource(f.Path) {
			subjects = append(subjects, f.Path)
		}
	}
	c.add(Claim{
		ID:   "api-diff",
		Kind: KindAPIDiff,
		Statement: fmt.Sprintf("Exported Go API change: %d added, %d removed, %d changed across %d package(s)",
			len(data.Added), len(data.Removed), len(data.Changed), len(data.Packages)),
		Result:   result,
		Subjects: subjects,
		Data:     mustJSON(data),
		Evidence: []Evidence{{Type: EvidenceDerived, Method: MethodAPISurface, Digest: digest}},
		Notes:    notes,
	})
	return nil
}

// SecretScanData is the credential scan of the changed files.
type SecretScanData struct {
	FilesScanned int             `json:"files_scanned"`
	Skipped      []string        `json:"skipped"`
	Findings     []SecretFinding `json:"findings"`
}

// SecretFinding locates a possible credential without reproducing it.
type SecretFinding struct {
	File       string `json:"file"`
	Line       int    `json:"line"`
	Rule       string `json:"rule"`
	Confidence string `json:"confidence"`
}

// computeSecretScan runs the credential scanner over the certified content
// of every changed file (read from git objects, not the disk).
func computeSecretScan(ctx context.Context, snap snapshot) (SecretScanData, error) {
	data := SecretScanData{Skipped: []string{}, Findings: []SecretFinding{}}
	for _, f := range snap.present() {
		if f.Mode == "160000" || f.Mode == "120000" {
			continue // Submodule commits and symlinks have no scannable content.
		}
		content, err := blobContent(ctx, snap.root, f.Blob)
		if err != nil {
			return data, err
		}
		if len(content) > maxScanBlob || bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0 {
			data.Skipped = append(data.Skipped, f.Path)
			continue
		}
		data.FilesScanned++
		for _, finding := range secrets.ScanText(f.Path, string(content), secrets.Options{MinConfidence: secrets.ConfidenceMedium}) {
			data.Findings = append(data.Findings, SecretFinding{File: f.Path, Line: finding.Line, Rule: finding.Rule, Confidence: string(finding.Confidence)})
		}
	}
	slices.SortFunc(data.Findings, func(a, b SecretFinding) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	return data, nil
}

func (c *collector) collectSecrets() error {
	if len(c.snap.present()) == 0 {
		return nil
	}
	data, err := computeSecretScan(c.ctx, c.snap)
	if err != nil {
		return fmt.Errorf("scan changed files for credentials: %w", err)
	}
	digest, err := DigestValue(data)
	if err != nil {
		return err
	}
	result := ResultPass
	var notes []string
	high := slices.ContainsFunc(data.Findings, func(f SecretFinding) bool { return f.Confidence == string(secrets.ConfidenceHigh) })
	switch {
	case high:
		result = ResultFail
		notes = append(notes, "a changed file contains a high-confidence credential; remove and rotate it")
	case len(data.Findings) > 0:
		result = ResultWarn
		notes = append(notes, "possible credentials found; review each location")
	}
	subjects := make([]string, 0, len(c.snap.files))
	for _, f := range c.snap.present() {
		subjects = append(subjects, f.Path)
	}
	c.add(Claim{
		ID:        "secret-scan",
		Kind:      KindSecrets,
		Statement: fmt.Sprintf("Changed files contain no credentials (%d scanned, %d finding(s))", data.FilesScanned, len(data.Findings)),
		Result:    result,
		Subjects:  subjects,
		Data:      mustJSON(data),
		Evidence:  []Evidence{{Type: EvidenceDerived, Method: MethodSecretScan, Digest: digest}},
		Notes:     notes,
	})
	return nil
}

// MutationData records a changed-line mutation run and its settings, so the
// run can be repeated.
type MutationData struct {
	Command        string   `json:"command"`
	Max            int      `json:"max"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	Files          []string `json:"files"`
	Generated      int      `json:"generated"`
	Killed         int      `json:"killed"`
	Survived       int      `json:"survived"`
	Invalid        int      `json:"invalid"`
	Unsupported    int      `json:"unsupported"`
	Error          string   `json:"error,omitempty"`
}

// mutationChanges builds the changed-line input for the mutation engine:
// changed Go sources with the line numbers the change added.
func mutationChanges(ctx context.Context, snap snapshot) ([]verification.Change, []string, error) {
	var changes []verification.Change
	var files []string
	for _, f := range snap.present() {
		if !isGoSource(f.Path) {
			continue
		}
		lines, err := addedLines(ctx, snap.root, snap.base, snap.tree, f.Path)
		if err != nil {
			return nil, nil, err
		}
		if len(lines) == 0 {
			continue
		}
		// The engine compares the copied file with After, so After is the
		// file on disk (which may differ from the blob in line endings).
		after, err := os.ReadFile(filepath.Join(snap.root, filepath.FromSlash(f.Path)))
		if err != nil {
			return nil, nil, err
		}
		changes = append(changes, verification.Change{Path: f.Path, After: string(after), Lines: lines})
		files = append(files, f.Path)
	}
	return changes, files, nil
}

// runMutation executes the mutation run described by data's settings and
// fills in its counts.
func runMutation(ctx context.Context, snap snapshot, run Runner, data *MutationData) error {
	changes, files, err := mutationChanges(ctx, snap)
	if err != nil {
		return err
	}
	data.Files = nonNil(files)
	if len(changes) == 0 {
		return nil
	}
	report, err := verification.RunMutations(ctx, snap.root, changes, verification.MutationOptions{
		Max: data.Max, Timeout: time.Duration(data.TimeoutSeconds) * time.Second, Command: data.Command,
	}, verification.Runner(run))
	data.Generated, data.Killed, data.Survived = report.Generated, report.Killed, report.Survived
	data.Invalid, data.Unsupported = report.Invalid, report.Unsupported
	return err
}

func (c *collector) collectMutation() {
	opts := c.opts.Mutation
	data := MutationData{Command: opts.Command, Max: opts.Max, TimeoutSeconds: int(opts.Timeout / time.Second)}
	if data.Command == "" {
		data.Command = defaultMutationCommand
	}
	if data.Max <= 0 {
		data.Max = defaultMutationMax
	}
	if data.TimeoutSeconds <= 0 {
		data.TimeoutSeconds = int(defaultMutationTimeout / time.Second)
	}
	var notes []string
	result := ResultPass
	if err := runMutation(c.ctx, c.snap, c.opts.Runner, &data); err != nil {
		data.Error = err.Error()
		result = ResultFail
		notes = append(notes, "the mutation run did not complete: "+err.Error())
	}
	switch {
	case result == ResultFail:
	case data.Survived > 0:
		result = ResultFail
		notes = append(notes, fmt.Sprintf("%d mutant(s) of changed lines survived the tests", data.Survived))
	case len(data.Files) == 0:
		result = ResultWarn
		notes = append(notes, "no changed Go source lines to mutate")
	case data.Generated == 0 || data.Invalid > 0 || data.Unsupported > 0:
		result = ResultWarn
		notes = append(notes, fmt.Sprintf("mutation coverage is partial: generated=%d invalid=%d unsupported=%d", data.Generated, data.Invalid, data.Unsupported))
	}
	digest, err := DigestValue(data)
	if err != nil {
		digest = ""
	}
	c.add(Claim{
		ID:   "mutation",
		Kind: KindMutation,
		Statement: fmt.Sprintf("Tests kill every mutant of the changed lines (%d killed, %d survived of %d)",
			data.Killed, data.Survived, data.Generated),
		Result:   result,
		Subjects: data.Files,
		Data:     mustJSON(data),
		Evidence: []Evidence{{Type: EvidenceDerived, Method: MethodMutation, Command: data.Command, Digest: digest}},
		Notes:    notes,
	})
}
