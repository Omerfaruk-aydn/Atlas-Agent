package subagents

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsAutoSessionMode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		configured string
		want       bool
	}{
		{name: "empty defaults to auto", configured: "", want: true},
		{name: "whitespace defaults to auto", configured: "   ", want: true},
		{name: "explicit auto", configured: "auto", want: true},
		{name: "mixed case auto with spaces", configured: "  AuTo  ", want: true},
		{name: "explicit review mode", configured: "review", want: false},
		{name: "explicit orchestrator mode", configured: "orchestrator", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, IsAutoSessionMode(tc.configured))
		})
	}
}

func TestAutoRouteSelectionAndGuardrails(t *testing.T) {
	t.Parallel()

	catalog := append(Builtin(), &Subagent{
		Name:        "graphql-schema",
		Description: "Designs GraphQL schemas, resolvers, and federation subgraphs.",
	})

	cases := []struct {
		name      string
		prompt    string
		available []string
		wantOK    bool
		wantMode  string
	}{
		{
			name:     "strong debug signal",
			prompt:   "Please debug this crash in the session loader",
			wantOK:   true,
			wantMode: "debug",
		},
		{
			name:     "strong frontend signal in Turkish",
			prompt:   "Yeni arayüz bileşenini responsive olarak geliştir",
			wantOK:   true,
			wantMode: "frontend",
		},
		{
			name:     "Turkish ASCII accessibility audit of HTML form",
			prompt:   "bir HTML formu icin erisilebilirlik denetimi yap",
			wantOK:   true,
			wantMode: "frontend",
		},
		{
			name:     "Turkish diacritic accessibility review of HTML form",
			prompt:   "Bu HTML formunun erişilebilirliğini incele",
			wantOK:   true,
			wantMode: "frontend",
		},
		{
			name:     "English accessibility and a11y audit",
			prompt:   "Run an a11y accessibility audit on the checkout HTML form",
			wantOK:   true,
			wantMode: "frontend",
		},
		{
			name:     "Turkish ASCII UI prompt",
			prompt:   "Arayuzu daha okunabilir hale getir",
			wantOK:   true,
			wantMode: "frontend",
		},
		{
			name:   "weak continuation in Turkish selects no mode",
			prompt: "tamam, devam",
			wantOK: false,
		},
		{
			name:   "weak acknowledgement selects no mode",
			prompt: "evet",
			wantOK: false,
		},
		{
			name:     "strong security signal",
			prompt:   "Audit this authentication flow for security vulnerability issues",
			wantOK:   true,
			wantMode: "security",
		},
		{
			name:     "custom mode with sufficient keyword overlap",
			prompt:   "Update the GraphQL federation resolvers for billing",
			wantOK:   true,
			wantMode: "graphql-schema",
		},
		{
			name:   "low confidence generic prompt selects no mode",
			prompt: "hello, can you help me with a quick question?",
			wantOK: false,
		},
		{
			name:   "single coincidental keyword does not select custom mode",
			prompt: "list the subgraphs",
			wantOK: false,
		},
		{
			name:   "empty prompt selects no mode",
			prompt: "   ",
			wantOK: false,
		},
		{
			name:   "orchestrator is never auto-selected even when prompt matches its description",
			prompt: "orchestrator parallel workers team board",
			wantOK: false,
		},
		{
			name:      "incompatible available tools skips specialist",
			prompt:    "Please debug this crash in the session loader",
			available: []string{"ls"},
			wantOK:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := AutoRoute(catalog, tc.prompt, tc.available)
			require.Equal(t, tc.wantOK, ok)
			if tc.wantOK {
				require.Equal(t, tc.wantMode, got.Name)
				require.NotEqual(t, OrchestratorMode, got.Name)
				require.Positive(t, got.Score)
			}
		})
	}
}
