package engineering

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A completion is committed against the revision it was decided on, so a
// drift check that finds nothing must leave the revision alone.
func TestNoteSourceDriftWritesOnlyOnDrift(t *testing.T) {
	t.Parallel()
	s := NewStore(t.TempDir())
	ctx := t.Context()
	require.NoError(t, s.RecordVerifiedSource(ctx, "s", "fp1"))
	before, err := s.Read(ctx, "s")
	require.NoError(t, err)

	drifted, err := s.NoteSourceDrift(ctx, "s", "fp1")
	require.NoError(t, err)
	require.False(t, drifted)
	after, err := s.Read(ctx, "s")
	require.NoError(t, err)
	require.Equal(t, before.Revision, after.Revision)

	drifted, err = s.NoteSourceDrift(ctx, "s", "fp2")
	require.NoError(t, err)
	require.True(t, drifted)
	after, err = s.Read(ctx, "s")
	require.NoError(t, err)
	require.Equal(t, before.Generation+1, after.Generation)
	require.Nil(t, after.VerifiedSource)
}
