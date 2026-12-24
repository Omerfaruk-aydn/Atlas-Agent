package computer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The application catalog is the one place Atlas finds and launches
// installed applications: the local computer tool's launch_app and the
// remote /support launch both resolve through it on the computer that runs
// the application, so paths discovered on one computer are never used on
// another. Discovery is on demand and targeted (registry App Paths, Start
// menu entries, a few well-known install folders, running windows); it
// never scans the whole filesystem.

// Launch methods.
const (
	// LaunchExecutable starts a verified executable with structured args.
	LaunchExecutable = "executable"
	// LaunchAppsFolder starts a Start menu entry through the shell by its
	// AppUserModelID; it accepts no arguments.
	LaunchAppsFolder = "apps_folder"
)

// AppLauncher is how an entry is started. Arguments are always passed as a
// list; they are never joined into shell text.
type AppLauncher struct {
	Method string `json:"method"`
	Path   string `json:"path,omitempty"`
	AppID  string `json:"app_user_model_id,omitempty"`
}

// AppWindow relates a running process to its visible window.
type AppWindow struct {
	WindowID  string `json:"window_id"`
	ProcessID uint32 `json:"process_id"`
	Title     string `json:"title,omitempty"`
}

// BrowserProfile names a browser profile by its directory and display name
// only. Account e-mail addresses, cookies, passwords and tokens are never
// read into the catalog.
type BrowserProfile struct {
	Directory string `json:"directory"`
	Name      string `json:"name"`
}

// AppEntry is one installed application.
type AppEntry struct {
	ID           string           `json:"app_id"`
	Name         string           `json:"name"`
	Aliases      []string         `json:"aliases,omitempty"`
	Launch       AppLauncher      `json:"launch"`
	Sources      []string         `json:"sources"`
	Scope        string           `json:"scope"`
	Verified     bool             `json:"verified"`
	Running      []AppWindow      `json:"running,omitempty"`
	Capabilities []string         `json:"capabilities"`
	Profiles     []BrowserProfile `json:"browser_profiles,omitempty"`
	DiscoveredAt int64            `json:"discovered_at"`
	// Generation is the catalog generation the entry was discovered in;
	// it changes on every rediscovery and target change.
	Generation uint64 `json:"generation"`
}

// AppDiscoverer is implemented by backends that can list installed apps.
type AppDiscoverer interface {
	DiscoverApps(ctx context.Context) ([]AppEntry, error)
}

// Catalog errors carry the stable codes the tools report.
var (
	ErrAppNotFound     = errors.New("app_not_found")
	ErrAppAmbiguous    = errors.New("app_ambiguous")
	ErrAppNotInstalled = errors.New("app_not_installed")
	ErrProfileNotFound = errors.New("profile_not_found")
	ErrProfileAmbig    = errors.New("profile_ambiguous")
	ErrLaunchArgs      = errors.New("invalid_launch_args")
)

// AppCatalog caches discovery for a bounded time. Entries are re-verified
// when they are used, so an uninstalled application is noticed even inside
// the cache window.
type AppCatalog struct {
	mu         sync.Mutex
	discover   func(context.Context) ([]AppEntry, error)
	ttl        time.Duration
	now        func() time.Time
	entries    []AppEntry
	at         time.Time
	generation uint64
	// exists checks that a launcher path is still a regular file.
	exists func(string) bool
}

// NewAppCatalog wraps a discovery function; ttl <= 0 means 10 minutes.
func NewAppCatalog(discover func(context.Context) ([]AppEntry, error), ttl time.Duration) *AppCatalog {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &AppCatalog{discover: discover, ttl: ttl, now: time.Now, exists: regularFile}
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Invalidate drops the cache, for example after an installation, an
// uninstallation or a change of target computer.
func (c *AppCatalog) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries, c.at = nil, time.Time{}
}

// Generation is the current discovery generation (0 before the first).
func (c *AppCatalog) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

func (c *AppCatalog) load(ctx context.Context, refresh bool) ([]AppEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !refresh && !c.at.IsZero() && c.now().Sub(c.at) < c.ttl {
		return c.entries, nil
	}
	found, err := c.discover(ctx)
	if err != nil {
		return nil, err
	}
	c.generation++
	stamp := c.now().UnixMilli()
	entries := mergeEntries(found)
	for i := range entries {
		entries[i].DiscoveredAt, entries[i].Generation = stamp, c.generation
	}
	c.entries, c.at = entries, c.now()
	return entries, nil
}

// List returns entries matching query (all entries when query is empty),
// best matches first.
func (c *AppCatalog) List(ctx context.Context, query string, refresh bool) ([]AppEntry, error) {
	entries, err := c.load(ctx, refresh)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(query) == "" {
		return slices.Clone(entries), nil
	}
	exact, partial := matchEntries(entries, query)
	return append(exact, partial...), nil
}

// Resolve finds exactly one entry by app_id or name and verifies that it
// is still installed. A missing launcher invalidates the cache and is
// looked up once more before the application is reported as removed.
func (c *AppCatalog) Resolve(ctx context.Context, idOrName string) (AppEntry, error) {
	for attempt := range 2 {
		entries, err := c.load(ctx, attempt == 1)
		if err != nil {
			return AppEntry{}, err
		}
		entry, err := pickEntryLoose(entries, idOrName)
		if err != nil {
			if attempt == 0 && errors.Is(err, ErrAppNotFound) {
				continue
			}
			return AppEntry{}, err
		}
		if entry.Launch.Method != LaunchExecutable || c.exists(entry.Launch.Path) {
			return entry, nil
		}
		if attempt == 1 {
			return AppEntry{}, fmt.Errorf("%w: %s (%s) is no longer at %s", ErrAppNotInstalled, entry.Name, entry.ID, entry.Launch.Path)
		}
	}
	return AppEntry{}, fmt.Errorf("%w: %q", ErrAppNotFound, idOrName)
}

// ResolveCached is Resolve for a latency-sensitive guess. It reads the
// cached list only: a name that is not in it is reported as not found at
// once, with no re-discovery, so a miss costs microseconds instead of a
// full scan. The cache is filled by the first call or by List.
func (c *AppCatalog) ResolveCached(ctx context.Context, idOrName string) (AppEntry, error) {
	entries, err := c.load(ctx, false)
	if err != nil {
		return AppEntry{}, err
	}
	entry, err := pickEntryLoose(entries, idOrName)
	if err != nil {
		return AppEntry{}, err
	}
	if entry.Launch.Method != LaunchExecutable || c.exists(entry.Launch.Path) {
		return entry, nil
	}
	return AppEntry{}, fmt.Errorf("%w: %s (%s) is no longer at %s", ErrAppNotInstalled, entry.Name, entry.ID, entry.Launch.Path)
}

// pickEntryLoose is pickEntry for a name a person said. When the name as
// given is not found it also tries the name without a Turkish case or
// possessive ending ("hesap makinesini" for "Hesap Makinesi") and the
// common system-app aliases ("calc", "task manager"). A candidate that
// is ambiguous counts as a miss: only the name as given may report
// ambiguity, so a guess never picks between two programs.
func pickEntryLoose(entries []AppEntry, idOrName string) (AppEntry, error) {
	entry, err := pickEntry(entries, idOrName)
	if err == nil || !errors.Is(err, ErrAppNotFound) {
		return entry, err
	}
	for _, cand := range NameCandidates(idOrName)[1:] {
		if e, cerr := pickEntry(entries, cand); cerr == nil {
			return e, nil
		}
	}
	if e, ok := systemAlias(entries, idOrName); ok {
		return e, nil
	}
	return AppEntry{}, err
}

// turkishEndings are accusative and possessive endings in folded
// spelling (ı→i, ü→u), longest first, so "makinesini" yields "makinesi"
// before it yields "makines".
var turkishEndings = []string{"ini", "unu", "ni", "nu", "yi", "yu", "i", "u"}

// NameCandidates lists the names to try for a spoken application name,
// most specific first: the name as given, then the name with an
// apostrophe ending cut, then the last word with each Turkish ending
// removed. Only the last word carries the ending. Entries are never
// empty and never repeat.
func NameCandidates(name string) []string {
	out := []string{name}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	base := strings.ReplaceAll(strings.TrimSpace(name), "’", "'")
	if i := strings.IndexByte(base, '\''); i > 0 {
		base = base[:i]
		add(base)
	}
	words := strings.Fields(FoldName(base))
	if len(words) == 0 {
		return out
	}
	last := words[len(words)-1]
	for _, end := range turkishEndings {
		// Keep at least three letters: "i" must never shrink a short
		// word such as "wifi" into noise.
		if len(last)-len(end) >= 3 && strings.HasSuffix(last, end) {
			w := slices.Clone(words)
			w[len(w)-1] = strings.TrimSuffix(last, end)
			add(strings.Join(w, " "))
		}
	}
	return out
}

// systemApps maps a folded spoken name, in English or Turkish, to the
// launcher id fragments of the real program. An alias only resolves when
// an installed entry carries one of the fragments, so a machine without
// the program reports a miss.
var systemApps = []struct {
	names []string
	ids   []string
	// titles are folded display names the program has on localized
	// systems, for programs whose launcher id says nothing.
	titles []string
}{
	{[]string{"calc", "calculator", "hesap makinesi", "hesap makinasi"}, []string{"windowscalculator", `\calc.exe`, "exe:calc"}, nil},
	{[]string{"notepad", "not defteri", "notepad exe"}, []string{`\notepad.exe`, "exe:notepad", "windowsnotepad"}, nil},
	{[]string{"paint", "mspaint", "boya"}, []string{"mspaint"}, nil},
	{[]string{"explorer", "file explorer", "windows explorer", "dosya gezgini"}, []string{"windows.explorer", "exe:explorer"}, nil},
	{[]string{"settings", "windows settings", "ayarlar"}, []string{"immersivecontrolpanel"}, nil},
	{[]string{"task manager", "taskmgr", "gorev yoneticisi"}, []string{"taskmgr"}, []string{"gorev yoneticisi", "task manager"}},
	{[]string{"command prompt", "cmd", "komut istemi", "komut satiri"}, []string{`\cmd.exe`, "exe:cmd"}, nil},
	{[]string{"powershell", "power shell", "windows powershell"}, []string{"exe:powershell", `\powershell.exe`}, nil},
	{[]string{"snipping tool", "snippingtool", "ekran alintisi araci", "ekran alintisi"}, []string{"snippingtool", "screenclip"}, nil},
}

// systemAlias resolves a built-in alias against the installed entries.
// Each candidate spelling of the name is tried; exactly one entry must
// carry the id fragment.
func systemAlias(entries []AppEntry, name string) (AppEntry, bool) {
	for _, cand := range NameCandidates(name) {
		f := FoldName(cand)
		for _, app := range systemApps {
			if !slices.Contains(app.names, f) {
				continue
			}
			for _, title := range app.titles {
				var hit []AppEntry
				for _, e := range entries {
					if FoldName(e.Name) == title {
						hit = append(hit, e)
					}
				}
				if len(hit) == 1 {
					return hit[0], true
				}
			}
			for _, frag := range app.ids {
				var hit []AppEntry
				for _, e := range entries {
					if strings.Contains(strings.ToLower(e.ID), frag) {
						hit = append(hit, e)
					}
				}
				if len(hit) == 1 {
					return hit[0], true
				}
			}
		}
	}
	return AppEntry{}, false
}

func pickEntry(entries []AppEntry, idOrName string) (AppEntry, error) {
	for _, e := range entries {
		if e.ID == idOrName {
			return e, nil
		}
	}
	exact, partial := matchEntries(entries, idOrName)
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		return AppEntry{}, ambiguous(idOrName, exact)
	case len(partial) == 1:
		return partial[0], nil
	case len(partial) > 1:
		return AppEntry{}, ambiguous(idOrName, partial)
	}
	return AppEntry{}, fmt.Errorf("%w: no installed application matches %q; list apps to see what is installed", ErrAppNotFound, idOrName)
}

func ambiguous(q string, entries []AppEntry) error {
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, fmt.Sprintf("%s (%s, %s)", e.ID, e.Name, e.Scope))
	}
	return fmt.Errorf("%w: %q matches %s; pass one app_id", ErrAppAmbiguous, q, strings.Join(ids, "; "))
}

// matchEntries splits entries into exact name/alias matches and partial
// (token subset) matches of query.
func matchEntries(entries []AppEntry, query string) (exact, partial []AppEntry) {
	q := FoldName(query)
	if q == "" {
		return nil, nil
	}
	for _, e := range entries {
		names := append([]string{e.Name}, e.Aliases...)
		hit := 0
		for _, n := range names {
			f := FoldName(n)
			switch {
			case f == q:
				hit = 2
			case hit == 0 && queryWithinName(q, f):
				hit = 1
			}
		}
		switch hit {
		case 2:
			exact = append(exact, e)
		case 1:
			partial = append(partial, e)
		}
	}
	return exact, partial
}

// tokenSubset reports whether every token of the shorter name occurs in
// the longer one ("chrome" in "google chrome", "omer faruk" in "omer faruk
// aydin"). Profile names match this way in both directions.
func tokenSubset(a, b string) bool {
	ta, tb := strings.Fields(a), strings.Fields(b)
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	if len(ta) > len(tb) {
		ta, tb = tb, ta
	}
	for _, t := range ta {
		if !slices.Contains(tb, t) {
			return false
		}
	}
	return true
}

// queryWithinName reports whether every token of the query occurs in the
// application's name. Application matching goes one way on purpose: a query
// with extra words ("atlas fixture 58c8") names something else, and starting
// the app whose name it merely contains would launch the wrong program.
func queryWithinName(query, name string) bool {
	tq, tn := strings.Fields(query), strings.Fields(name)
	if len(tq) == 0 || len(tn) == 0 {
		return false
	}
	for _, t := range tq {
		if !slices.Contains(tn, t) {
			return false
		}
	}
	return true
}

// FoldName normalizes a display name for matching: case-insensitive
// without Turkish dotted/dotless I surprises, Turkish letters folded to
// ASCII, punctuation collapsed to single spaces.
func FoldName(s string) string {
	var b strings.Builder
	space := true
	for _, r := range s {
		switch r {
		case 'İ', 'I', 'ı':
			r = 'i'
		case 'Ş', 'ş':
			r = 's'
		case 'Ğ', 'ğ':
			r = 'g'
		case 'Ü', 'ü':
			r = 'u'
		case 'Ö', 'ö':
			r = 'o'
		case 'Ç', 'ç':
			r = 'c'
		default:
			r = unicode.ToLower(r)
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// mergeEntries joins entries that launch the same executable (for example
// App Paths and a known install folder), assigns stable ids and sorts by
// name. Executables sharing a base name at different paths keep separate
// ids with a path suffix.
func mergeEntries(found []AppEntry) []AppEntry {
	byKey := map[string]int{}
	var out []AppEntry
	for _, e := range found {
		key := launchKey(e.Launch)
		if key == "" {
			continue
		}
		if i, ok := byKey[key]; ok {
			m := &out[i]
			for _, s := range e.Sources {
				if !slices.Contains(m.Sources, s) {
					m.Sources = append(m.Sources, s)
				}
			}
			for _, a := range append([]string{e.Name}, e.Aliases...) {
				if a != "" && a != m.Name && !slices.Contains(m.Aliases, a) {
					m.Aliases = append(m.Aliases, a)
				}
			}
			for _, w := range e.Running {
				if !slices.ContainsFunc(m.Running, func(r AppWindow) bool { return r.WindowID == w.WindowID }) {
					m.Running = append(m.Running, w)
				}
			}
			if len(m.Profiles) == 0 {
				m.Profiles = e.Profiles
			}
			m.Verified = m.Verified || e.Verified
			continue
		}
		byKey[key] = len(out)
		out = append(out, e)
	}
	// Stable ids. Executables are named by base name; a base name used by
	// several paths gets a short path hash.
	bases := map[string]int{}
	for _, e := range out {
		if e.Launch.Method == LaunchExecutable {
			bases[exeBase(e.Launch.Path)]++
		}
	}
	for i := range out {
		e := &out[i]
		switch e.Launch.Method {
		case LaunchExecutable:
			base := exeBase(e.Launch.Path)
			e.ID = "exe:" + base
			if bases[base] > 1 {
				sum := sha256.Sum256([]byte(strings.ToLower(e.Launch.Path)))
				e.ID += "#" + hex.EncodeToString(sum[:3])
			}
		case LaunchAppsFolder:
			e.ID = "start:" + e.Launch.AppID
		}
		e.Aliases = slices.DeleteFunc(slices.Clone(e.Aliases), func(a string) bool { return a == e.Name })
		sort.Strings(e.Aliases)
		e.Aliases = slices.Compact(e.Aliases)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if FoldName(out[i].Name) != FoldName(out[j].Name) {
			return FoldName(out[i].Name) < FoldName(out[j].Name)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func launchKey(l AppLauncher) string {
	switch l.Method {
	case LaunchExecutable:
		if l.Path == "" {
			return ""
		}
		return "exe|" + strings.ToLower(filepath.Clean(l.Path))
	case LaunchAppsFolder:
		if l.AppID == "" {
			return ""
		}
		return "start|" + strings.ToLower(l.AppID)
	}
	return ""
}

func exeBase(path string) string {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(path, `\`, "/")))
	return strings.TrimSuffix(base, ".exe")
}

// LaunchPlan is a structured launch: the program and its literal argv.
type LaunchPlan struct {
	Entry   AppEntry        `json:"app"`
	Argv    []string        `json:"argv"`
	Profile *BrowserProfile `json:"profile,omitempty"`
	// ProcessName identifies the windows that verify the launch.
	ProcessName string `json:"process_name,omitempty"`
}

// PlanLaunch builds the argv for an entry. args are literal arguments;
// profile is a browser profile display name or directory, resolved against
// the entry's discovered profiles. Nothing is joined into shell text.
func PlanLaunch(entry AppEntry, args []string, profile string) (LaunchPlan, error) {
	if len(args) > 32 {
		return LaunchPlan{}, fmt.Errorf("%w: at most 32 arguments", ErrLaunchArgs)
	}
	for _, a := range args {
		if strings.ContainsRune(a, 0) || len(a) > 4096 {
			return LaunchPlan{}, fmt.Errorf("%w: arguments must be at most 4096 bytes without NUL", ErrLaunchArgs)
		}
		if strings.HasPrefix(strings.ToLower(a), "--profile-directory") {
			return LaunchPlan{}, fmt.Errorf("%w: choose a profile with profile, not a raw --profile-directory argument", ErrLaunchArgs)
		}
	}
	plan := LaunchPlan{Entry: entry}
	switch entry.Launch.Method {
	case LaunchExecutable:
		plan.Argv = append([]string{entry.Launch.Path}, args...)
		plan.ProcessName = filepath.Base(strings.ReplaceAll(entry.Launch.Path, `\`, "/"))
	case LaunchAppsFolder:
		if len(args) > 0 || profile != "" {
			return LaunchPlan{}, fmt.Errorf("%w: %s is a Start menu entry and accepts no arguments or profile", ErrLaunchArgs, entry.Name)
		}
		plan.Argv = []string{`explorer.exe`, `shell:AppsFolder\` + entry.Launch.AppID}
	default:
		return LaunchPlan{}, fmt.Errorf("%w: unknown launch method %q", ErrLaunchArgs, entry.Launch.Method)
	}
	if profile != "" {
		if !slices.Contains(entry.Capabilities, "browser_profiles") {
			return LaunchPlan{}, fmt.Errorf("%w: %s has no browser profiles", ErrLaunchArgs, entry.Name)
		}
		p, err := MatchProfile(entry.Profiles, profile)
		if err != nil {
			return LaunchPlan{}, err
		}
		plan.Profile = &p
		plan.Argv = append([]string{plan.Argv[0], "--profile-directory=" + p.Directory}, plan.Argv[1:]...)
	}
	return plan, nil
}

// MatchProfile resolves a profile by directory, exact display name, or a
// unique token match ("ömer faruk aydın" finds the profile "ömer faruk").
// Several candidates are reported instead of guessed.
func MatchProfile(profiles []BrowserProfile, want string) (BrowserProfile, error) {
	for _, p := range profiles {
		if p.Directory == want {
			return p, nil
		}
	}
	q := FoldName(want)
	var exact, partial []BrowserProfile
	for _, p := range profiles {
		f := FoldName(p.Name)
		switch {
		case f == q:
			exact = append(exact, p)
		case tokenSubset(q, f):
			partial = append(partial, p)
		}
	}
	pick := exact
	if len(pick) == 0 {
		pick = closestProfiles(partial, q)
	}
	switch len(pick) {
	case 1:
		return pick[0], nil
	case 0:
		names := make([]string, 0, len(profiles))
		for _, p := range profiles {
			names = append(names, p.Name)
		}
		return BrowserProfile{}, fmt.Errorf("%w: no profile matches %q; profiles: %s", ErrProfileNotFound, want, strings.Join(names, ", "))
	}
	names := make([]string, 0, len(pick))
	for _, p := range pick {
		names = append(names, fmt.Sprintf("%s (%s)", p.Name, p.Directory))
	}
	return BrowserProfile{}, fmt.Errorf("%w: %q matches %s; ask which one", ErrProfileAmbig, want, strings.Join(names, ", "))
}

// closestProfiles keeps the partial matches sharing the most words with q:
// "ömer faruk aydın" prefers "Ömer Faruk" over "Ömer". Equal overlap stays
// ambiguous.
func closestProfiles(partial []BrowserProfile, q string) []BrowserProfile {
	best, out := 0, []BrowserProfile(nil)
	for _, p := range partial {
		n := 0
		for _, t := range strings.Fields(FoldName(p.Name)) {
			if slices.Contains(strings.Fields(q), t) {
				n++
			}
		}
		switch {
		case n > best:
			best, out = n, []BrowserProfile{p}
		case n == best:
			out = append(out, p)
		}
	}
	return out
}
