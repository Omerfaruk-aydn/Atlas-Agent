package autopsy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchSignaturesSameVsDifferent(t *testing.T) {
	t.Parallel()

	expected := ErrorSignature{
		ErrorType:   "runtime error: nil pointer dereference",
		TopRepoFile: "internal/billing/invoice.go",
		TopFunction: "Total",
		Canonical:   "runtime error: nil pointer dereference|internal/billing/invoice.go|Total",
	}

	// Exact match -> verified.
	same := ErrorSignature{
		ErrorType:   "runtime error: nil pointer dereference",
		TopRepoFile: "internal/billing/invoice.go",
		TopFunction: "(*Invoice).Total",
	}
	res := MatchSignatures(expected, same)
	require.True(t, res.Matched)
	require.True(t, res.TypeMatched)
	require.True(t, res.TopFrameMatched)

	// Different error type -> rejected.
	diffType := ErrorSignature{
		ErrorType:   "runtime error: index out of range",
		TopRepoFile: "internal/billing/invoice.go",
		TopFunction: "Total",
	}
	res = MatchSignatures(expected, diffType)
	require.False(t, res.Matched)
	require.False(t, res.TypeMatched)

	// Same error type, different top in-repo frame -> rejected.
	diffFrame := ErrorSignature{
		ErrorType:   "runtime error: nil pointer dereference",
		TopRepoFile: "internal/api/checkout.go",
		TopFunction: "HandleCheckout",
	}
	res = MatchSignatures(expected, diffFrame)
	require.False(t, res.Matched)
	require.True(t, res.TypeMatched)
	require.False(t, res.TopFrameMatched)

	// Qualified vs unqualified Java exception names match.
	javaExp := ErrorSignature{
		ErrorType:   "java.lang.NullPointerException",
		TopRepoFile: "src/main/java/com/acme/Tax.java",
		TopFunction: "compute",
	}
	javaObs := ErrorSignature{
		ErrorType:   "NullPointerException",
		TopRepoFile: "src/main/java/com/acme/Tax.java",
		TopFunction: "compute",
	}
	require.True(t, MatchSignatures(javaExp, javaObs).Matched)
}
