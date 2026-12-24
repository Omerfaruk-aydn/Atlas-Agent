package debugops

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reUUID    = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reHexAddr = regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b`)
	reLongHex = regexp.MustCompile(`(?i)\b[0-9a-f]{12,}\b`)
	reNumbers = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
	reSpaces  = regexp.MustCompile(`\s+`)
)

// ComputeSignature derives a stable bug signature from a normalized analysis.
// Signature prefixes are "B-". Lines, addresses, ids and volatile numbers are
// normalized so the same defect keeps one key across reruns and builds.
func ComputeSignature(a AnalysisResult) string {
	lang := NormalizeLanguage(a.Language)
	if lang == "" {
		lang = "unknown"
	}
	exception := normalizeSignatureToken(a.Exception)
	message := normalizeSignatureMessage(a.Message)
	if exception == "" && message == "" {
		// Fall back to the first informative error line from signals.
		for _, sig := range a.Signals {
			if sig.Matched != "" && sig.Category != "" && sig.Category != "flaky" {
				message = normalizeSignatureMessage(sig.Matched)
				break
			}
		}
	}
	var frameKeys []string
	frames := a.ProjectFrames
	if len(frames) == 0 {
		frames = a.Frames
	}
	for _, f := range frames {
		if len(frameKeys) >= 2 {
			break
		}
		key := frameSignatureKey(f)
		if key == "" {
			continue
		}
		dup := false
		for _, existing := range frameKeys {
			if existing == key {
				dup = true
				break
			}
		}
		if !dup {
			frameKeys = append(frameKeys, key)
		}
	}
	if exception == "" && message == "" && len(frameKeys) == 0 {
		return ""
	}
	seed := strings.Join([]string{"stack", lang, exception, message, strings.Join(frameKeys, ",")}, "|")
	return "B-" + shortHash(seed, 12)
}

// SignatureForCase computes a signature from raw error text, falling back to
// the title/component when the text has no recognizable failure signature.
func SignatureForCase(root, language, text, title, component string) string {
	if strings.TrimSpace(text) != "" {
		parsed := ParseTrace(text, language, root)
		analysis := AnalysisResult{
			Language:  parsed.Language,
			Exception: parsed.Exception,
			Message:   parsed.Message,
			Frames:    parsed.Frames,
		}
		for _, f := range parsed.Frames {
			if f.Project {
				analysis.ProjectFrames = append(analysis.ProjectFrames, f)
			}
		}
		if sig := ComputeSignature(analysis); sig != "" {
			return sig
		}
		// No trace: use the first error-looking line as a stable fallback.
		line := firstErrorLine(text)
		if line != "" {
			analysis.Signals = []Signal{{Matched: line, Category: "error"}}
			if sig := ComputeSignature(analysis); sig != "" {
				return sig
			}
		}
	}
	seed := "title|" + NormalizeLanguage(language) + "|" + strings.ToLower(strings.TrimSpace(title)) + "|" + strings.ToLower(strings.TrimSpace(component))
	return "B-" + shortHash(seed, 12)
}

func frameSignatureKey(f Frame) string {
	file := strings.ToLower(filepath.Base(strings.ReplaceAll(f.File, "\\", "/")))
	funcName := strings.TrimSpace(f.Func)
	if idx := strings.IndexByte(funcName, '('); idx > 0 {
		funcName = funcName[:idx]
	}
	funcName = strings.ToLower(strings.TrimSpace(funcName))
	// Keep the last two dotted segments so package paths do not dominate.
	parts := strings.Split(funcName, ".")
	if len(parts) > 2 {
		funcName = strings.Join(parts[len(parts)-2:], ".")
	}
	if file == "" && funcName == "" {
		return ""
	}
	return file + ":" + funcName
}

func normalizeSignatureToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ":")
	return normalizeSignatureMessage(s)
}

func normalizeSignatureMessage(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	s = reUUID.ReplaceAllString(s, "<uuid>")
	s = reHexAddr.ReplaceAllString(s, "0x#")
	s = reLongHex.ReplaceAllString(s, "<hex>")
	s = reNumbers.ReplaceAllString(s, "#")
	s = reSpaces.ReplaceAllString(s, " ")
	// Drop volatile trailing punctuation and bound length.
	s = strings.Trim(s, " \t\r\n.:;,")
	if len(s) > 180 {
		s = s[:180]
	}
	return s
}

func firstErrorLine(text string) string {
	for _, raw := range strings.Split(cleanTraceText(text), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error") || strings.Contains(lower, "panic") || strings.Contains(lower, "exception") ||
			strings.Contains(lower, "fatal") || strings.Contains(lower, "failed") || strings.Contains(lower, "timeout") ||
			strings.Contains(lower, "refused") || strings.Contains(lower, "denied") || strings.Contains(lower, "not found") {
			return line
		}
	}
	return ""
}

func shortHash(seed string, n int) string {
	sum := sha256.Sum256([]byte(seed))
	out := hex.EncodeToString(sum[:])
	if n > 0 && n < len(out) {
		return out[:n]
	}
	return out
}

// HashText returns the hex SHA-256 of text.
func HashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// SignatureLabel formats a signature with its short fingerprint for display.
func SignatureLabel(sig string) string {
	if sig == "" {
		return "(none)"
	}
	return sig
}
