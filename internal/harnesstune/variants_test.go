package harnesstune

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSingleFactorIsBoundedAndValid(t *testing.T) {
	t.Parallel()
	space := SearchSpace{Capabilities: Capabilities{CapRouter: true, CapAdvisor: true, CapEscalator: true}}
	all := SingleFactor(nil, space, 10_000)
	require.Greater(t, len(all), 20)
	for _, limit := range []int{0, 1, 5, 9} {
		require.Len(t, SingleFactor(nil, space, limit), limit)
	}
	for _, v := range all {
		require.Equal(t, PhaseSingle, v.Phase)
		require.Len(t, v.Changes, 1, "one factor at a time")
		for id := range v.Changes {
			_, ok := KnobByID(id)
			require.True(t, ok, id)
		}
		require.NoError(t, v.Apply(nil).Validate(), v.ID)
	}
}

func TestSingleFactorHonoursPinsAllowListAndCapabilities(t *testing.T) {
	t.Parallel()
	for _, v := range SingleFactor(nil, SearchSpace{Pinned: []string{"harness.red_green", "gate.evaluator"}}, 1000) {
		for id := range v.Changes {
			require.NotEqual(t, "harness.red_green", id)
			require.NotEqual(t, "gate.evaluator", id)
		}
	}
	only := SingleFactor(nil, SearchSpace{Allowed: []string{"harness.red_green"}}, 1000)
	require.Len(t, only, 1)
	require.Equal(t, true, only[0].Changes["harness.red_green"])
	for _, v := range SingleFactor(nil, SearchSpace{}, 1000) {
		for id := range v.Changes {
			k, _ := KnobByID(id)
			require.Empty(t, k.Requires, "%s needs a capability that is absent", id)
		}
	}
}

func TestSingleFactorSkipsTheCurrentValueAndOffersReset(t *testing.T) {
	t.Parallel()
	base := Overrides{"harness.red_green": true}
	for _, v := range SingleFactor(base, SearchSpace{Allowed: []string{"harness.red_green"}}, 10) {
		require.Equal(t, false, v.Changes["harness.red_green"], "only the other value is tried")
		require.Empty(t, v.Apply(base), "returning to the default removes the override")
	}
}

func TestSingleFactorPrefersLessTestedKnobs(t *testing.T) {
	t.Parallel()
	space := SearchSpace{Tested: map[string]int{"harness.red_green": 3, "harness.victory_audit": 1}}
	first := SingleFactor(nil, space, 1)
	require.Len(t, first, 1)
	for id := range first[0].Changes {
		require.NotContains(t, []string{"harness.red_green", "harness.victory_audit"}, id)
	}
}

func TestPairwiseCombinesDistinctKnobsWithinLimit(t *testing.T) {
	t.Parallel()
	singles := SingleFactor(nil, SearchSpace{Allowed: []string{"harness.red_green", "harness.victory_audit", "gate.evaluator", "harness.no_progress_steps"}}, 100)
	pairs := Pairwise(singles, 3)
	require.Len(t, pairs, 3)
	for _, p := range pairs {
		require.Equal(t, PhasePair, p.Phase)
		require.Len(t, p.Changes, 2)
		require.NoError(t, p.Apply(nil).Validate())
	}
	require.Empty(t, Pairwise(singles, 0))
	// Two values of the same knob never combine.
	same := SingleFactor(nil, SearchSpace{Allowed: []string{"harness.no_progress_steps"}}, 100)
	require.Len(t, same, 2)
	require.Empty(t, Pairwise(same, 5))
}

func TestUnknownKnobs(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"nope"}, UnknownKnobs([]string{"harness.red_green", "nope"}))
}
