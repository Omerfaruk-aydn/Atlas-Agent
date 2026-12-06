package harnesstune

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s := NewStore(t.TempDir())
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	return s
}

func TestAdoptWritesProfileHistoryAndFragment(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p, err := s.Load()
	require.NoError(t, err)
	require.Empty(t, p.Overrides)
	frag, err := s.Fragment()
	require.NoError(t, err)
	require.Nil(t, frag, "no profile contributes nothing to the config")

	entry, err := s.Adopt(Overrides{"harness.red_green": true, "gate.evaluator": true}, "tool", "t-1", "won")
	require.NoError(t, err)
	require.Equal(t, ActionAdopt, entry.Action)
	require.Equal(t, []Change{{"gate.evaluator", false, true}, {"harness.red_green", false, true}}, entry.Diff)

	p, err = s.Load()
	require.NoError(t, err)
	require.Equal(t, entry.RevisionAfter, p.Revision)
	frag, err = s.Fragment()
	require.NoError(t, err)
	require.JSONEq(t, `{"options":{"harness":{"red_green":true,"disabled_gates":["evaluator"]}}}`, string(frag))

	history, err := s.History()
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "t-1", history[0].Report)
}

func TestAdoptRefusesInvalidAndNoOp(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, err := s.Adopt(Overrides{"harness.bogus": true}, "tool", "", "")
	require.Error(t, err)
	_, err = s.Adopt(Overrides{}, "tool", "", "")
	require.ErrorContains(t, err, "does not change")
	_, err = s.Adopt(Overrides{"harness.red_green": false}, "tool", "", "")
	require.ErrorContains(t, err, "does not change", "an override equal to the default changes nothing")
	_, statErr := os.Stat(s.ProfilePath())
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestRollbackWalksBackThroughHistory(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	first, err := s.Adopt(Overrides{"harness.red_green": true}, "tool", "", "")
	require.NoError(t, err)
	_, err = s.Adopt(Overrides{"harness.red_green": true, "harness.victory_audit": true}, "scheduled", "", "")
	require.NoError(t, err)

	back, err := s.Rollback("", "tool")
	require.NoError(t, err)
	require.Equal(t, ActionRollback, back.Action)
	p, _ := s.Load()
	require.Equal(t, Overrides{"harness.red_green": true}, p.Overrides)

	_, err = s.Rollback("", "tool")
	require.NoError(t, err)
	p, _ = s.Load()
	require.Empty(t, p.Overrides)
	_, statErr := os.Stat(s.ProfilePath())
	require.ErrorIs(t, statErr, os.ErrNotExist, "an empty profile leaves no file")

	_, err = s.Rollback("", "tool")
	require.ErrorContains(t, err, "no adoption left")

	// Go forward again by naming a revision.
	_, err = s.Rollback(first.RevisionAfter, "tool")
	require.NoError(t, err)
	p, _ = s.Load()
	require.Equal(t, Overrides{"harness.red_green": true}, p.Overrides)

	history, _ := s.History()
	require.Len(t, history, 5, "every change is logged, rollbacks included")
}

func TestRollbackToNoneAndUnknownRevision(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, err := s.Adopt(Overrides{"harness.red_green": true}, "tool", "", "")
	require.NoError(t, err)
	_, err = s.Rollback("r-unknown", "tool")
	require.ErrorContains(t, err, "not in the history")
	_, err = s.Rollback("none", "tool")
	require.NoError(t, err)
	_, err = s.Rollback("none", "tool")
	require.ErrorContains(t, err, "already matches")
}

func TestLoadRejectsCorruptOrInvalidProfile(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	require.NoError(t, os.MkdirAll(s.dir, 0o755))
	require.NoError(t, os.WriteFile(s.ProfilePath(), []byte(`{"overrides":{"harness.nope":true}}`), 0o644))
	_, err := s.Load()
	require.ErrorContains(t, err, "unknown tuning knob")
	require.NoError(t, os.WriteFile(s.ProfilePath(), []byte(`not json`), 0o644))
	_, err = LoadFragment(filepath.Dir(s.dir))
	require.Error(t, err)
}

func TestProfileFileRoundTripsNumbers(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, err := s.Adopt(Overrides{"harness.no_progress_steps": 16}, "tool", "", "")
	require.NoError(t, err)
	p, err := s.Load()
	require.NoError(t, err)
	require.Equal(t, 16, p.Overrides["harness.no_progress_steps"])
	data, _ := os.ReadFile(s.ProfilePath())
	require.True(t, json.Valid(data))
}

func TestProfileFileIsAlsoAValidConfigFile(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, err := s.Adopt(Overrides{"harness.red_green": true, "gate.evaluator": true}, "tool", "", "")
	require.NoError(t, err)
	data, err := os.ReadFile(s.ProfilePath())
	require.NoError(t, err)
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &doc))
	require.JSONEq(t, `{"harness":{"red_green":true,"disabled_gates":["evaluator"]}}`, string(doc["options"]))
	// The loader decodes config files leniently into config.Config.
	var cfg config.Config
	require.NoError(t, json.Unmarshal(data, &cfg))
	require.True(t, cfg.Options.Harness.RedGreenEnabled())
	require.Equal(t, []string{"evaluator"}, cfg.Options.Harness.DisabledGates)
}
