package invariantforge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeriveGoFindsRoundTripAndSortedness(t *testing.T) {
	t.Parallel()
	root := writeFixture(t, map[string]string{
		"codec/codec.go":   codecSource,
		"sorter/sorter.go": sorterSource,
		"mathx/mathx.go": `package mathx

func Add(a, b int) int { return a + b }

func ClampLevel(x int) int {
	if x < 0 {
		return 0
	}
	if x > 10 {
		return 10
	}
	return x
}

func NormalizeName(s string) string { return s }

func DedupInts(xs []int) []int { return xs }

func SortInPlace(xs []int) {}
`,
	})
	ctx := context.Background()
	f, err := New(Options{Root: root, Functions: []string{"Encode", "SortedCopy", "Add", "ClampLevel", "NormalizeName", "DedupInts", "SortInPlace"}})
	require.NoError(t, err)
	rep, err := f.Analyze(ctx)
	require.NoError(t, err)

	enc := kindsOf(t, rep, "Encode")
	require.Contains(t, enc, KindRoundTrip)
	require.Equal(t, "Decode(Encode(x)) == x", enc[KindRoundTrip].Description)
	require.Contains(t, enc, KindNoPanic)
	require.NotContains(t, kindsOf(t, rep, "Decode"), KindRoundTrip, "Decode was not changed, so it owns no pair")

	sorted := kindsOf(t, rep, "SortedCopy")
	require.Contains(t, sorted, KindSorted)
	require.Contains(t, sorted[KindSorted].Description, "permutation")

	require.Contains(t, kindsOf(t, rep, "Add"), KindCommutative)
	mon := kindsOf(t, rep, "ClampLevel")
	require.Contains(t, mon, KindMonotonic)
	require.Contains(t, mon, KindIdempotent)
	require.Contains(t, kindsOf(t, rep, "NormalizeName"), KindIdempotent)
	require.Contains(t, kindsOf(t, rep, "DedupInts"), KindLengthLE)
	require.Contains(t, kindsOf(t, rep, "SortInPlace"), KindSorted)
	require.Equal(t, SchemaVersion, rep.SchemaVersion)
	require.Equal(t, "analyzed", rep.Status)
}

func TestRoundTripOwnerIsTheChangedEncoder(t *testing.T) {
	t.Parallel()
	root := codecFixture(t)
	f, err := New(Options{Root: root, Functions: []string{"Decode"}})
	require.NoError(t, err)
	rep, err := f.Analyze(context.Background())
	require.NoError(t, err)
	// Only Decode is changed: the pair is attached to it because Encode is not
	// part of the run.
	require.Contains(t, kindsOf(t, rep, "Decode"), KindRoundTrip)
}

func TestHasWord(t *testing.T) {
	t.Parallel()
	require.True(t, hasWord("SortedCopy", "sort"))
	require.True(t, hasWord("DedupeInts", "dedup"))
	require.True(t, hasWord("normalize_name", "normalize"))
	require.False(t, hasWord("Summarize", "sum"), "short tokens match whole words only")
	require.True(t, hasWord("AddInts", "add"))
	require.Equal(t, []string{"http", "server", "id"}, words("HTTPServerID")[:3])
}

func TestGoTypeGeneration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text  string
		ok    bool
		slice bool
	}{
		{"int", true, false}, {"[]string", true, true}, {"float64", true, false}, {"map[string]int", false, false}, {"[]*int", false, false}, {"error", false, false},
	} {
		typ, ok := (&goPkg{}).resolveType(tc.text)
		require.Equal(t, tc.ok, ok, tc.text)
		if ok {
			require.Equal(t, tc.slice, typ.Slice)
			require.NotEmpty(t, typ.gen())
			require.NotEmpty(t, typ.seeds())
		}
	}
}
