package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChangedFileSecretScanSkipsOnlyDeletedFiles(t *testing.T) {
	t.Parallel()
	a, env, _ := newWorkLoopAgent(t, &scriptedModel{})
	ledger := &evaluatorLedger{root: env.workingDir, files: []string{"deleted.txt"}}
	decision, stop := a.scanChangedSecretsWithStat(ledger, func(string) (os.FileInfo, error) {
		return nil, fs.ErrNotExist
	})
	require.False(t, stop)
	require.Empty(t, decision.Unverified)
}

func TestChangedFileSecretScanFailsClosedOnStatErrors(t *testing.T) {
	t.Parallel()
	a, env, _ := newWorkLoopAgent(t, &scriptedModel{})
	ledger := &evaluatorLedger{root: env.workingDir, files: []string{"unreadable.txt"}}
	decision, stop := a.scanChangedSecretsWithStat(ledger, func(string) (os.FileInfo, error) {
		return nil, errors.New("simulated I/O failure")
	})
	require.True(t, stop)
	require.Equal(t, "Changed-file secret scan could not finish", decision.Unverified)
}

func TestChangedFileSecretScanRejectsNonRegularFiles(t *testing.T) {
	t.Parallel()
	a, env, _ := newWorkLoopAgent(t, &scriptedModel{})
	require.NoError(t, os.Mkdir(filepath.Join(env.workingDir, "changed-dir"), 0o700))
	ledger := &evaluatorLedger{root: env.workingDir, files: []string{"changed-dir"}}
	decision, stop := a.scanChangedSecrets(ledger)
	require.True(t, stop)
	require.Equal(t, "Changed-file secret scan could not finish", decision.Unverified)
}

// A session started with "-c ." owns a plan the agent writes under the
// absolute path of the same folder: the root does not move, and the changed
// file is still named relative to it.
func TestChangedFilesStayNamedWhenTheRootIsGivenRelative(t *testing.T) {
	t.Parallel()
	wd, err := os.Getwd()
	require.NoError(t, err)
	require.True(t, sameRoot(".", wd))
	require.True(t, sameRoot(".", filepath.Join(wd, "x", "..")))
	require.False(t, sameRoot(".", filepath.Dir(wd)))

	a, _, _ := newWorkLoopAgent(t, &scriptedModel{})
	l := &evaluatorLedger{
		root:          wd,
		projectBefore: map[string]fileBaseline{},
		projectLatest: map[string]fileBaseline{},
	}
	a.evaluatorLedgers.Set("s", l)
	before, err := snapshotProject(t.Context(), ".")
	require.NoError(t, err)
	l.projectBefore, l.projectLatest = before, before
	a.syncProjectEvidence(t.Context(), "s")
	require.NotEmpty(t, l.files)
	for _, name := range l.files {
		require.NotEmpty(t, name)
		require.NotEqual(t, ".", name)
	}
}
