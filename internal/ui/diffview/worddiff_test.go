package diffview

import "testing"

func TestTokenizeWords(t *testing.T) {
	t.Parallel()

	got := tokenizeWords("foo(x) + bar")
	want := []string{"foo", "(", "x", ")", " ", "+", " ", "bar"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("token %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCommonMarksMarksOnlySharedTokens(t *testing.T) {
	t.Parallel()

	a := tokenizeWords("let x = 1")
	b := tokenizeWords("let x = 2")
	ca, cb := commonMarks(a, b)

	if len(ca) != len(a) || len(cb) != len(b) {
		t.Fatalf("mark lengths must match token counts")
	}
	// The final token changed on both sides.
	if ca[len(ca)-1] || cb[len(cb)-1] {
		t.Fatal("the changed token must not be marked common")
	}
	// The leading "let" is common.
	if !ca[0] || !cb[0] {
		t.Fatal("shared leading token must be marked common")
	}
}
