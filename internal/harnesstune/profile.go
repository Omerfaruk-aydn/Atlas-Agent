package harnesstune

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
)

// File names of the tuned profile, relative to the project's .atlas
// directory.
const (
	// ProfileFile is the tuned profile: the overrides currently in force.
	ProfileFile = "tuned.json"
	// HistoryFile is the append-only log of every adoption and rollback.
	HistoryFile = "tuned.history.jsonl"

	profileVersion = 1
	maxHistory     = 500
)

// Profile is the contents of .atlas/tuned.json.
type Profile struct {
	Version   int       `json:"version"`
	Revision  string    `json:"revision"`
	UpdatedAt time.Time `json:"updated_at"`
	// Overrides are the tuned knob values. The configuration fragment the
	// config loader merges is derived from them by Fragment, so there is a
	// single source of truth.
	Overrides Overrides `json:"overrides"`
	// Options is the config fragment derived from Overrides, written so the
	// file is itself a valid Atlas config file: the loader reads it as one and
	// ignores the metadata keys. It is regenerated on every write and never
	// read back, so editing it by hand has no effect.
	Options json.RawMessage `json:"options,omitempty"`
}

// HistoryAction is what a history entry did.
type HistoryAction string

// The history actions.
const (
	ActionAdopt    HistoryAction = "adopt"
	ActionRollback HistoryAction = "rollback"
)

// HistoryEntry records one change of the profile.
type HistoryEntry struct {
	ID             string        `json:"id"`
	Time           time.Time     `json:"time"`
	Action         HistoryAction `json:"action"`
	Source         string        `json:"source"`
	RevisionBefore string        `json:"revision_before"`
	RevisionAfter  string        `json:"revision_after"`
	Before         Overrides     `json:"before"`
	After          Overrides     `json:"after"`
	Diff           []Change      `json:"diff"`
	// Report names the tuning report that justified an adoption.
	Report string `json:"report,omitempty"`
	// Evidence is a one-line summary of why an adoption was made.
	Evidence string `json:"evidence,omitempty"`
	// UndoOf is the entry a rollback reverted.
	UndoOf string `json:"undo_of,omitempty"`
}

// Store reads and writes the tuned profile of one project. Its methods are
// safe for concurrent use within the process.
type Store struct {
	dir string
	now func() time.Time
}

var storeLocks sync.Map

// NewStore returns the store under <workDir>/.atlas.
func NewStore(workDir string) *Store {
	return &Store{dir: filepath.Join(workDir, ".atlas"), now: time.Now}
}

// ProfilePath returns the path of the tuned profile.
func (s *Store) ProfilePath() string { return filepath.Join(s.dir, ProfileFile) }

// HistoryPath returns the path of the history log.
func (s *Store) HistoryPath() string { return filepath.Join(s.dir, HistoryFile) }

func (s *Store) lock() func() {
	v, _ := storeLocks.LoadOrStore(s.dir, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Load returns the profile in force. A project without a profile has an
// empty one with an empty revision.
func (s *Store) Load() (Profile, error) {
	data, err := os.ReadFile(s.ProfilePath())
	if errors.Is(err, fs.ErrNotExist) {
		return Profile{Version: profileVersion, Overrides: Overrides{}}, nil
	}
	if err != nil {
		return Profile{}, err
	}
	var p Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return Profile{}, fmt.Errorf("%s: %w", s.ProfilePath(), err)
	}
	p.Options = nil
	p.Overrides = p.Overrides.Normalize()
	if p.Overrides == nil {
		p.Overrides = Overrides{}
	}
	if err := p.Overrides.Validate(); err != nil {
		return Profile{}, fmt.Errorf("%s: %w", s.ProfilePath(), err)
	}
	return p, nil
}

// Fragment returns the config fragment the profile contributes, or nil when
// the project has no tuned overrides. This is what the config loader merges.
func (s *Store) Fragment() (json.RawMessage, error) {
	p, err := s.Load()
	if err != nil {
		return nil, err
	}
	if len(p.Overrides) == 0 {
		return nil, nil
	}
	frag, err := p.Overrides.Fragment()
	if err != nil {
		return nil, err
	}
	if err := ValidateFragment(frag); err != nil {
		return nil, err
	}
	return frag, nil
}

// LoadFragment is the hook the configuration loader calls: it returns the
// tuned fragment of the project at workDir, or nil.
func LoadFragment(workDir string) (json.RawMessage, error) {
	return NewStore(workDir).Fragment()
}

func (s *Store) write(p Profile) error {
	p.Version = profileVersion
	p.Options = nil
	if len(p.Overrides) > 0 {
		frag, err := p.Overrides.Fragment()
		if err != nil {
			return err
		}
		var doc struct {
			Options json.RawMessage `json:"options"`
		}
		if err := json.Unmarshal(frag, &doc); err != nil {
			return err
		}
		p.Options = doc.Options
	}
	if len(p.Overrides) == 0 {
		// An empty profile is no profile: remove the file so the project is
		// exactly as before tuning.
		if err := os.Remove(s.ProfilePath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return engineering.AtomicWrite(s.ProfilePath(), append(data, '\n'))
}

func (s *Store) appendHistory(e HistoryEntry) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.HistoryPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}

// History returns the log, oldest first. Unreadable lines are skipped.
func (s *Store) History() ([]HistoryEntry, error) {
	f, err := os.Open(s.HistoryPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []HistoryEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		var e HistoryEntry
		if json.Unmarshal(bytes.TrimSpace(sc.Bytes()), &e) == nil && e.ID != "" {
			out = append(out, e)
		}
	}
	if len(out) > maxHistory {
		out = out[len(out)-maxHistory:]
	}
	return out, sc.Err()
}

var revisionSeq atomic.Uint64

func (s *Store) revisionID() string {
	return fmt.Sprintf("%s-%d", s.now().UTC().Format("20060102-150405"), revisionSeq.Add(1))
}

// Adopt replaces the profile's overrides with after, validating them first,
// and logs the change. It refuses a no-op so the history holds only real
// changes.
func (s *Store) Adopt(after Overrides, source, report, evidence string) (HistoryEntry, error) {
	defer s.lock()()
	after = after.Normalize()
	if err := after.Validate(); err != nil {
		return HistoryEntry{}, err
	}
	frag, err := after.Fragment()
	if err != nil {
		return HistoryEntry{}, err
	}
	if err := ValidateFragment(frag); err != nil {
		return HistoryEntry{}, err
	}
	current, err := s.Load()
	if err != nil {
		return HistoryEntry{}, err
	}
	diff := Diff(current.Overrides, after)
	if len(diff) == 0 {
		return HistoryEntry{}, errors.New("the proposal does not change the tuned profile")
	}
	return s.commitLocked(current, after, HistoryEntry{Action: ActionAdopt, Source: source, Report: report, Evidence: evidence})
}

func (s *Store) commitLocked(current Profile, after Overrides, e HistoryEntry) (HistoryEntry, error) {
	now := s.now().UTC()
	rev := s.revisionID()
	e.ID, e.Time = "h-"+rev, now
	e.RevisionBefore, e.RevisionAfter = current.Revision, rev
	e.Before, e.After, e.Diff = current.Overrides.Clone(), after.Clone(), Diff(current.Overrides, after)
	if e.Before == nil {
		e.Before = Overrides{}
	}
	// History first: a crash between the two writes then leaves a logged
	// change that can be rolled back, never an unlogged one.
	if err := s.appendHistory(e); err != nil {
		return HistoryEntry{}, err
	}
	if err := s.write(Profile{Revision: rev, UpdatedAt: now, Overrides: after}); err != nil {
		return HistoryEntry{}, err
	}
	return e, nil
}

// Rollback reverts the profile. With an empty target it undoes the most
// recent adoption that has not been undone yet, so repeated rollbacks walk
// back through history. With a revision it restores the profile as it was
// right after that revision; the revision "none" clears every override.
func (s *Store) Rollback(target, source string) (HistoryEntry, error) {
	defer s.lock()()
	current, err := s.Load()
	if err != nil {
		return HistoryEntry{}, err
	}
	history, err := s.History()
	if err != nil {
		return HistoryEntry{}, err
	}
	var restore Overrides
	var undone string
	switch target {
	case "":
		undoneIDs := map[string]bool{}
		for _, h := range history {
			if h.UndoOf != "" {
				undoneIDs[h.UndoOf] = true
			}
		}
		found := false
		for i := len(history) - 1; i >= 0; i-- {
			h := history[i]
			if h.Action == ActionAdopt && !undoneIDs[h.ID] {
				restore, undone, found = h.Before, h.ID, true
				break
			}
		}
		if !found {
			return HistoryEntry{}, errors.New("there is no adoption left to roll back")
		}
	case "none":
		restore = Overrides{}
	default:
		found := false
		for _, h := range history {
			if h.RevisionAfter == target || h.ID == target {
				restore, found = h.After, true
			}
		}
		if !found {
			return HistoryEntry{}, fmt.Errorf("revision %q is not in the history", target)
		}
	}
	restore = restore.Normalize()
	if len(Diff(current.Overrides, restore)) == 0 {
		return HistoryEntry{}, errors.New("the profile already matches that state")
	}
	return s.commitLocked(current, restore, HistoryEntry{Action: ActionRollback, Source: source, UndoOf: undone, Evidence: "rolled back to " + targetLabel(target)})
}

func targetLabel(target string) string {
	if target == "" {
		return "the state before the last adoption"
	}
	return "revision " + target
}
