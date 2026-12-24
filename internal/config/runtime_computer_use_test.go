package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

func TestRuntimeComputerUseRestoresBaselineWithoutPersistence(t *testing.T) {
	t.Parallel()
	for _, baseline := range []*bool{nil, new(true), new(false)} {
		t.Run(baselineName(baseline), func(t *testing.T) {
			t.Parallel()
			timeout := time.Minute
			original := &config.Config{
				Options: &config.Options{SessionMode: "coder"},
				Tools: config.Tools{Computer: config.ToolComputer{
					Enabled: baseline, ActionTimeout: &timeout,
				}},
				Models: map[config.SelectedModelType]config.SelectedModel{
					config.SelectedModelTypeLarge: {Provider: "existing", Model: "existing"},
				},
			}
			dir := t.TempDir()
			store := config.NewTestStore(original).Scoped(dir)
			for _, value := range []bool{true, false, true} {
				before := store.Config()
				input := value
				store.SetRuntimeComputerUse(&input)
				input = !value
				enabled, override := store.RuntimeComputerUse()
				require.Equal(t, value, enabled)
				require.Equal(t, value, *override)
				*override = !value
				require.NotSame(t, before, store.Config())
				require.Equal(t, baseline, original.Tools.Computer.Enabled)
				require.Equal(t, original.Models, store.Config().Models)
				require.Equal(t, original.Options, store.Config().Options)
				require.Equal(t, original.Tools.Computer.ActionTimeout, store.Config().Tools.Computer.ActionTimeout)
				require.Nil(t, store.Config().Tools.Computer.Overlay)
				require.Nil(t, store.Config().Tools.Browser.Enabled)
			}
			store.SetRuntimeComputerUse(nil)
			require.Equal(t, original, store.Config())
			_, override := store.RuntimeComputerUse()
			require.Nil(t, override)
			store.SetRuntimeComputerUse(nil)
			require.Equal(t, original, store.Config())
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Empty(t, entries, "no workspace config or lock file is created")
		})
	}
}

func baselineName(value *bool) string {
	if value == nil {
		return "unset"
	}
	if *value {
		return "true"
	}
	return "false"
}

func TestRuntimeComputerUseScopedViewsAreIndependent(t *testing.T) {
	t.Parallel()
	original := &config.Config{}
	root := config.NewTestStore(original)
	first := root.Scoped(t.TempDir())
	second := root.Scoped(t.TempDir())
	first.SetRuntimeComputerUse(new(true))
	require.True(t, root.Config().Tools.Computer.IsEnabled())
	require.True(t, second.Config().Tools.Computer.IsEnabled())
	inherited := first.Scoped(t.TempDir())
	inherited.SetRuntimeComputerUse(nil)
	require.Nil(t, inherited.Config().Tools.Computer.Enabled)
	require.True(t, first.Config().Tools.Computer.IsEnabled())
	second.SetRuntimeComputerUse(new(false))
	first.SetRuntimeComputerUse(nil)
	require.Nil(t, first.Config().Tools.Computer.Enabled)
	_, override := second.RuntimeComputerUse()
	require.Equal(t, new(false), override)
	require.Equal(t, &config.Config{}, original)
}

func TestRuntimeComputerUseReloadReappliesAndRefreshesBaseline(t *testing.T) {
	workDir, dataDir := isolateReloadEnv(t)
	t.Setenv("CATWALK_URL", "")
	path := filepath.Join(workDir, "atlas.json")
	initial := `{"options":{"disable_provider_auto_update":true},"tools":{"computer":{"enabled":false}}}`
	require.NoError(t, os.WriteFile(path, []byte(initial), 0o600))
	store := config.NewTestStore(&config.Config{
		Options: &config.Options{DataDirectory: dataDir},
		Tools:   config.Tools{Computer: config.ToolComputer{Enabled: new(false)}},
	}).Scoped(workDir)
	store.SetRuntimeComputerUse(new(false))
	fresh := `{"options":{"disable_provider_auto_update":true},"tools":{"computer":{"enabled":true}}}`
	require.NoError(t, os.WriteFile(path, []byte(fresh), 0o600))
	require.NoError(t, store.ReloadFromDisk(t.Context()))
	enabled, override := store.RuntimeComputerUse()
	require.False(t, enabled)
	require.Equal(t, new(false), override)
	store.SetRuntimeComputerUse(nil)
	require.Equal(t, new(true), store.Config().Tools.Computer.Enabled)

	store.SetRuntimeComputerUse(new(true))
	unset := `{"options":{"disable_provider_auto_update":true}}`
	require.NoError(t, os.WriteFile(path, []byte(unset), 0o600))
	require.NoError(t, store.ReloadFromDisk(t.Context()))
	require.True(t, store.Config().Tools.Computer.IsEnabled())
	store.SetRuntimeComputerUse(nil)
	require.Nil(t, store.Config().Tools.Computer.Enabled)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, unset, string(data))
	require.NoFileExists(t, filepath.Join(dataDir, "atlas.json"))
	require.NoFileExists(t, config.GlobalConfigData())

	store.SetRuntimeComputerUse(new(true))
	require.NoError(t, os.WriteFile(path, []byte(`{invalid`), 0o600))
	require.Error(t, store.ReloadFromDisk(t.Context()))
	store.SetRuntimeComputerUse(nil)
	require.Nil(t, store.Config().Tools.Computer.Enabled, "failed reload keeps the previous baseline")
}
