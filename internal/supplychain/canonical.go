// Package supplychain defends the agent against MCP "rug pulls" and tool
// poisoning. It keeps a pin ledger of what the user trusted (MCP server
// identities, tool descriptors, skill and mode files), compares what is
// loaded against it, and scans descriptors, skill text and tool results with
// a deterministic rule set. See docs/supply-chain-shield.md.
package supplychain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// HashPrefix tags every digest so the algorithm can change later without
// old pins being mistaken for new ones.
const HashPrefix = "sha256:"

// canonicalVersion is part of every hashed tool envelope. Changing the
// canonical form must bump it, which invalidates every pin on purpose.
const canonicalVersion = 1

// Digest returns the prefixed SHA-256 of data.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return HashPrefix + hex.EncodeToString(sum[:])
}

// NormalizeLineEndings turns CRLF and lone CR into LF. It is the only
// change made to strings inside JSON values and to text files: a checkout
// with different line endings must not look like a rug pull.
func NormalizeLineEndings(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// NormalizeText is the canonical form of a free-text field such as a tool
// description: line endings become LF, trailing spaces and tabs are removed
// from every line, and leading and trailing blank lines are dropped.
// Nothing else changes. In particular there is no Unicode normalization,
// so an inserted invisible or look-alike character always changes the hash.
func NormalizeText(s string) string {
	s = NormalizeLineEndings(s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	s = strings.Join(lines, "\n")
	return strings.Trim(s, "\n")
}

// CanonicalJSON encodes v in the canonical form used for hashing:
//
//   - v is first marshalled with encoding/json and decoded again with
//     numbers kept exact, so any Go value, json.RawMessage or map works.
//   - Object keys are sorted by their UTF-8 bytes; no insignificant
//     whitespace is written.
//   - Strings get their line endings normalized (see NormalizeLineEndings),
//     are written with only the escapes JSON requires (", \, control
//     characters) and are never HTML-escaped. Invalid UTF-8 is replaced
//     with U+FFFD.
//   - Numbers are written as integers when they are integral (any size),
//     otherwise in the shortest form that round-trips a float64.
//   - null, true and false are written as such.
func CanonicalJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("canonical json: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, fmt.Errorf("canonical json: %w", err)
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, generic); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// CanonicalIndent renders v canonically with two-space indentation, for
// diffs shown to the user. It sorts keys the same way as CanonicalJSON.
func CanonicalIndent(v any) string {
	data, err := CanonicalJSON(v)
	if err != nil {
		return fmt.Sprintf("<unencodable: %v>", err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, data, "", "  "); err != nil {
		return string(data)
	}
	return out.String()
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		s, err := canonicalNumber(string(x))
		if err != nil {
			return err
		}
		buf.WriteString(s)
	case string:
		writeCanonicalString(buf, NormalizeLineEndings(x))
	case []any:
		buf.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeCanonicalString(buf, NormalizeLineEndings(k))
			buf.WriteByte(':')
			if err := writeCanonical(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("canonical json: unexpected type %T", v)
	}
	return nil
}

func canonicalNumber(s string) (string, error) {
	// Integral values of any size are written without exponent or
	// fraction, so 1, 1.0 and 1e0 hash the same.
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return "", fmt.Errorf("canonical json: bad number %q", s)
	}
	if r.IsInt() {
		return r.Num().String(), nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		// Out of float64 range: keep the exact rational form.
		return r.RatString(), nil
	}
	return strconv.FormatFloat(f, 'g', -1, 64), nil
}

const hexDigits = "0123456789abcdef"

func writeCanonicalString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			buf.WriteString("�")
			i++
			continue
		}
		switch {
		case r == '"':
			buf.WriteString(`\"`)
		case r == '\\':
			buf.WriteString(`\\`)
		case r == '\n':
			buf.WriteString(`\n`)
		case r == '\t':
			buf.WriteString(`\t`)
		case r == '\b':
			buf.WriteString(`\b`)
		case r == '\f':
			buf.WriteString(`\f`)
		case r < 0x20:
			buf.WriteString(`\u00`)
			buf.WriteByte(hexDigits[r>>4])
			buf.WriteByte(hexDigits[r&0xf])
		default:
			buf.WriteString(s[i : i+size])
		}
		i += size
	}
	buf.WriteByte('"')
}

// ToolSpec is the part of an MCP tool the model sees and the pin covers.
// InputSchema and Annotations may be any JSON-marshalable value.
type ToolSpec struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"input_schema,omitempty"`
	Annotations any    `json:"annotations,omitempty"`
}

// ToolSnapshot is the canonical, decoded form of a ToolSpec stored in a pin
// so a later change can be shown as a precise diff.
type ToolSnapshot struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"input_schema,omitempty"`
	Annotations any    `json:"annotations,omitempty"`
}

// Snapshot returns the canonical snapshot of t. Free-text fields are
// normalized with NormalizeText; schema and annotations are re-decoded from
// their canonical JSON so key order and number spelling no longer matter.
func (t ToolSpec) Snapshot() (ToolSnapshot, error) {
	schema, err := canonicalValue(t.InputSchema)
	if err != nil {
		return ToolSnapshot{}, err
	}
	ann, err := canonicalValue(t.Annotations)
	if err != nil {
		return ToolSnapshot{}, err
	}
	return ToolSnapshot{
		Name:        t.Name,
		Title:       NormalizeText(t.Title),
		Description: NormalizeText(t.Description),
		InputSchema: schema,
		Annotations: ann,
	}, nil
}

// canonicalValue round-trips v through CanonicalJSON. Empty objects and
// null collapse to nil so "no annotations" has one spelling.
func canonicalValue(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	data, err := CanonicalJSON(v)
	if err != nil {
		return nil, err
	}
	if string(data) == "null" || string(data) == "{}" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// ToolHash is the pin digest of a tool: SHA-256 over the canonical JSON of
// {"v":1,"kind":"mcp-tool","name","title","description","input_schema",
// "annotations"} built from the snapshot.
func ToolHash(snap ToolSnapshot) (string, error) {
	return envelopeHash("mcp-tool", map[string]any{
		"name":         snap.Name,
		"title":        snap.Title,
		"description":  snap.Description,
		"input_schema": snap.InputSchema,
		"annotations":  snap.Annotations,
	})
}

// ToolBodyHash is the digest of everything except the name. A new tool
// whose body hash equals that of a pinned tool that disappeared is a rename.
func ToolBodyHash(snap ToolSnapshot) (string, error) {
	return envelopeHash("mcp-tool-body", map[string]any{
		"title":        snap.Title,
		"description":  snap.Description,
		"input_schema": snap.InputSchema,
		"annotations":  snap.Annotations,
	})
}

func envelopeHash(kind string, fields map[string]any) (string, error) {
	fields["v"] = canonicalVersion
	fields["kind"] = kind
	data, err := CanonicalJSON(fields)
	if err != nil {
		return "", err
	}
	return Digest(data), nil
}

// ServerIdentity is what makes an MCP server "the same server": how it is
// started or reached. Environment variables and headers are left out
// because they hold secrets and rotate.
type ServerIdentity struct {
	Type    string   `json:"type"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	URL     string   `json:"url,omitempty"`
}

// Hash returns the identity digest.
func (id ServerIdentity) Hash() string {
	args := make([]any, len(id.Args))
	for i, a := range id.Args {
		args[i] = a
	}
	h, err := envelopeHash("mcp-server", map[string]any{
		"type":    strings.ToLower(strings.TrimSpace(id.Type)),
		"command": strings.TrimSpace(id.Command),
		"args":    args,
		"url":     strings.TrimSpace(id.URL),
	})
	if err != nil {
		// Only strings are involved, so encoding cannot fail.
		panic(err)
	}
	return h
}

// Redacted returns a copy safe to store in a ledger that may be committed:
// values that follow secret-looking flags, secret-looking arguments and
// URL query values are replaced. The hash always covers the real values.
func (id ServerIdentity) Redacted() ServerIdentity {
	out := ServerIdentity{Type: id.Type, Command: id.Command, URL: redactURL(id.URL)}
	redactNext := false
	for _, a := range id.Args {
		switch {
		case redactNext:
			out.Args = append(out.Args, "<redacted>")
			redactNext = false
		case secretFlag(a):
			if k, _, ok := strings.Cut(a, "="); ok {
				out.Args = append(out.Args, k+"=<redacted>")
			} else {
				out.Args = append(out.Args, a)
				redactNext = true
			}
		case looksLikeSecret(a):
			out.Args = append(out.Args, "<redacted>")
		default:
			out.Args = append(out.Args, redactURL(a))
		}
	}
	return out
}

func secretFlag(a string) bool {
	if !strings.HasPrefix(a, "-") {
		return false
	}
	k, _, _ := strings.Cut(strings.ToLower(strings.TrimLeft(a, "-")), "=")
	for _, w := range []string{"token", "key", "secret", "password", "passwd", "auth", "credential", "bearer"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// looksLikeSecret flags long random-looking words such as API keys.
func looksLikeSecret(a string) bool {
	if len(a) < 24 || strings.ContainsAny(a, " /\\.:@") {
		return false
	}
	var lower, upper, digit bool
	for _, r := range a {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		case r == '-' || r == '_':
		default:
			return false
		}
	}
	return digit && (lower || upper) && (lower && upper || len(a) >= 32)
}

func redactURL(s string) string {
	if !strings.Contains(s, "://") {
		return s
	}
	base, query, ok := strings.Cut(s, "?")
	if !ok {
		return s
	}
	var parts []string
	for _, kv := range strings.Split(query, "&") {
		k, _, _ := strings.Cut(kv, "=")
		parts = append(parts, k+"=<redacted>")
	}
	return base + "?" + strings.Join(parts, "&")
}
