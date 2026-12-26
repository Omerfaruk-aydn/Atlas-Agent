package secops

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	playbookStateVersion = 2
	maxCustomPlaybooks   = 200
	maxPlaybookFileBytes = 256 << 10
	maxPlaybookHistory   = 25
	maxSelectionHistory  = 50
)

// PlaybookState is the persisted outcome memory of the playbook library. It
// drives UCB selection and failure analysis, and is kept separate from run
// history so selecting and scoring playbooks never rewrites engagement data.
type PlaybookState struct {
	Version   int                     `json:"version"`
	UpdatedAt time.Time               `json:"updated_at,omitempty"`
	Stats     map[string]PlaybookStat `json:"stats"`
	// Contexts holds per-context outcome stats keyed by bucket
	// (phase:<phase>, asset:<asset_type>, category:<category>) and then
	// playbook id. Selection pools these with the global stats so a
	// playbook that works on APIs but not on networks is ranked correctly
	// without forgetting what it learned everywhere else.
	Contexts map[string]map[string]PlaybookStat `json:"contexts,omitempty"`
	// Selections records recent UCB selections for inspection and audit.
	Selections []PlaybookSelectionRecord `json:"selections,omitempty"`
}

// PlaybookSelectionRecord is one ranked selection made for an engagement
// context. History is bounded so state stays small.
type PlaybookSelectionRecord struct {
	At        time.Time `json:"at"`
	Target    string    `json:"target,omitempty"`
	AssetType string    `json:"asset_type,omitempty"`
	Phase     string    `json:"phase,omitempty"`
	Tags      []string  `json:"tags,omitempty"`
	Selected  []string  `json:"selected"`
}

// PlaybookStat aggregates outcome feedback for one playbook.
type PlaybookStat struct {
	PlaybookID     string            `json:"playbook_id"`
	Trials         int               `json:"trials"`
	Wins           int               `json:"wins"`
	NoFindings     int               `json:"no_findings"`
	Refuted        int               `json:"refuted"`
	FalsePositives int               `json:"false_positives"`
	Reward         float64           `json:"reward"`
	LastResult     string            `json:"last_result,omitempty"`
	LastPlayedAt   time.Time         `json:"last_played_at,omitempty"`
	History        []PlaybookOutcome `json:"history,omitempty"`
}

// Failures counts outcomes that did not confirm a finding.
func (s PlaybookStat) Failures() int {
	return s.NoFindings + s.Refuted + s.FalsePositives
}

// MeanReward returns the average reward across recorded trials.
func (s PlaybookStat) MeanReward() float64 {
	if s.Trials <= 0 {
		return 0
	}
	return s.Reward / float64(s.Trials)
}

// PlaybookOutcome is one recorded result of applying a playbook to a target
// or engagement phase.
type PlaybookOutcome struct {
	PlaybookID string    `json:"playbook_id"`
	Target     string    `json:"target,omitempty"`
	AssetType  string    `json:"asset_type,omitempty"`
	Phase      string    `json:"phase,omitempty"`
	Result     string    `json:"result"`
	Severity   string    `json:"severity,omitempty"`
	FindingKey string    `json:"finding_key,omitempty"`
	Note       string    `json:"note,omitempty"`
	Reward     float64   `json:"reward"`
	At         time.Time `json:"at"`
}

// PlaybooksDir holds the workspace playbook state and custom playbooks.
func (s *Store) PlaybooksDir() string {
	return filepath.Join(s.Dir(), "playbooks")
}

// CustomPlaybooksDir holds workspace-authored playbook definitions.
func (s *Store) CustomPlaybooksDir() string {
	return filepath.Join(s.PlaybooksDir(), "custom")
}

// PlaybookStatePath returns the file holding outcome statistics.
func (s *Store) PlaybookStatePath() string {
	return filepath.Join(s.PlaybooksDir(), "state.json")
}

func (s *Store) customPlaybookPath(id string) (string, error) {
	if !playbookIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid playbook id %q", id)
	}
	return filepath.Join(s.CustomPlaybooksDir(), id+".json"), nil
}

func newPlaybookState() PlaybookState {
	return PlaybookState{
		Version:  playbookStateVersion,
		Stats:    map[string]PlaybookStat{},
		Contexts: map[string]map[string]PlaybookStat{},
	}
}

func (s *Store) loadPlaybookStateLocked() (PlaybookState, error) {
	data, err := os.ReadFile(s.PlaybookStatePath())
	if errors.Is(err, os.ErrNotExist) {
		return newPlaybookState(), nil
	}
	if err != nil {
		return PlaybookState{}, fmt.Errorf("reading playbook state: %w", err)
	}
	state := newPlaybookState()
	if err := json.Unmarshal(data, &state); err != nil {
		return PlaybookState{}, fmt.Errorf("parsing playbook state: %w", err)
	}
	if state.Stats == nil {
		state.Stats = map[string]PlaybookStat{}
	}
	if state.Contexts == nil {
		state.Contexts = map[string]map[string]PlaybookStat{}
	}
	if state.Version <= 0 {
		state.Version = playbookStateVersion
	}
	return state, nil
}

func (s *Store) savePlaybookStateLocked(state PlaybookState) error {
	state.Version = playbookStateVersion
	if state.Stats == nil {
		state.Stats = map[string]PlaybookStat{}
	}
	if state.Contexts == nil {
		state.Contexts = map[string]map[string]PlaybookStat{}
	}
	if err := os.MkdirAll(s.PlaybooksDir(), 0o755); err != nil {
		return fmt.Errorf("creating playbooks directory: %w", err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.PlaybookStatePath(), append(data, '\n'))
}

// LoadPlaybookState returns the persisted outcome statistics. A missing
// state file is an empty state.
func (s *Store) LoadPlaybookState() (PlaybookState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadPlaybookStateLocked()
}

func (s *Store) loadCustomPlaybooksLocked() ([]Playbook, error) {
	entries, err := os.ReadDir(s.CustomPlaybooksDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading custom playbooks: %w", err)
	}
	if len(entries) > maxCustomPlaybooks {
		return nil, fmt.Errorf("custom playbook directory has more than %d files", maxCustomPlaybooks)
	}
	builtinIDs := map[string]bool{}
	for _, pb := range BuiltinPlaybooks() {
		builtinIDs[pb.ID] = true
	}
	out := make([]Playbook, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		path := filepath.Join(s.CustomPlaybooksDir(), entry.Name())
		info, statErr := entry.Info()
		if statErr != nil {
			return nil, fmt.Errorf("reading custom playbook %s: %w", entry.Name(), statErr)
		}
		if info.Size() > maxPlaybookFileBytes {
			return nil, fmt.Errorf("custom playbook %s exceeds %d bytes", entry.Name(), maxPlaybookFileBytes)
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, fmt.Errorf("reading custom playbook %s: %w", entry.Name(), readErr)
		}
		var pb Playbook
		if err := json.Unmarshal(data, &pb); err != nil {
			return nil, fmt.Errorf("parsing custom playbook %s: %w", entry.Name(), err)
		}
		pb.Source = PlaybookSourceCustom
		if err := ValidatePlaybook(&pb); err != nil {
			return nil, fmt.Errorf("custom playbook %s: %w", entry.Name(), err)
		}
		if builtinIDs[pb.ID] {
			return nil, fmt.Errorf("custom playbook %s reuses built-in id %q; derive a new id with based_on", entry.Name(), pb.ID)
		}
		if seen[pb.ID] {
			return nil, fmt.Errorf("duplicate custom playbook id %q", pb.ID)
		}
		seen[pb.ID] = true
		out = append(out, pb)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// LoadPlaybookLibrary returns the built-in playbooks followed by the
// workspace's custom playbooks, sorted by id.
func (s *Store) LoadPlaybookLibrary() ([]Playbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadPlaybookLibraryLocked()
}

func (s *Store) loadPlaybookLibraryLocked() ([]Playbook, error) {
	builtins := BuiltinPlaybooks()
	custom, err := s.loadCustomPlaybooksLocked()
	if err != nil {
		return nil, err
	}
	out := make([]Playbook, 0, len(builtins)+len(custom))
	out = append(out, builtins...)
	out = append(out, custom...)
	return out, nil
}

func findPlaybookInLibrary(library []Playbook, id string) (Playbook, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, pb := range library {
		if pb.ID == want {
			return pb, true
		}
	}
	return Playbook{}, false
}

// FindPlaybook looks up one playbook by id in the current library.
func (s *Store) FindPlaybook(id string) (Playbook, bool, error) {
	library, err := s.LoadPlaybookLibrary()
	if err != nil {
		return Playbook{}, false, err
	}
	pb, ok := findPlaybookInLibrary(library, id)
	return pb, ok, nil
}

// PlaybookExists reports whether the workspace library contains the id.
func (s *Store) PlaybookExists(id string) (bool, error) {
	_, ok, err := s.FindPlaybook(id)
	return ok, err
}

// SaveCustomPlaybook validates and stores a workspace playbook. Creating a
// new id starts at version 1; saving an existing id increments its version
// and preserves the original creation time. Built-in ids are reserved and
// must be refined through a derived id with based_on.
func (s *Store) SaveCustomPlaybook(pb Playbook) (Playbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveCustomPlaybookLocked(pb)
}

func (s *Store) saveCustomPlaybookLocked(pb Playbook) (Playbook, error) {
	pb.ID = strings.ToLower(strings.TrimSpace(pb.ID))
	pb.Source = PlaybookSourceCustom
	builtinIDs := map[string]bool{}
	for _, built := range BuiltinPlaybooks() {
		builtinIDs[built.ID] = true
	}
	if builtinIDs[pb.ID] {
		return Playbook{}, fmt.Errorf("playbook id %q is reserved by a built-in playbook; set a new pb-... id and based_on", pb.ID)
	}
	custom, err := s.loadCustomPlaybooksLocked()
	if err != nil {
		return Playbook{}, err
	}
	now := time.Now().UTC()
	var existing *Playbook
	for i := range custom {
		if custom[i].ID == pb.ID {
			existing = &custom[i]
			break
		}
	}
	if existing != nil {
		pb.Version = existing.Version + 1
		pb.CreatedAt = existing.CreatedAt
		if pb.BasedOn == "" {
			pb.BasedOn = existing.BasedOn
		}
	} else {
		pb.Version = 1
		pb.CreatedAt = now
	}
	pb.UpdatedAt = now
	if err := ValidatePlaybook(&pb); err != nil {
		return Playbook{}, err
	}
	if err := ValidatePlaybookSafety(pb); err != nil {
		return Playbook{}, err
	}
	if existing != nil {
		if err := s.archivePlaybookRevisionLocked(*existing); err != nil {
			return Playbook{}, err
		}
	}
	path, err := s.customPlaybookPath(pb.ID)
	if err != nil {
		return Playbook{}, err
	}
	if err := os.MkdirAll(s.CustomPlaybooksDir(), 0o755); err != nil {
		return Playbook{}, fmt.Errorf("creating custom playbook directory: %w", err)
	}
	data, err := json.MarshalIndent(pb, "", "  ")
	if err != nil {
		return Playbook{}, err
	}
	if err := writeFileAtomic(path, append(data, '\n')); err != nil {
		return Playbook{}, err
	}
	_ = s.appendAuditLocked(AuditEvent{Event: "playbook_saved", Status: fmt.Sprintf("v%d", pb.Version), Detail: pb.ID + " " + pb.Title})
	return pb, nil
}

// RecordPlaybookOutcome records one outcome for a playbook and returns its
// updated statistics. Confirmed findings earn reward 1; every other result
// earns 0, so failures lower the mean reward and the UCB exploration bonus
// gives under-tested playbooks another turn.
func (s *Store) RecordPlaybookOutcome(outcome PlaybookOutcome) (PlaybookStat, error) {
	outcome.PlaybookID = strings.ToLower(strings.TrimSpace(outcome.PlaybookID))
	if outcome.PlaybookID == "" {
		return PlaybookStat{}, fmt.Errorf("playbook_id is required")
	}
	result, err := ParsePlaybookResult(outcome.Result)
	if err != nil {
		return PlaybookStat{}, err
	}
	outcome.Result = result
	outcome.Target = strings.TrimSpace(outcome.Target)
	if len(outcome.Target) > 300 || strings.ContainsAny(outcome.Target, "\x00\r\n") {
		return PlaybookStat{}, fmt.Errorf("playbook outcome target is invalid or too long")
	}
	phase, err := NormalizePlaybookPhase(outcome.Phase, true)
	if err != nil {
		return PlaybookStat{}, err
	}
	outcome.Phase = phase
	assetType, err := normalizePlaybookAssetType(outcome.AssetType)
	if err != nil {
		return PlaybookStat{}, err
	}
	outcome.AssetType = assetType
	if raw := strings.TrimSpace(outcome.Severity); raw != "" {
		severity, sevErr := ParseSeverity(raw)
		if sevErr != nil {
			return PlaybookStat{}, sevErr
		}
		outcome.Severity = string(severity)
	}
	outcome.FindingKey = strings.TrimSpace(outcome.FindingKey)
	if len(outcome.FindingKey) > 128 || strings.ContainsAny(outcome.FindingKey, "\x00\r\n") {
		return PlaybookStat{}, fmt.Errorf("playbook outcome finding_key is invalid or too long")
	}
	outcome.Note = strings.TrimSpace(outcome.Note)
	if len(outcome.Note) > 1000 || strings.ContainsRune(outcome.Note, '\x00') {
		return PlaybookStat{}, fmt.Errorf("playbook outcome note is invalid or too long")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	library, err := s.loadPlaybookLibraryLocked()
	if err != nil {
		return PlaybookStat{}, err
	}
	pb, ok := findPlaybookInLibrary(library, outcome.PlaybookID)
	if !ok {
		return PlaybookStat{}, fmt.Errorf("unknown playbook %q", outcome.PlaybookID)
	}
	state, err := s.loadPlaybookStateLocked()
	if err != nil {
		return PlaybookStat{}, err
	}
	now := time.Now().UTC()
	outcome.At = now
	outcome.Reward = 0
	if result == PlaybookResultConfirmed {
		outcome.Reward = 1
	}
	stat := state.Stats[outcome.PlaybookID]
	applyPlaybookOutcome(&stat, outcome, now)
	state.Stats[outcome.PlaybookID] = stat
	for _, bucket := range playbookContextBuckets(pb, outcome) {
		if state.Contexts[bucket] == nil {
			state.Contexts[bucket] = map[string]PlaybookStat{}
		}
		ctxStat := state.Contexts[bucket][outcome.PlaybookID]
		applyPlaybookOutcome(&ctxStat, outcome, now)
		state.Contexts[bucket][outcome.PlaybookID] = ctxStat
	}
	state.UpdatedAt = now
	if err := s.savePlaybookStateLocked(state); err != nil {
		return PlaybookStat{}, err
	}
	return stat, nil
}
