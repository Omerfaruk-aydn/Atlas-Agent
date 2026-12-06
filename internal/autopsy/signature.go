package autopsy

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/errmemory"
)

var (
	sigHexRe   = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b|\b[0-9a-f]{12,}\b`)
	sigNumRe   = regexp.MustCompile(`\b\d+(\.\d+)*\b`)
	sigSpaceRe = regexp.MustCompile(`\s+`)
)

// BuildSignature computes the canonical ErrorSignature for an Incident using
// its normalized error type and top in-repo frame.
func BuildSignature(inc Incident) ErrorSignature {
	errType := normalizeErrorType(inc.ErrorType)
	normMsg := normalizeErrorMessage(inc.Message)
	sig := ErrorSignature{
		ErrorType:         errType,
		NormalizedMessage: normMsg,
	}
	if top, ok := inc.TopRepoFrame(); ok {
		sig.TopRepoFile = filepath.ToSlash(top.RepoPath)
		sig.TopRepoLine = top.Line
		sig.TopFunction = normalizeFunctionName(top.Symbol, top.Function)
	} else if len(inc.Frames) > 0 {
		// Fall back to the first raw frame when no repo mapping exists yet.
		sig.TopFunction = normalizeFunctionName("", inc.Frames[0].Function)
	}

	if sig.ErrorType == "" && inc.Raw != "" {
		if errSig, _, ok := errmemory.Signature(inc.Raw); ok {
			sig.ErrorType = "error"
			if sig.NormalizedMessage == "" {
				sig.NormalizedMessage = errSig
			}
		}
	}

	parts := []string{sig.ErrorType}
	if sig.TopRepoFile != "" {
		parts = append(parts, sig.TopRepoFile)
		if sig.TopFunction != "" {
			parts = append(parts, sig.TopFunction)
		}
	} else if sig.TopFunction != "" {
		parts = append(parts, sig.TopFunction)
	} else if sig.NormalizedMessage != "" {
		parts = append(parts, sig.NormalizedMessage)
	}
	sig.Canonical = strings.Join(parts, "|")
	return sig
}

// MatchSignatures determines whether an observed failure signature matches the
// target incident signature. Reproduction is only considered verified when
// both the error type and the top in-repo frame match (or, when the incident
// has no in-repo frame, error type and normalized message match).
func MatchSignatures(expected, observed ErrorSignature) SignatureMatchResult {
	if expected.ErrorType == "" && expected.TopRepoFile == "" && expected.NormalizedMessage == "" {
		return SignatureMatchResult{
			Matched: false,
			Reason:  "expected incident has no verifiable error signature",
		}
	}
	if observed.ErrorType == "" && observed.TopRepoFile == "" && observed.NormalizedMessage == "" {
		return SignatureMatchResult{
			Matched: false,
			Reason:  "observed output did not contain a recognizable error signature",
		}
	}

	typeMatched := errorTypesMatch(expected.ErrorType, observed.ErrorType)
	if !typeMatched {
		return SignatureMatchResult{
			Matched:     false,
			TypeMatched: false,
			Reason:      fmt.Sprintf("error type mismatch: expected %q, observed %q", expected.ErrorType, observed.ErrorType),
		}
	}

	if expected.TopRepoFile != "" {
		fileMatched := strings.EqualFold(filepath.ToSlash(expected.TopRepoFile), filepath.ToSlash(observed.TopRepoFile))
		fnMatched := expected.TopFunction == "" || observed.TopFunction == "" ||
			strings.EqualFold(lastSymbolToken(expected.TopFunction), lastSymbolToken(observed.TopFunction))
		if !fileMatched {
			return SignatureMatchResult{
				Matched:         false,
				TypeMatched:     true,
				TopFrameMatched: false,
				Reason:          fmt.Sprintf("top in-repo frame mismatch: expected %q, observed %q", expected.TopRepoFile, observed.TopRepoFile),
			}
		}
		if !fnMatched {
			return SignatureMatchResult{
				Matched:         false,
				TypeMatched:     true,
				TopFrameMatched: false,
				Reason:          fmt.Sprintf("top in-repo function mismatch: expected %q, observed %q", expected.TopFunction, observed.TopFunction),
			}
		}
		return SignatureMatchResult{
			Matched:         true,
			TypeMatched:     true,
			TopFrameMatched: true,
			Reason:          fmt.Sprintf("matched error type %q at %s", expected.ErrorType, expected.TopRepoFile),
		}
	}

	// Incident has no in-repo frame (e.g. HAR or raw log without stack trace):
	// require normalized message overlap in addition to error type.
	if expected.NormalizedMessage != "" && observed.NormalizedMessage != "" {
		if strings.Contains(observed.NormalizedMessage, expected.NormalizedMessage) ||
			strings.Contains(expected.NormalizedMessage, observed.NormalizedMessage) {
			return SignatureMatchResult{
				Matched:         true,
				TypeMatched:     true,
				TopFrameMatched: false,
				Reason:          fmt.Sprintf("matched error type %q and normalized message (no in-repo stack frame)", expected.ErrorType),
			}
		}
		return SignatureMatchResult{
			Matched:     false,
			TypeMatched: true,
			Reason:      fmt.Sprintf("message mismatch without in-repo frame: expected %q, observed %q", expected.NormalizedMessage, observed.NormalizedMessage),
		}
	}
	return SignatureMatchResult{
		Matched:     false,
		TypeMatched: true,
		Reason:      "insufficient signature specificity (missing both top in-repo frame and message)",
	}
}

func errorTypesMatch(a, b string) bool {
	na := normalizeErrorType(a)
	nb := normalizeErrorType(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	// Match qualified vs unqualified exception names, e.g.
	// java.lang.NullPointerException vs NullPointerException.
	if lastSymbolToken(na) == lastSymbolToken(nb) && lastSymbolToken(na) != "" {
		return true
	}
	return false
}

func normalizeErrorType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	t = sigSpaceRe.ReplaceAllString(t, " ")
	return t
}

func normalizeErrorMessage(msg string) string {
	msg = strings.ToLower(strings.TrimSpace(msg))
	if msg == "" {
		return ""
	}
	msg = sigHexRe.ReplaceAllString(msg, "<hex>")
	msg = sigNumRe.ReplaceAllString(msg, "<n>")
	msg = sigSpaceRe.ReplaceAllString(msg, " ")
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return strings.TrimSpace(msg)
}

func normalizeFunctionName(symbol, fn string) string {
	chosen := strings.TrimSpace(symbol)
	if chosen == "" {
		chosen = strings.TrimSpace(fn)
	}
	if chosen == "" {
		return ""
	}
	return lastSymbolToken(chosen)
}
