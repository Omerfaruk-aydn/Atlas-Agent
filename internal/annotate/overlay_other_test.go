//go:build !windows

package annotate

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServiceUnsupportedPlatform(t *testing.T) {
	t.Parallel()

	_, err := NewService()
	require.ErrorIs(t, err, ErrUnsupportedPlatform)

	_, err = platformBounds()
	require.True(t, errors.Is(err, ErrUnsupportedPlatform))
}
