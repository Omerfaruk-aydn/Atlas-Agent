package supplychain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func goodPin() ServerPin {
	snap, _ := baseSpec().Snapshot()
	h, _ := ToolHash(snap)
	b, _ := ToolBodyHash(snap)
	return ServerPin{
		Identity: testIdentity.Redacted(), IdentityHash: testIdentity.Hash(),
		Tools: map[string]ToolPin{"read_file": {Hash: h, BodyHash: b, Snapshot: snap}},
	}
}

func TestStoreRoundTripAndLayout(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	s := ProjectStore(work)
	require.Equal(t, filepath.Join(work, ".atlas", "supply-chain", "pins.json"), s.Path())
	l, err := s.Load()
	require.NoError(t, err)
	require.True(t, l.Empty(), "a missing file is an empty ledger")

	require.NoError(t, s.Update(func(l *Ledger) error {
		l.Servers["fs"] = goodPin()
		l.addAck("mcp:fs/read_file", []string{"b", "a", "a"})
		return nil
	}))
	data, err := os.ReadFile(s.Path())
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(data), "\n"))
	var raw map[string]any
	require.NoError(t, json.Unmarshal(data, &raw))
	require.EqualValues(t, LedgerVersion, raw["version"])

	l, err = s.Load()
	require.NoError(t, err)
	require.Equal(t, goodPin().IdentityHash, l.Servers["fs"].IdentityHash)
	require.Equal(t, []string{"a", "b"}, l.Acks["mcp:fs/read_file"])
	entries, err := os.ReadDir(filepath.Dir(s.Path()))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no temporary files are left behind")
}

func TestStoreUpdateErrorWritesNothing(t *testing.T) {
	t.Parallel()
	s := ProjectStore(t.TempDir())
	require.NoError(t, s.Update(func(l *Ledger) error { l.Servers["a"] = goodPin(); return nil }))
	before, err := os.ReadFile(s.Path())
	require.NoError(t, err)
	err = s.Update(func(l *Ledger) error {
		l.Servers["b"] = goodPin()
		return os.ErrInvalid
	})
	require.ErrorIs(t, err, os.ErrInvalid)
	after, err := os.ReadFile(s.Path())
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}

func TestStoreConcurrentUpdatesLoseNothing(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	var wg sync.WaitGroup
	// Two stores on the same file model two Atlas processes.
	stores := []*Store{ProjectStore(work), ProjectStore(work)}
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := "srv" + string(rune('a'+i))
			require.NoError(t, stores[i%2].Update(func(l *Ledger) error {
				l.Servers[name] = goodPin()
				return nil
			}))
		}()
	}
	wg.Wait()
	l, err := stores[0].Load()
	require.NoError(t, err)
	// The lock file serialises writers across the two stores, so every
	// update survives.
	require.Len(t, l.Servers, 16)
	require.NoError(t, l.validate())
	entries, err := os.ReadDir(filepath.Dir(stores[0].Path()))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no lock or temporary file is left behind")
}

func TestLedgerRejectsMalformedAndHostileFiles(t *testing.T) {
	t.Parallel()
	good := goodPin()
	h := good.IdentityHash
	cases := map[string]string{
		"not json":         `{`,
		"future version":   `{"version":99}`,
		"unknown field":    `{"version":1,"servers":{},"evil":true}`,
		"bad hash":         `{"version":1,"servers":{"s":{"identity":{"type":"stdio"},"identity_hash":"nope","tools":{}}}}`,
		"empty server":     `{"version":1,"servers":{"":{"identity":{"type":"stdio"},"identity_hash":"` + h + `","tools":{}}}}`,
		"traversal":        `{"version":1,"skills":{"s":{"hash":"` + h + `","files":{"../../etc/passwd":{"hash":"` + h + `","size":1}}}}}`,
		"absolute":         `{"version":1,"skills":{"s":{"hash":"` + h + `","files":{"/etc/passwd":{"hash":"` + h + `","size":1}}}}}`,
		"drive":            `{"version":1,"modes":{"s":{"hash":"` + h + `","files":{"C:/x":{"hash":"` + h + `","size":1}}}}}`,
		"backslash":        `{"version":1,"modes":{"s":{"hash":"` + h + `","files":{"a\\b":{"hash":"` + h + `","size":1}}}}}`,
		"empty tool name":  `{"version":1,"servers":{"s":{"identity":{"type":"stdio"},"identity_hash":"` + h + `","tools":{"":{"hash":"` + h + `","body_hash":"` + h + `","snapshot":{"name":""}}}}}}`,
		"short body hash":  `{"version":1,"servers":{"s":{"identity":{"type":"stdio"},"identity_hash":"` + h + `","tools":{"t":{"hash":"` + h + `","body_hash":"sha256:abc","snapshot":{"name":"t"}}}}}}`,
		"trailing garbage": `{"version":1} {"version":1}`,
	}
	for name, content := range cases {
		s := ProjectStore(t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Dir(s.Path()), 0o755))
		require.NoError(t, os.WriteFile(s.Path(), []byte(content), 0o644))
		_, err := s.Load()
		if name == "trailing garbage" {
			// json.Decoder reads the first value only; make sure that is
			// still a valid, harmless ledger.
			require.NoError(t, err)
			continue
		}
		require.Error(t, err, name)
		require.Error(t, s.Update(func(*Ledger) error { return nil }), name+": update must not repair silently")
	}
}

func TestSafeRelPath(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"SKILL.md", "scripts/setup.sh", "a/b/c.txt", ".hidden", "a b/c"} {
		require.True(t, SafeRelPath(ok), ok)
	}
	for _, bad := range []string{"", "/abs", "../x", "a/../b", "a//b", "./a", "a/.", "a\\b", "C:/x", "a/b/", "x\x00y", "a\nb", "a/./b", strings.Repeat("a/", 600)} {
		require.False(t, SafeRelPath(bad), bad)
	}
}

func TestStorePathMustStayInsideRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()

	s := NewStore(filepath.Join(root, "..", "elsewhere", "pins.json"), root)
	require.Error(t, s.Update(func(*Ledger) error { return nil }))
	_, err := s.Load()
	require.Error(t, err)

	// A symlinked .atlas directory pointing out of the project is refused.
	link := filepath.Join(root, ".atlas")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	p := ProjectStore(root)
	require.Error(t, p.Update(func(l *Ledger) error { l.Servers["x"] = goodPin(); return nil }))
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, entries, "nothing is written through the link")
}

func TestStoreRefusesNonRegularLedger(t *testing.T) {
	t.Parallel()
	s := ProjectStore(t.TempDir())
	require.NoError(t, os.MkdirAll(s.Path(), 0o755)) // The ledger path is a directory.
	_, err := s.Load()
	require.Error(t, err)
}

func TestParseScope(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]Scope{"": ScopeProject, "project": ScopeProject, " USER ": ScopeUser, "global": ScopeUser} {
		got, err := ParseScope(in)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	_, err := ParseScope("team")
	require.Error(t, err)
}

func TestLedgerNeverStoresSecrets(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id := ServerIdentity{Type: "stdio", Command: "srv", Args: []string{"--api-key", "sk-live-0123456789abcdef", "--token=topsecret"}}
	h.shield.CheckServer("s", id, fsTools())
	data, err := os.ReadFile(h.project.Path())
	require.NoError(t, err)
	require.NotContains(t, string(data), "sk-live")
	require.NotContains(t, string(data), "topsecret")
	require.Contains(t, string(data), "<redacted>")
}

func TestStaleLockFileIsBroken(t *testing.T) {
	t.Parallel()
	s := ProjectStore(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Dir(s.Path()), 0o755))
	lock := s.Path() + ".lock"
	require.NoError(t, os.WriteFile(lock, []byte("999999\n"), 0o600))
	old := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(lock, old, old))
	require.NoError(t, s.Update(func(l *Ledger) error { l.Servers["a"] = goodPin(); return nil }))
	_, err := os.Stat(lock)
	require.ErrorIs(t, err, os.ErrNotExist)
}
