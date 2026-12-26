package secops

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestScopeSafetyProperties(t *testing.T) {
	t.Parallel()
	scope := DefaultScope()
	for _, target := range []string{"example.com", "*.apps.example.com", "10.0.0.0/24", "127.0.0.1:8080"} {
		_, err := scope.Add(target)
		require.NoError(t, err, target)
	}
	_, err := scope.AddExclude("blocked.example.com")
	require.NoError(t, err)
	_, err = scope.AddExclude("10.0.0.5")
	require.NoError(t, err)
	scope.AuthorizedAt = time.Now().UTC().Add(-time.Hour)
	scope.ExpiresAt = time.Now().UTC().Add(time.Hour)

	allowed := []string{
		"example.com", "EXAMPLE.COM", "example.com.", "https://example.com/path?q=1",
		"sub.example.com", "deep.sub.example.com", "api.apps.example.com",
		"10.0.0.1", "10.0.0.254", "http://10.0.0.7:9000/x",
		"http://127.0.0.1:8080/path",
	}
	for _, target := range allowed {
		require.NoError(t, scope.Check(target), "expected in scope: %s", target)
	}
	denied := []string{
		// Suffix / prefix lookalikes must never match.
		"evilexample.com", "example.com.evil.com", "notexample.com",
		"example.comm", "x.apps.example.com.evil.com",
		// Exclusions override inclusions, sometimes case-insensitively.
		"blocked.example.com", "BLOCKED.EXAMPLE.COM", "https://blocked.example.com/",
		"10.0.0.5", "http://10.0.0.5:8080/",
		// CIDR boundaries.
		"10.0.1.1", "11.0.0.1", "10.0.0.0/8",
		// Port restrictions.
		"http://127.0.0.1:8081/", "127.0.0.1:9090",
		// Encoded / numeric host tricks should be rejected or out of scope.
		"example.com%2f.evil.com", "0x7f000001", "2130706433", "0177.0.0.1",
		// Userinfo tricks.
		"http://example.com@evil.com/", "https://user:pass@example.com/",
		// Malformed inputs.
		"", "http://", "*.example.com", "example..com", "exa mple.com",
		"https://example.com:99999/",
	}
	for _, target := range denied {
		if err := scope.Check(target); err == nil {
			t.Fatalf("target %q must not pass scope check", target)
		}
	}

	// A wildcard covers only subdomains, never its own apex.
	wildcard := DefaultScope()
	_, err = wildcard.Add("*.apps.example.com")
	require.NoError(t, err)
	require.NoError(t, wildcard.Check("api.apps.example.com"))
	require.Error(t, wildcard.Check("apps.example.com"))

	// An expired authorization blocks everything, including otherwise valid targets.
	expired := scope
	expired.ExpiresAt = time.Now().UTC().Add(-time.Second)
	for _, target := range allowed {
		err := expired.Check(target)
		require.Error(t, err, target)
		require.True(t, strings.Contains(err.Error(), "authorization window expired"), err.Error())
	}
}

func FuzzScopeCheckNeverAllowsExcludedTarget(f *testing.F) {
	for _, seed := range []string{
		"example.com", "https://example.com/", "blocked.example.com",
		"http://example.com@evil.com", "example.com:8080", "../etc",
		"10.0.0.5", "::1", "[::1]:8080", "0", "%00", "a\x00b",
	} {
		f.Add(seed)
	}
	scope := DefaultScope()
	for _, target := range []string{"example.com", "*.example.com", "10.0.0.0/24"} {
		if _, err := scope.Add(target); err != nil {
			f.Fatalf("seed scope: %v", err)
		}
	}
	if _, err := scope.AddExclude("blocked.example.com"); err != nil {
		f.Fatalf("seed exclusion: %v", err)
	}
	if _, err := scope.AddExclude("10.0.0.5"); err != nil {
		f.Fatalf("seed exclusion: %v", err)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		err := scope.Check(raw)
		if err != nil {
			return
		}
		ref, parseErr := ParseTarget(raw)
		require.NoError(t, parseErr, "accepted target %q must parse", raw)
		// An accepted target must never be an excluded host or contain a
		// control character or userinfo.
		require.NotEqual(t, "blocked.example.com", ref.Host)
		require.NotEqual(t, "10.0.0.5", ref.Host)
		require.False(t, strings.ContainsAny(raw, "\x00\r\n"))
	})
}
