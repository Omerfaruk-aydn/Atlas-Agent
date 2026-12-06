package proof

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanonicalStability(t *testing.T) {
	t.Parallel()

	a := []byte(`{
		"z": 1,
		"a": [true, false, null, "hello\nworld"],
		"nested": {"b": 2, "a": 1}
	}`)
	b := []byte(`{"nested":{"a":1,"b":2},"a":[true,false,null,"hello\nworld"],"z":1}`)

	ca, err := Canonical(a)
	require.NoError(t, err)
	cb, err := Canonical(b)
	require.NoError(t, err)
	require.Equal(t, string(cb), string(ca))
	require.Equal(t, `{"a":[true,false,null,"hello\nworld"],"nested":{"a":1,"b":2},"z":1}`, string(ca))
	require.Equal(t, DigestBytes(ca), DigestBytes(cb))
}

func TestCanonicalUTF16KeyOrder(t *testing.T) {
	t.Parallel()

	// U+1F600 (surrogate pair D83D DE00) sorts before U+E000 in UTF-16,
	// whereas UTF-8 byte order puts U+E000 before U+1F600.
	raw := []byte("{\"\uE000\":1,\"\U0001F600\":2}")
	got, err := Canonical(raw)
	require.NoError(t, err)
	require.Equal(t, "{\"\U0001F600\":2,\"\uE000\":1}", string(got))
}

func TestCanonicalStringEscaping(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"s":"a\"b\\c\b\f\n\r\t\u0001"}`)
	got, err := Canonical(raw)
	require.NoError(t, err)
	require.Equal(t, `{"s":"a\"b\\c\b\f\n\r\t\u0001"}`, string(got))
}

func TestCanonicalRejectsFloatsAndUnsafeIntegers(t *testing.T) {
	t.Parallel()

	_, err := Canonical([]byte(`{"x": 1.5}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "not an integer")

	_, err = Canonical([]byte(`{"x": 1e5}`))
	require.Error(t, err)

	// 2^53 is outside IEEE-754 safe integer range (2^53 - 1).
	_, err = Canonical([]byte(`{"x": 9007199254740992}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "outside the exactly representable range")

	// 2^53 - 1 is accepted.
	got, err := Canonical([]byte(`{"x": 9007199254740991}`))
	require.NoError(t, err)
	require.Equal(t, `{"x":9007199254740991}`, string(got))
}

func TestCanonicalRejectsTrailingData(t *testing.T) {
	t.Parallel()

	_, err := Canonical([]byte(`{"a":1}{"b":2}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "trailing data")
}
