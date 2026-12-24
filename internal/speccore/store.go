package speccore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lock"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

var storeMu sync.Mutex

// withLock runs fn under the in-process store mutex and the cross-process
// advisory file lock under .atlas/specs.
func withLock(root string, fn func() error) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	lockDir := specRoot(root)
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release, err := lock.File(ctx, filepath.Join(lockDir, "specs.lock"))
	if err != nil {
		return fmt.Errorf("acquire specification store lock: %w", err)
	}
	defer release()
	return fn()
}

func specRoot(root string) string { return filepath.Join(root, filepath.FromSlash(Dir)) }

func specDir(root, id string) string { return filepath.Join(specRoot(root), id) }

func specPath(root, id string) string { return filepath.Join(specDir(root, id), SpecFile) }

func markdownPath(root, id string) string {
	return filepath.Join(specDir(root, id), MarkdownFile)
}

func historyDir(root, id string) string { return filepath.Join(specDir(root, id), HistoryDir) }

func historyPath(root, id string, version int) string {
	return filepath.Join(historyDir(root, id), fmt.Sprintf("%s-v%04d.json", id, version))
}

// SpecPath returns the canonical file path of one specification.
func SpecPath(root, id string) string { return specPath(root, id) }

// Load reads one specification by ID. It returns nil, nil when it does not
// exist. A malformed specification is an error rather than silently ignored.
func Load(root, id string) (*Spec, error) {
	id = strings.TrimSpace(id)
	if root == "" || workplan.IsAtlasHome(root) || !specIDPattern.MatchString(id) {
		return nil, nil
	}
	data, err := readBounded(specPath(root, id), MaxSpecBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse decodes and validates a specification document.
func Parse(data []byte) (*Spec, error) {
	var spec Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", SpecFile, err)
	}
	Normalize(&spec)
	if err := Validate(&spec); err != nil {
		return nil, fmt.Errorf("%s: %w", SpecFile, err)
	}
	spec.Digest = spec.DefinitionDigest()
	return &spec, nil
}

// List reads every specification under root, sorted by ID. The directory is
// created only on write; a missing directory is an empty list.
func List(root string) ([]*Spec, error) {
	if root == "" || workplan.IsAtlasHome(root) {
		return nil, nil
	}
	entries, err := os.ReadDir(specRoot(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	specs := make([]*Spec, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !specIDPattern.MatchString(entry.Name()) {
			continue
		}
		spec, err := Load(root, entry.Name())
		if err != nil {
			return nil, err
		}
		if spec != nil {
			specs = append(specs, spec)
		}
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].ID < specs[j].ID })
	return specs, nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", filepath.Base(path), limit>>10)
	}
	return os.ReadFile(path)
}

// Normalize canonicalizes the fields that are compared, hashed and stored.
func Normalize(s *Spec) {
	if s == nil {
		return
	}
	s.ID = strings.TrimSpace(s.ID)
	s.Title = strings.TrimSpace(s.Title)
	s.Summary = strings.TrimSpace(s.Summary)
	s.Goal = strings.TrimSpace(s.Goal)
	if s.Status == "" {
		s.Status = StatusDraft
	}
	s.Status = Status(strings.ToLower(strings.TrimSpace(string(s.Status))))
	s.NonGoals = trimList(s.NonGoals)
	s.Constraints = trimList(s.Constraints)
	s.Owners = trimList(s.Owners)
	s.Tags = trimList(s.Tags)
	s.Verify = normalizeCommands(s.Verify)
	s.Supersedes = strings.TrimSpace(s.Supersedes)
	s.SupersededBy = strings.TrimSpace(s.SupersededBy)
	s.ClosureNote = strings.TrimSpace(s.ClosureNote)
	for i := range s.Requirements {
		r := &s.Requirements[i]
		r.ID = strings.TrimSpace(r.ID)
		r.Title = strings.TrimSpace(r.Title)
		r.Text = strings.TrimSpace(r.Text)
		r.Priority = Priority(strings.ToLower(strings.TrimSpace(string(r.Priority))))
		if r.Priority == "" {
			r.Priority = PriorityShould
		}
		r.Acceptance = trimList(r.Acceptance)
		r.Verify = normalizeCommands(r.Verify)
		r.Inspect = trimList(r.Inspect)
		r.Paths = normalizePaths(r.Paths)
		r.DependsOn = trimList(r.DependsOn)
		r.Notes = strings.TrimSpace(r.Notes)
	}
	for i := range s.Decisions {
		d := &s.Decisions[i]
		d.ID = strings.TrimSpace(d.ID)
		d.Title = strings.TrimSpace(d.Title)
		d.Status = strings.ToLower(strings.TrimSpace(d.Status))
		if d.Status == "" {
			d.Status = DecisionAccepted
		}
		d.Context = strings.TrimSpace(d.Context)
		d.Choice = strings.TrimSpace(d.Choice)
		d.Rationale = strings.TrimSpace(d.Rationale)
		d.Alternatives = trimList(d.Alternatives)
		d.SupersededBy = strings.TrimSpace(d.SupersededBy)
	}
	for i := range s.Approvals {
		a := &s.Approvals[i]
		a.Digest = strings.TrimSpace(a.Digest)
		a.By = strings.TrimSpace(a.By)
		a.Mode = strings.ToLower(strings.TrimSpace(a.Mode))
		a.Note = strings.TrimSpace(a.Note)
	}
	for i := range s.Reviews {
		r := &s.Reviews[i]
		r.Digest = strings.TrimSpace(r.Digest)
		r.Verdict = strings.ToLower(strings.TrimSpace(r.Verdict))
		r.Findings = trimList(r.Findings)
		r.Reviewer = strings.TrimSpace(r.Reviewer)
	}
	for i := range s.Verifications {
		v := &s.Verifications[i]
		v.Digest = strings.TrimSpace(v.Digest)
		v.By = strings.TrimSpace(v.By)
		v.Note = strings.TrimSpace(v.Note)
		for j := range v.Evidence {
			v.Evidence[j] = trimEvidence(v.Evidence[j])
		}
	}
	for i := range s.Revisions {
		s.Revisions[i].Reason = strings.TrimSpace(s.Revisions[i].Reason)
	}
}

func trimEvidence(ev Evidence) Evidence {
	ev.ID = strings.TrimSpace(ev.ID)
	ev.Kind = strings.ToLower(strings.TrimSpace(ev.Kind))
	ev.Check = strings.TrimSpace(ev.Check)
	ev.Command = strings.Join(strings.Fields(ev.Command), " ")
	ev.Result = strings.ToLower(strings.TrimSpace(ev.Result))
	ev.Detail = strings.TrimSpace(ev.Detail)
	ev.RequirementIDs = normalizedRequirementIDs(ev.RequirementIDs)
	ev.Hash = strings.TrimSpace(ev.Hash)
	return ev
}

func trimList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if v := strings.TrimSpace(s); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeCommands(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, cmd := range in {
		v := strings.Join(strings.Fields(cmd), " ")
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizePaths(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		v := normalizePath(s)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizePath canonicalizes a project-relative path to forward slashes.
func normalizePath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	p = strings.TrimRight(p, "/")
	if p == "." {
		return ""
	}
	return p
}

// writeSpecLocked writes the canonical JSON and rendered Markdown view.
// Callers hold the store lock and have normalized the specification.
func writeSpecLocked(root string, s *Spec) error {
	Normalize(s)
	if err := Validate(s); err != nil {
		return err
	}
	s.Digest = s.DefinitionDigest()
	if err := os.MkdirAll(specDir(root, s.ID), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicWrite(specPath(root, s.ID), append(data, '\n')); err != nil {
		return err
	}
	return atomicWrite(markdownPath(root, s.ID), []byte(RenderMarkdown(s)))
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".spec-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func archiveLocked(root string, s *Spec) error {
	if s == nil {
		return nil
	}
	if err := os.MkdirAll(historyDir(root, s.ID), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(historyPath(root, s.ID, s.Version), append(data, '\n'))
}

// History returns the archived version numbers of a specification, ascending.
func History(root, id string) ([]int, error) {
	if !specIDPattern.MatchString(strings.TrimSpace(id)) {
		return nil, fmt.Errorf("invalid specification id %q", id)
	}
	entries, err := os.ReadDir(historyDir(root, id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix := id + "-v"
	var versions []int
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		num := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json")
		if v, err := strconv.Atoi(num); err == nil {
			versions = append(versions, v)
		}
	}
	sort.Ints(versions)
	return versions, nil
}

// LoadVersion reads one archived specification version.
func LoadVersion(root, id string, version int) (*Spec, error) {
	if !specIDPattern.MatchString(strings.TrimSpace(id)) {
		return nil, fmt.Errorf("invalid specification id %q", id)
	}
	data, err := readBounded(historyPath(root, id, version), MaxSpecBytes)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Create registers a new draft specification. If a specification with the same
// ID exists it is rejected unless replace is true, in which case the old
// version is archived first.
func Create(root string, input Spec, replace bool) (*Spec, error) {
	var created *Spec
	err := withLock(root, func() error {
		spec := input
		Normalize(&spec)
		now := time.Now()
		if spec.ID == "" {
			spec.ID = newSpecID(spec.Title, now)
		}
		if !specIDPattern.MatchString(spec.ID) {
			return fmt.Errorf("specification id %q must match %s", spec.ID, specIDPattern)
		}
		current, err := Load(root, spec.ID)
		if err != nil {
			return err
		}
		if current != nil && !replace {
			return fmt.Errorf("specification %s already exists (version %d, status %s); update or revise it instead", current.ID, current.Version, current.Status)
		}
		if spec.Supersedes != "" {
			if spec.Supersedes == spec.ID {
				return fmt.Errorf("specification %s cannot supersede itself", spec.ID)
			}
			previous, err := Load(root, spec.Supersedes)
			if err != nil {
				return err
			}
			if previous == nil {
				return fmt.Errorf("supersedes names unknown specification %q", spec.Supersedes)
			}
		}
		spec.Version = 1
		spec.Status = StatusDraft
		spec.Approvals, spec.Reviews, spec.Verifications, spec.Revisions = nil, nil, nil, nil
		spec.SupersededBy, spec.ClosureNote, spec.ClosedAt = "", "", 0
		spec.CreatedAt = now.Unix()
		spec.UpdatedAt = now.Unix()
		for i := range spec.Decisions {
			if spec.Decisions[i].At == 0 {
				spec.Decisions[i].At = now.Unix()
			}
		}
		if current != nil {
			if err := archiveLocked(root, current); err != nil {
				return err
			}
		}
		if err := writeSpecLocked(root, &spec); err != nil {
			return err
		}
		created = &spec
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// Update replaces a draft or in-review specification. Changing the definition
// sends it back to draft and requires a fresh review and approval.
func Update(root, id string, input Spec) (*Spec, error) {
	var updated *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		if current.Status != StatusDraft && current.Status != StatusInReview {
			return fmt.Errorf("specification %s version %d is %s; use revise to change an approved, implementing or verified specification", current.ID, current.Version, current.Status)
		}
		next := input
		Normalize(&next)
		next.ID = current.ID
		next.Version = current.Version
		next.CreatedAt = current.CreatedAt
		next.UpdatedAt = time.Now().Unix()
		next.Digest = next.DefinitionDigest()
		next.Approvals = current.Approvals
		next.Reviews = current.Reviews
		next.Verifications = current.Verifications
		next.Revisions = current.Revisions
		next.Supersedes = current.Supersedes
		next.SupersededBy = current.SupersededBy
		next.ClosureNote = current.ClosureNote
		next.ClosedAt = current.ClosedAt
		next.Status = current.Status
		if next.DefinitionDigest() != current.Digest {
			next.Status = StatusDraft
		}
		for i := range next.Decisions {
			if next.Decisions[i].At == 0 {
				if i < len(current.Decisions) && current.Decisions[i].ID == next.Decisions[i].ID {
					next.Decisions[i].At = current.Decisions[i].At
				} else {
					next.Decisions[i].At = next.UpdatedAt
				}
			}
		}
		if err := writeSpecLocked(root, &next); err != nil {
			return err
		}
		updated = &next
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// Revise creates the next version of an approved, implementing or verified
// specification. The previous version is archived, the definition must change,
// and the new version starts as a draft needing fresh review and approval.
func Revise(root, id string, input Spec, reason string) (*Spec, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("revise requires a reason explaining why the definition changed")
	}
	var revised *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		if current.Status.Terminal() {
			return fmt.Errorf("specification %s is %s and cannot be revised; create a new specification instead", current.ID, current.Status)
		}
		next := input
		Normalize(&next)
		next.ID = current.ID
		next.Version = current.Version + 1
		next.CreatedAt = current.CreatedAt
		next.UpdatedAt = time.Now().Unix()
		next.Status = StatusDraft
		next.Supersedes = current.Supersedes
		next.SupersededBy, next.ClosureNote, next.ClosedAt = "", "", 0
		next.Approvals, next.Reviews, next.Verifications = nil, nil, nil
		next.Revisions = append(append([]RevisionNote(nil), current.Revisions...), RevisionNote{
			Version: next.Version, Reason: reason, At: next.UpdatedAt,
		})
		next.Digest = next.DefinitionDigest()
		if next.Digest == current.Digest {
			return fmt.Errorf("specification %s revision %d has an identical definition digest; edit the definition before revising", current.ID, next.Version)
		}
		if err := archiveLocked(root, current); err != nil {
			return err
		}
		if err := writeSpecLocked(root, &next); err != nil {
			return err
		}
		revised = &next
		return nil
	})
	if err != nil {
		return nil, err
	}
	return revised, nil
}

// RecordReview stores an independent review verdict bound to the current
// definition digest. A passing review moves a draft to in_review; a failing
// review returns an in-review specification to draft.
func RecordReview(root, id, digest, verdict string, findings []string, reviewer string) (*Spec, error) {
	var reviewed *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		if digest != "" && digest != current.Digest {
			return fmt.Errorf("review names digest %s but the current definition digest is %s; reload the specification and review the current version", ShortDigest(digest), ShortDigest(current.Digest))
		}
		verdict = strings.ToLower(strings.TrimSpace(verdict))
		if verdict != VerdictPass && verdict != VerdictFail {
			return fmt.Errorf("review verdict must be %q or %q", VerdictPass, VerdictFail)
		}
		clean := trimList(findings)
		if len(clean) > 30 {
			clean = clean[:30]
		}
		if verdict == VerdictFail && len(clean) == 0 {
			return fmt.Errorf("a failing review must include at least one concrete finding")
		}
		if current.Status.Terminal() {
			return fmt.Errorf("specification %s version %d is %s and cannot be reviewed", current.ID, current.Version, current.Status)
		}
		current.Reviews = append(current.Reviews, Review{
			Digest: current.Digest, Verdict: verdict, Findings: clean,
			Reviewer: strings.TrimSpace(reviewer), At: time.Now().Unix(),
		})
		if verdict == VerdictPass && current.Status == StatusDraft {
			current.Status = StatusInReview
		}
		if verdict == VerdictFail && current.Status == StatusInReview {
			current.Status = StatusDraft
		}
		current.UpdatedAt = time.Now().Unix()
		if err := writeSpecLocked(root, current); err != nil {
			return err
		}
		reviewed = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return reviewed, nil
}

// Approve binds an approval to the current definition digest. Approval
// requires a clean lint and, unless mode is turbo, a passing independent
// review of the exact same digest.
func Approve(root, id, digest, by, mode, note string) (*Spec, error) {
	var approved *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		if digest != "" && digest != current.Digest {
			return fmt.Errorf("approval names digest %s but the current definition digest is %s; reload the specification and approve the current version", ShortDigest(digest), ShortDigest(current.Digest))
		}
		mode = strings.ToLower(strings.TrimSpace(mode))
		if mode == "" {
			mode = ApprovalAlways
		}
		switch mode {
		case ApprovalAlways, ApprovalAuto, ApprovalTurbo:
		default:
			return fmt.Errorf("unknown approval mode %q", mode)
		}
		errs, _ := SplitProblems(Lint(current))
		if len(errs) > 0 {
			return fmt.Errorf("the specification has %d lint error(s) and cannot be approved:\n%s", len(errs), FormatProblems(errs))
		}
		if current.Status.Terminal() {
			return fmt.Errorf("specification %s version %d is %s and cannot be approved", current.ID, current.Version, current.Status)
		}
		if current.Status == StatusApproved || current.Status == StatusImplementing || current.Status == StatusVerified {
			if _, ok := current.Approved(current.Digest); ok {
				approved = current
				return nil
			}
		}
		if mode != ApprovalTurbo {
			review, ok := current.LatestReview(current.Digest)
			if !ok || review.Verdict != VerdictPass {
				return fmt.Errorf("specification %s version %d needs a passing independent review of digest %s before approval; run review first", current.ID, current.Version, ShortDigest(current.Digest))
			}
		}
		if strings.TrimSpace(by) == "" {
			by = "auto"
		}
		now := time.Now().Unix()
		current.Approvals = append(current.Approvals, Approval{
			Digest: current.Digest, By: by, Mode: mode, Note: strings.TrimSpace(note), At: now,
		})
		current.Status = StatusApproved
		current.UpdatedAt = now
		if err := writeSpecLocked(root, current); err != nil {
			return err
		}
		approved = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return approved, nil
}

// AutoProceed reports whether a small, low-risk specification may be approved
// without asking the user. The rules are deterministic and never override a
// failed lint, a missing review or an inspection-only requirement.
func AutoProceed(s *Spec) (bool, string) {
	if s == nil {
		return false, "there is no specification"
	}
	const maxAutoRequirements = 12
	errs, _ := SplitProblems(Lint(s))
	if len(errs) > 0 {
		return false, fmt.Sprintf("the specification has %d lint error(s)", len(errs))
	}
	if len(s.Requirements) > maxAutoRequirements {
		return false, fmt.Sprintf("it has %d requirements (auto approval allows %d)", len(s.Requirements), maxAutoRequirements)
	}
	for _, req := range s.Requirements {
		if req.Priority == PriorityMust && len(req.Inspect) > 0 {
			return false, fmt.Sprintf("requirement %s has inspection-only criteria", req.ID)
		}
		for _, raw := range req.Paths {
			lower := strings.ToLower(normalizePath(raw))
			for _, sensitive := range sensitiveSpecPaths {
				if strings.Contains(lower, sensitive) {
					return false, fmt.Sprintf("requirement %s touches %s, a build, CI, dependency or credential path", req.ID, raw)
				}
			}
		}
	}
	return true, ""
}

var sensitiveSpecPaths = []string{
	".github/", ".gitlab-ci", ".circleci/", "dockerfile", "docker-compose", "go.mod", "go.sum",
	"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "cargo.toml", "cargo.lock",
	".env", ".ssh/", "secrets", "credentials", "id_rsa", ".npmrc", "makefile", "taskfile",
}

// Implement moves an approved or verified specification into implementation.
func Implement(root, id string) (*Spec, error) {
	var out *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		if current.Status.Terminal() {
			return fmt.Errorf("specification %s is %s and cannot be implemented", current.ID, current.Status)
		}
		if current.Status == StatusImplementing {
			out = current
			return nil
		}
		if current.Status != StatusApproved && current.Status != StatusVerified {
			return fmt.Errorf("specification %s version %d is %s; approve it before starting implementation", current.ID, current.Version, current.Status)
		}
		errs, _ := SplitProblems(Lint(current))
		if len(errs) > 0 {
			return fmt.Errorf("the specification has %d lint error(s); fix them before starting implementation:\n%s", len(errs), FormatProblems(errs))
		}
		if _, ok := current.Approved(current.Digest); !ok {
			return fmt.Errorf("specification %s has no approval bound to digest %s", current.ID, ShortDigest(current.Digest))
		}
		now := time.Now().Unix()
		current.Status = StatusImplementing
		current.UpdatedAt = now
		if err := writeSpecLocked(root, current); err != nil {
			return err
		}
		out = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Verify records passing evidence that proves every requirement and contract
// check of the current definition, snapshots linked files, and marks the
// specification verified. Re-verifying a verified specification refreshes the
// fingerprints after intended changes.
func Verify(root, id string, evidence []Evidence, note, by string) (*Spec, error) {
	var out *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		if current.Status.Terminal() {
			return fmt.Errorf("specification %s is %s and cannot be verified", current.ID, current.Status)
		}
		if _, ok := current.Approved(current.Digest); !ok {
			return fmt.Errorf("specification %s version %d is %s; approve digest %s before recording verification", current.ID, current.Version, current.Status, ShortDigest(current.Digest))
		}
		errs, _ := SplitProblems(Lint(current))
		if len(errs) > 0 {
			return fmt.Errorf("the specification has %d lint error(s); fix them before recording verification:\n%s", len(errs), FormatProblems(errs))
		}
		now := time.Now().Unix()
		recorded, err := prepareEvidence(evidence, now)
		if err != nil {
			return err
		}
		if err := bindVerificationRequirements(current, recorded); err != nil {
			return err
		}
		if err := checkVerificationEvidence(current, recorded); err != nil {
			return err
		}
		fingerprints, err := Fingerprints(root, current)
		if err != nil {
			return err
		}
		if strings.TrimSpace(by) == "" {
			by = "agent"
		}
		current.Verifications = append(current.Verifications, Verification{
			Digest: current.Digest, By: strings.TrimSpace(by), At: now,
			Note: strings.TrimSpace(note), Evidence: recorded, Fingerprints: fingerprints,
		})
		current.Status = StatusVerified
		current.UpdatedAt = now
		if err := writeSpecLocked(root, current); err != nil {
			return err
		}
		out = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func prepareEvidence(in []Evidence, now int64) ([]Evidence, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("evidence is required; record what was actually observed")
	}
	if len(in) > MaxEvidence {
		return nil, fmt.Errorf("at most %d evidence entries per verification", MaxEvidence)
	}
	out := make([]Evidence, 0, len(in))
	for i, raw := range in {
		if strings.TrimSpace(raw.Result) == "" {
			return nil, fmt.Errorf("evidence[%d]: result is required (pass, fail or info); record what was actually observed", i)
		}
		ev := NormalizeEvidence(raw, now)
		if ev.Kind == "" {
			return nil, fmt.Errorf("evidence[%d]: kind is required (command, test, debug, inspection or user)", i)
		}
		switch ev.Kind {
		case EvidenceCommand, EvidenceTest, EvidenceDebug:
			if strings.TrimSpace(ev.Command) == "" {
				return nil, fmt.Errorf("evidence[%d]: %s evidence requires the exact command that was run", i, ev.Kind)
			}
			if workplan.CheckProblem(ev.Command) != "" {
				return nil, fmt.Errorf("evidence[%d]: %s is not a runnable verification command", i, workplan.CheckProblem(ev.Command))
			}
		case EvidenceInspection, EvidenceUser:
			if strings.TrimSpace(ev.Detail) == "" {
				return nil, fmt.Errorf("evidence[%d]: %s evidence requires what was observed in detail", i, ev.Kind)
			}
		default:
			return nil, fmt.Errorf("evidence[%d]: unknown kind %q (command, test, debug, inspection or user)", i, ev.Kind)
		}
		if ev.Result == ResultFail {
			return nil, fmt.Errorf("evidence[%d] reports a failed result; fix the problem or revise the specification instead of verifying", i)
		}
		out = append(out, ev)
	}
	return out, nil
}

// bindVerificationRequirements links each evidence entry to the requirements
// it actually proves. Omitted IDs are inferred from the requirement's verify
// and inspect criteria; explicit IDs must be known and must be proven by the
// evidence, so a requirement cannot be certified by an unrelated command.
func bindVerificationRequirements(s *Spec, evidence []Evidence) error {
	known := make(map[string]bool, len(s.Requirements))
	for _, req := range s.Requirements {
		known[req.ID] = true
	}
	for i := range evidence {
		ev := &evidence[i]
		if ev.Result != ResultPass {
			continue
		}
		var matched []string
		for _, req := range s.Requirements {
			if evidenceSatisfiesRequirement(ev, req) {
				matched = append(matched, req.ID)
			}
		}
		explicit := normalizedRequirementIDs(ev.RequirementIDs)
		if len(explicit) > 0 {
			for _, id := range explicit {
				if !known[id] {
					return fmt.Errorf("evidence[%d] names unknown requirement %q", i, id)
				}
				if !slices.Contains(matched, id) {
					return fmt.Errorf("evidence[%d] is tagged with requirement %s but does not prove its verify, inspect or acceptance criteria", i, id)
				}
			}
			ev.RequirementIDs = explicit
		} else {
			ev.RequirementIDs = normalizedRequirementIDs(matched)
		}
		ev.Hash = EvidenceHash(*ev)
		if ev.ID == "" || strings.HasPrefix(ev.ID, "E-") {
			ev.ID = "E-" + strings.TrimPrefix(ev.Hash, "sha256:")[:10]
		}
	}
	return nil
}

func evidenceSatisfiesRequirement(ev *Evidence, req Requirement) bool {
	switch ev.Kind {
	case EvidenceCommand, EvidenceTest, EvidenceDebug:
		for _, cmd := range req.Verify {
			if workplan.Satisfies(ev.Command, cmd) {
				return true
			}
		}
	case EvidenceInspection, EvidenceUser:
		for _, criterion := range req.Inspect {
			if inspectionMatches(ev, criterion) {
				return true
			}
		}
		if len(req.Verify) == 0 && len(req.Inspect) == 0 && inspectionMatches(ev, req.Text) {
			return true
		}
	}
	return false
}

func inspectionMatches(ev *Evidence, criterion string) bool {
	want := normalizedWhitespace(criterion)
	return normalizedWhitespace(ev.Check) == want || strings.Contains(normalizedWhitespace(ev.Detail), want)
}

func checkVerificationEvidence(s *Spec, evidence []Evidence) error {
	var missing []string
	for _, req := range s.Requirements {
		for _, cmd := range req.Verify {
			if !hasCommandEvidence(evidence, cmd) {
				missing = append(missing, fmt.Sprintf("requirement %s command `%s`", req.ID, cmd))
			}
		}
		for _, criterion := range req.Inspect {
			if !hasInspectionEvidence(evidence, criterion) {
				missing = append(missing, fmt.Sprintf("requirement %s inspection of `%s`", req.ID, criterion))
			}
		}
		if len(req.Verify) == 0 && len(req.Inspect) == 0 && !hasInspectionEvidence(evidence, req.Text) {
			missing = append(missing, fmt.Sprintf("requirement %s evidence", req.ID))
		}
	}
	for _, cmd := range s.Verify {
		if !hasCommandEvidence(evidence, cmd) {
			missing = append(missing, fmt.Sprintf("contract check `%s`", cmd))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("specification %s is not proven yet; missing passing evidence for: %s", s.ID, strings.Join(missing, "; "))
	}
	return nil
}

func hasCommandEvidence(evidence []Evidence, required string) bool {
	for _, ev := range evidence {
		if ev.Result != ResultPass {
			continue
		}
		switch ev.Kind {
		case EvidenceCommand, EvidenceTest, EvidenceDebug:
			if workplan.Satisfies(ev.Command, required) {
				return true
			}
		}
	}
	return false
}

func hasInspectionEvidence(evidence []Evidence, criterion string) bool {
	want := normalizedWhitespace(criterion)
	for _, ev := range evidence {
		if ev.Result != ResultPass {
			continue
		}
		if ev.Kind != EvidenceInspection && ev.Kind != EvidenceUser {
			continue
		}
		if normalizedWhitespace(ev.Check) == want || strings.Contains(normalizedWhitespace(ev.Detail), want) {
			return true
		}
	}
	return false
}

// Supersede closes a specification because another one replaces it.
func Supersede(root, id, byID, note string) (*Spec, error) {
	var out *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		byID = strings.TrimSpace(byID)
		if byID == "" {
			return fmt.Errorf("supersede requires the replacement specification ID")
		}
		if byID == id {
			return fmt.Errorf("specification %s cannot supersede itself", id)
		}
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		replacement, err := Load(root, byID)
		if err != nil {
			return err
		}
		if replacement == nil {
			return fmt.Errorf("replacement specification %q does not exist", byID)
		}
		now := time.Now().Unix()
		current.Status = StatusSuperseded
		current.SupersededBy = byID
		current.ClosureNote = strings.TrimSpace(note)
		current.ClosedAt = now
		current.UpdatedAt = now
		if err := writeSpecLocked(root, current); err != nil {
			return err
		}
		if replacement.Supersedes != id {
			replacement.Supersedes = id
			replacement.UpdatedAt = now
			if err := writeSpecLocked(root, replacement); err != nil {
				return err
			}
		}
		out = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Deprecate closes a specification without a replacement.
func Deprecate(root, id, reason string) (*Spec, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("deprecate requires a reason")
	}
	var out *Spec
	err := withLock(root, func() error {
		id = strings.TrimSpace(id)
		current, err := Load(root, id)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("specification %q does not exist", id)
		}
		if current.Status == StatusDeprecated {
			out = current
			return nil
		}
		if current.Status == StatusSuperseded {
			return fmt.Errorf("specification %s is already superseded by %s", id, current.SupersededBy)
		}
		now := time.Now().Unix()
		current.Status = StatusDeprecated
		current.ClosureNote = reason
		current.ClosedAt = now
		current.UpdatedAt = now
		if err := writeSpecLocked(root, current); err != nil {
			return err
		}
		out = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
