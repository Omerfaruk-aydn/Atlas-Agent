package diffview

import (
	"strings"
	"unicode"

	udiff "github.com/aymanbagabas/go-udiff"
)

// wordLineMarks is one changed line prepared for intra-line highlighting:
// its tokens and which of them differ from the paired line on the other
// side of the edit.
type wordLineMarks struct {
	tokens  []string
	changed []bool
}

// tokenizeWords splits a line into word, whitespace and punctuation runs.
// Keeping whitespace as its own token means an edit that only reflows words
// does not mark the surrounding spaces as changed.
func tokenizeWords(s string) []string {
	var (
		tokens  []string
		cur     strings.Builder
		curKind int
	)
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		kind := 3 // punctuation / symbol
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			kind = 1
		case unicode.IsSpace(r):
			kind = 2
		}
		if kind != curKind {
			flush()
			curKind = kind
		}
		cur.WriteRune(r)
	}
	flush()
	return tokens
}

// commonMarks returns, for each side, whether its token at that index is part
// of the longest common subsequence. Tokens left unmarked differ.
func commonMarks(a, b []string) ([]bool, []bool) {
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else {
				dp[i][j] = max(dp[i-1][j], dp[i][j-1])
			}
		}
	}
	commonA := make([]bool, n)
	commonB := make([]bool, m)
	i, j := n, m
	for i > 0 && j > 0 {
		switch {
		case a[i-1] == b[j-1]:
			commonA[i-1], commonB[j-1] = true, true
			i--
			j--
		case dp[i-1][j] >= dp[i][j-1]:
			i--
		default:
			j--
		}
	}
	return commonA, commonB
}

// wordLinesForHunk pairs each run of deleted lines with the inserted lines
// that follow it and records the intra-line marks for the pairs. Unpaired
// lines are left out so they keep the normal whole-line rendering.
func wordLinesForHunk(lines []udiff.Line) map[int]wordLineMarks {
	out := make(map[int]wordLineMarks)
	for j := 0; j < len(lines); {
		if lines[j].Kind != udiff.Delete {
			j++
			continue
		}
		delStart := j
		for j < len(lines) && lines[j].Kind == udiff.Delete {
			j++
		}
		insStart := j
		for j < len(lines) && lines[j].Kind == udiff.Insert {
			j++
		}
		pairs := min(insStart-delStart, j-insStart)
		for k := range pairs {
			di, ii := delStart+k, insStart+k
			a := tokenizeWords(strings.TrimSuffix(lines[di].Content, "\n"))
			b := tokenizeWords(strings.TrimSuffix(lines[ii].Content, "\n"))
			commonA, commonB := commonMarks(a, b)
			out[di] = wordLineMarks{tokens: a, changed: invertMarks(commonA)}
			out[ii] = wordLineMarks{tokens: b, changed: invertMarks(commonB)}
		}
	}
	return out
}

func invertMarks(common []bool) []bool {
	changed := make([]bool, len(common))
	for i, c := range common {
		changed[i] = !c
	}
	return changed
}
