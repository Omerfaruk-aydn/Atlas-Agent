package proto_test

import (
	"encoding/json"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func TestConfigProviderKeyRequestStringRoundTrip(t *testing.T) {
	t.Parallel()

	apiKey, err := json.Marshal("sk-test-123")
	require.NoError(t, err)

	src := proto.ConfigProviderKeyRequest{
		Scope:      config.ScopeGlobal,
		ProviderID: "openai",
		Kind:       proto.APIKeyKindString,
		APIKey:     apiKey,
	}
	b, err := json.Marshal(src)
	require.NoError(t, err)

	var got proto.ConfigProviderKeyRequest
	require.NoError(t, json.Unmarshal(b, &got))
	require.Equal(t, proto.APIKeyKindString, got.Kind)

	decoded, err := got.DecodeAPIKey()
	require.NoError(t, err)
	s, ok := decoded.(string)
	require.True(t, ok, "expected string, got %T", decoded)
	require.Equal(t, "sk-test-123", s)
}

func TestConfigProviderKeyRequestOAuthRoundTrip(t *testing.T) {
	t.Parallel()

	tok := &oauth.Token{
		AccessToken:  "access",
		RefreshToken: "refresh",
		ExpiresIn:    60,
		ExpiresAt:    1234567890,
	}
	apiKey, err := json.Marshal(tok)
	require.NoError(t, err)

	src := proto.ConfigProviderKeyRequest{
		Scope:      config.ScopeGlobal,
		ProviderID: "hyper",
		Kind:       proto.APIKeyKindOAuth,
		APIKey:     apiKey,
	}
	b, err := json.Marshal(src)
	require.NoError(t, err)

	var got proto.ConfigProviderKeyRequest
	require.NoError(t, json.Unmarshal(b, &got))
	require.Equal(t, proto.APIKeyKindOAuth, got.Kind)

	decoded, err := got.DecodeAPIKey()
	require.NoError(t, err)
	gotTok, ok := decoded.(*oauth.Token)
	require.True(t, ok, "expected *oauth.Token, got %T", decoded)
	require.Equal(t, tok, gotTok)
}

func TestConfigProviderKeyRequestUnknownKind(t *testing.T) {
	t.Parallel()

	req := proto.ConfigProviderKeyRequest{
		Kind:   proto.APIKeyKind("bogus"),
		APIKey: json.RawMessage(`"x"`),
	}
	_, err := req.DecodeAPIKey()
	require.Error(t, err)
	require.Contains(t, err.Error(), "bogus")
}

func TestConfigProviderKeyRequestMalformedPayload(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		kind proto.APIKeyKind
		raw  string
	}{
		{"string kind with object payload", proto.APIKeyKindString, `{"foo":"bar"}`},
		{"oauth kind with string payload", proto.APIKeyKindOAuth, `"not-a-token"`},
		{"oauth kind with invalid json", proto.APIKeyKindOAuth, `{`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := proto.ConfigProviderKeyRequest{
				Kind:   tc.kind,
				APIKey: json.RawMessage(tc.raw),
			}
			_, err := req.DecodeAPIKey()
			require.Error(t, err)
		})
	}
}

func TestSwarmStatusJSONShape(t *testing.T) {
	t.Parallel()

	empty := proto.EmptySwarmStatus()
	rawEmpty, err := json.Marshal(empty)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"active": false,
		"members": [],
		"workers": [],
		"messages": [],
		"alerts": []
	}`, string(rawEmpty))

	full := proto.SwarmStatus{
		Active:    true,
		Task:      "Build feature X",
		StartedAt: "2026-12-02T10:00:00Z",
		Members: []proto.SwarmMember{
			{
				Name:     "lead",
				State:    "working",
				Since:    "2026-12-02T10:00:00Z",
				LastPost: "2026-12-02T10:01:00Z",
			},
			{
				Name:  "worker-1",
				State: "waiting",
				Since: "2026-12-02T10:00:30Z",
			},
		},
		Workers: []proto.SwarmWorker{
			{
				ID:        "agent-12345678",
				Label:     "backend: add handler",
				State:     "running",
				StartedAt: "2026-12-02T10:00:10Z",
			},
		},
		Messages: []proto.SwarmMessage{
			{
				Seq:  1,
				Name: "worker-1",
				Text: "@lead done",
				Time: "2026-12-02T10:01:00Z",
				To:   []string{"lead"},
			},
		},
		Alerts: []string{"@worker-1 is waiting."},
	}
	rawFull, err := json.Marshal(full)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"active": true,
		"task": "Build feature X",
		"started_at": "2026-12-02T10:00:00Z",
		"members": [
			{"name":"lead","state":"working","since":"2026-12-02T10:00:00Z","last_post":"2026-12-02T10:01:00Z"},
			{"name":"worker-1","state":"waiting","since":"2026-12-02T10:00:30Z"}
		],
		"workers": [
			{"id":"agent-12345678","label":"backend: add handler","state":"running","started_at":"2026-12-02T10:00:10Z"}
		],
		"messages": [
			{"seq":1,"name":"worker-1","text":"@lead done","time":"2026-12-02T10:01:00Z","to":["lead"]}
		],
		"alerts": ["@worker-1 is waiting."]
	}`, string(rawFull))

	reqRaw, err := json.Marshal(proto.AgentSwarmRequest{Task: "ship it"})
	require.NoError(t, err)
	require.JSONEq(t, `{"task":"ship it"}`, string(reqRaw))
}
