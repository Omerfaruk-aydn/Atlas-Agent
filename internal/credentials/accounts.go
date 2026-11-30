package credentials

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AccountStateFileName is the file an Accounts tracker persists to,
// relative to the workspace's data directory.
const AccountStateFileName = "account_state.json"

// Block reasons recorded with an account cooldown.
const (
	ReasonQuota       = "quota"
	ReasonRateLimit   = "rate_limit"
	ReasonAuth        = "auth"
	ReasonUnsupported = "unsupported_model"
)

// Cooldown is why and until when an account is left out.
type Cooldown struct {
	Until  time.Time `json:"until"`
	Reason string    `json:"reason"`
	// Model limits the cooldown to one model; empty means every model.
	Model string `json:"model,omitempty"`
}

// AccountState is the on-disk form of an Accounts tracker.
type AccountState struct {
	// Cooldowns maps provider id, then account slot, to its cooldowns.
	Cooldowns map[string]map[string][]Cooldown `json:"cooldowns,omitempty"`
	// Active maps provider id to the slot that last answered, so a new
	// session starts on the account that works instead of re-trying one
	// that ran out.
	Active map[string]string `json:"active,omitempty"`
}

// Accounts remembers which accounts of a provider ran out of quota and
// until when, shared by every session of the process and persisted so a
// restart does not hand an exhausted account the next request.
type Accounts struct {
	mu    sync.Mutex
	path  string
	state AccountState
	now   func() time.Time
	// loaded is the modification time of the file when state was read,
	// so a change another Atlas process wrote is picked up.
	loaded time.Time
}

// NewAccounts returns an in-memory tracker.
func NewAccounts() *Accounts {
	return &Accounts{now: time.Now}
}

// LoadAccounts returns a tracker persisted at path. A missing or corrupt
// file starts empty.
func LoadAccounts(path string) *Accounts {
	a := &Accounts{path: path, now: time.Now}
	a.syncLocked()
	return a
}

// syncLocked re-reads the file when another process changed it since the
// last read or write. Callers hold a.mu (or own a).
func (a *Accounts) syncLocked() {
	if a.path == "" {
		return
	}
	info, err := os.Stat(a.path)
	if err != nil || !info.ModTime().After(a.loaded) {
		return
	}
	a.state = ReadAccountState(a.path)
	a.loaded = info.ModTime()
}

// ReadAccountState reads the persisted state at path, for read-only
// consumers such as `atlas provider accounts`.
func ReadAccountState(path string) AccountState {
	var state AccountState
	data, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return AccountState{}
	}
	return state
}

// Block leaves slot of provider out until until. A later block of the
// same reason and model replaces the earlier one.
func (a *Accounts) Block(provider, slot string, c Cooldown) {
	if a == nil || provider == "" || slot == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.syncLocked()
	if a.state.Cooldowns == nil {
		a.state.Cooldowns = map[string]map[string][]Cooldown{}
	}
	if a.state.Cooldowns[provider] == nil {
		a.state.Cooldowns[provider] = map[string][]Cooldown{}
	}
	now := a.now()
	kept := []Cooldown{c}
	for _, old := range a.state.Cooldowns[provider][slot] {
		if old.Until.After(now) && (old.Reason != c.Reason || old.Model != c.Model) {
			kept = append(kept, old)
		}
	}
	a.state.Cooldowns[provider][slot] = kept
	if a.state.Active[provider] == slot {
		delete(a.state.Active, provider)
	}
	a.saveLocked()
}

// Blocked reports whether slot of provider is cooling down for model, and
// the cooldown that applies.
func (a *Accounts) Blocked(provider, slot, model string) (Cooldown, bool) {
	if a == nil {
		return Cooldown{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.syncLocked()
	now := a.now()
	var found Cooldown
	ok := false
	for _, c := range a.state.Cooldowns[provider][slot] {
		if !c.Until.After(now) || (c.Model != "" && c.Model != model) {
			continue
		}
		if !ok || c.Until.After(found.Until) {
			found, ok = c, true
		}
	}
	return found, ok
}

// Succeeded records that slot answered for provider: its rate-limit and
// auth cooldowns end, and it becomes the account new sessions start on.
func (a *Accounts) Succeeded(provider, slot string) {
	if a == nil || provider == "" || slot == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.syncLocked()
	changed := false
	if a.state.Active[provider] != slot {
		if a.state.Active == nil {
			a.state.Active = map[string]string{}
		}
		a.state.Active[provider] = slot
		changed = true
	}
	if list := a.state.Cooldowns[provider][slot]; len(list) > 0 {
		var kept []Cooldown
		for _, c := range list {
			if c.Reason == ReasonUnsupported || c.Reason == ReasonQuota && c.Model != "" {
				kept = append(kept, c)
			}
		}
		if len(kept) != len(list) {
			a.state.Cooldowns[provider][slot] = kept
			changed = true
		}
	}
	if changed {
		a.saveLocked()
	}
}

// Active returns the slot that last answered for provider.
func (a *Accounts) Active(provider string) string {
	if a == nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.syncLocked()
	return a.state.Active[provider]
}

// Reset clears every cooldown of provider, or of every provider when
// provider is empty.
func (a *Accounts) Reset(provider string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if provider == "" {
		a.state = AccountState{}
	} else {
		delete(a.state.Cooldowns, provider)
		delete(a.state.Active, provider)
	}
	a.saveLocked()
}

// State returns a copy of the current state.
func (a *Accounts) State() AccountState {
	if a == nil {
		return AccountState{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.syncLocked()
	data, _ := json.Marshal(a.state)
	var out AccountState
	_ = json.Unmarshal(data, &out)
	return out
}

// Swap exchanges the cooldowns of two slots of provider, after the
// accounts in them traded places, and lets new sessions start on the first
// account again.
func (a *Accounts) Swap(provider, x, y string) {
	if a == nil || provider == "" || x == y {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.syncLocked()
	if slots := a.state.Cooldowns[provider]; slots != nil {
		cx, okx := slots[x]
		cy, oky := slots[y]
		delete(slots, x)
		delete(slots, y)
		if okx {
			slots[y] = cx
		}
		if oky {
			slots[x] = cy
		}
	}
	delete(a.state.Active, provider)
	a.saveLocked()
}

// SwapAccountState is Swap on the state persisted at path.
func SwapAccountState(path, provider, x, y string) {
	LoadAccounts(path).Swap(provider, x, y)
}

// ResetAccountState clears the persisted cooldowns at path for provider,
// or for every provider when provider is empty.
func ResetAccountState(path, provider string) {
	a := LoadAccounts(path)
	a.Reset(provider)
}

// saveLocked persists the state, dropping expired cooldowns. A write
// failure is logged; the tracker keeps working in memory.
func (a *Accounts) saveLocked() {
	now := a.now()
	for provider, slots := range a.state.Cooldowns {
		for slot, list := range slots {
			var kept []Cooldown
			for _, c := range list {
				if c.Until.After(now) {
					kept = append(kept, c)
				}
			}
			if len(kept) == 0 {
				delete(slots, slot)
			} else {
				slots[slot] = kept
			}
		}
		if len(slots) == 0 {
			delete(a.state.Cooldowns, provider)
		}
	}
	if a.path == "" {
		return
	}
	data, err := json.MarshalIndent(a.state, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0o755); err != nil {
		slog.Warn("Failed to persist account state", "path", a.path, "error", err)
		return
	}
	tmp := a.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		slog.Warn("Failed to persist account state", "path", a.path, "error", err)
		return
	}
	if err := os.Rename(tmp, a.path); err != nil {
		slog.Warn("Failed to persist account state", "path", a.path, "error", err)
		return
	}
	if info, err := os.Stat(a.path); err == nil {
		a.loaded = info.ModTime()
	}
}
