package config

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/embedded"
)

type catwalkClient interface {
	GetProviders(context.Context, string) ([]catwalk.Provider, error)
}

var _ syncer[[]catwalk.Provider] = (*catwalkSync)(nil)

type catwalkSync struct {
	once       sync.Once
	result     []catwalk.Provider
	err        error
	cache      cache[[]catwalk.Provider]
	client     catwalkClient
	autoupdate bool
	init       atomic.Bool
}

func (s *catwalkSync) Init(client catwalkClient, path string, autoupdate bool) {
	s.client = client
	s.cache = newCache[[]catwalk.Provider](path)
	s.autoupdate = autoupdate
	s.init.Store(true)
}

// mergeEmbeddedProviders returns the union of `primary` (remote/cache)
// and the embedded catalog: providers only in embedded are appended,
// and models only in embedded are appended to the matching provider.
// This keeps newer embedded-only providers (e.g. commandcode, added
// after the cache was written) visible even when a stale remote/cache
// catalog wins: the embedded catalog never loses a provider it ships.
func mergeEmbeddedProviders(primary []catwalk.Provider) []catwalk.Provider {
	embeddedProviders := embedded.GetAll()
	if len(primary) == 0 {
		return embeddedProviders
	}
	byID := make(map[catwalk.InferenceProvider]int, len(primary))
	for i := range primary {
		byID[primary[i].ID] = i
	}
	for _, ep := range embeddedProviders {
		idx, ok := byID[ep.ID]
		if !ok {
			byID[ep.ID] = len(primary)
			primary = append(primary, ep)
			continue
		}
		have := make(map[string]bool, len(primary[idx].Models))
		for _, m := range primary[idx].Models {
			have[m.ID] = true
		}
		for _, m := range ep.Models {
			if !have[m.ID] {
				primary[idx].Models = append(primary[idx].Models, m)
			}
		}
	}
	return primary
}

func (s *catwalkSync) Get(ctx context.Context) ([]catwalk.Provider, error) {
	if !s.init.Load() {
		panic("called Get before Init")
	}

	// The result and the error are memoized together so that every caller
	// sees the same outcome, not just the one that won the once.
	s.once.Do(func() {
		if !s.autoupdate {
			slog.Info("Using embedded Catwalk providers")
			s.result = embedded.GetAll()
			return
		}
		defer func() {
			// The embedded catalog is the floor: a remote/cache reply
			// that predates a provider this binary ships must not hide
			// it (commandcode vanished from both picker and app that way).
			s.result = mergeEmbeddedProviders(s.result)
		}()

		cached, etag, cachedErr := s.cache.Get()
		if len(cached) == 0 || cachedErr != nil {
			// if cached file is empty, default to embedded providers
			cached = embedded.GetAll()
		}

		slog.Info("Fetching providers from Catwalk")
		result, err := s.client.GetProviders(ctx, etag)
		if errors.Is(err, context.DeadlineExceeded) {
			slog.Warn("Catwalk providers not updated in time")
			s.result = cached
			return
		}
		if errors.Is(err, catwalk.ErrNotModified) {
			slog.Info("Catwalk providers not modified")
			s.result = cached
			return
		}
		if err != nil {
			// Fall back to cached (which defaults to embedded if empty).
			// Being offline is routine and the fallback is sound, so this
			// is logged rather than reported to the caller.
			slog.Warn("Could not fetch providers from Catwalk", "error", err)
			s.result = cached
			return
		}
		if len(result) == 0 {
			s.result = cached
			s.err = errors.New("empty providers list from catwalk")
			return
		}

		// The catalog is usable from here on. A cache write failure only
		// costs the next run a refresh, so it is reported alongside a valid
		// result rather than in place of one.
		s.result = result
		s.err = s.cache.Store(result)
	})
	return s.result, s.err
}
