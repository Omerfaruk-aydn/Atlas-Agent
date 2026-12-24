package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/stretchr/testify/require"
)

func smallTestConfig(small *config.SelectedModel) *config.Config {
	cfg := &config.Config{
		Providers: csync.NewMapFrom(map[string]config.ProviderConfig{
			"evren": {
				ID: "evren", APIKey: "test-key",
				Models: []catwalk.Model{
					{ID: "dots-ocr", Name: "Dots OCR", ContextWindow: 131_072},
					{ID: "deepseek-ocr-2", Name: "DeepSeek OCR 2", ContextWindow: 8_192},
					{ID: "qwen3-embedding-8b", Name: "Qwen3 Embedding 8B", ContextWindow: 40_960},
					{ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", CostPer1MIn: 0, CostPer1MOut: 0, ContextWindow: 1_048_576},
					{ID: "glm-5.3", Name: "GLM 5.3", CostPer1MIn: 0, CostPer1MOut: 0, ContextWindow: 524_288},
				},
			},
			"paid": {
				ID: "paid", APIKey: "test-key",
				Models: []catwalk.Model{
					{ID: "big", Name: "Big", CostPer1MIn: 10, CostPer1MOut: 50, ContextWindow: 200_000},
					{ID: "cheap-chat", Name: "Cheap Chat", CostPer1MIn: 1, CostPer1MOut: 2, ContextWindow: 128_000},
				},
			},
			"nocred": {
				ID: "nocred",
				Models: []catwalk.Model{
					{ID: "free-chat", Name: "Free Chat", CostPer1MIn: 0, CostPer1MOut: 0, ContextWindow: 999_000},
				},
			},
		}),
		Models: map[config.SelectedModelType]config.SelectedModel{
			config.SelectedModelTypeLarge: {Provider: "evren", Model: "deepseek-v4.1-flash"},
		},
	}
	if small != nil {
		cfg.Models[config.SelectedModelTypeSmall] = *small
	}
	return cfg
}

func TestNonChatModelID(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"dots-ocr", "deepseek-ocr-2", "qwen3-embedding-8b", "whisper-1", "tts-1", "some-guard-4b", "chatgpt-image-latest", "gemini-2.5-flash-image"} {
		require.True(t, isNonChatModelID(id), id)
	}
	for _, id := range []string{"deepseek-v4.1-flash", "glm-5.3", "claude-haiku-4-5", "gpt-4o-mini", "gemini-2.5-flash", "qwen3-vl-30b"} {
		require.False(t, isNonChatModelID(id), id)
	}
}

func TestAutoSmallCandidatesSkipsNonChatAndUncredentialed(t *testing.T) {
	t.Parallel()
	cfg := smallTestConfig(nil)
	large := cfg.Models[config.SelectedModelTypeLarge]
	candidates := autoSmallCandidates(cfg, large)
	require.NotEmpty(t, candidates)
	// Free same-provider chat model wins the bulk ranking.
	require.Equal(t, config.SelectedModel{Provider: "evren", Model: "deepseek-v4.1-flash"}, candidates[0])
	for _, c := range candidates {
		require.False(t, isNonChatModelID(c.Model), c.Model)
		require.NotEqual(t, "free-chat", c.Model)
	}
	// The cheap paid chat model from the other provider is in the ladder.
	require.Contains(t, candidates, config.SelectedModel{Provider: "paid", Model: "cheap-chat"})
}

func TestResolveSmallSelectionExplicitChatWins(t *testing.T) {
	t.Parallel()
	cfg := smallTestConfig(&config.SelectedModel{Provider: "paid", Model: "cheap-chat"})
	primary, _ := resolveSmallSelection(cfg, cfg.Models[config.SelectedModelTypeLarge])
	require.Equal(t, config.SelectedModel{Provider: "paid", Model: "cheap-chat"}, primary)
}

func TestResolveSmallSelectionNonChatExplicitFallsBack(t *testing.T) {
	t.Parallel()
	cfg := smallTestConfig(&config.SelectedModel{Provider: "evren", Model: "dots-ocr"})
	primary, backups := resolveSmallSelection(cfg, cfg.Models[config.SelectedModelTypeLarge])
	require.NotEqual(t, "dots-ocr", primary.Model)
	require.Equal(t, "deepseek-v4.1-flash", primary.Model)
	for _, b := range backups {
		require.NotEqual(t, "dots-ocr", b.Model)
	}
}

func TestResolveSmallSelectionUnsetFallsBackToLarge(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		Providers: csync.NewMapFrom(map[string]config.ProviderConfig{
			"evren": {
				ID: "evren",
				Models: []catwalk.Model{
					{ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", ContextWindow: 1_048_576},
				},
			},
		}),
		Models: map[config.SelectedModelType]config.SelectedModel{
			config.SelectedModelTypeLarge: {Provider: "evren", Model: "deepseek-v4.1-flash"},
		},
	}
	primary, backups := resolveSmallSelection(cfg, cfg.Models[config.SelectedModelTypeLarge])
	require.Equal(t, cfg.Models[config.SelectedModelTypeLarge], primary)
	require.Empty(t, backups)
}
