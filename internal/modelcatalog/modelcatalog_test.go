package modelcatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

func validDocument() Document {
	return Document{
		SchemaVersion: CurrentSchemaVersion,
		Providers: map[string]Provider{
			"openai": {
				DefaultLargeModelID: "gpt-new",
				Models: []catwalk.Model{
					{ID: "gpt-existing", Name: "GPT Existing", CostPer1MIn: 2, CostPer1MOut: 8, ContextWindow: 128000, DefaultMaxTokens: 16384},
					{ID: "gpt-new", Name: "GPT New", CostPer1MIn: 1, CostPer1MOut: 4, ContextWindow: 200000, DefaultMaxTokens: 32768},
				},
				DisabledModels: []string{"gpt-old"},
			},
		},
	}
}

func TestDecodeDocumentStrictValidation(t *testing.T) {
	t.Parallel()

	doc := validDocument()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	decoded, err := DecodeDocument(data)
	require.NoError(t, err)
	require.Equal(t, doc.Providers["openai"].DefaultLargeModelID, decoded.Providers["openai"].DefaultLargeModelID)

	// Unknown fields (for example an attempted endpoint override) fail.
	withUnknown := strings.Replace(string(data), `"schema_version":1`, `"schema_version":1,"api_endpoint":"https://evil.example"`, 1)
	_, err = DecodeDocument([]byte(withUnknown))
	require.ErrorContains(t, err, "unknown field")

	// Trailing data fails.
	_, err = DecodeDocument(append(append([]byte{}, data...), []byte(` {"x":1}`)...))
	require.ErrorContains(t, err, "trailing data")

	bad := []struct {
		name   string
		mutate func(*Document)
		want   string
	}{
		{"unsupported schema", func(d *Document) { d.SchemaVersion = 99 }, "unsupported catalog schema_version"},
		{"no providers", func(d *Document) { d.Providers = nil }, "no providers"},
		{"bad provider id", func(d *Document) { d.Providers["Bad ID"] = d.Providers["openai"] }, "invalid provider id"},
		{"duplicate model", func(d *Document) {
			p := d.Providers["openai"]
			p.Models = append(p.Models, p.Models[0])
			d.Providers["openai"] = p
		}, "duplicate model"},
		{"negative cost", func(d *Document) {
			p := d.Providers["openai"]
			p.Models[0].CostPer1MIn = -1
			d.Providers["openai"] = p
		}, "out-of-range cost"},
		{"whitespace model id", func(d *Document) {
			p := d.Providers["openai"]
			p.Models[0].ID = "bad id"
			d.Providers["openai"] = p
		}, "whitespace"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := validDocument()
			tc.mutate(&d)
			require.ErrorContains(t, ValidateDocument(d), tc.want)
		})
	}
}

func TestDecodeDocumentRejectsOversize(t *testing.T) {
	t.Parallel()
	data := make([]byte, MaxDocumentBytes+1)
	_, err := DecodeDocument(data)
	require.ErrorContains(t, err, "more than the limit")
}

func TestMergeAppliesOverlayAndKeepsBaseUntouched(t *testing.T) {
	t.Parallel()

	lifecycle := &catwalk.ModelLifecycle{Status: "deprecated", SourceURL: "https://example.com/models", VerifiedAt: "2026-01-01"}
	base := []catwalk.Provider{{
		ID:                  "openai",
		Name:                "OpenAI",
		DefaultLargeModelID: "gpt-old",
		DefaultSmallModelID: "gpt-existing",
		Models: []catwalk.Model{
			{ID: "gpt-existing", Name: "Old Name", ContextWindow: 100, DefaultMaxTokens: 10, CostPer1MIn: 1},
			{ID: "gpt-old", Name: "Old", ContextWindow: 100, DefaultMaxTokens: 10, Lifecycle: lifecycle},
		},
	}, {
		ID:     "anthropic",
		Name:   "Anthropic",
		Models: []catwalk.Model{{ID: "claude"}},
	}}
	original := base[0].Models[0]

	doc := Document{
		SchemaVersion: CurrentSchemaVersion,
		Providers: map[string]Provider{
			"openai": {
				DefaultLargeModelID: "gpt-new",
				Models: []catwalk.Model{
					{ID: "gpt-existing", Name: "New Name", ContextWindow: 1000, DefaultMaxTokens: 100, CostPer1MIn: 2},
					{ID: "gpt-new", Name: "New", ContextWindow: 2000, DefaultMaxTokens: 200},
					{ID: "gpt-old", Name: "Old Updated", ContextWindow: 100, DefaultMaxTokens: 10},
				},
				DisabledModels: []string{"gpt-old"},
			},
			"unknown-provider": {Models: []catwalk.Model{{ID: "x"}}},
		},
	}
	merged, stats := Merge(base, doc)

	require.Equal(t, 1, stats.AppliedProviders)
	require.Equal(t, 1, stats.IgnoredProviders)
	require.Equal(t, 1, stats.AddedModels)
	require.Equal(t, 1, stats.UpdatedModels)
	require.Equal(t, 1, stats.DisabledModels)
	require.True(t, stats.Changed())

	require.Equal(t, original, base[0].Models[0], "Merge must not mutate the base catalog")
	p := merged[0]
	require.Equal(t, "gpt-new", p.DefaultLargeModelID)
	require.Equal(t, "gpt-existing", p.DefaultSmallModelID)
	var ids []string
	for _, m := range p.Models {
		ids = append(ids, m.ID)
	}
	require.Equal(t, []string{"gpt-existing", "gpt-new"}, ids, "disabled model is removed and new model is appended")
	require.Equal(t, "New Name", p.Models[0].Name)
	require.Equal(t, float64(2), p.Models[0].CostPer1MIn)
	require.Equal(t, int64(2000), p.Models[1].ContextWindow)
	require.Equal(t, []catwalk.Model{{ID: "claude"}}, merged[1].Models)
}

func TestLifecyclePreservedWhenOverlayOmitsIt(t *testing.T) {
	t.Parallel()
	lifecycle := &catwalk.ModelLifecycle{Status: "retired", SourceURL: "https://example.com", VerifiedAt: "2026-01-01"}
	base := []catwalk.Provider{{ID: "p", Models: []catwalk.Model{{ID: "m", Lifecycle: lifecycle}}}}
	doc := Document{SchemaVersion: CurrentSchemaVersion, Providers: map[string]Provider{
		"p": {Models: []catwalk.Model{{ID: "m", Name: "M", ContextWindow: 10, DefaultMaxTokens: 1}}},
	}}
	merged, _ := Merge(base, doc)
	require.NotNil(t, merged[0].Models[0].Lifecycle)
	require.Equal(t, "retired", merged[0].Models[0].Lifecycle.Status)
}

func TestDocumentRevisionAndSameContent(t *testing.T) {
	t.Parallel()
	providers := []catwalk.Provider{{ID: "openai", Models: []catwalk.Model{{ID: "a", Name: "A"}}}}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	docA := BuildDocument(providers, "test", now)
	docB := BuildDocument(providers, "other-source", now.Add(time.Hour))
	require.Equal(t, docA.Revision, docB.Revision)
	require.Equal(t, DocumentRevision(docA), docA.Revision)
	require.True(t, SameContent(docA, docB))

	providers[0].Models = append(providers[0].Models, catwalk.Model{ID: "b", Name: "B"})
	docC := BuildDocument(providers, "test", now)
	require.NotEqual(t, docA.Revision, docC.Revision)
	require.False(t, SameContent(docA, docC))
}

func TestDiffProviders(t *testing.T) {
	t.Parallel()
	base := []catwalk.Provider{{ID: "openai", Models: []catwalk.Model{{ID: "a", ContextWindow: 1}, {ID: "b", ContextWindow: 1}, {ID: "c", ContextWindow: 1}}}}
	effective := []catwalk.Provider{{ID: "openai", Models: []catwalk.Model{{ID: "a", ContextWindow: 2}, {ID: "b", ContextWindow: 1}, {ID: "d", ContextWindow: 1}}}}
	changes := DiffProviders(base, effective)
	require.Equal(t, []ModelChange{
		{Provider: "openai", ModelID: "a", Kind: "updated"},
		{Provider: "openai", ModelID: "c", Kind: "disabled"},
		{Provider: "openai", ModelID: "d", Kind: "added"},
	}, changes)
}

func TestSyncRemoteFetchesCachesRevalidatesAndFallsBack(t *testing.T) {
	t.Parallel()
	doc := validDocument()
	body, err := json.Marshal(doc)
	require.NoError(t, err)

	var requests atomic.Int32
	var etag atomic.Value
	etag.Store(`"v1"`)
	var failMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if failMode.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		current := etag.Load().(string)
		if r.Header.Get("If-None-Match") == current {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", current)
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	opts := RemoteOptions{URL: srv.URL, Dir: dir, TTL: time.Hour, Timeout: 2 * time.Second, Now: clock}

	got, meta, status, err := SyncRemote(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, "updated", status)
	require.NotNil(t, got)
	require.Equal(t, 1, len(got.Providers))
	require.Equal(t, `"v1"`, meta.ETag)
	require.Equal(t, len(body), meta.Bytes)
	require.Equal(t, int32(1), requests.Load())

	// Fresh cache is used without a request.
	now = now.Add(30 * time.Minute)
	got, _, status, err = SyncRemote(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, "cached", status)
	require.NotNil(t, got)
	require.Equal(t, int32(1), requests.Load())

	// Stale cache revalidates with If-None-Match and keeps the cached doc on 304.
	now = now.Add(2 * time.Hour)
	got, _, status, err = SyncRemote(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, "not_modified", status)
	require.NotNil(t, got)
	require.Equal(t, int32(2), requests.Load())

	// Server failure falls back to the cached copy and records the error.
	failMode.Store(true)
	now = now.Add(2 * time.Hour)
	got, meta, status, err = SyncRemote(context.Background(), opts)
	require.Error(t, err)
	require.Equal(t, "stale", status)
	require.NotNil(t, got)
	require.Contains(t, meta.LastError, "HTTP 500")

	// Recent failure is retried only after the retry interval.
	before := requests.Load()
	now = now.Add(5 * time.Minute)
	got, _, status, err = SyncRemote(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, "stale", status)
	require.NotNil(t, got)
	require.Equal(t, before, requests.Load())
}

func TestSyncRemoteRejectsInvalidDocumentAndKeepsCache(t *testing.T) {
	t.Parallel()
	doc := validDocument()
	good, err := json.Marshal(doc)
	require.NoError(t, err)
	mode := atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() == 0 {
			_, _ = w.Write(good)
			return
		}
		_, _ = w.Write([]byte(`{"schema_version":1,"providers":{"openai":{"models":[{"id":"x","context_window":-5}]}}}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	opts := RemoteOptions{URL: srv.URL, Dir: dir, Force: true, Timeout: 2 * time.Second}
	_, _, _, err = SyncRemote(context.Background(), opts)
	require.NoError(t, err)
	mode.Store(1)
	got, _, status, err := SyncRemote(context.Background(), opts)
	require.Error(t, err)
	require.Equal(t, "stale", status)
	require.NotNil(t, got, "the last valid cached document is returned")
	require.Contains(t, got.Providers, "openai")
	cached, err := LoadDocumentFile(filepath.Join(dir, RemoteFileName))
	require.NoError(t, err)
	require.Equal(t, doc.Providers["openai"].DefaultLargeModelID, cached.Providers["openai"].DefaultLargeModelID)
}

func TestSyncRemoteInvalidURL(t *testing.T) {
	t.Parallel()
	_, _, _, err := SyncRemote(context.Background(), RemoteOptions{URL: "ftp://example.com/catalog.json", Dir: t.TempDir()})
	require.ErrorContains(t, err, "http or https")
}

func TestLoadOverridesMissingAndInvalid(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, ok, err := LoadOverrides(dir)
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, os.WriteFile(filepath.Join(dir, OverridesFileName), []byte(`{"schema_version":1,"providers":{}}`), 0o600))
	_, _, err = LoadOverrides(dir)
	require.ErrorContains(t, err, "no providers")
}

func TestProbeOpenAIStyleParsesMetadataAndFiltersNonChat(t *testing.T) {
	t.Parallel()
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		require.Equal(t, "/models", r.URL.Path)
		_, _ = w.Write([]byte(`{"data":[
			{"id":"gpt-7","name":"GPT 7","context_window":256000,"max_completion_tokens":32000},
			{"id":"embed-1","context_length":8000},
			{"id":"claude-new","display_name":"Claude New","supported_parameters":["reasoning","tools"]},
			{"id":"vision-model","context_length":65536,"architecture":{"input_modalities":["text","image"]}},
			{"id":"rich-model","display_name":"Rich Model","context_window_tokens":131072,"maximum_output_tokens":32768,"supports_reasoning":true,"supports_image_input":true,"input_modalities":["text","pdf"]},
			{"id":"orpheus-v1","output_modalities":["transcription"]},
			{"id":"whisper-1"},
			{"id":"gpt-image-1"}
		]}`))
	}))
	defer srv.Close()

	models, err := Probe(context.Background(), ProbeOptions{
		Type: catwalk.TypeOpenAICompat, BaseURL: srv.URL, APIKey: "secret-key",
	})
	require.NoError(t, err)
	require.Equal(t, "Bearer secret-key", gotAuth)
	require.Len(t, models, 4)
	require.Equal(t, "gpt-7", models[0].ID)
	require.Equal(t, "GPT 7", models[0].Name)
	require.Equal(t, int64(256000), models[0].ContextWindow)
	require.Equal(t, int64(32000), models[0].DefaultMaxTokens)
	require.Equal(t, "claude-new", models[1].ID)
	require.True(t, models[1].CanReason)
	require.Equal(t, int64(128000), models[1].ContextWindow, "unknown context gets the conservative default")
	require.Equal(t, "Claude New", models[1].Name)
	require.True(t, models[2].SupportsImages)
	require.Equal(t, "rich-model", models[3].ID)
	require.Equal(t, int64(131072), models[3].ContextWindow)
	require.Equal(t, int64(32768), models[3].DefaultMaxTokens)
	require.True(t, models[3].CanReason)
	require.True(t, models[3].SupportsImages)
}

func TestProbeAnthropicAndGoogleShapes(t *testing.T) {
	t.Parallel()
	anthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "key-1", r.Header.Get("x-api-key"))
		require.Equal(t, "2023-06-01", r.Header.Get("anthropic-version"))
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-x","display_name":"Claude X"}]}`))
	}))
	defer anthropic.Close()
	models, err := Probe(context.Background(), ProbeOptions{Type: catwalk.TypeAnthropic, BaseURL: anthropic.URL, APIKey: "key-1"})
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "claude-x", models[0].ID)
	require.Equal(t, "Claude X", models[0].Name)

	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1beta/models", r.URL.Path)
		require.Equal(t, "key-2", r.Header.Get("x-goog-api-key"))
		_, _ = w.Write([]byte(`{"models":[
			{"name":"models/gemini-5","displayName":"Gemini 5","inputTokenLimit":1000000,"outputTokenLimit":65536,"supportedGenerationMethods":["generateContent"]},
			{"name":"models/gemini-embedding-1","supportedGenerationMethods":["embedContent"]},
			{"name":"models/old","supportedGenerationMethods":["countTokens"]}
		]}`))
	}))
	defer google.Close()
	models, err = Probe(context.Background(), ProbeOptions{Type: catwalk.TypeGoogle, BaseURL: google.URL, APIKey: "key-2"})
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "gemini-5", models[0].ID)
	require.Equal(t, int64(1000000), models[0].ContextWindow)
	require.Equal(t, int64(65536), models[0].DefaultMaxTokens)
}

func TestProbeFallsBackToV1OnNotFound(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			http.NotFound(w, r)
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	models, err := Probe(context.Background(), ProbeOptions{Type: catwalk.TypeOpenAICompat, BaseURL: srv.URL, APIKey: "k"})
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "m1", models[0].ID)
}

func TestLooksLikeChatModel(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"gpt-6", "claude-opus-5", "gemini-4-hydrogen", "qwen3.8-max", "deepseek-v4", "llama-4:free", "meta-models/muse-spark-open"} {
		require.True(t, LooksLikeChatModel(id), id)
	}
	for _, id := range []string{"text-embedding-3-small", "whisper-1", "tts-1", "mimo-v2.5-asr", "canopylabs/orpheus-v1-english", "dall-e-3", "gpt-image-1", "omni-moderation-latest", "gemini-embedding-exp", "rerank-v3", "gpt-4o-realtime-preview", "sora-2"} {
		require.False(t, LooksLikeChatModel(id), id)
	}
}

func TestMergeDiscoveredAddsOnlyUnknownAndSkipsDisabled(t *testing.T) {
	t.Parallel()
	existing := []catwalk.Model{{ID: "known", ContextWindow: 100, DefaultMaxTokens: 10}}
	discovered := []catwalk.Model{
		{ID: "known", ContextWindow: 999},
		{ID: "new-model"},
		{ID: "blocked"},
		{ID: "bad-embedding"},
		{ID: "new-model"},
	}
	merged, added := MergeDiscovered(existing, discovered, map[string]bool{"blocked": true})
	require.Equal(t, 1, added)
	require.Len(t, merged, 2)
	require.Equal(t, "known", merged[0].ID)
	require.Equal(t, int64(100), merged[0].ContextWindow, "existing curated metadata wins")
	require.Equal(t, "new-model", merged[1].ID)
	require.Equal(t, int64(128000), merged[1].ContextWindow)
	require.Equal(t, int64(16384), merged[1].DefaultMaxTokens)
}

func TestMergeRemotePreservesCuratedReasoningLevels(t *testing.T) {
	t.Parallel()
	base := []catwalk.Provider{{
		ID: "alibaba-token-plan-sgp",
		Models: []catwalk.Model{{
			ID:                     "deepseek-v4.1-flash-1214",
			ContextWindow:          1000000,
			DefaultMaxTokens:       384000,
			CanReason:              true,
			ReasoningLevels:        []string{"low", "high", "max"},
			DefaultReasoningEffort: "high",
		}},
	}}
	doc := Document{
		SchemaVersion: CurrentSchemaVersion,
		Providers: map[string]Provider{
			"alibaba-token-plan-sgp": {Models: []catwalk.Model{{
				ID:               "deepseek-v4.1-flash-1214",
				ContextWindow:    1000000,
				DefaultMaxTokens: 384000,
				CanReason:        true,
			}}},
		},
	}
	merged, _ := Merge(base, doc)
	require.Equal(t, []string{"low", "high", "max"}, merged[0].Models[0].ReasoningLevels)
	require.Equal(t, "high", merged[0].Models[0].DefaultReasoningEffort)
}

func TestDiscoveryStoreCachesByEndpointAndCredential(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := OpenDiscoveryStore(filepath.Join(dir, DiscoveredFileName), time.Hour)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	models := []catwalk.Model{{ID: "m1", Name: "m1", ContextWindow: 1000, DefaultMaxTokens: 100}}

	cached, fresh := store.Lookup("openai", "https://api.example.com/v1", "key-a", now)
	require.False(t, fresh)
	require.Empty(t, cached)

	require.NoError(t, store.Record("openai", "https://api.example.com/v1", "key-a", models, now))
	got, fresh := store.Lookup("openai", "https://api.example.com/v1/", "key-a", now.Add(30*time.Minute))
	require.True(t, fresh)
	require.Equal(t, models, got)

	stale, fresh := store.Lookup("openai", "https://api.example.com/v1", "key-a", now.Add(2*time.Hour))
	require.False(t, fresh)
	require.Equal(t, models, stale, "stale cache is still available as fallback")

	_, fresh = store.Lookup("openai", "https://api.example.com/v1", "key-b", now)
	require.False(t, fresh, "a different credential has a separate cache entry")

	// Persistence round-trip.
	reopened := OpenDiscoveryStore(filepath.Join(dir, DiscoveredFileName), time.Hour)
	data, err := os.ReadFile(filepath.Join(dir, DiscoveredFileName))
	require.NoError(t, err)
	require.NotContains(t, string(data), "key-a", "credentials must never be stored")
	got, fresh = reopened.Lookup("openai", "https://api.example.com/v1", "key-a", now)
	require.True(t, fresh)
	require.Equal(t, models, got)

	// Corrupt cache starts empty instead of failing.
	require.NoError(t, os.WriteFile(filepath.Join(dir, DiscoveredFileName), []byte("{"), 0o600))
	corrupt := OpenDiscoveryStore(filepath.Join(dir, DiscoveredFileName), time.Hour)
	_, fresh = corrupt.Lookup("openai", "https://api.example.com/v1", "key-a", now)
	require.False(t, fresh)
}

func TestDiscoveryStoreTracksMissingModelsAndRestoresThem(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, DiscoveredFileName)
	store := OpenDiscoveryStore(path, time.Hour)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	candidates := []string{"keep", "retiring"}
	listed := []catwalk.Model{
		{ID: "keep", Name: "keep", ContextWindow: 1000, DefaultMaxTokens: 100},
	}

	// First omission is only an observation; the model is still visible.
	result, err := store.RecordListing("openai", "https://api.example.com/v1", "key-a", listed, candidates, 2, now)
	require.NoError(t, err)
	require.Empty(t, result.Hidden)
	require.Empty(t, result.NewlyHidden)
	entry, ok := store.LookupEntry("openai", "https://api.example.com/v1", "key-a")
	require.True(t, ok)
	require.Equal(t, 1, entry.Missing["retiring"].Misses)
	require.True(t, entry.Missing["retiring"].FirstMissed.Equal(now))
	require.NotContains(t, entry.Missing, "keep")

	// Second consecutive omission hides the model, and the decision persists.
	result, err = store.RecordListing("openai", "https://api.example.com/v1", "key-a", listed, candidates, 2, now.Add(12*time.Hour))
	require.NoError(t, err)
	require.Equal(t, []string{"retiring"}, result.Hidden)
	require.Equal(t, []string{"retiring"}, result.NewlyHidden)
	require.Empty(t, result.Restored)
	reopened := OpenDiscoveryStore(path, time.Hour)
	entry, ok = reopened.LookupEntry("openai", "https://api.example.com/v1", "key-a")
	require.True(t, ok)
	require.Equal(t, []string{"retiring"}, ConfirmedMissing(entry, 2))

	// A later listing that reports the model again restores it immediately.
	listed = append(listed, catwalk.Model{ID: "retiring", Name: "retiring", ContextWindow: 2000, DefaultMaxTokens: 200})
	result, err = store.RecordListing("openai", "https://api.example.com/v1", "key-a", listed, candidates, 2, now.Add(24*time.Hour))
	require.NoError(t, err)
	require.Empty(t, result.Hidden)
	require.Empty(t, result.NewlyHidden)
	require.Equal(t, []string{"retiring"}, result.Restored)
	entry, ok = store.LookupEntry("openai", "https://api.example.com/v1", "key-a")
	require.True(t, ok)
	require.Empty(t, entry.Missing)

	// An empty listing is inconclusive and must not hide anything or replace
	// the cached models.
	result, err = store.RecordListing("openai", "https://api.example.com/v1", "key-a", nil, candidates, 2, now.Add(36*time.Hour))
	require.NoError(t, err)
	require.Empty(t, result.Hidden)
	require.Empty(t, result.NewlyHidden)
	entry, ok = store.LookupEntry("openai", "https://api.example.com/v1", "key-a")
	require.True(t, ok)
	require.Equal(t, listed, entry.Models)
	require.Empty(t, entry.Missing)
}

func TestFetchAndApplyUpstream(t *testing.T) {
	t.Parallel()
	payload := map[string]any{
		"anthropic": map[string]any{
			"id": "anthropic",
			"models": map[string]any{
				"claude-existing": map[string]any{
					"id": "claude-existing", "name": "Claude Existing",
					"cost":      map[string]any{"input": 5.0, "output": 25.0, "cache_read": 0.5},
					"limit":     map[string]any{"context": 500000, "output": 64000},
					"reasoning": true, "attachment": true, "tool_call": true,
				},
				"claude-new": map[string]any{
					"id": "claude-new", "name": "Claude New",
					"cost":      map[string]any{"input": 3.0, "output": 15.0},
					"limit":     map[string]any{"context": 1000000, "output": 128000},
					"reasoning": true, "tool_call": true,
					"modalities": map[string]any{"input": []string{"text", "image"}},
				},
				"claude-no-tools": map[string]any{
					"id": "claude-no-tools", "tool_call": false,
				},
			},
		},
		"unmapped": map[string]any{
			"id":     "unmapped",
			"models": map[string]any{"m": map[string]any{"id": "m", "tool_call": true}},
		},
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	upstream, err := FetchUpstream(context.Background(), srv.Client(), srv.URL)
	require.NoError(t, err)

	providers := []catwalk.Provider{
		{
			ID: "anthropic",
			Models: []catwalk.Model{
				{ID: "claude-existing", Name: "Curated Name", CostPer1MIn: 1, CostPer1MOut: 2, ContextWindow: 100, DefaultMaxTokens: 10},
			},
		},
		{ID: "other", Models: []catwalk.Model{{ID: "keep"}}},
	}
	got, stats := ApplyUpstream(providers, upstream)
	require.Equal(t, 1, stats.MappedProviders)
	require.Equal(t, 1, stats.UpdatedModels)
	require.Equal(t, 1, stats.AddedModels)

	require.Len(t, got[0].Models, 2)
	updated := got[0].Models[0]
	require.Equal(t, "Curated Name", updated.Name, "curated display name wins")
	require.InDelta(t, 5.0, updated.CostPer1MIn, 1e-9)
	require.Equal(t, int64(500000), updated.ContextWindow)
	require.True(t, updated.CanReason)
	require.True(t, updated.SupportsImages)
	added := got[0].Models[1]
	require.Equal(t, "claude-new", added.ID)
	require.InDelta(t, 3.0, added.CostPer1MIn, 1e-9)
	require.Equal(t, int64(1000000), added.ContextWindow)
	require.Equal(t, int64(128000), added.DefaultMaxTokens)
	require.True(t, added.SupportsImages)
	require.Equal(t, []catwalk.Model{{ID: "keep"}}, got[1].Models)

	// Upstream without prices never clears curated prices.
	emptyModel := UpstreamModel{ID: "claude-existing"}
	emptyModel.Limit.Context = 200
	empty := map[string]UpstreamProvider{"anthropic": {Models: map[string]UpstreamModel{
		"claude-existing": emptyModel,
	}}}
	kept, _ := ApplyUpstream(providers, empty)
	require.InDelta(t, 1.0, kept[0].Models[0].CostPer1MIn, 1e-9)
	require.Equal(t, int64(200), kept[0].Models[0].ContextWindow)
}

func TestApplyUpstreamSubscriptionMirrors(t *testing.T) {
	t.Parallel()
	upstream := map[string]UpstreamProvider{
		"anthropic": {ID: "anthropic", Models: map[string]UpstreamModel{
			"claude-opus-5-5": {ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Limit: struct {
				Context int64 `json:"context"`
				Output  int64 `json:"output"`
			}{Context: 1000000, Output: 128000}, Reasoning: true},
			"claude-opus-5-6": {ID: "claude-opus-5-6", Name: "Claude Opus 5.6", Limit: struct {
				Context int64 `json:"context"`
				Output  int64 `json:"output"`
			}{Context: 1000000, Output: 128000}, Reasoning: true, ToolCall: boolPtr(true)},
		}},
		"openai": {ID: "openai", Models: map[string]UpstreamModel{
			"gpt-6.3-astra":            {ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", ToolCall: boolPtr(true)},
			"gpt-6.3-astra-healthcare": {ID: "gpt-6.3-astra-healthcare", Name: "GPT-6.3 Astra Healthcare", ToolCall: boolPtr(true)},
			"gpt-daybreak-blue-latest": {ID: "gpt-daybreak-blue-latest", Name: "Daybreak Blue", ToolCall: boolPtr(true)},
		}},
		"github-copilot": {ID: "github-copilot", Models: map[string]UpstreamModel{
			"claude-sonnet-5-6": {ID: "claude-sonnet-5-6", Name: "Claude Sonnet 5.6", ToolCall: boolPtr(true)},
		}},
	}
	providers := []catwalk.Provider{
		{ID: "claude", Models: []catwalk.Model{{ID: "claude-opus-5-5", CostPer1MIn: 0}}},
		{ID: "chatgpt", Models: []catwalk.Model{{ID: "gpt-6.2-astra"}}},
		{ID: "copilot", Models: []catwalk.Model{{ID: "gpt-6.2-astra"}}},
	}
	got, stats := ApplyUpstream(providers, upstream)
	require.Equal(t, 3, stats.MappedProviders)
	require.Len(t, got[0].Models, 2)
	require.Equal(t, "claude-opus-5-6", got[0].Models[1].ID)
	require.Zero(t, got[0].Models[1].CostPer1MIn, "subscription models keep zero cost")
	require.Len(t, got[1].Models, 2)
	require.Equal(t, "gpt-6.3-astra", got[1].Models[1].ID)
	for _, m := range got[1].Models {
		require.NotContains(t, m.ID, "healthcare")
		require.NotContains(t, m.ID, "daybreak")
	}
	require.Equal(t, []string{"gpt-6.2-astra", "claude-sonnet-5-6"}, modelIDsOf(got[2].Models))
	require.Zero(t, got[2].Models[1].CostPer1MIn)
}

func modelIDsOf(models []catwalk.Model) []string {
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	return ids
}

func TestApplyUpstreamReasoningOptions(t *testing.T) {
	t.Parallel()
	payload := map[string]any{
		"alibaba-token-plan": map[string]any{
			"id": "alibaba-token-plan",
			"models": map[string]any{
				"deepseek-v4.1-flash-1214": map[string]any{
					"id": "deepseek-v4.1-flash-1214", "name": "DeepSeek V4.1 Flash 1214",
					"reasoning": true, "attachment": true,
					"reasoning_options": []map[string]any{
						{"type": "toggle"},
						{"type": "effort", "values": []string{"low", "high", "max"}},
					},
					"limit": map[string]any{"context": 1000000, "output": 384000},
				},
				"qwen4-max": map[string]any{
					"id": "qwen4-max", "reasoning": true,
					"reasoning_options": []map[string]any{
						{"type": "effort", "values": []string{"none", "low", "high", "xhigh"}},
					},
					"limit": map[string]any{"context": 1000000, "output": 262144},
				},
				"glm-5.1": map[string]any{
					"id": "glm-5.1", "reasoning": true,
					"reasoning_options": []map[string]any{{"type": "toggle"}},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	upstream, err := FetchUpstream(context.Background(), srv.Client(), srv.URL)
	require.NoError(t, err)

	providers := []catwalk.Provider{{
		ID:     "alibaba-token-plan-sgp",
		Models: []catwalk.Model{{ID: "deepseek-v4.1-flash-1214", ContextWindow: 1000000, DefaultMaxTokens: 384000, CanReason: true}},
	}}
	got, _ := ApplyUpstream(providers, upstream)
	byID := map[string]catwalk.Model{}
	for _, m := range got[0].Models {
		byID[m.ID] = m
	}
	deepseek := byID["deepseek-v4.1-flash-1214"]
	require.Equal(t, []string{"low", "high", "max"}, deepseek.ReasoningLevels)
	require.Equal(t, "high", deepseek.DefaultReasoningEffort)
	qwen := byID["qwen4-max"]
	require.Equal(t, []string{"none", "low", "high", "xhigh"}, qwen.ReasoningLevels)
	require.Equal(t, "high", qwen.DefaultReasoningEffort)
	require.Equal(t, int64(1000000), qwen.ContextWindow)
	require.Equal(t, int64(262144), qwen.DefaultMaxTokens)
	glm := byID["glm-5.1"]
	require.True(t, glm.CanReason)
	require.Empty(t, glm.ReasoningLevels, "toggle-only reasoning must not invent effort levels")
}

func TestSyncUpstreamCachesMappedProvidersAndFallsBack(t *testing.T) {
	t.Parallel()
	payload := map[string]any{
		"alibaba-token-plan": map[string]any{
			"id": "alibaba-token-plan",
			"models": map[string]any{
				"deepseek-v4.1-flash-1214": map[string]any{
					"id": "deepseek-v4.1-flash-1214", "reasoning": true,
					"reasoning_options": []map[string]any{{"type": "effort", "values": []string{"low", "high", "max"}}},
					"limit":             map[string]any{"context": 1000000, "output": 384000},
				},
			},
		},
		"unmapped-provider": map[string]any{
			"id":     "unmapped-provider",
			"models": map[string]any{"m": map[string]any{"id": "m"}},
		},
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	var hits atomic.Int32
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	opts := UpstreamSyncOptions{URL: srv.URL, Dir: dir, TTL: 24 * time.Hour, Now: func() time.Time { return now }}
	providers, meta, status, err := SyncUpstream(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, "updated", status)
	require.Equal(t, `"v1"`, meta.ETag)
	require.Contains(t, providers, "alibaba-token-plan")
	require.NotContains(t, providers, "unmapped-provider")
	model := providers["alibaba-token-plan"].Models["deepseek-v4.1-flash-1214"]
	require.True(t, model.Reasoning)
	require.Len(t, model.ReasoningOptions, 1)
	require.Equal(t, int64(1000000), model.Limit.Context)

	// Fresh cache avoids another request.
	_, _, status, err = SyncUpstream(context.Background(), opts)
	require.NoError(t, err)
	require.Equal(t, "cached", status)
	require.Equal(t, int32(1), hits.Load())

	// A stale cache is returned when the refresh fails.
	fail.Store(true)
	staleOpts := opts
	staleOpts.Now = func() time.Time { return now.Add(48 * time.Hour) }
	providers, _, status, err = SyncUpstream(context.Background(), staleOpts)
	require.Error(t, err)
	require.Equal(t, "stale", status)
	require.Contains(t, providers, "alibaba-token-plan")
}

func TestSaveDocumentWritesAtomicJSON(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "catalog.json")
	doc := validDocument()
	require.NoError(t, SaveDocument(path, doc))
	loaded, err := LoadDocumentFile(path)
	require.NoError(t, err)
	require.True(t, SameContent(doc, loaded))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")))
}

func TestApplyUpstreamHonorsProviderPolicy(t *testing.T) {
	t.Parallel()
	// A flat-rate token plan: upstream prices are ignored (cost stays zero)
	// and new plan models are appended at zero cost.
	planNew := UpstreamModel{ID: "mimo-new", Name: "MiMo New", Reasoning: true}
	planNew.Cost.Input = 5
	planNew.Cost.Output = 20
	planNew.Limit.Context = 200000
	planNew.Limit.Output = 32000
	upstream := map[string]UpstreamProvider{
		"xiaomi-token-plan-sgp": {Models: map[string]UpstreamModel{"mimo-new": planNew}},
		// Azure is deployment-gated: existing metadata updates, new models
		// are never added.
		"azure": {Models: map[string]UpstreamModel{
			"gpt-existing":     {ID: "gpt-existing", Cost: planNew.Cost, Limit: planNew.Limit},
			"gpt-not-deployed": {ID: "gpt-not-deployed", ToolCall: boolPtr(true), Limit: planNew.Limit},
		}},
	}
	providers := []catwalk.Provider{
		{ID: "xiaomi-token-plan-sgp", Models: []catwalk.Model{{ID: "mimo-old", ContextWindow: 1000, DefaultMaxTokens: 100}}},
		{ID: "azure", Models: []catwalk.Model{{ID: "gpt-existing", ContextWindow: 100, DefaultMaxTokens: 10, CostPer1MIn: 1}}},
	}
	got, stats := ApplyUpstream(providers, upstream)
	require.Equal(t, 2, stats.MappedProviders)
	require.Equal(t, 1, stats.AddedModels)
	require.Equal(t, 1, stats.UpdatedModels)

	require.Len(t, got[0].Models, 2)
	require.Equal(t, "mimo-new", got[0].Models[1].ID)
	require.Zero(t, got[0].Models[1].CostPer1MIn, "flat-rate plan must not import upstream prices")
	require.Zero(t, got[0].Models[1].CostPer1MOut)
	require.True(t, got[0].Models[1].CanReason)
	require.Equal(t, int64(200000), got[0].Models[1].ContextWindow)

	require.Len(t, got[1].Models, 1, "deployment-gated provider must not gain upstream-only models")
	require.Equal(t, float64(5), got[1].Models[0].CostPer1MIn)
	require.Equal(t, int64(200000), got[1].Models[0].ContextWindow)
}

func boolPtr(v bool) *bool { return &v }
