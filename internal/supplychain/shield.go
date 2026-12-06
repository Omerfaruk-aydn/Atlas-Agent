package supplychain

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// UnpinnedPolicy says what happens to an item the ledger has never seen.
type UnpinnedPolicy string

const (
	// UnpinnedAllow loads new items and leaves them unpinned.
	UnpinnedAllow UnpinnedPolicy = "allow"
	// UnpinnedPrompt holds new items until the user approves them.
	UnpinnedPrompt UnpinnedPolicy = "prompt"
	// UnpinnedPin records the first-seen state of a new MCP server and its
	// tools as the pin (trust on first use), so later changes are caught.
	// Tools a server adds after it was pinned are held like UnpinnedPrompt,
	// and skills and modes, which the agent itself can write, are treated
	// like UnpinnedAllow: they are never pinned without the user.
	UnpinnedPin UnpinnedPolicy = "pin"
)

// Settings control the shield. The zero value is not useful; start from
// DefaultSettings.
type Settings struct {
	// Enabled turns the shield on. When off every item loads and nothing
	// is pinned or scanned.
	Enabled bool
	// Unpinned is the policy for items not in the ledger.
	Unpinned UnpinnedPolicy
	// BlockSeverity is the lowest finding severity that blocks an item
	// the user has not acknowledged. SeverityNone never blocks.
	BlockSeverity Severity
	// ScanResults scans MCP tool results for injection markers.
	ScanResults bool
	// ResultTagSeverity is the lowest severity that tags a result as
	// untrusted. SeverityNone never tags.
	ResultTagSeverity Severity
	// TrustProjectAcks lets the project ledger acknowledge scanner
	// findings. Off by default: a cloned repository must not be able to
	// silence the scanner for its own content.
	TrustProjectAcks bool
}

// DefaultSettings returns the shipped defaults.
func DefaultSettings() Settings {
	return Settings{
		Enabled:           true,
		Unpinned:          UnpinnedPin,
		BlockSeverity:     SeverityHigh,
		ScanResults:       true,
		ResultTagSeverity: SeverityMedium,
	}
}

func (s Settings) normalized() Settings {
	switch s.Unpinned {
	case UnpinnedAllow, UnpinnedPrompt, UnpinnedPin:
	default:
		s.Unpinned = UnpinnedPin
	}
	return s
}

// Status is the relation of a loaded item to its pin.
type Status string

const (
	// StatusPinned means the item matches its pin.
	StatusPinned Status = "pinned"
	// StatusUnpinned means the ledger has no entry for the item.
	StatusUnpinned Status = "unpinned"
	// StatusChanged means the item differs from its pin.
	StatusChanged Status = "changed"
	// StatusRenamed means a tool has the body of a pinned tool that is now
	// missing, under a new name.
	StatusRenamed Status = "renamed"
	// StatusServerChanged means the server is started or reached
	// differently than when it was pinned.
	StatusServerChanged Status = "server_changed"
	// StatusRemoved is a pinned item that is no longer present.
	StatusRemoved Status = "removed"
)

// ItemState is what the shield knows about one loaded item.
type ItemState struct {
	Key    string   `json:"key"`
	Kind   ItemKind `json:"kind"`
	Server string   `json:"server,omitempty"`
	// Name is the tool, skill or mode name; empty for a server.
	Name        string   `json:"name,omitempty"`
	Status      Status   `json:"status"`
	Blocked     bool     `json:"blocked"`
	Reasons     []string `json:"reasons,omitempty"`
	RenamedFrom string   `json:"renamed_from,omitempty"`
	Hash        string   `json:"hash,omitempty"`
	PinScope    Scope    `json:"pin_scope,omitempty"`
	Changes     []Change `json:"changes,omitempty"`
	// Findings are all scanner findings; Blocking are the ones that
	// block (at or above the block severity and not acknowledged).
	Findings []Finding `json:"findings,omitempty"`
	Blocking []Finding `json:"blocking,omitempty"`
}

// ToolVerdict is the decision for one tool of a server.
type ToolVerdict struct {
	// Index is the position of the tool in the list given to CheckServer.
	Index   int
	Tool    ToolSpec
	State   ItemState
	Allowed bool
}

// ServerReport is the result of checking one MCP server.
type ServerReport struct {
	Server string
	// State is the server-level state: identity pinned, changed or new.
	State ItemState
	Tools []ToolVerdict
	// Removed lists pinned tools the server no longer offers.
	Removed []string
}

// AllowedNames returns the names of tools that may be offered.
func (r ServerReport) AllowedNames() map[string]bool {
	out := make(map[string]bool, len(r.Tools))
	for _, t := range r.Tools {
		if t.Allowed {
			if _, seen := out[t.Tool.Name]; !seen {
				out[t.Tool.Name] = true
			}
		} else {
			out[t.Tool.Name] = false
		}
	}
	return out
}

// Blocked returns the tools that are held back.
func (r ServerReport) Blocked() []ToolVerdict {
	var out []ToolVerdict
	for _, t := range r.Tools {
		if !t.Allowed {
			out = append(out, t)
		}
	}
	return out
}

// Event tells a subscriber that an approval or revocation changed what is
// allowed, so loaded registries should be re-evaluated.
type Event struct {
	Kind   ItemKind
	Server string
	Name   string
}

// Options configure NewShield.
type Options struct {
	Settings Settings
	// Project is the project ledger store (may be nil).
	Project *Store
	// User is the user ledger store (may be nil).
	User *Store
	// ScanCachePath overrides the persistent scan cache path. When empty,
	// scan-cache.json is stored next to the user ledger (or project ledger
	// if no user ledger is configured).
	ScanCachePath string
	// RuleSetVersion overrides DefaultRuleSetVersion() for testing cache
	// invalidation across rule-set upgrades.
	RuleSetVersion string
	// Now returns the current time; nil uses time.Now.
	Now func() time.Time
}

type serverObs struct {
	id    ServerIdentity
	tools []ToolSpec
}

type treeObs struct {
	tree    Tree
	display string
}

// Shield compares loaded MCP servers, skills and modes with the pin ledger
// and the scanner, and remembers the outcome.
type Shield struct {
	mu       sync.Mutex
	settings Settings
	project  *Store
	user     *Store
	now      func() time.Time
	onChange func(Event)
	tracker  *Tracker

	obs    map[string]*serverObs
	trees  map[string]*treeObs
	states map[string]ItemState
	// scanCache holds tree and tool findings by content hash + rule-set
	// version, persisted next to the ledger so unchanged skills and tools
	// are not rescanned on startup.
	scanCache   *persistentScanCache
	onCacheMiss func(key string)
	// removed lists pinned tools or items that were not loaded.
	removed map[string]ItemState
}

// NewShield returns a shield.
func NewShield(o Options) *Shield {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	cachePath, cacheRoot := resolveScanCacheLocation(o)
	return &Shield{
		settings: o.Settings.normalized(),
		project:  o.Project, user: o.User, now: now, tracker: Results,
		obs:       map[string]*serverObs{},
		trees:     map[string]*treeObs{},
		states:    map[string]ItemState{},
		scanCache: newPersistentScanCache(cachePath, cacheRoot, o.RuleSetVersion),
		removed:   map[string]ItemState{},
	}
}

// SetTracker replaces the tracker that records tagged results; nil stops
// recording.
func (s *Shield) SetTracker(t *Tracker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tracker = t
}

// Settings returns the current settings.
func (s *Shield) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SetSettings replaces the settings. Loaded items are not re-evaluated
// until the next check or an approval.
func (s *Shield) SetSettings(st Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = st.normalized()
}

// OnChange registers fn, called after an approval or revocation changed
// the state of an item. It runs without the shield's lock held.
func (s *Shield) OnChange(fn func(Event)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = fn
}

// ledgerView is a consistent read of both ledgers.
type ledgerView struct {
	user, project       *Ledger
	userErr, projectErr error
	hasUserStore        bool
	trustProjectAcks    bool
}

func (s *Shield) view() ledgerView {
	v := ledgerView{hasUserStore: s.user != nil, trustProjectAcks: s.settings.TrustProjectAcks}
	if s.user != nil {
		v.user, v.userErr = s.user.Load()
	}
	if s.project != nil {
		v.project, v.projectErr = s.project.Load()
	}
	return v
}

func (v ledgerView) err() error {
	if v.userErr != nil {
		return v.userErr
	}
	return v.projectErr
}

type scoped struct {
	scope  Scope
	ledger *Ledger
}

// ledgers lists the loaded ledgers in lookup order: user first.
func (v ledgerView) ledgers() []scoped {
	var out []scoped
	if v.user != nil {
		out = append(out, scoped{ScopeUser, v.user})
	}
	if v.project != nil {
		out = append(out, scoped{ScopeProject, v.project})
	}
	return out
}

// acked returns the fingerprints the user has acknowledged for key.
func (v ledgerView) acked(key string) map[string]bool {
	out := map[string]bool{}
	for _, l := range v.ledgers() {
		if l.scope == ScopeProject && v.hasUserStore && !v.trustProjectAcks {
			continue
		}
		for _, fp := range l.ledger.Acks[key] {
			out[fp] = true
		}
	}
	return out
}

func (v ledgerView) serverPin(server, identityHash string) (ServerPin, Scope, bool) {
	var first ServerPin
	var firstScope Scope
	found := false
	for _, l := range v.ledgers() {
		sp, ok := l.ledger.Servers[server]
		if !ok {
			continue
		}
		if sp.IdentityHash == identityHash {
			return sp, l.scope, true
		}
		if !found {
			first, firstScope, found = sp, l.scope, true
		}
	}
	return first, firstScope, found
}

func (v ledgerView) itemPin(kind ItemKind, name, hash string) (ItemPin, Scope, bool) {
	var first ItemPin
	var firstScope Scope
	found := false
	for _, l := range v.ledgers() {
		m := l.ledger.Skills
		if kind == ItemMode {
			m = l.ledger.Modes
		}
		ip, ok := m[name]
		if !ok {
			continue
		}
		if ip.Hash == hash {
			return ip, l.scope, true
		}
		if !found {
			first, firstScope, found = ip, l.scope, true
		}
	}
	return first, firstScope, found
}

// ToolKey is the state key of an MCP tool.
func ToolKey(server, tool string) string { return "mcp:" + server + "/" + tool }

// ServerKey is the state key of an MCP server.
func ServerKey(server string) string { return "mcp:" + server }

type toolEval struct {
	spec     ToolSpec
	snap     ToolSnapshot
	hash     string
	body     string
	findings []Finding
	err      error
}

func (s *Shield) evalTool(spec ToolSpec) (toolEval, bool) {
	e := toolEval{spec: spec}
	snap, err := spec.Snapshot()
	if err != nil {
		e.err = err
		return e, false
	}
	e.snap = snap
	if e.hash, err = ToolHash(snap); err != nil {
		e.err = err
		return e, false
	}
	if e.body, err = ToolBodyHash(snap); err != nil {
		e.err = err
		return e, false
	}
	cacheKey := "tool:" + e.hash
	if cached, ok := s.scanCache.get(cacheKey); ok {
		e.findings = cached
		return e, false
	}
	if s.onCacheMiss != nil {
		s.onCacheMiss(cacheKey)
	}
	e.findings = ScanTool(spec)
	s.scanCache.put(cacheKey, e.findings)
	return e, true
}

func (s *Shield) blocking(findings []Finding, acked map[string]bool) []Finding {
	var out []Finding
	for _, f := range AtLeast(findings, s.settings.BlockSeverity) {
		if !acked[f.Fingerprint()] {
			out = append(out, f)
		}
	}
	return out
}

func findingReason(blocking []Finding) string {
	ids := map[string]bool{}
	var list []string
	for _, f := range blocking {
		if !ids[f.RuleID] {
			ids[f.RuleID] = true
			list = append(list, f.RuleID)
		}
	}
	return fmt.Sprintf("the scanner reported %d finding(s) of high severity (%s)", len(blocking), strings.Join(list, ", "))
}

// CheckServer compares the tools a server offers with the ledger and
// returns, for each tool, whether it may be offered to the model.
func (s *Shield) CheckServer(server string, id ServerIdentity, tools []ToolSpec) ServerReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	specs := make([]ToolSpec, len(tools))
	copy(specs, tools)
	s.obs[server] = &serverObs{id: id, tools: specs}
	return s.evalServer(server)
}

// ForgetServer drops what the shield remembers about a server that is no
// longer connected. Its pins stay.
func (s *Shield) ForgetServer(server string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.obs, server)
	s.dropServerStates(server)
}

func (s *Shield) dropServerStates(server string) {
	prefix := ServerKey(server) + "/"
	for k := range s.states {
		if k == ServerKey(server) || strings.HasPrefix(k, prefix) {
			delete(s.states, k)
		}
	}
	for k := range s.removed {
		if strings.HasPrefix(k, prefix) {
			delete(s.removed, k)
		}
	}
}

// evalServer evaluates the stored observation of a server. s.mu is held.
func (s *Shield) evalServer(server string) ServerReport {
	ob := s.obs[server]
	rep := ServerReport{Server: server}
	s.dropServerStates(server)
	if ob == nil {
		return rep
	}
	evals := make([]toolEval, len(ob.tools))
	cacheDirty := false
	for i, t := range ob.tools {
		var missed bool
		evals[i], missed = s.evalTool(t)
		cacheDirty = cacheDirty || missed
	}
	if cacheDirty {
		_ = s.scanCache.save()
	}
	idHash := ob.id.Hash()
	srvKey := ServerKey(server)
	rep.State = ItemState{Key: srvKey, Kind: ItemMCPTool, Server: server, Hash: idHash, Status: StatusUnpinned}

	allow := func(i int, st ItemState) {
		st.Blocked = false
		rep.Tools = append(rep.Tools, ToolVerdict{Index: i, Tool: evals[i].spec, State: st, Allowed: true})
	}
	block := func(i int, st ItemState) {
		st.Blocked = true
		rep.Tools = append(rep.Tools, ToolVerdict{Index: i, Tool: evals[i].spec, State: st, Allowed: false})
	}
	finish := func() ServerReport {
		sort.SliceStable(rep.Tools, func(i, j int) bool { return rep.Tools[i].Tool.Name < rep.Tools[j].Tool.Name })
		for _, t := range rep.Tools {
			s.states[t.State.Key] = t.State
		}
		for _, r := range rep.Removed {
			s.removed[ToolKey(server, r)] = ItemState{
				Key: ToolKey(server, r), Kind: ItemMCPTool, Server: server, Name: r, Status: StatusRemoved,
				Reasons: []string{"pinned, but the server no longer offers this tool"},
			}
		}
		rep.State.Blocked = rep.State.Blocked || rep.State.Status == StatusServerChanged
		s.states[srvKey] = rep.State
		return rep
	}

	if !s.settings.Enabled {
		rep.State.Status = StatusUnpinned
		rep.State.Reasons = []string{"supply-chain shield is disabled"}
		for i := range evals {
			allow(i, ItemState{Key: ToolKey(server, evals[i].spec.Name), Kind: ItemMCPTool, Server: server, Name: evals[i].spec.Name, Status: StatusUnpinned})
		}
		return finish()
	}

	base := func(i int) ItemState {
		return ItemState{
			Key: ToolKey(server, evals[i].spec.Name), Kind: ItemMCPTool, Server: server, Name: evals[i].spec.Name,
			Hash: evals[i].hash, Findings: evals[i].findings,
		}
	}

	view := s.view()
	if err := view.err(); err != nil {
		rep.State.Reasons = []string{fmt.Sprintf("the pin ledger cannot be read: %v", err)}
		for i := range evals {
			st := base(i)
			st.Status = StatusUnpinned
			st.Reasons = []string{fmt.Sprintf("the pin ledger cannot be read (%v); fix or delete it", err)}
			block(i, st)
		}
		rep.State.Blocked = true
		return finish()
	}

	// Acknowledgements are per tool: accepting the findings of one tool
	// must not silence the same text in another.
	ackedFor := func(name string) map[string]bool { return view.acked(ToolKey(server, name)) }

	pin, pinScope, pinned := view.serverPin(server, idHash)
	if pinned && pin.IdentityHash != idHash {
		rep.State.Status = StatusServerChanged
		rep.State.PinScope = pinScope
		rep.State.Changes = DiffIdentity(pin.Identity, ob.id)
		if len(rep.State.Changes) == 0 {
			rep.State.Changes = []Change{{Field: "identity", Op: opModified, Before: "(pinned)", After: "(secret-looking argument values differ)"}}
		}
		reason := "the server's command or URL changed since it was pinned; approve the server again to trust the new one"
		rep.State.Reasons = []string{reason}
		for i := range evals {
			st := base(i)
			st.Status = StatusServerChanged
			st.PinScope = pinScope
			st.Reasons = []string{reason}
			st.Blocking = s.blocking(evals[i].findings, ackedFor(evals[i].spec.Name))
			block(i, st)
		}
		for name := range pin.Tools {
			if !slices.ContainsFunc(evals, func(e toolEval) bool { return e.spec.Name == name }) {
				rep.Removed = append(rep.Removed, name)
			}
		}
		sort.Strings(rep.Removed)
		return finish()
	}

	if !pinned {
		return s.evalUnpinnedServer(server, ob, evals, base, allow, block, finish, &rep, ackedFor)
	}

	rep.State.Status = StatusPinned
	rep.State.PinScope = pinScope
	names := map[string]bool{}
	for _, e := range evals {
		names[e.spec.Name] = true
	}
	// Pinned tools that are gone, by body hash, to recognise renames.
	goneByBody := map[string]string{}
	for name, tp := range pin.Tools {
		if !names[name] {
			rep.Removed = append(rep.Removed, name)
			goneByBody[tp.BodyHash] = name
		}
	}
	sort.Strings(rep.Removed)

	for i, e := range evals {
		st := base(i)
		st.PinScope = pinScope
		if e.err != nil {
			st.Status = StatusChanged
			st.Reasons = []string{fmt.Sprintf("the tool cannot be hashed: %v", e.err)}
			block(i, st)
			continue
		}
		st.Blocking = s.blocking(e.findings, ackedFor(e.spec.Name))
		tp, has := pin.Tools[e.spec.Name]
		var reasons []string
		switch {
		case has && tp.Hash == e.hash:
			st.Status = StatusPinned
		case has:
			st.Status = StatusChanged
			st.Changes = DiffTools(tp.Snapshot, e.snap)
			reasons = append(reasons, "the tool changed since it was pinned")
		default:
			if from, ok := goneByBody[e.body]; ok {
				st.Status = StatusRenamed
				st.RenamedFrom = from
				st.Changes = []Change{{Field: "name", Op: opModified, Before: from, After: e.spec.Name}}
				reasons = append(reasons, fmt.Sprintf("the tool was renamed from %q", from))
			} else {
				st.Status = StatusUnpinned
				st.Changes = []Change{{Field: "tool", Op: opAdded, After: e.spec.Name}}
				if s.settings.Unpinned != UnpinnedAllow {
					reasons = append(reasons, "the server added this tool after it was pinned")
				}
			}
		}
		if len(st.Blocking) > 0 {
			reasons = append(reasons, findingReason(st.Blocking))
		}
		st.Reasons = reasons
		if len(reasons) > 0 && !(st.Status == StatusUnpinned && s.settings.Unpinned == UnpinnedAllow && len(st.Blocking) == 0) {
			block(i, st)
		} else {
			allow(i, st)
		}
	}
	return finish()
}

// evalUnpinnedServer handles a server the ledger has never seen.
func (s *Shield) evalUnpinnedServer(server string, ob *serverObs, evals []toolEval,
	base func(int) ItemState, allow, block func(int, ItemState), finish func() ServerReport,
	rep *ServerReport, ackedFor func(string) map[string]bool,
) ServerReport {
	rep.State.Status = StatusUnpinned
	var pinNow []int
	for i, e := range evals {
		st := base(i)
		st.Status = StatusUnpinned
		if e.err != nil {
			st.Reasons = []string{fmt.Sprintf("the tool cannot be hashed: %v", e.err)}
			block(i, st)
			continue
		}
		st.Blocking = s.blocking(e.findings, ackedFor(e.spec.Name))
		var reasons []string
		if len(st.Blocking) > 0 {
			reasons = append(reasons, findingReason(st.Blocking))
		}
		switch s.settings.Unpinned {
		case UnpinnedPrompt:
			reasons = append(reasons, "the server is not pinned yet and unpinned items need approval")
		case UnpinnedPin:
			if len(st.Blocking) == 0 {
				pinNow = append(pinNow, i)
			}
		}
		st.Reasons = reasons
		if len(reasons) > 0 {
			block(i, st)
		} else {
			allow(i, st)
		}
	}
	if s.settings.Unpinned != UnpinnedPin || len(pinNow) == 0 {
		return finish()
	}
	store := s.project
	scope := ScopeProject
	if store == nil {
		store, scope = s.user, ScopeUser
	}
	if store == nil {
		rep.State.Reasons = []string{"no ledger is configured, so the server could not be pinned"}
		return finish()
	}
	pin := ServerPin{
		Identity: ob.id.Redacted(), IdentityHash: ob.id.Hash(),
		Tools: map[string]ToolPin{}, PinnedAt: s.now().UTC(),
	}
	for _, i := range pinNow {
		pin.Tools[evals[i].spec.Name] = ToolPin{Hash: evals[i].hash, BodyHash: evals[i].body, Snapshot: evals[i].snap, PinnedAt: pin.PinnedAt}
	}
	err := store.Update(func(l *Ledger) error {
		if _, exists := l.Servers[server]; exists {
			return errors.New("the server was pinned concurrently")
		}
		l.Servers[server] = pin
		return nil
	})
	if err != nil {
		rep.State.Reasons = []string{fmt.Sprintf("the server could not be pinned: %v", err)}
		return finish()
	}
	rep.State.Status = StatusPinned
	rep.State.PinScope = scope
	rep.State.Reasons = []string{"pinned on first use"}
	for i := range rep.Tools {
		t := &rep.Tools[i]
		if _, ok := pin.Tools[t.Tool.Name]; ok {
			t.State.Status = StatusPinned
			t.State.PinScope = scope
			t.State.Reasons = []string{"pinned on first use"}
		}
	}
	return finish()
}

// CheckSkill compares a skill directory with the ledger.
func (s *Shield) CheckSkill(t Tree, display string) ItemState {
	t.Kind = ItemSkill
	return s.checkItem(t, display)
}

// CheckMode compares a mode file with the ledger.
func (s *Shield) CheckMode(t Tree, display string) ItemState {
	t.Kind = ItemMode
	return s.checkItem(t, display)
}

func (s *Shield) checkItem(t Tree, display string) ItemState {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ItemKey(t.Kind, t.Name)
	s.trees[key] = &treeObs{tree: t, display: display}
	return s.evalItem(key)
}

// evalItem evaluates a stored tree observation. s.mu is held.
func (s *Shield) evalItem(key string) ItemState {
	ob := s.trees[key]
	if ob == nil {
		return ItemState{}
	}
	t := ob.tree
	st := ItemState{Key: key, Kind: t.Kind, Name: t.Name, Hash: t.Hash(), Status: StatusUnpinned}
	defer func() { s.states[key] = st }()
	if !s.settings.Enabled {
		st.Reasons = []string{"supply-chain shield is disabled"}
		return st
	}
	cacheKey := "tree:" + st.Hash
	cached, ok := s.scanCache.get(cacheKey)
	if !ok {
		if s.onCacheMiss != nil {
			s.onCacheMiss(cacheKey)
		}
		cached = ScanTree(t)
		s.scanCache.put(cacheKey, cached)
		_ = s.scanCache.save()
	}
	st.Findings = cached
	view := s.view()
	if err := view.err(); err != nil {
		st.Blocked = true
		st.Reasons = []string{fmt.Sprintf("the pin ledger cannot be read (%v); fix or delete it", err)}
		return st
	}
	st.Blocking = s.blocking(st.Findings, view.acked(key))
	pin, scope, pinned := view.itemPin(t.Kind, t.Name, st.Hash)
	var reasons []string
	switch {
	case pinned && pin.Hash == st.Hash:
		st.Status = StatusPinned
		st.PinScope = scope
	case pinned:
		st.Status = StatusChanged
		st.PinScope = scope
		st.Changes = DiffTree(pin, t)
		reasons = append(reasons, fmt.Sprintf("the %s changed since it was pinned", t.Kind))
	default:
		if s.settings.Unpinned == UnpinnedPrompt {
			reasons = append(reasons, fmt.Sprintf("the %s is not pinned yet and unpinned items need approval", t.Kind))
		}
	}
	if len(st.Blocking) > 0 {
		reasons = append(reasons, findingReason(st.Blocking))
	}
	st.Reasons = reasons
	st.Blocked = len(reasons) > 0
	return st
}

// ForgetItem drops the observation of a skill or mode.
func (s *Shield) ForgetItem(kind ItemKind, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ItemKey(kind, name)
	delete(s.trees, key)
	delete(s.states, key)
}

// Items returns every known state, sorted by key, followed by removals.
func (s *Shield) Items() []ItemState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ItemState, 0, len(s.states)+len(s.removed))
	for _, st := range s.states {
		out = append(out, st)
	}
	for _, st := range s.removed {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// State returns the state of one key.
func (s *Shield) State(key string) (ItemState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[key]
	return st, ok
}

// ToolBlocked reports whether the tool of a server is held back and why.
// An unknown tool is not blocked: only tools the shield has seen can be.
func (s *Shield) ToolBlocked(server, tool string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[ToolKey(server, tool)]
	if !ok || !st.Blocked {
		return "", false
	}
	return strings.Join(st.Reasons, "; "), true
}

// ItemBlocked reports whether a skill or mode is held back and why.
func (s *Shield) ItemBlocked(kind ItemKind, name string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[ItemKey(kind, name)]
	if !ok || !st.Blocked {
		return "", false
	}
	return strings.Join(st.Reasons, "; "), true
}

// Target names what an approval or revocation applies to.
type Target struct {
	Kind ItemKind
	// Server is the MCP server for Kind ItemMCPTool.
	Server string
	// Name is the tool name for an MCP tool (empty for the whole server),
	// or the skill or mode name.
	Name string
}

func (t Target) String() string {
	switch t.Kind {
	case ItemMCPTool:
		if t.Name == "" {
			return "mcp server " + t.Server
		}
		return "mcp tool " + t.Server + "/" + t.Name
	default:
		return string(t.Kind) + " " + t.Name
	}
}

// ErrNothingToApprove is returned when the target already matches its pin
// and has no unacknowledged findings.
var ErrNothingToApprove = errors.New("already pinned and unchanged; nothing to approve")

// ErrStale is returned by Commit when the loaded state changed after the
// plan was made, so what the user saw is no longer what would be pinned.
var ErrStale = errors.New("the item changed while waiting for approval; review it again")

// Plan is a prepared approval: exactly what would be pinned, shown to the
// user before they decide. Commit pins it.
type Plan struct {
	Target Target
	Scope  Scope
	Items  []ItemState
	// Removed lists pinned tools that approving a whole server drops.
	Removed []string
	// Summary is the text shown to the user: changes and findings.
	Summary string
	token   string
}

func planToken(t Target, scope Scope, hashes []string) string {
	return Digest([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%s", t.Kind, t.Server, t.Name, scope, strings.Join(hashes, ","), "plan")))
}

func (s *Shield) scopeStore(scope Scope) (*Store, Scope, error) {
	switch scope {
	case ScopeUser:
		if s.user == nil {
			return nil, scope, errors.New("no user ledger is configured")
		}
		return s.user, scope, nil
	default:
		if s.project == nil {
			if s.user == nil {
				return nil, scope, errors.New("no ledger is configured")
			}
			return s.user, ScopeUser, nil
		}
		return s.project, ScopeProject, nil
	}
}

// Prepare builds the approval plan for target. It changes nothing.
func (s *Shield) Prepare(t Target, scope Scope) (*Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, scope, err := s.scopeStore(scope)
	if err != nil {
		return nil, err
	}
	p := &Plan{Target: t, Scope: scope}
	var hashes []string
	switch t.Kind {
	case ItemMCPTool:
		ob := s.obs[t.Server]
		if ob == nil {
			return nil, fmt.Errorf("mcp server %q has not been loaded in this session; nothing to approve", t.Server)
		}
		prefix := ServerKey(t.Server) + "/"
		srv := s.states[ServerKey(t.Server)]
		if t.Name != "" {
			st, ok := s.states[ToolKey(t.Server, t.Name)]
			if !ok {
				return nil, fmt.Errorf("mcp server %q has no loaded tool %q", t.Server, t.Name)
			}
			if srv.Status == StatusServerChanged {
				return nil, fmt.Errorf("server %q changed how it is started or reached; approve the whole server, not a single tool", t.Server)
			}
			p.Items = []ItemState{st}
			hashes = append(hashes, st.Key+"="+st.Hash)
		} else {
			if srv.Status == StatusServerChanged || srv.Status == StatusUnpinned || srv.Status == StatusPinned {
				p.Items = append(p.Items, srv)
				hashes = append(hashes, srv.Key+"="+srv.Hash)
			}
			var keys []string
			for k := range s.states {
				if strings.HasPrefix(k, prefix) {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				p.Items = append(p.Items, s.states[k])
				hashes = append(hashes, k+"="+s.states[k].Hash)
			}
			for k, r := range s.removed {
				if strings.HasPrefix(k, prefix) {
					p.Removed = append(p.Removed, r.Name)
				}
			}
			sort.Strings(p.Removed)
		}
	case ItemSkill, ItemMode:
		key := ItemKey(t.Kind, t.Name)
		st, ok := s.states[key]
		if !ok {
			return nil, fmt.Errorf("%s %q has not been loaded in this session; nothing to approve", t.Kind, t.Name)
		}
		p.Items = []ItemState{st}
		hashes = append(hashes, key+"="+st.Hash)
	default:
		return nil, fmt.Errorf("unknown item kind %q", t.Kind)
	}
	if len(p.Items) == 0 {
		return nil, errors.New("nothing to approve")
	}
	needed := len(p.Removed) > 0
	for _, it := range p.Items {
		if it.Status != StatusPinned || len(it.Blocking) > 0 || it.PinScope != scope {
			needed = true
		}
	}
	if !needed {
		return nil, ErrNothingToApprove
	}
	for _, it := range p.Items {
		if it.Kind == ItemMCPTool && it.Name != "" && it.Hash == "" {
			return nil, fmt.Errorf("tool %q cannot be hashed and cannot be approved: %s", it.Name, strings.Join(it.Reasons, "; "))
		}
	}
	p.token = planToken(t, scope, hashes)
	p.Summary = FormatPlan(p)
	return p, nil
}

// Commit pins what the plan shows. It must only be called after the user
// approved the plan. It fails with ErrStale if the loaded state no longer
// matches the plan.
func (s *Shield) Commit(p *Plan) error {
	ev, err := s.commit(p)
	if err != nil {
		return err
	}
	s.mu.Lock()
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn(ev)
	}
	return nil
}

func (s *Shield) commit(p *Plan) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p == nil {
		return Event{}, errors.New("no plan")
	}
	current, err := s.currentTokenLocked(p.Target, p.Scope)
	if err != nil {
		return Event{}, err
	}
	if current != p.token {
		return Event{}, ErrStale
	}
	store, _, err := s.scopeStore(p.Scope)
	if err != nil {
		return Event{}, err
	}
	ackStore := s.user
	if ackStore == nil {
		ackStore = store
	}
	now := s.now().UTC()
	t := p.Target
	acks := map[string][]string{}
	for _, it := range p.Items {
		var fps []string
		for _, f := range AtLeast(it.Findings, s.settings.BlockSeverity) {
			fps = append(fps, f.Fingerprint())
		}
		if len(fps) > 0 {
			acks[it.Key] = fps
		}
	}

	switch t.Kind {
	case ItemMCPTool:
		ob := s.obs[t.Server]
		if ob == nil {
			return Event{}, ErrStale
		}
		err = store.Update(func(l *Ledger) error {
			sp, exists := l.Servers[t.Server]
			idHash := ob.id.Hash()
			if t.Name == "" {
				sp = ServerPin{Identity: ob.id.Redacted(), IdentityHash: idHash, Tools: map[string]ToolPin{}, PinnedAt: now}
			} else {
				if exists && sp.IdentityHash != idHash {
					return fmt.Errorf("server %q is pinned with a different command or URL; approve the whole server", t.Server)
				}
				if !exists {
					sp = ServerPin{Identity: ob.id.Redacted(), IdentityHash: idHash, Tools: map[string]ToolPin{}, PinnedAt: now}
				}
			}
			for _, spec := range ob.tools {
				if t.Name != "" && spec.Name != t.Name {
					continue
				}
				e, _ := s.evalTool(spec)
				if e.err != nil {
					return fmt.Errorf("tool %q cannot be hashed: %w", spec.Name, e.err)
				}
				sp.Tools[spec.Name] = ToolPin{Hash: e.hash, BodyHash: e.body, Snapshot: e.snap, PinnedAt: now}
			}
			l.Servers[t.Server] = sp
			return nil
		})
	case ItemSkill, ItemMode:
		ob := s.trees[ItemKey(t.Kind, t.Name)]
		if ob == nil {
			return Event{}, ErrStale
		}
		err = store.Update(func(l *Ledger) error {
			pin := ob.tree.Pin(ob.display)
			pin.PinnedAt = now
			if t.Kind == ItemSkill {
				l.Skills[t.Name] = pin
			} else {
				l.Modes[t.Name] = pin
			}
			return nil
		})
	}
	if err != nil {
		return Event{}, err
	}
	if len(acks) > 0 {
		if err := ackStore.Update(func(l *Ledger) error {
			for k, v := range acks {
				l.addAck(k, v)
			}
			return nil
		}); err != nil {
			return Event{}, fmt.Errorf("record acknowledgement: %w", err)
		}
	}
	s.reevaluate(t)
	return Event{Kind: t.Kind, Server: t.Server, Name: t.Name}, nil
}

// currentTokenLocked recomputes the token of the plan for target from the
// current states.
func (s *Shield) currentTokenLocked(t Target, scope Scope) (string, error) {
	var hashes []string
	switch t.Kind {
	case ItemMCPTool:
		if t.Name != "" {
			st, ok := s.states[ToolKey(t.Server, t.Name)]
			if !ok {
				return "", ErrStale
			}
			hashes = append(hashes, st.Key+"="+st.Hash)
			break
		}
		prefix := ServerKey(t.Server) + "/"
		srv, ok := s.states[ServerKey(t.Server)]
		if ok && (srv.Status == StatusServerChanged || srv.Status == StatusUnpinned || srv.Status == StatusPinned) {
			hashes = append(hashes, srv.Key+"="+srv.Hash)
		}
		var keys []string
		for k := range s.states {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			hashes = append(hashes, k+"="+s.states[k].Hash)
		}
	default:
		key := ItemKey(t.Kind, t.Name)
		st, ok := s.states[key]
		if !ok {
			return "", ErrStale
		}
		hashes = append(hashes, key+"="+st.Hash)
	}
	return planToken(t, scope, hashes), nil
}

// reevaluate re-runs the checks for a target after the ledger changed.
func (s *Shield) reevaluate(t Target) {
	switch t.Kind {
	case ItemMCPTool:
		s.evalServer(t.Server)
	default:
		s.evalItem(ItemKey(t.Kind, t.Name))
	}
}

// Revoke removes the pin of target from the given scopes ("" or "all" for
// both) and the acknowledgements stored for it. The item becomes unpinned,
// so under the prompt policy it is held again.
func (s *Shield) Revoke(t Target, scope string) ([]Scope, error) {
	s.mu.Lock()
	var scopes []Scope
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", "all", "both":
		if s.project != nil {
			scopes = append(scopes, ScopeProject)
		}
		if s.user != nil {
			scopes = append(scopes, ScopeUser)
		}
	default:
		sc, err := ParseScope(scope)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		scopes = []Scope{sc}
	}
	var done []Scope
	var firstErr error
	for _, sc := range scopes {
		store := s.project
		if sc == ScopeUser {
			store = s.user
		}
		if store == nil {
			continue
		}
		removed := false
		err := store.Update(func(l *Ledger) error {
			removed = revokeIn(l, t)
			return nil
		})
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if err == nil && removed {
			done = append(done, sc)
		}
	}
	if firstErr == nil && len(done) == 0 {
		firstErr = fmt.Errorf("%s is not pinned in %s", t, scopeNames(scopes))
	}
	if len(done) > 0 {
		s.reevaluate(t)
	}
	fn := s.onChange
	s.mu.Unlock()
	if len(done) > 0 && fn != nil {
		fn(Event{Kind: t.Kind, Server: t.Server, Name: t.Name})
	}
	if firstErr != nil && len(done) == 0 {
		return nil, firstErr
	}
	return done, firstErr
}

func scopeNames(scopes []Scope) string {
	if len(scopes) == 0 {
		return "any ledger"
	}
	var parts []string
	for _, s := range scopes {
		parts = append(parts, string(s))
	}
	return strings.Join(parts, " or ")
}

func revokeIn(l *Ledger, t Target) bool {
	removed := false
	switch t.Kind {
	case ItemMCPTool:
		sp, ok := l.Servers[t.Server]
		if !ok {
			return false
		}
		if t.Name == "" {
			delete(l.Servers, t.Server)
			removed = true
			for k := range l.Acks {
				if k == ServerKey(t.Server) || strings.HasPrefix(k, ServerKey(t.Server)+"/") {
					delete(l.Acks, k)
				}
			}
		} else if _, ok := sp.Tools[t.Name]; ok {
			delete(sp.Tools, t.Name)
			l.Servers[t.Server] = sp
			delete(l.Acks, ToolKey(t.Server, t.Name))
			removed = true
		}
	case ItemSkill:
		if _, ok := l.Skills[t.Name]; ok {
			delete(l.Skills, t.Name)
			delete(l.Acks, ItemKey(t.Kind, t.Name))
			removed = true
		}
	case ItemMode:
		if _, ok := l.Modes[t.Name]; ok {
			delete(l.Modes, t.Name)
			delete(l.Acks, ItemKey(t.Kind, t.Name))
			removed = true
		}
	}
	return removed
}

// ShortToken is a short identifier of a plan, unique to its content. The
// agent tool uses it to keep a remembered "allow" from covering later plans.
func ShortToken(p *Plan) string {
	return strings.TrimPrefix(p.token, HashPrefix)[:16]
}

// ShortDigest is the first 16 hex digits of the SHA-256 of s.
func ShortDigest(s string) string {
	return strings.TrimPrefix(Digest([]byte(s)), HashPrefix)[:16]
}
