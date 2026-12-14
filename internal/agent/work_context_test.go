package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/stretchr/testify/require"
)

func TestAdaptiveEffort(t *testing.T) {
	t.Parallel()
	store := engineering.NewStore(t.TempDir())
	autoModel := Model{
		CatwalkCfg: catwalk.Model{
			CanReason:              true,
			DefaultReasoningEffort: "medium",
			ReasoningLevels:        []string{"low", "medium", "high"},
		},
		ModelCfg: config.SelectedModel{ReasoningEffort: config.ReasoningEffortAuto},
	}

	t.Run("auto selects low for direct greeting", func(t *testing.T) {
		t.Parallel()
		got, reason := adaptiveEffort(t.Context(), store, "s-direct", "merhaba", "", autoModel)
		require.Equal(t, "low", got.ModelCfg.ReasoningEffort)
		require.Contains(t, reason, "auto effort selected low")
	})

	t.Run("auto selects medium for standard task", func(t *testing.T) {
		t.Parallel()
		got, reason := adaptiveEffort(t.Context(), store, "s-std", "fix pagination bug", "", autoModel)
		require.Equal(t, "medium", got.ModelCfg.ReasoningEffort)
		require.Contains(t, reason, "auto effort selected medium")
	})

	t.Run("auto selects high for deep task", func(t *testing.T) {
		t.Parallel()
		got, reason := adaptiveEffort(t.Context(), store, "s-deep", "mimariyi yeniden tasarla", "", autoModel)
		require.Equal(t, "high", got.ModelCfg.ReasoningEffort)
		require.Contains(t, reason, "auto effort selected high")
	})

	t.Run("default empty effort stays empty", func(t *testing.T) {
		t.Parallel()
		defModel := Model{CatwalkCfg: autoModel.CatwalkCfg}
		got, reason := adaptiveEffort(t.Context(), store, "s-default", "merhaba", "", defModel)
		require.Equal(t, "", got.ModelCfg.ReasoningEffort)
		require.Empty(t, reason)
		gotDeep, reasonDeep := adaptiveEffort(t.Context(), store, "s-default-deep", "", engineering.TierDeep, defModel)
		require.Equal(t, "", gotDeep.ModelCfg.ReasoningEffort)
		require.Empty(t, reasonDeep)
	})

	t.Run("explicit fixed effort is never changed", func(t *testing.T) {
		t.Parallel()
		pinned := Model{
			CatwalkCfg: autoModel.CatwalkCfg,
			ModelCfg:   config.SelectedModel{ReasoningEffort: "medium"},
		}
		got, reason := adaptiveEffort(t.Context(), store, "s-pinned", "merhaba", "", pinned)
		require.Equal(t, "medium", got.ModelCfg.ReasoningEffort)
		require.Empty(t, reason)
	})

	t.Run("two-level model chooses low then high", func(t *testing.T) {
		t.Parallel()
		two := Model{
			CatwalkCfg: catwalk.Model{
				CanReason:              true,
				DefaultReasoningEffort: "high",
				ReasoningLevels:        []string{"low", "high"},
			},
			ModelCfg: config.SelectedModel{ReasoningEffort: config.ReasoningEffortAuto},
		}
		gotDirect, _ := adaptiveEffort(t.Context(), store, "s-two-d", "merhaba", "", two)
		require.Equal(t, "low", gotDirect.ModelCfg.ReasoningEffort)
		gotStd, _ := adaptiveEffort(t.Context(), store, "s-two-s", "fix bug", "", two)
		require.Equal(t, "high", gotStd.ModelCfg.ReasoningEffort)
	})

	t.Run("auto avoids none and minimal levels on direct turn", func(t *testing.T) {
		t.Parallel()
		withNone := Model{
			CatwalkCfg: catwalk.Model{
				CanReason:              true,
				DefaultReasoningEffort: "medium",
				ReasoningLevels:        []string{"none", "minimal", "low", "medium", "high", "xhigh"},
			},
			ModelCfg: config.SelectedModel{ReasoningEffort: config.ReasoningEffortAuto},
		}
		got, _ := adaptiveEffort(t.Context(), store, "s-none", "merhaba", "", withNone)
		require.Equal(t, "low", got.ModelCfg.ReasoningEffort)
	})
}
