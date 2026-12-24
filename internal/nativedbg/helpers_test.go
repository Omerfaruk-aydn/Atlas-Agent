package nativedbg

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchHitCondition(t *testing.T) {
	t.Parallel()
	require.True(t, matchHitCondition("", 1))
	require.True(t, matchHitCondition("3", 3))
	require.False(t, matchHitCondition("3", 2))
	require.True(t, matchHitCondition(">= 3", 4))
	require.False(t, matchHitCondition(">= 3", 2))
	require.True(t, matchHitCondition("<= 2", 2))
	require.True(t, matchHitCondition("!= 2", 3))
	require.True(t, matchHitCondition("% 3", 6))
	require.False(t, matchHitCondition("% 3", 5))
}

func TestRenderLogMessage(t *testing.T) {
	t.Parallel()
	values := map[string]string{"i": "2", "total": "3"}
	eval := func(expr string) (string, error) {
		if v, ok := values[expr]; ok {
			return v, nil
		}
		return "", errors.New("unknown")
	}
	require.Equal(t, "i=2 total=3", renderLogMessage("i={i} total={total}", eval))
	require.Equal(t, "plain {}", renderLogMessage("plain {}", eval))
	require.Contains(t, renderLogMessage("x={missing}", eval), "<error:")
	require.Equal(t, "no braces", renderLogMessage("no braces", eval))
}

func TestNewUnsupportedKind(t *testing.T) {
	t.Parallel()
	_, err := New(LaunchConfig{Kind: "ruby"}, Options{})
	require.ErrorIs(t, err, ErrUnsupported)
}

func TestScriptPathMapping(t *testing.T) {
	t.Parallel()
	if p := scriptURLToPath("file:///C:/work/app.js"); p != "" {
		require.Contains(t, nodePathKey(p), "app.js")
	}
	require.Equal(t, "node:internal", scriptURLToPath("node:internal"))
}
