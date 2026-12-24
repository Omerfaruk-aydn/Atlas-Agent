package secops

import (
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseTargetAndScopeMatching(t *testing.T) {
	t.Parallel()

	scope := DefaultScope()
	added, err := scope.Add("https://App.Example.com/login?next=/")
	require.NoError(t, err)
	require.True(t, added)
	require.Equal(t, []string{"app.example.com"}, scope.Targets)

	// A domain rule covers its subdomains and any path on the host.
	added, err = scope.Add("example.com")
	require.NoError(t, err)
	require.True(t, added)
	require.NoError(t, scope.Check("https://api.example.com/v1/users"))
	require.NoError(t, scope.Check("example.com"))
	require.ErrorIs(t, scope.Check("example.org"), ErrOutOfScope)
	require.ErrorIs(t, scope.Check("notexample.com"), ErrOutOfScope)
}

func TestScopePortWildcardIPAndCIDR(t *testing.T) {
	t.Parallel()

	scope := DefaultScope()
	for _, target := range []string{"*.example.com", "127.0.0.1:8080", "10.10.0.0/16", "127.0.0.1"} {
		_, err := scope.Add(target)
		require.NoError(t, err, target)
	}
	require.NoError(t, scope.Check("https://sub.example.com"))
	require.ErrorIs(t, scope.Check("example.com"), ErrOutOfScope, "wildcard must not cover the apex")
	require.NoError(t, scope.Check("http://127.0.0.1:8080/path"))
	require.NoError(t, scope.Check("http://127.0.0.1:9999"))
	require.NoError(t, scope.Check("10.10.2.3"))
	require.ErrorIs(t, scope.Check("10.11.2.3"), ErrOutOfScope)
	// The wildcard rule was canonicalized as written.
	require.Contains(t, scope.Targets, "*.example.com")
}

func TestScopeCanonicalizationAndDedup(t *testing.T) {
	t.Parallel()

	scope := DefaultScope()
	added, err := scope.Add("example.com:443")
	require.NoError(t, err)
	require.True(t, added)
	added, err = scope.Add("EXAMPLE.com:443")
	require.NoError(t, err)
	require.False(t, added)
	require.Len(t, scope.Targets, 1)

	// An explicit port restricts matching.
	require.NoError(t, scope.Check("https://example.com"))
	require.ErrorIs(t, scope.Check("http://example.com:80"), ErrOutOfScope)

	removed, err := scope.Remove("example.com:443")
	require.NoError(t, err)
	require.True(t, removed)
	require.Empty(t, scope.Targets)
	require.ErrorIs(t, scope.Check("example.com"), ErrScopeEmpty)
}

func TestScopeRejectsInvalidTargets(t *testing.T) {
	t.Parallel()
	scope := DefaultScope()
	for _, bad := range []string{"", "http:// user@example.com", "https://user:pass@example.com", "*", "exa mple.com", "ftp://example.com", "http://example.com\n", "999.1.1.1"} {
		_, err := scope.Add(bad)
		require.Error(t, err, bad)
	}
	require.False(t, scope.AllowActive)
	require.Error(t, scope.CanRun(true))
	require.NoError(t, scope.CanRun(false))
}

func TestParseScopeIPv6(t *testing.T) {
	t.Parallel()
	canonical, err := ParseScopeTarget("[::1]:8080")
	require.NoError(t, err)
	require.Equal(t, "[::1]:8080", canonical)
	scope := DefaultScope()
	_, err = scope.Add(canonical)
	require.NoError(t, err)
	require.NoError(t, scope.Check("http://[::1]:8080/x"))
	require.True(t, net.ParseIP("::1") != nil)
	require.False(t, errors.Is(nil, ErrOutOfScope))
}

func TestScopePersistenceStore(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	scope, err := store.LoadScope()
	require.NoError(t, err)
	require.Empty(t, scope.Targets)
	require.Equal(t, DefaultTimeoutSeconds, scope.TimeoutSeconds)

	scope.AllowActive = true
	scope.RateLimit = 25
	_, err = scope.Add("https://example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	loaded, err := store.LoadScope()
	require.NoError(t, err)
	require.Equal(t, []string{"example.com"}, loaded.Targets)
	require.True(t, loaded.AllowActive)
	require.Equal(t, 25, loaded.RateLimit)
}
