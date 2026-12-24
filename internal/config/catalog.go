package config

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelcatalog"
)

const (
	defaultCatalogTTLHours          = 24
	defaultCatalogTimeoutSeconds    = 8
	defaultCatalogDiscoveryTTLHours = 12
	catalogDiscoveryTimeout         = 5 * time.Second
	catalogRemoteRetryInterval      = 10 * time.Minute
)

// CatalogOptions configures the live model catalog: the remote curated
// metadata overlay and live discovery from provider model-listing endpoints.
type CatalogOptions struct {
	URL               string `json:"url,omitempty" jsonschema:"description=Remote catalog document URL. Defaults to the Atlas-Agent repository catalog; the ATLAS_CATALOG_URL environment variable overrides it (set it to off to disable).,format=uri"`
	DisableRemote     bool   `json:"disable_remote,omitempty" jsonschema:"description=Do not fetch the remote curated model catalog. Embedded metadata, the local overrides file and live provider discovery keep working.,default=false"`
	TTLHours          int    `json:"ttl_hours,omitempty" jsonschema:"description=Hours a fetched remote catalog stays fresh before it is revalidated with the server. 0 uses the default of 24.,default=24,minimum=0"`
	TimeoutSeconds    int    `json:"timeout_seconds,omitempty" jsonschema:"description=Seconds to wait for one remote catalog fetch. 0 uses the default of 8.,default=8,minimum=0"`
	DisableDiscovery  bool   `json:"disable_discovery,omitempty" jsonschema:"description=Do not query configured providers' model-listing endpoints to discover models that are missing from the catalog.,default=false"`
	DiscoveryTTLHours int    `json:"discovery_ttl_hours,omitempty" jsonschema:"description=Hours a live provider model listing stays cached. 0 uses the default of 12.,default=12,minimum=0"`
}

// isTestProcess reports whether this binary is a Go test executable. Network
// defaults (remote catalog fetch and live provider discovery) stay off in
// tests unless the test explicitly configures a URL or endpoint.
func isTestProcess() bool {
	return flag.Lookup("test.v") != nil || strings.HasSuffix(strings.ToLower(os.Args[0]), ".test") || strings.HasSuffix(strings.ToLower(os.Args[0]), ".test.exe")
}

// CatalogCacheDir is where the deployed catalog cache, local overrides and
// discovery cache live, next to the global config file.
func CatalogCacheDir() string {
	return filepath.Join(filepath.Dir(GlobalConfigData()), "catalog")
}

func (c *Config) catalogOptions() *CatalogOptions {
	if c == nil || c.Options == nil {
		return nil
	}
	return c.Options.Catalog
}

// catalogRemoteURL resolves the active remote catalog URL. Precedence is the
// ATLAS_CATALOG_URL environment variable, the explicit catalog.url option,
// then the built-in repository catalog for real (non-test) processes.
func (c *Config) catalogRemoteURL() string {
	if raw, ok := os.LookupEnv("ATLAS_CATALOG_URL"); ok {
		raw = strings.TrimSpace(raw)
		switch strings.ToLower(raw) {
		case "off", "none", "false", "0":
			return ""
		case "":
			// Empty env var behaves like unset.
		default:
			return raw
		}
	}
	opts := c.catalogOptions()
	if opts != nil && opts.DisableRemote {
		return ""
	}
	if opts != nil && strings.TrimSpace(opts.URL) != "" {
		return strings.TrimSpace(opts.URL)
	}
	if isTestProcess() {
		return ""
	}
	return modelcatalog.DefaultRemoteURL
}

// CatalogRemoteURL returns the remote catalog URL that would be used with
// this configuration (empty when disabled).
func (c *Config) CatalogRemoteURL() string { return c.catalogRemoteURL() }

// catalogUpstreamURL resolves the models.dev metadata URL used to refresh
// context limits, capabilities and reasoning effort levels at startup. The
// ATLAS_CATALOG_UPSTREAM_URL environment variable overrides it; off/none/
// false/0 disables it, as does disabling the remote catalog (unless the
// upstream variable is set explicitly).
func (c *Config) catalogUpstreamURL() string {
	if raw, ok := os.LookupEnv("ATLAS_CATALOG_UPSTREAM_URL"); ok {
		raw = strings.TrimSpace(raw)
		switch strings.ToLower(raw) {
		case "off", "none", "false", "0":
			return ""
		case "":
			// Empty means unset; fall through to defaults.
		default:
			return raw
		}
	}
	if raw, ok := os.LookupEnv("ATLAS_CATALOG_URL"); ok {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "off", "none", "false", "0":
			return ""
		}
	}
	opts := c.catalogOptions()
	if opts != nil && opts.DisableRemote {
		return ""
	}
	if isTestProcess() {
		return ""
	}
	return modelcatalog.DefaultUpstreamURL
}

// CatalogUpstreamURL returns the models.dev metadata URL that would be used
// with this configuration (empty when disabled).
func (c *Config) CatalogUpstreamURL() string { return c.catalogUpstreamURL() }

// CatalogDiscoveryEnabled reports whether live provider model discovery is on.
func (c *Config) CatalogDiscoveryEnabled() bool { return c.catalogDiscoveryEnabled() }

func (c *Config) catalogTTL() time.Duration {
	hours := defaultCatalogTTLHours
	if opts := c.catalogOptions(); opts != nil && opts.TTLHours > 0 {
		hours = min(opts.TTLHours, 24*30)
	}
	return time.Duration(hours) * time.Hour
}

func (c *Config) catalogTimeout() time.Duration {
	seconds := defaultCatalogTimeoutSeconds
	if opts := c.catalogOptions(); opts != nil && opts.TimeoutSeconds > 0 {
		seconds = min(opts.TimeoutSeconds, 120)
	}
	return time.Duration(seconds) * time.Second
}

// catalogDiscoveryEnabled reports whether live model discovery is on. It is
// on by default outside tests and can be turned off globally or per provider
// with discover_models: false.
func (c *Config) catalogDiscoveryEnabled() bool {
	opts := c.catalogOptions()
	if opts != nil && opts.DisableDiscovery {
		return false
	}
	if raw, ok := os.LookupEnv("ATLAS_CATALOG_DISCOVER"); ok {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "off", "none", "false", "0":
			return false
		}
	}
	if isTestProcess() && opts == nil {
		return false
	}
	return true
}

func (c *Config) catalogDiscoveryTTL() time.Duration {
	hours := defaultCatalogDiscoveryTTLHours
	if opts := c.catalogOptions(); opts != nil && opts.DiscoveryTTLHours > 0 {
		hours = min(opts.DiscoveryTTLHours, 24*30)
	}
	return time.Duration(hours) * time.Hour
}

// applyLiveCatalog merges upstream metadata, the remote curated catalog and
// the local overrides document onto the base provider list. It never fails
// startup: a missing, unreachable or invalid source leaves the best available
// catalog in place. Precedence stays embedded -> upstream -> remote curated ->
// local overrides, so operator overrides always win.
func applyLiveCatalog(ctx context.Context, cfg *Config, base []catwalk.Provider) []catwalk.Provider {
	if url := cfg.catalogUpstreamURL(); url != "" {
		upstream, _, status, err := modelcatalog.SyncUpstream(ctx, modelcatalog.UpstreamSyncOptions{
			URL:           url,
			Dir:           CatalogCacheDir(),
			TTL:           cfg.catalogTTL(),
			Timeout:       max(cfg.catalogTimeout(), modelcatalog.DefaultUpstreamTimeout),
			RetryInterval: catalogRemoteRetryInterval,
		})
		if err != nil {
			slog.Warn("Upstream model metadata refresh failed; keeping the best available metadata", "url", url, "status", status, "error", err)
		}
		if len(upstream) > 0 {
			var stats modelcatalog.SyncStats
			base, stats = modelcatalog.ApplyUpstream(base, upstream)
			if stats.UpdatedModels > 0 || stats.AddedModels > 0 {
				slog.Info("Applied upstream model metadata", "status", status,
					"mapped_providers", stats.MappedProviders, "updated_models", stats.UpdatedModels, "added_models", stats.AddedModels)
			}
		}
	}

	if url := cfg.catalogRemoteURL(); url != "" {
		doc, meta, status, err := modelcatalog.SyncRemote(ctx, modelcatalog.RemoteOptions{
			URL:           url,
			Dir:           CatalogCacheDir(),
			TTL:           cfg.catalogTTL(),
			Timeout:       cfg.catalogTimeout(),
			RetryInterval: catalogRemoteRetryInterval,
		})
		if err != nil {
			slog.Warn("Live model catalog refresh failed; keeping the best available catalog", "url", url, "status", status, "error", err)
		}
		if doc != nil {
			var stats modelcatalog.MergeStats
			base, stats = modelcatalog.Merge(base, *doc)
			if status == "updated" || stats.Changed() {
				slog.Info("Applied live model catalog", "status", status, "revision", meta.Revision,
					"added_models", stats.AddedModels, "updated_models", stats.UpdatedModels, "disabled_models", stats.DisabledModels)
			}
		}
	}

	overrides, ok, err := modelcatalog.LoadOverrides(CatalogCacheDir())
	if err != nil {
		slog.Warn("Ignoring invalid local model catalog overrides; fix the file or remove it", "path", filepath.Join(CatalogCacheDir(), modelcatalog.OverridesFileName), "error", err)
	} else if ok {
		var stats modelcatalog.MergeStats
		base, stats = modelcatalog.Merge(base, overrides)
		if stats.Changed() {
			slog.Info("Applied local model catalog overrides", "path", filepath.Join(CatalogCacheDir(), modelcatalog.OverridesFileName),
				"added_models", stats.AddedModels, "updated_models", stats.UpdatedModels, "disabled_models", stats.DisabledModels)
		}
	}
	return base
}

// activeCatalogDisabledModels returns the kill-switch IDs declared by the
// remote cache and local overrides, keyed by provider ID. Discovery consults
// it so a model an operator disabled is not immediately re-added by a probe.
func activeCatalogDisabledModels() map[string]map[string]bool {
	disabled := map[string]map[string]bool{}
	add := func(doc modelcatalog.Document) {
		for providerID, p := range doc.Providers {
			for _, id := range p.DisabledModels {
				if disabled[providerID] == nil {
					disabled[providerID] = map[string]bool{}
				}
				disabled[providerID][id] = true
			}
		}
	}
	if doc, _, ok := modelcatalog.LoadCachedRemoteDocument(CatalogCacheDir()); ok {
		add(doc)
	}
	if doc, ok, err := modelcatalog.LoadOverrides(CatalogCacheDir()); err == nil && ok {
		add(doc)
	}
	return disabled
}

type catalogProbeCandidate struct {
	id           string
	baseURL      string
	credential   string
	providerType catwalk.Type
	candidates   []string
	protected    map[string]bool
}

type discoveryListing struct {
	id          string
	models      []catwalk.Model
	hidden      []string
	newlyHidden []string
	restored    []string
}

// discoveryCandidates returns the curated model IDs that a provider listing
// is expected to reflect, excluding models the user declared explicitly.
func discoveryCandidates(models []catwalk.Model, protected map[string]bool) []string {
	ids := make([]string, 0, len(models))
	for _, model := range models {
		if model.ID == "" || protected[model.ID] {
			continue
		}
		ids = append(ids, model.ID)
	}
	return ids
}

func withoutProtected(ids []string, protected map[string]bool) []string {
	if len(protected) == 0 || len(ids) == 0 {
		return ids
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !protected[id] {
			out = append(out, id)
		}
	}
	return out
}

func hiddenForEntry(entry modelcatalog.DiscoveryEntry, protected map[string]bool) []string {
	return withoutProtected(
		modelcatalog.ConfirmedMissing(entry, modelcatalog.DefaultMissingThreshold),
		protected,
	)
}

// mergeKnownProviderDiscovery discovers models from configured known
// providers' model-listing endpoints, appends only models the catalog does not
// know yet and hides curated models that successful listings have stopped
// reporting. Curated metadata always wins. Runs concurrently, caches its
// answer per provider/endpoint/credential fingerprint and falls back to the
// stale cache when a probe fails.
func (c *Config) mergeKnownProviderDiscovery(
	ctx context.Context,
	store *ConfigStore,
	resolver VariableResolver,
	knownProviderNames map[string]bool,
	declared map[string]map[string]bool,
) {
	if !c.catalogDiscoveryEnabled() {
		return
	}
	disabled := activeCatalogDisabledModels()
	discoveryStore := modelcatalog.OpenDiscoveryStore(
		modelcatalog.DiscoveryPath(CatalogCacheDir()),
		c.catalogDiscoveryTTL(),
	)

	var candidates []catalogProbeCandidate
	var ready []discoveryListing
	now := time.Now()

	for id, pc := range c.Providers.Seq2() {
		if !knownProviderNames[id] || id == string(catwalk.InferenceProviderNvidiaNIM) {
			continue
		}
		if supportsAccountModels(id) {
			// OAuth account providers list their entitlement through their
			// own account listing, which negotiates provider-specific tokens
			// and headers.
			continue
		}
		if pc.Disable {
			continue
		}
		if pc.AutoDiscoverModels != nil && !*pc.AutoDiscoverModels {
			continue
		}
		if !modelcatalog.SupportsModelListing(pc.Type) {
			continue
		}
		baseURL, err := resolver.ResolveValue(pc.BaseURL)
		if err != nil || strings.TrimSpace(baseURL) == "" {
			continue
		}
		credential := resolveDiscoveryCredential(pc, resolver)
		if credential == "" {
			continue
		}
		protected := declared[id]
		if entry, ok := discoveryStore.LookupEntry(id, baseURL, credential); ok {
			if discoveryStore.Fresh(entry, now) {
				if len(entry.Models) > 0 {
					ready = append(ready, discoveryListing{
						id:     id,
						models: entry.Models,
						hidden: hiddenForEntry(entry, protected),
					})
				}
				continue
			}
		}
		candidates = append(candidates, catalogProbeCandidate{
			id:           id,
			baseURL:      baseURL,
			credential:   credential,
			providerType: pc.Type,
			candidates:   discoveryCandidates(pc.Models, protected),
			protected:    protected,
		})
	}

	probed := make(map[string]discoveryListing, len(candidates))
	if len(candidates) > 0 {
		probeCtx, cancel := context.WithTimeout(ctx, catalogDiscoveryTimeout)
		defer cancel()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, candidate := range candidates {
			candidate := candidate
			wg.Go(func() {
				models, err := modelcatalog.Probe(probeCtx, modelcatalog.ProbeOptions{
					Type:    candidate.providerType,
					BaseURL: candidate.baseURL,
					APIKey:  candidate.credential,
					Timeout: catalogDiscoveryTimeout,
				})
				if err == nil && len(models) == 0 {
					err = errors.New("provider returned an empty model list")
				}
				if err != nil {
					slog.Debug("Live model discovery probe failed", "provider", candidate.id, "error", err)
					if entry, ok := discoveryStore.LookupEntry(candidate.id, candidate.baseURL, candidate.credential); ok && len(entry.Models) > 0 {
						mu.Lock()
						probed[candidate.id] = discoveryListing{
							id:     candidate.id,
							models: entry.Models,
							hidden: hiddenForEntry(entry, candidate.protected),
						}
						mu.Unlock()
					}
					return
				}
				result, err := discoveryStore.RecordListing(
					candidate.id,
					candidate.baseURL,
					candidate.credential,
					models,
					candidate.candidates,
					modelcatalog.DefaultMissingThreshold,
					time.Now(),
				)
				if err != nil {
					slog.Debug("Could not save discovered models", "provider", candidate.id, "error", err)
				}
				mu.Lock()
				probed[candidate.id] = discoveryListing{
					id:          candidate.id,
					models:      models,
					hidden:      withoutProtected(result.Hidden, candidate.protected),
					newlyHidden: withoutProtected(result.NewlyHidden, candidate.protected),
					restored:    withoutProtected(result.Restored, candidate.protected),
				}
				mu.Unlock()
			})
		}
		wg.Wait()
	}

	for _, item := range ready {
		c.mergeDiscoveredModels(item, disabled)
	}
	for _, item := range probed {
		c.mergeDiscoveredModels(item, disabled)
	}
}

func (c *Config) mergeDiscoveredModels(item discoveryListing, disabled map[string]map[string]bool) {
	pc, ok := c.Providers.Get(item.id)
	if !ok || pc.Disable {
		return
	}
	skip := make(map[string]bool, len(disabled[item.id])+len(item.hidden))
	for id := range disabled[item.id] {
		skip[id] = true
	}
	for _, id := range item.hidden {
		skip[id] = true
	}

	var removedIDs []string
	if len(item.hidden) > 0 {
		hiddenSet := make(map[string]bool, len(item.hidden))
		for _, id := range item.hidden {
			hiddenSet[id] = true
		}
		kept := make([]catwalk.Model, 0, len(pc.Models))
		for _, m := range pc.Models {
			if hiddenSet[m.ID] {
				removedIDs = append(removedIDs, m.ID)
				continue
			}
			kept = append(kept, m)
		}
		pc.Models = kept
	}
	merged, added := modelcatalog.MergeDiscovered(pc.Models, item.models, skip)
	if len(removedIDs) == 0 && added == 0 {
		if len(item.restored) > 0 {
			slog.Info("Live model discovery restored models reported by the provider",
				"provider", item.id, "count", len(item.restored), "models", item.restored)
		}
		return
	}
	pc.Models = merged
	c.Providers.Set(item.id, pc)
	if len(removedIDs) > 0 {
		slog.Info("Live model discovery hid models missing from the provider listing",
			"provider", item.id, "count", len(removedIDs), "models", removedIDs)
	} else if len(item.newlyHidden) > 0 {
		slog.Info("Live model discovery hid models missing from the provider listing",
			"provider", item.id, "count", len(item.newlyHidden), "models", item.newlyHidden)
	}
	if added > 0 {
		slog.Info("Live model discovery added models", "provider", item.id, "count", added)
	}
	if len(item.restored) > 0 {
		slog.Info("Live model discovery restored models reported by the provider",
			"provider", item.id, "count", len(item.restored), "models", item.restored)
	}
}

func resolveDiscoveryCredential(pc ProviderConfig, resolver VariableResolver) string {
	if pc.APIKey != "" {
		if key, err := resolver.ResolveValue(pc.APIKey); err == nil && key != "" {
			return key
		}
	}
	for _, template := range pc.APIKeys {
		if key, err := resolver.ResolveValue(template); err == nil && key != "" {
			return key
		}
	}
	if pc.OAuthToken != nil && !pc.OAuthToken.IsExpired() {
		if pc.OAuthToken.AccessToken != "" {
			return pc.OAuthToken.AccessToken
		}
	}
	return ""
}
