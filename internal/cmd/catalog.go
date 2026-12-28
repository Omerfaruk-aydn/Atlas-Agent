package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/embedded"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/modelcatalog"
	"github.com/spf13/cobra"
)

var catalogCmd = &cobra.Command{
	Use:   "catalog",
	Short: "Inspect and update the live model catalog",
	Long: `The live model catalog lets new provider models and updated pricing,
context limits and capabilities reach Atlas-Agent without waiting for a new
application release. A curated catalog document is fetched over HTTPS with
ETag revalidation and validated before use; a local overrides file and live
provider model-listings add to it. Live listings also hide curated models a
provider stops reporting after repeated successful observations, and restore
them if a later listing reports them again. The embedded catalog bundled with
the binary is always the floor.

Typical commands:
  atlas catalog status      show the active sources and cache state
  atlas catalog refresh     fetch the remote catalog now
  atlas catalog diff        compare the effective catalog with embedded
  atlas catalog probe       ask configured providers which models they serve
  atlas catalog export      export the current catalog as JSON
  atlas catalog sync        refresh the distributable catalog (maintainers/CI)
  atlas catalog validate    validate catalog document files`,
}

func init() {
	catalogCmd.AddCommand(
		catalogStatusCmd,
		catalogRefreshCmd,
		catalogDiffCmd,
		catalogValidateCmd,
		catalogExportCmd,
		catalogProbeCmd,
		catalogSyncCmd,
	)
}

var catalogStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show live model catalog sources and cache state",
	RunE: func(cmd *cobra.Command, args []string) error {
		asJSON, _ := cmd.Flags().GetBool("json")
		dir := config.CatalogCacheDir()

		type sourceStatus struct {
			Path      string `json:"path,omitempty"`
			Present   bool   `json:"present"`
			Providers int    `json:"providers,omitempty"`
			Models    int    `json:"models,omitempty"`
			Revision  string `json:"revision,omitempty"`
			Error     string `json:"error,omitempty"`
		}
		type discoveredStatus struct {
			Entries    int            `json:"entries"`
			Models     int            `json:"models"`
			Missing    int            `json:"missing"`
			Hidden     int            `json:"hidden"`
			ByProvider map[string]int `json:"by_provider,omitempty"`
			Error      string         `json:"error,omitempty"`
		}
		type report struct {
			EmbeddedProviders int                       `json:"embedded_providers"`
			EmbeddedModels    int                       `json:"embedded_models"`
			RemoteURL         string                    `json:"remote_url,omitempty"`
			UpstreamURL       string                    `json:"upstream_url,omitempty"`
			Meta              modelcatalog.RemoteMeta   `json:"remote_meta,omitempty"`
			UpstreamMeta      modelcatalog.UpstreamMeta `json:"upstream_meta,omitempty"`
			RemoteCache       sourceStatus              `json:"remote_cache"`
			UpstreamCache     sourceStatus              `json:"upstream_cache"`
			Overrides         sourceStatus              `json:"overrides"`
			Discovered        discoveredStatus          `json:"discovered"`
		}

		embeddedProviders := embedded.GetAll()
		rep := report{EmbeddedProviders: len(embeddedProviders)}
		for _, p := range embeddedProviders {
			rep.EmbeddedModels += len(p.Models)
		}

		cwd, _ := ResolveCwd(cmd)
		dataDir, _ := cmd.Flags().GetString("data-dir")
		if cfgStore, err := config.LoadProviderSnapshot(cwd, dataDir); err == nil {
			rep.RemoteURL = cfgStore.Config().CatalogRemoteURL()
		} else {
			rep.RemoteURL = catalogRemoteURLFromEnv()
		}
		rep.UpstreamURL = catalogUpstreamURLFromEnv()
		rep.Meta = modelcatalog.LoadRemoteMeta(dir)
		rep.UpstreamMeta = modelcatalog.LoadUpstreamMeta(dir)

		rep.RemoteCache = sourceStatus{Path: filepath.Join(dir, modelcatalog.RemoteFileName)}
		if doc, _, ok := modelcatalog.LoadCachedRemoteDocument(dir); ok {
			rep.RemoteCache.Present = true
			rep.RemoteCache.Providers = len(doc.Providers)
			rep.RemoteCache.Models = documentModelCount(doc)
			rep.RemoteCache.Revision = doc.Revision
		}
		rep.UpstreamCache = sourceStatus{Path: filepath.Join(dir, modelcatalog.UpstreamFileName)}
		if providers, _, ok := modelcatalog.LoadCachedUpstream(dir); ok {
			rep.UpstreamCache.Present = true
			rep.UpstreamCache.Providers = len(providers)
			for _, p := range providers {
				rep.UpstreamCache.Models += len(p.Models)
			}
		}

		rep.Overrides = sourceStatus{Path: filepath.Join(dir, modelcatalog.OverridesFileName)}
		if doc, ok, err := modelcatalog.LoadOverrides(dir); err != nil {
			rep.Overrides.Error = err.Error()
		} else if ok {
			rep.Overrides.Present = true
			rep.Overrides.Providers = len(doc.Providers)
			rep.Overrides.Models = documentModelCount(doc)
			rep.Overrides.Revision = doc.Revision
		}

		rep.Discovered = discoveredStatus{ByProvider: map[string]int{}}
		if entries, err := modelcatalog.LoadDiscoveryFile(modelcatalog.DiscoveryPath(dir)); err != nil {
			rep.Discovered.Error = err.Error()
		} else {
			rep.Discovered.Entries = len(entries)
			for _, entry := range entries {
				rep.Discovered.Models += len(entry.Models)
				rep.Discovered.Missing += len(entry.Missing)
				rep.Discovered.Hidden += len(modelcatalog.ConfirmedMissing(entry, modelcatalog.DefaultMissingThreshold))
				rep.Discovered.ByProvider[entry.ProviderID] += len(entry.Models)
			}
		}

		if asJSON {
			return printCatalogJSON(cmd, rep)
		}
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Embedded catalog: %d providers, %d models\n", rep.EmbeddedProviders, rep.EmbeddedModels)
		remoteState := "disabled"
		if rep.RemoteURL != "" {
			remoteState = rep.RemoteURL
		}
		fmt.Fprintf(out, "Remote catalog:   %s\n", remoteState)
		if rep.RemoteCache.Present {
			fmt.Fprintf(out, "  cached: %d providers, %d models, revision %s", rep.RemoteCache.Providers, rep.RemoteCache.Models, rep.RemoteCache.Revision)
			if !rep.Meta.FetchedAt.IsZero() {
				fmt.Fprintf(out, ", fetched %s", rep.Meta.FetchedAt.Local().Format(time.RFC3339))
			}
			fmt.Fprintln(out)
		} else {
			fmt.Fprintln(out, "  cached: none")
		}
		if rep.Meta.LastError != "" {
			fmt.Fprintf(out, "  last error: %s\n", rep.Meta.LastError)
		}
		if rep.UpstreamURL != "" {
			fmt.Fprintf(out, "Upstream metadata: %s\n", rep.UpstreamURL)
			if rep.UpstreamCache.Present {
				fmt.Fprintf(out, "  cached: %d providers, %d models", rep.UpstreamCache.Providers, rep.UpstreamCache.Models)
				if !rep.UpstreamMeta.FetchedAt.IsZero() {
					fmt.Fprintf(out, ", fetched %s", rep.UpstreamMeta.FetchedAt.Local().Format(time.RFC3339))
				}
				fmt.Fprintln(out)
			} else {
				fmt.Fprintln(out, "  cached: none")
			}
			if rep.UpstreamMeta.LastError != "" {
				fmt.Fprintf(out, "  last error: %s\n", rep.UpstreamMeta.LastError)
			}
		}
		fmt.Fprintf(out, "Local overrides:  %s", rep.Overrides.Path)
		if rep.Overrides.Present {
			fmt.Fprintf(out, " (%d providers, %d models)", rep.Overrides.Providers, rep.Overrides.Models)
		} else if rep.Overrides.Error != "" {
			fmt.Fprintf(out, " (invalid: %s)", rep.Overrides.Error)
		} else {
			fmt.Fprint(out, " (none)")
		}
		fmt.Fprintln(out)
		fmt.Fprintf(out, "Discovered models: %d entries, %d models", rep.Discovered.Entries, rep.Discovered.Models)
		if len(rep.Discovered.ByProvider) > 0 {
			var ids []string
			for id := range rep.Discovered.ByProvider {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			var parts []string
			for _, id := range ids {
				parts = append(parts, fmt.Sprintf("%s=%d", id, rep.Discovered.ByProvider[id]))
			}
			fmt.Fprintf(out, " (%s)", strings.Join(parts, ", "))
		}
		if rep.Discovered.Hidden > 0 || rep.Discovered.Missing > 0 {
			fmt.Fprintf(out, "; %d hidden as missing from provider listings", rep.Discovered.Hidden)
			if pending := rep.Discovered.Missing - rep.Discovered.Hidden; pending > 0 {
				fmt.Fprintf(out, ", %d awaiting confirmation", pending)
			}
		}
		fmt.Fprintln(out)
		return nil
	},
}

var catalogRefreshCmd = &cobra.Command{
	Use:   "refresh",
	Short: "Fetch and validate the remote model catalog now",
	RunE: func(cmd *cobra.Command, args []string) error {
		url, _ := cmd.Flags().GetString("url")
		timeoutSeconds, _ := cmd.Flags().GetInt("timeout")
		if strings.TrimSpace(url) == "" {
			url = catalogRemoteURLFromEnv()
		}
		if strings.TrimSpace(url) == "" {
			url = modelcatalog.DefaultRemoteURL
		}
		if timeoutSeconds <= 0 {
			timeoutSeconds = 15
		}
		dir := config.CatalogCacheDir()
		timeout := time.Duration(timeoutSeconds) * time.Second
		if upstreamURL := catalogUpstreamURLFromEnv(); upstreamURL != "" {
			providers, meta, status, err := modelcatalog.SyncUpstream(cmd.Context(), modelcatalog.UpstreamSyncOptions{
				URL:     upstreamURL,
				Dir:     dir,
				Force:   true,
				Timeout: max(timeout, modelcatalog.DefaultUpstreamTimeout),
			})
			if err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: upstream metadata refresh failed (status: %s): %v\n", status, err)
			} else {
				models := 0
				for _, p := range providers {
					models += len(p.Models)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Upstream metadata %s: %s\nproviders: %d, models: %d, fetched: %s\ncache: %s\n",
					status, upstreamURL, len(providers), models, meta.FetchedAt.Local().Format(time.RFC3339), filepath.Join(dir, modelcatalog.UpstreamFileName))
			}
		}
		doc, meta, status, err := modelcatalog.SyncRemote(cmd.Context(), modelcatalog.RemoteOptions{
			URL:     url,
			Dir:     dir,
			Force:   true,
			Timeout: timeout,
		})
		if err != nil {
			return err
		}
		if doc == nil {
			return fmt.Errorf("no catalog document available (status: %s)", status)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Catalog %s: %s\nrevision: %s\nproviders: %d, models: %d\ncache: %s\n",
			status, url, meta.Revision, len(doc.Providers), documentModelCount(*doc), filepath.Join(dir, modelcatalog.RemoteFileName))
		return nil
	},
}

var catalogDiffCmd = &cobra.Command{
	Use:   "diff",
	Short: "Show how the effective catalog differs from the embedded catalog",
	RunE: func(cmd *cobra.Command, args []string) error {
		asJSON, _ := cmd.Flags().GetBool("json")
		base := embedded.GetAll()
		effective := base
		dir := config.CatalogCacheDir()
		if doc, _, ok := modelcatalog.LoadCachedRemoteDocument(dir); ok {
			effective, _ = modelcatalog.Merge(effective, doc)
		}
		if doc, ok, err := modelcatalog.LoadOverrides(dir); err != nil {
			return err
		} else if ok {
			effective, _ = modelcatalog.Merge(effective, doc)
		}
		changes := modelcatalog.DiffProviders(base, effective)
		if asJSON {
			return printCatalogJSON(cmd, changes)
		}
		out := cmd.OutOrStdout()
		if len(changes) == 0 {
			fmt.Fprintln(out, "Effective catalog matches the embedded catalog.")
			return nil
		}
		counts := map[string]int{}
		for _, change := range changes {
			counts[change.Kind]++
			fmt.Fprintf(out, "%-8s %s/%s\n", change.Kind, change.Provider, change.ModelID)
		}
		fmt.Fprintf(out, "%d added, %d updated, %d disabled\n", counts["added"], counts["updated"], counts["disabled"])
		return nil
	},
}

var catalogValidateCmd = &cobra.Command{
	Use:   "validate <file>...",
	Short: "Validate catalog document files",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		for _, path := range args {
			doc, err := modelcatalog.LoadDocumentFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "ok: %s (%d providers, %d models, revision %s)\n",
				path, len(doc.Providers), documentModelCount(doc), modelcatalog.DocumentRevision(doc))
		}
		return nil
	},
}

var catalogExportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export the catalog as a validated JSON document",
	RunE: func(cmd *cobra.Command, args []string) error {
		outPath, _ := cmd.Flags().GetString("out")
		effective, _ := cmd.Flags().GetBool("effective")
		providers := embedded.GetAll()
		source := "atlas catalog export"
		if effective {
			dir := config.CatalogCacheDir()
			if doc, _, ok := modelcatalog.LoadCachedRemoteDocument(dir); ok {
				providers, _ = modelcatalog.Merge(providers, doc)
			}
			if doc, ok, err := modelcatalog.LoadOverrides(dir); err != nil {
				return err
			} else if ok {
				providers, _ = modelcatalog.Merge(providers, doc)
			}
			source = "atlas catalog export --effective"
		}
		doc := modelcatalog.BuildDocument(providers, source, time.Now())
		if outPath == "" || outPath == "-" {
			data, err := json.MarshalIndent(doc, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return err
		}
		if err := modelcatalog.SaveDocument(outPath, doc); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s (%d providers, %d models, revision %s)\n",
			outPath, len(doc.Providers), documentModelCount(doc), doc.Revision)
		return nil
	},
}

var catalogSyncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Refresh the distributable catalog from embedded data and upstream sources",
	Long: `Build the catalog snapshot published for clients: start from the embedded
provider catalogs, merge current metadata and newly launched models from
models.dev for the providers whose IDs map one-to-one, validate the result
and write it to --out. When the content matches the existing file it is left
untouched so generated timestamps do not create empty commits. This command
is what the catalog-sync workflow runs on a schedule.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		outPath, _ := cmd.Flags().GetString("out")
		upstreamURL, _ := cmd.Flags().GetString("upstream-url")
		offline, _ := cmd.Flags().GetBool("offline")
		timeoutSeconds, _ := cmd.Flags().GetInt("timeout")
		if timeoutSeconds <= 0 {
			timeoutSeconds = 30
		}
		providers := embedded.GetAll()
		var syncStats modelcatalog.SyncStats
		if !offline {
			client := &http.Client{Timeout: time.Duration(timeoutSeconds) * time.Second}
			upstream, err := modelcatalog.FetchUpstream(cmd.Context(), client, upstreamURL)
			if err != nil {
				return err
			}
			providers, syncStats = modelcatalog.ApplyUpstream(providers, upstream)
		}
		doc := modelcatalog.BuildDocument(providers, "atlas catalog sync", time.Now())
		if err := modelcatalog.ValidateDocument(doc); err != nil {
			return fmt.Errorf("generated catalog failed validation: %w", err)
		}
		if outPath == "" {
			outPath = filepath.Join("catalog", "catalog.json")
		}
		if existing, err := modelcatalog.LoadDocumentFile(outPath); err == nil && modelcatalog.SameContent(existing, doc) {
			fmt.Fprintf(cmd.OutOrStdout(), "catalog up to date: revision %s (%d providers, %d models; upstream updated %d, added %d)\n",
				existing.Revision, len(existing.Providers), documentModelCount(existing), syncStats.UpdatedModels, syncStats.AddedModels)
			return nil
		}
		if err := modelcatalog.SaveDocument(outPath, doc); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "wrote %s: revision %s (%d providers, %d models; upstream updated %d, added %d)\n",
			outPath, doc.Revision, len(doc.Providers), documentModelCount(doc), syncStats.UpdatedModels, syncStats.AddedModels)
		return nil
	},
}

var catalogProbeCmd = &cobra.Command{
	Use:   "probe [provider...]",
	Short: "Query configured providers for models missing from the catalog",
	RunE: func(cmd *cobra.Command, args []string) error {
		asJSON, _ := cmd.Flags().GetBool("json")
		save, _ := cmd.Flags().GetBool("save")
		cwd, err := ResolveCwd(cmd)
		if err != nil {
			return err
		}
		dataDir, _ := cmd.Flags().GetString("data-dir")
		debug, _ := cmd.Flags().GetBool("debug")

		// This command probes explicitly; turn off the automatic pass so the
		// load does not spend time on the same requests first.
		prev, hadPrev := os.LookupEnv("ATLAS_CATALOG_DISCOVER")
		_ = os.Setenv("ATLAS_CATALOG_DISCOVER", "off")
		store, err := config.Init(cwd, dataDir, debug)
		if err != nil {
			restoreEnv("ATLAS_CATALOG_DISCOVER", prev, hadPrev)
			return err
		}
		restoreEnv("ATLAS_CATALOG_DISCOVER", prev, hadPrev)

		wanted := map[string]bool{}
		for _, arg := range args {
			wanted[arg] = true
		}
		cfg := store.Config()
		discoveryStore := modelcatalog.OpenDiscoveryStore(modelcatalog.DiscoveryPath(config.CatalogCacheDir()), modelcatalog.DefaultDiscoveryTTL)

		type probeReport struct {
			Provider string   `json:"provider"`
			New      []string `json:"new"`
			Hidden   []string `json:"hidden,omitempty"`
			Restored []string `json:"restored,omitempty"`
			Error    string   `json:"error,omitempty"`
		}
		var reports []probeReport
		for id, pc := range cfg.Providers.Seq2() {
			if len(wanted) > 0 && !wanted[id] {
				continue
			}
			if pc.Disable || !modelcatalog.SupportsModelListing(pc.Type) {
				continue
			}
			baseURL, err := store.Resolve(pc.BaseURL)
			if err != nil || strings.TrimSpace(baseURL) == "" {
				reports = append(reports, probeReport{Provider: id, Error: "base URL could not be resolved"})
				continue
			}
			credential := ""
			if pc.APIKey != "" {
				if key, err := store.Resolve(pc.APIKey); err == nil && key != "" {
					credential = key
				}
			}
			if credential == "" && pc.OAuthToken != nil && !pc.OAuthToken.IsExpired() {
				credential = pc.OAuthToken.AccessToken
			}
			if credential == "" {
				reports = append(reports, probeReport{Provider: id, Error: "no usable credential"})
				continue
			}
			models, err := modelcatalog.Probe(cmd.Context(), modelcatalog.ProbeOptions{
				Type:    pc.Type,
				BaseURL: baseURL,
				APIKey:  credential,
				Timeout: 10 * time.Second,
			})
			if err != nil {
				reports = append(reports, probeReport{Provider: id, Error: err.Error()})
				continue
			}
			if len(models) == 0 {
				reports = append(reports, probeReport{Provider: id, Error: "provider returned an empty model list"})
				continue
			}
			_, _ = modelcatalog.MergeDiscovered(pc.Models, models, nil)
			var newIDs []string
			seen := make(map[string]bool, len(pc.Models))
			candidates := make([]string, 0, len(pc.Models))
			for _, m := range pc.Models {
				seen[m.ID] = true
				if m.ID != "" {
					candidates = append(candidates, m.ID)
				}
			}
			for _, m := range models {
				if !seen[m.ID] && modelcatalog.LooksLikeChatModel(m.ID) {
					seen[m.ID] = true
					newIDs = append(newIDs, m.ID)
				}
			}
			sort.Strings(newIDs)
			report := probeReport{Provider: id, New: newIDs}
			if save {
				result, err := discoveryStore.RecordListing(
					id,
					baseURL,
					credential,
					models,
					candidates,
					modelcatalog.DefaultMissingThreshold,
					time.Now(),
				)
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not save discovered models for %s: %v\n", id, err)
				}
				report.Hidden = result.Hidden
				report.Restored = result.Restored
			}
			reports = append(reports, report)
		}
		if asJSON {
			return printCatalogJSON(cmd, reports)
		}
		out := cmd.OutOrStdout()
		if len(reports) == 0 {
			fmt.Fprintln(out, "No configured provider supports model listing (or none matched).")
			return nil
		}
		for _, rep := range reports {
			if rep.Error != "" {
				fmt.Fprintf(out, "%s: error: %s\n", rep.Provider, rep.Error)
				continue
			}
			var parts []string
			if len(rep.New) > 0 {
				parts = append(parts, fmt.Sprintf("%d new model(s): %s", len(rep.New), strings.Join(rep.New, ", ")))
			}
			if len(rep.Hidden) > 0 {
				parts = append(parts, fmt.Sprintf("%d hidden as missing: %s", len(rep.Hidden), strings.Join(rep.Hidden, ", ")))
			}
			if len(rep.Restored) > 0 {
				parts = append(parts, fmt.Sprintf("%d restored: %s", len(rep.Restored), strings.Join(rep.Restored, ", ")))
			}
			if len(parts) == 0 {
				fmt.Fprintf(out, "%s: no new models listed\n", rep.Provider)
				continue
			}
			fmt.Fprintf(out, "%s: %s\n", rep.Provider, strings.Join(parts, "; "))
		}
		return nil
	},
}

func restoreEnv(key, value string, had bool) {
	if had {
		_ = os.Setenv(key, value)
		return
	}
	_ = os.Unsetenv(key)
}

func catalogRemoteURLFromEnv() string {
	raw, ok := os.LookupEnv("ATLAS_CATALOG_URL")
	if ok {
		raw = strings.TrimSpace(raw)
		switch strings.ToLower(raw) {
		case "off", "none", "false", "0", "":
		default:
			return raw
		}
	}
	return modelcatalog.DefaultRemoteURL
}

func catalogUpstreamURLFromEnv() string {
	raw, ok := os.LookupEnv("ATLAS_CATALOG_UPSTREAM_URL")
	if ok {
		raw = strings.TrimSpace(raw)
		switch strings.ToLower(raw) {
		case "off", "none", "false", "0":
			return ""
		case "":
			// Unset behaves like the default.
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
	return modelcatalog.DefaultUpstreamURL
}

func documentModelCount(doc modelcatalog.Document) int {
	total := 0
	for _, p := range doc.Providers {
		total += len(p.Models)
	}
	return total
}

func printCatalogJSON(cmd *cobra.Command, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}

func init() {
	catalogStatusCmd.Flags().Bool("json", false, "Print status as JSON")
	catalogRefreshCmd.Flags().String("url", "", "Catalog document URL (defaults to ATLAS_CATALOG_URL or the repository catalog)")
	catalogRefreshCmd.Flags().Int("timeout", 15, "Fetch timeout in seconds")
	catalogDiffCmd.Flags().Bool("json", false, "Print differences as JSON")
	catalogExportCmd.Flags().String("out", "", "Write the catalog to this file (- or empty for stdout)")
	catalogExportCmd.Flags().Bool("effective", false, "Export the effective catalog including cached remote and local overrides")
	catalogProbeCmd.Flags().Bool("json", false, "Print probe results as JSON")
	catalogProbeCmd.Flags().Bool("save", true, "Save discovered models to the discovery cache")
	catalogSyncCmd.Flags().String("out", filepath.Join("catalog", "catalog.json"), "Output catalog document path")
	catalogSyncCmd.Flags().String("upstream-url", modelcatalog.DefaultUpstreamURL, "Upstream models.dev API URL")
	catalogSyncCmd.Flags().Bool("offline", false, "Skip upstream fetch and export embedded catalog only")
	catalogSyncCmd.Flags().Int("timeout", 30, "Upstream fetch timeout in seconds")
}
