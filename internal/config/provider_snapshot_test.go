package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadProviderSnapshotDoesNotPersistFallbacks(t *testing.T) {
	root, global, data := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("ATLAS_AGENT_GLOBAL_CONFIG", global)
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", data)
	t.Setenv("SNAPSHOT_TEST_KEY", "fixture-key")
	file := filepath.Join(root, "atlas.json")
	original := []byte(`{"providers":{"openai":{"api_key":"$SNAPSHOT_TEST_KEY"}},"models":{"large":{"provider":"openai","model":"not-a-real-model"}}}`)
	require.NoError(t, os.WriteFile(file, original, 0o644))
	store, err := LoadProviderSnapshot(root, data)
	require.NoError(t, err)
	provider, ok := store.Config().Providers.Get("openai")
	require.True(t, ok)
	key, err := store.Resolve(provider.APIKey)
	require.NoError(t, err)
	require.Equal(t, "fixture-key", key)
	require.Equal(t, "https://api.openai.com/v1", provider.BaseURL)
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, original, after)
	entries, err := os.ReadDir(data)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestLoadProviderSnapshotHonorsShellAndWorkspaceOverrides(t *testing.T) {
	root, global, data := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("ATLAS_AGENT_GLOBAL_CONFIG", global)
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", t.TempDir())
	t.Setenv("SNAPSHOT_FIRST", "first")
	shell := []byte("provider add openai --api-key '$SNAPSHOT_FIRST'\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "atlasrc"), shell, 0o644))
	workspace := []byte(`{"providers":{"openai":{"api_key":"second"}},"options":{"disable_default_providers":true}}`)
	require.NoError(t, os.WriteFile(filepath.Join(data, "atlas.json"), workspace, 0o644))
	store, err := LoadProviderSnapshot(root, data)
	require.NoError(t, err)
	provider, ok := store.Config().Providers.Get("openai")
	require.True(t, ok)
	require.Equal(t, "second", provider.APIKey)
	require.Equal(t, 1, store.Config().Providers.Len())
	after, err := os.ReadFile(filepath.Join(data, "atlas.json"))
	require.NoError(t, err)
	require.Equal(t, workspace, after)
}

func TestLoadProviderSnapshotEnvironmentIsPrivate(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ATLAS_AGENT_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", t.TempDir())
	t.Setenv("SNAPSHOT_PRIVATE", "outside")
	data := []byte(`{"env":{"SNAPSHOT_PRIVATE":"inside"},"providers":{"openai":{"api_key":"$SNAPSHOT_PRIVATE"}}}`)
	require.NoError(t, os.WriteFile(filepath.Join(root, "atlas.json"), data, 0o644))
	store, err := LoadProviderSnapshot(root, t.TempDir())
	require.NoError(t, err)
	provider, _ := store.Config().Providers.Get("openai")
	key, err := store.Resolve(provider.APIKey)
	require.NoError(t, err)
	require.Equal(t, "inside", key)
	require.Equal(t, "outside", os.Getenv("SNAPSHOT_PRIVATE"))
}
