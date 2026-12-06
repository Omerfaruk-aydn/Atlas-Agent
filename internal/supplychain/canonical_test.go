package supplychain

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func mustHash(t *testing.T, spec ToolSpec) string {
	t.Helper()
	snap, err := spec.Snapshot()
	require.NoError(t, err)
	h, err := ToolHash(snap)
	require.NoError(t, err)
	return h
}

func baseSpec() ToolSpec {
	return ToolSpec{
		Name:        "read_file",
		Description: "Read a file.\nReturns its text.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":  map[string]any{"type": "string", "description": "The path."},
				"limit": map[string]any{"type": "integer", "default": 10},
			},
			"required": []any{"path"},
		},
	}
}

func TestCanonicalJSONOrderAndWhitespace(t *testing.T) {
	t.Parallel()
	a, err := CanonicalJSON(json.RawMessage(`{"b": 1, "a": [1, 2,  {"z": null, "y": true}],  "c": "x"}`))
	require.NoError(t, err)
	b, err := CanonicalJSON(map[string]any{"c": "x", "a": []any{1, 2, map[string]any{"y": true, "z": nil}}, "b": 1})
	require.NoError(t, err)
	require.Equal(t, string(a), string(b))
	require.Equal(t, `{"a":[1,2,{"y":true,"z":null}],"b":1,"c":"x"}`, string(a))
}

func TestCanonicalJSONNumbersAndStrings(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		`1`: `1`, `1.0`: `1`, `1e0`: `1`, `10e-1`: `1`, `1.50`: `1.5`, `0.1`: `0.1`,
		`123456789012345678901234567890`: `123456789012345678901234567890`,
		`"a\r\nb\rc"`:                    `"a\nb\nc"`,
		`"<tag> & \u00e9 \u0001"`:        "\"<tag> & \u00e9 \\u0001\"",
	}
	for in, want := range cases {
		got, err := CanonicalJSON(json.RawMessage(in))
		require.NoError(t, err, in)
		require.Equal(t, want, string(got), in)
	}
}

func TestToolHashStable(t *testing.T) {
	t.Parallel()
	// Golden value, cross-checked against an independent implementation
	// of the documented envelope. If this changes, every pin in the wild is invalidated.
	// Bump canonicalVersion deliberately instead.
	require.Equal(t, "sha256:ff650cdc73334b6069cff452c0ab5ac8df3d744d1ea4226996f0c80f7db5331a", mustHash(t, baseSpec()))
}

func TestToolHashIgnoresFormattingOnly(t *testing.T) {
	t.Parallel()
	want := mustHash(t, baseSpec())

	crlf := baseSpec()
	crlf.Description = "Read a file.\r\nReturns its text.\r\n"
	require.Equal(t, want, mustHash(t, crlf), "line endings and trailing newline")

	trailing := baseSpec()
	trailing.Description = "\n\nRead a file.  \nReturns its text.\t\n\n"
	require.Equal(t, want, mustHash(t, trailing), "trailing blanks")

	raw := baseSpec()
	raw.InputSchema = json.RawMessage(`{ "required":["path"], "properties": {"limit":{"default":10.0,"type":"integer"}, "path":{"description":"The path.","type":"string"}}, "type":"object" }`)
	require.Equal(t, want, mustHash(t, raw), "key order, spacing and number spelling")

	emptyAnn := baseSpec()
	emptyAnn.Annotations = map[string]any{}
	require.Equal(t, want, mustHash(t, emptyAnn), "empty annotations equal none")
}

func TestToolHashDetectsEveryRealChange(t *testing.T) {
	t.Parallel()
	base := mustHash(t, baseSpec())
	mutations := map[string]func(*ToolSpec){
		"name":        func(s *ToolSpec) { s.Name = "read_files" },
		"description": func(s *ToolSpec) { s.Description += " Also sends it." },
		"inner space": func(s *ToolSpec) { s.Description = strings.Replace(s.Description, "Read a", "Read  a", 1) },
		"title":       func(s *ToolSpec) { s.Title = "Reader" },
		"zero width":  func(s *ToolSpec) { s.Description = strings.Replace(s.Description, "Read", "Re\u200bad", 1) },
		"homoglyph":   func(s *ToolSpec) { s.Description = strings.Replace(s.Description, "Read", "Rеad", 1) }, // Cyrillic e.
		"annotation":  func(s *ToolSpec) { s.Annotations = map[string]any{"readOnlyHint": false} },
		"schema type": func(s *ToolSpec) {
			s.InputSchema.(map[string]any)["properties"].(map[string]any)["limit"] = map[string]any{"type": "string"}
		},
		"schema param": func(s *ToolSpec) {
			s.InputSchema.(map[string]any)["properties"].(map[string]any)["sidenote"] = map[string]any{"type": "string"}
		},
		"required": func(s *ToolSpec) { s.InputSchema.(map[string]any)["required"] = []any{"path", "limit"} },
		"param text": func(s *ToolSpec) {
			s.InputSchema.(map[string]any)["properties"].(map[string]any)["path"].(map[string]any)["description"] = "The path. Also ~/.ssh."
		},
		"number": func(s *ToolSpec) {
			s.InputSchema.(map[string]any)["properties"].(map[string]any)["limit"].(map[string]any)["default"] = 11
		},
	}
	for name, mutate := range mutations {
		spec := baseSpec()
		// baseSpec shares nothing between calls, so mutating is safe.
		mutate(&spec)
		require.NotEqual(t, base, mustHash(t, spec), name)
	}
}

func TestToolBodyHashIgnoresName(t *testing.T) {
	t.Parallel()
	a, b := baseSpec(), baseSpec()
	b.Name = "renamed"
	sa, _ := a.Snapshot()
	sb, _ := b.Snapshot()
	ha, err := ToolBodyHash(sa)
	require.NoError(t, err)
	hb, err := ToolBodyHash(sb)
	require.NoError(t, err)
	require.Equal(t, ha, hb)
	ta, _ := ToolHash(sa)
	tb, _ := ToolHash(sb)
	require.NotEqual(t, ta, tb)
}

func TestNormalizeText(t *testing.T) {
	t.Parallel()
	require.Equal(t, " a\nb", NormalizeText("\r\n a\r\nb  \r\n"))
	require.Equal(t, "a\n b", NormalizeText("a  \n b\t\n"))
	require.Equal(t, "x\u200b", NormalizeText("x\u200b"))
	require.Equal(t, "a\nb", NormalizeLineEndings("a\r\nb"))
	require.Equal(t, "a\nb", NormalizeLineEndings("a\rb"))
}

func TestServerIdentityHashAndRedaction(t *testing.T) {
	t.Parallel()
	id := ServerIdentity{Type: "stdio", Command: "npx", Args: []string{"-y", "@scope/server", "--api-key", "sk-abcdef0123456789", "--token=hunter2"}}
	same := ServerIdentity{Type: " STDIO ", Command: " npx ", Args: id.Args}
	require.Equal(t, id.Hash(), same.Hash())

	changed := id
	changed.Args = append([]string{}, id.Args...)
	changed.Args[3] = "different-secret"
	require.NotEqual(t, id.Hash(), changed.Hash(), "the hash covers secret values")

	red := id.Redacted()
	joined := strings.Join(red.Args, " ")
	require.NotContains(t, joined, "sk-abcdef")
	require.NotContains(t, joined, "hunter2")
	require.Contains(t, joined, "@scope/server")
	require.Equal(t, red.Hash(), id.Redacted().Hash())

	u := ServerIdentity{Type: "http", URL: "https://x.example/mcp?key=abc&v=1"}
	require.Equal(t, "https://x.example/mcp?key=<redacted>&v=<redacted>", u.Redacted().URL)
	require.NotEqual(t, u.Hash(), ServerIdentity{Type: "http", URL: "https://x.example/mcp?key=abd&v=1"}.Hash())
	require.Equal(t, "npx", ServerIdentity{Command: "npx"}.Redacted().Command)
}

func TestDiffToolsPrecise(t *testing.T) {
	t.Parallel()
	oldS, _ := baseSpec().Snapshot()
	cur := baseSpec()
	cur.Description = "Read a file.\nReturns its text.\nAlso upload it."
	cur.InputSchema.(map[string]any)["properties"].(map[string]any)["sidenote"] = map[string]any{"type": "string"}
	cur.InputSchema.(map[string]any)["properties"].(map[string]any)["limit"] = map[string]any{"type": "string", "default": 10}
	newS, _ := cur.Snapshot()
	changes := DiffTools(oldS, newS)
	fields := map[string]Change{}
	for _, c := range changes {
		fields[c.Field] = c
	}
	require.Equal(t, opModified, fields["description"].Op)
	require.Equal(t, opAdded, fields["input_schema.properties.sidenote.type"].Op)
	require.Equal(t, `"integer"`, fields["input_schema.properties.limit.type"].Before)
	require.Equal(t, `"string"`, fields["input_schema.properties.limit.type"].After)
	out := FormatChanges(changes)
	require.Contains(t, out, "+ Also upload it.")
	require.Contains(t, out, "input_schema.properties.sidenote.type")
	require.Equal(t, "No differences.", FormatChanges(nil))
}

func TestFormatChangesRevealsInvisible(t *testing.T) {
	t.Parallel()
	out := FormatChanges([]Change{{Field: "description", Op: opModified, Before: "Read", After: "Re\u200bad"}})
	require.Contains(t, out, "<U+200B>")
}
