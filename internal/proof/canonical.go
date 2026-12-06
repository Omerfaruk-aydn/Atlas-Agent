package proof

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// integerPattern matches the only number form a certificate may contain.
// Floating point numbers have several valid textual forms, so a document
// that allowed them could not be hashed stably across implementations.
var integerPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

// maxSafeInteger is the largest integer every JSON implementation (IEEE
// double precision included) represents exactly.
var maxSafeInteger = big.NewInt(1<<53 - 1)

// Canonical returns the canonical JSON encoding of data, which must be a
// single JSON value. The encoding follows RFC 8785 (JSON Canonicalization
// Scheme) for the subset certificates use: object keys sorted by UTF-16
// code units, no insignificant whitespace, strings escaped minimally, and
// integers only.
func Canonical(data []byte) ([]byte, error) {
	value, err := decodeGeneric(data)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, value); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// CanonicalValue marshals v with encoding/json and canonicalizes the result.
func CanonicalValue(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return Canonical(data)
}

// DigestBytes returns "sha256:<hex>" for data.
func DigestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// DigestValue returns the digest of v's canonical JSON encoding.
func DigestValue(v any) (string, error) {
	data, err := CanonicalValue(v)
	if err != nil {
		return "", err
	}
	return DigestBytes(data), nil
}

func decodeGeneric(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid JSON: trailing data after the value")
	}
	return value, nil
}

func writeCanonical(buf *bytes.Buffer, value any) error {
	switch v := value.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		buf.WriteString(strconv.FormatBool(v))
	case json.Number:
		text := v.String()
		if !integerPattern.MatchString(text) {
			return fmt.Errorf("canonical JSON: number %s is not an integer; certificates use integers only", text)
		}
		n, ok := new(big.Int).SetString(text, 10)
		if !ok || new(big.Int).Abs(n).Cmp(maxSafeInteger) > 0 {
			return fmt.Errorf("canonical JSON: integer %s is outside the exactly representable range", text)
		}
		buf.WriteString(text)
	case string:
		writeString(buf, v)
	case []any:
		buf.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		slices.SortFunc(keys, compareUTF16)
		buf.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeString(buf, key)
			buf.WriteByte(':')
			if err := writeCanonical(buf, v[key]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("canonical JSON: unsupported value of type %T", value)
	}
	return nil
}

// compareUTF16 orders strings by their UTF-16 code units, as RFC 8785
// requires. It differs from byte order only for characters outside the
// Basic Multilingual Plane compared with characters above U+E000.
func compareUTF16(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

const hexDigits = "0123456789abcdef"

func writeString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			// The decoder already replaced invalid input; this keeps the
			// encoder total for values built in memory.
			buf.WriteString(`�`)
			i++
			continue
		}
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				buf.WriteString(`\u00`)
				buf.WriteByte(hexDigits[r>>4])
				buf.WriteByte(hexDigits[r&0xf])
			} else {
				buf.WriteString(s[i : i+size])
			}
		}
		i += size
	}
	buf.WriteByte('"')
}
