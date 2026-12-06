package supplychain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// LedgerVersion is the file format version of pins.json.
const LedgerVersion = 1

// maxLedgerBytes bounds what is read from a ledger file.
const maxLedgerBytes = 16 << 20

// ProjectLedgerRel is where the project ledger lives, relative to the
// project root. It is meant to be committed so a team shares its pins.
var ProjectLedgerRel = filepath.Join(".atlas", "supply-chain", "pins.json")

// Scope names a ledger.
type Scope string

const (
	// ScopeProject is the ledger inside the project.
	ScopeProject Scope = "project"
	// ScopeUser is the ledger in the user's data directory.
	ScopeUser Scope = "user"
)

// ParseScope reads a scope name; empty means the project scope.
func ParseScope(s string) (Scope, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "project":
		return ScopeProject, nil
	case "user", "global":
		return ScopeUser, nil
	}
	return "", fmt.Errorf("unknown scope %q (want project or user)", s)
}

// ItemKind says what a pinned item is.
type ItemKind string

const (
	// ItemMCPTool is one tool of an MCP server.
	ItemMCPTool ItemKind = "mcp"
	// ItemSkill is a skill directory.
	ItemSkill ItemKind = "skill"
	// ItemMode is a mode (subagent) file.
	ItemMode ItemKind = "mode"
)

// ToolPin is the approved state of one MCP tool.
type ToolPin struct {
	Hash     string       `json:"hash"`
	BodyHash string       `json:"body_hash"`
	Snapshot ToolSnapshot `json:"snapshot"`
	PinnedAt time.Time    `json:"pinned_at"`
}

// ServerPin is the approved state of one MCP server.
type ServerPin struct {
	Identity     ServerIdentity     `json:"identity"`
	IdentityHash string             `json:"identity_hash"`
	Tools        map[string]ToolPin `json:"tools"`
	PinnedAt     time.Time          `json:"pinned_at"`
}

// FilePin is the approved digest of one file of a skill or mode.
type FilePin struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

// ItemPin is the approved state of a skill or mode: every file, plus a digest
// over all of them.
type ItemPin struct {
	Path     string             `json:"path,omitempty"`
	Hash     string             `json:"hash"`
	Files    map[string]FilePin `json:"files"`
	PinnedAt time.Time          `json:"pinned_at"`
}

// Ledger is the content of one pins.json.
type Ledger struct {
	Version int                  `json:"version"`
	Servers map[string]ServerPin `json:"servers,omitempty"`
	Skills  map[string]ItemPin   `json:"skills,omitempty"`
	Modes   map[string]ItemPin   `json:"modes,omitempty"`
	// Acks records scanner findings a user has seen and accepted, by item
	// key, as finding fingerprints. A pin alone never silences a finding.
	Acks map[string][]string `json:"acks,omitempty"`
}

func newLedger() *Ledger {
	return &Ledger{
		Version: LedgerVersion,
		Servers: map[string]ServerPin{},
		Skills:  map[string]ItemPin{},
		Modes:   map[string]ItemPin{},
		Acks:    map[string][]string{},
	}
}

func (l *Ledger) clone() *Ledger {
	data, err := json.Marshal(l)
	if err != nil {
		return newLedger()
	}
	out := newLedger()
	if err := json.Unmarshal(data, out); err != nil {
		return newLedger()
	}
	out.normalize()
	return out
}

func (l *Ledger) normalize() {
	l.Version = LedgerVersion
	if l.Servers == nil {
		l.Servers = map[string]ServerPin{}
	}
	if l.Skills == nil {
		l.Skills = map[string]ItemPin{}
	}
	if l.Modes == nil {
		l.Modes = map[string]ItemPin{}
	}
	if l.Acks == nil {
		l.Acks = map[string][]string{}
	}
	for name, sp := range l.Servers {
		if sp.Tools == nil {
			sp.Tools = map[string]ToolPin{}
			l.Servers[name] = sp
		}
	}
	for k, v := range l.Acks {
		if len(v) == 0 {
			delete(l.Acks, k)
		}
	}
}

// Empty reports whether the ledger holds nothing.
func (l *Ledger) Empty() bool {
	return len(l.Servers) == 0 && len(l.Skills) == 0 && len(l.Modes) == 0 && len(l.Acks) == 0
}

// SafeRelPath reports whether p is a clean slash-separated relative path
// that stays inside its root: no absolute paths, drive letters, "..",
// backslashes, empty or "." elements, or control characters.
func SafeRelPath(p string) bool {
	if p == "" || len(p) > 1024 || strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if len(p) >= 2 && p[1] == ':' {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return path.Clean(p) == p
}

// validate rejects a ledger that cannot have been written by this package.
// Ledgers can come from a repository the user just cloned, so nothing in
// them is trusted until it is checked.
func (l *Ledger) validate() error {
	if l.Version != LedgerVersion {
		return fmt.Errorf("unsupported ledger version %d (this build reads version %d)", l.Version, LedgerVersion)
	}
	checkHash := func(what, h string) error {
		if !strings.HasPrefix(h, HashPrefix) || len(h) != len(HashPrefix)+64 {
			return fmt.Errorf("%s has a malformed hash %q", what, h)
		}
		return nil
	}
	for name, sp := range l.Servers {
		if name == "" {
			return errors.New("server pin with an empty name")
		}
		if err := checkHash("server "+name, sp.IdentityHash); err != nil {
			return err
		}
		for tool, tp := range sp.Tools {
			if tool == "" {
				return fmt.Errorf("server %s has a tool pin with an empty name", name)
			}
			if err := checkHash("tool "+name+"/"+tool, tp.Hash); err != nil {
				return err
			}
			if err := checkHash("tool "+name+"/"+tool+" body", tp.BodyHash); err != nil {
				return err
			}
		}
	}
	for kind, items := range map[string]map[string]ItemPin{"skill": l.Skills, "mode": l.Modes} {
		for name, ip := range items {
			if name == "" {
				return fmt.Errorf("%s pin with an empty name", kind)
			}
			if err := checkHash(kind+" "+name, ip.Hash); err != nil {
				return err
			}
			for rel, fp := range ip.Files {
				if !SafeRelPath(rel) {
					return fmt.Errorf("%s %s pins unsafe path %q", kind, name, rel)
				}
				if err := checkHash(kind+" "+name+"/"+rel, fp.Hash); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Store reads and writes one ledger file. It is safe for concurrent use;
// every update re-reads the file first so two Atlas processes do not lose
// each other's pins.
type Store struct {
	path string
	root string
	mu   sync.Mutex
}

// NewStore returns a store for the ledger file at path. If root is not
// empty the file must be inside it, symlinks resolved, or every operation
// fails: a project ledger must not be redirected out of the project.
func NewStore(path, root string) *Store {
	return &Store{path: filepath.Clean(path), root: root}
}

// ProjectStore returns the store of the project ledger of workDir.
func ProjectStore(workDir string) *Store {
	return NewStore(filepath.Join(workDir, ProjectLedgerRel), workDir)
}

// UserStore returns the store of the user ledger inside dataDir. A user
// ledger can sit anywhere under dataDir.
func UserStore(dataDir string) *Store {
	return NewStore(filepath.Join(dataDir, "supply-chain", "pins.json"), dataDir)
}

// Path returns the ledger file path.
func (s *Store) Path() string { return s.path }

// checkPath verifies that the ledger path, with symlinks resolved for its
// existing part, stays inside the root.
func (s *Store) checkPath() error {
	if s.root == "" {
		return nil
	}
	root, err := resolveExisting(s.root)
	if err != nil {
		return fmt.Errorf("resolve ledger root: %w", err)
	}
	resolved, err := resolveExisting(s.path)
	if err != nil {
		return fmt.Errorf("resolve ledger path: %w", err)
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("ledger path %s resolves outside %s", s.path, root)
	}
	if info, err := os.Lstat(s.path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("ledger path %s is not a regular file", s.path)
	}
	return nil
}

// resolveExisting makes p absolute and resolves symlinks in the part of it
// that exists, so a path that does not exist yet compares correctly with
// one that does.
func resolveExisting(p string) (string, error) {
	full, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	existing, rest := full, ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
	if resolved, err := filepath.EvalSymlinks(existing); err == nil {
		existing = resolved
	}
	return filepath.Join(existing, rest), nil
}

// Load reads the ledger. A missing file is an empty ledger.
func (s *Store) Load() (*Ledger, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() (*Ledger, error) {
	if err := s.checkPath(); err != nil {
		return nil, err
	}
	f, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return newLedger(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("open ledger: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLedgerBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	if len(data) > maxLedgerBytes {
		return nil, fmt.Errorf("ledger %s is larger than %d bytes", s.path, maxLedgerBytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return newLedger(), nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	l := newLedger()
	if err := dec.Decode(l); err != nil {
		return nil, fmt.Errorf("parse ledger %s: %w", s.path, err)
	}
	if err := l.validate(); err != nil {
		return nil, fmt.Errorf("invalid ledger %s: %w", s.path, err)
	}
	l.normalize()
	return l, nil
}

// Update loads the ledger, lets fn change it, and writes it back
// atomically. If fn returns an error nothing is written.
func (s *Store) Update(fn func(*Ledger) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPath(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create ledger directory: %w", err)
	}
	if err := s.checkPath(); err != nil {
		return err
	}
	unlock, err := lockFile(s.path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	l, err := s.load()
	if err != nil {
		return err
	}
	work := l.clone()
	if err := fn(work); err != nil {
		return err
	}
	work.normalize()
	if err := work.validate(); err != nil {
		return fmt.Errorf("refusing to write an invalid ledger: %w", err)
	}
	return s.write(work)
}

func (s *Store) write(l *Ledger) error {
	// Descriptions contain angle brackets; keep them readable in diffs.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(l); err != nil {
		return fmt.Errorf("encode ledger: %w", err)
	}
	data := buf.Bytes()
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create ledger directory: %w", err)
	}
	// The directory now exists, so the path can be checked for real.
	if err := s.checkPath(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".pins-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary ledger: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("write ledger: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("sync ledger: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close ledger: %w", err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		cleanup()
		return fmt.Errorf("chmod ledger: %w", err)
	}
	if err := renameWithRetry(tmpName, s.path); err != nil {
		cleanup()
		return fmt.Errorf("replace ledger: %w", err)
	}
	return nil
}

// ItemKey is the key under which an item's acknowledgements are stored.
func ItemKey(kind ItemKind, name string) string { return string(kind) + ":" + name }

// addAck merges fingerprints into the ack list of key.
func (l *Ledger) addAck(key string, fingerprints []string) {
	if len(fingerprints) == 0 {
		return
	}
	merged := slices.Clone(l.Acks[key])
	for _, fp := range fingerprints {
		if !slices.Contains(merged, fp) {
			merged = append(merged, fp)
		}
	}
	slices.Sort(merged)
	l.Acks[key] = merged
}
