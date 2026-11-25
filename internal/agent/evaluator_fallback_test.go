package agent

import (
	"errors"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

func TestDifferentProviderRolePrefersAReviewRole(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{Options: &config.Options{ModelRoles: map[string]config.SelectedModel{
		"backend":  {Model: "gpt-5.6-sol", Provider: "chatgpt"},
		"frontend": {Model: "gpt-5.6-sol", Provider: "chatgpt"},
		"review":   {Model: "gpt-6.1-sol", Provider: "chatgpt"},
		"test":     {Model: "claude-sonnet-5-5", Provider: "claude"},
	}}}
	role, ok := differentProviderRole(cfg, "claude", nil)
	require.True(t, ok)
	require.Equal(t, "review", role)

	delete(cfg.Options.ModelRoles, "review")
	role, _ = differentProviderRole(cfg, "claude", nil)
	require.Equal(t, "backend", role, "without a review role the order stays by name")
}

func TestReviewerModelRejected(t *testing.T) {
	t.Parallel()
	require.True(t, reviewerModelRejected(errors.New("bad request: The 'gpt-5.6-sol' model is not supported when using Codex with a ChatGPT account.")))
	require.True(t, reviewerModelRejected(errors.New("404 model_not_found")))
	require.False(t, reviewerModelRejected(errors.New("context deadline exceeded")))
	require.False(t, reviewerModelRejected(errors.New("529 overloaded")))
}
