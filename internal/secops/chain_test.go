package secops

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuildChainGraphChainsCorrelationsAndBlastRadius(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	now := time.Now().UTC()

	appFinding := Finding{
		ID: "F1", Title: "Reflected XSS in search", Severity: SeverityHigh, Status: StatusUnconfirmed,
		Tool: "templates", Template: "template:xss", Target: "https://app.example/search",
		MatchedAt: "https://app.example/search?q=x", CWE: []string{"CWE-79"}, EvidenceIDs: []string{"E-1"},
	}
	ssrfFinding := Finding{
		ID: "F2", Title: "SSRF in fetch endpoint", Severity: SeverityMedium, Status: StatusUnconfirmed,
		Tool: "templates", Template: "template:ssrf", Target: "https://app.example/fetch",
		MatchedAt: "https://app.example/fetch?url=x", CWE: []string{"CWE-918"}, EvidenceIDs: []string{"E-2", "E-3"},
	}
	apiFinding := Finding{
		ID: "F1", Title: "Stored XSS in comments", Severity: SeverityHigh, Status: StatusUnconfirmed,
		Tool: "templates", Template: "template:xss", Target: "https://api.example/comments",
		MatchedAt: "https://api.example/comments", CWE: []string{"CWE-79"},
	}
	infoFinding := Finding{
		ID: "F9", Title: "Server header disclosed", Severity: SeverityLow, Status: StatusUnconfirmed,
		Tool: "web", Target: "https://app.example", MatchedAt: "https://app.example", CWE: []string{"CWE-200"},
	}
	appRun := Run{
		ID: "run-app", Adapter: "templates", Target: "https://app.example", Status: RunCompleted,
		StartedAt: now, Findings: []Finding{appFinding, ssrfFinding, infoFinding},
	}
	apiRun := Run{
		ID: "run-api", Adapter: "templates", Target: "https://api.example", Status: RunCompleted,
		StartedAt: now, Findings: []Finding{apiFinding},
	}
	require.NoError(t, store.SaveRun(appRun))
	require.NoError(t, store.SaveRun(apiRun))

	confirm := func(run Run, finding Finding, severity Severity) string {
		key := FindingKey(run.Target, finding)
		require.NoError(t, store.SaveTriageRecord(TriageRecord{
			Key: key, RunID: run.ID, FindingID: finding.ID, Target: run.Target, Title: finding.Title,
			Status: TriageConfirmed, Severity: severity, CWE: finding.CWE,
			Validations: []Validation{{ID: "V1", Kind: "request", Status: ValidationConfirmed, EvidenceID: "E-val-" + finding.ID}},
		}))
		return key
	}
	appKey := confirm(appRun, appFinding, SeverityHigh)
	ssrfKey := confirm(appRun, ssrfFinding, SeverityMedium)
	apiKey := confirm(apiRun, apiFinding, SeverityHigh)

	// Graph with an asset relation so blast radius can traverse.
	appAssetID := assetID("host", "app.example")
	ipAssetID := assetID("ip", "10.0.0.5")
	graph := Graph{
		Version: graphVersion,
		Assets: []Asset{
			{ID: appAssetID, Kind: "host", Value: "app.example", Findings: 3, BySeverity: map[string]int{"high": 1, "medium": 1, "low": 1}},
			{ID: ipAssetID, Kind: "ip", Value: "10.0.0.5"},
		},
		Edges: []GraphEdge{{ID: "E-rel", From: appAssetID, To: ipAssetID, Kind: "resolves_to"}},
	}
	require.NoError(t, store.saveGraphLocked(graph))

	chainGraph, err := store.BuildChainGraph()
	require.NoError(t, err)
	require.Equal(t, 4, chainGraph.Stats.Findings)
	require.Equal(t, 3, chainGraph.Stats.Confirmed)
	require.Len(t, chainGraph.Chains, 3, "only confirmed or fixed findings become attack chains")
	require.Equal(t, 3, chainGraph.Stats.Chains)

	var sawXSS, sawSSRF bool
	for _, chain := range chainGraph.Chains {
		require.Equal(t, "confirmed", chain.Confidence)
		require.Len(t, chain.Steps, 4)
		require.NotEmpty(t, chain.Nodes)
		require.NotEmpty(t, chain.Evidence)
		require.Len(t, chain.FindingKeys, 1)
		switch chain.FindingKeys[0] {
		case appKey:
			sawXSS = true
			require.Equal(t, string(SeverityHigh), chain.Severity)
			require.Contains(t, chain.CWEs, "CWE-79")
			require.Contains(t, chain.Impact, "Client-side script execution")
		case ssrfKey:
			sawSSRF = true
			require.Equal(t, string(SeverityMedium), chain.Severity)
			require.Contains(t, chain.Impact, "internal or metadata services")
		}
	}
	require.True(t, sawXSS)
	require.True(t, sawSSRF)

	// The unconfirmed info finding stays a node with no chain.
	unconfirmed := false
	for _, node := range chainGraph.Nodes {
		if node.Kind == ChainNodeFinding && node.Target == "https://app.example" && node.FindingKey != appKey && node.FindingKey != ssrfKey {
			require.Equal(t, string(TriageUnconfirmed), node.Status)
			unconfirmed = true
		}
	}
	require.True(t, unconfirmed, "unconfirmed observations remain graph nodes")

	// Correlations: two confirmed findings on app.example and two CWE-79
	// findings sharing the same impact.
	var assetCorrelation, impactCorrelation *ChainCorrelation
	for i := range chainGraph.Correlations {
		switch chainGraph.Correlations[i].Kind {
		case "asset":
			assetCorrelation = &chainGraph.Correlations[i]
		case "impact":
			impactCorrelation = &chainGraph.Correlations[i]
		}
	}
	require.NotNil(t, assetCorrelation)
	require.Len(t, assetCorrelation.FindingKeys, 2)
	require.Equal(t, string(SeverityHigh), assetCorrelation.MaxSeverity)
	require.NotNil(t, impactCorrelation)
	require.Contains(t, impactCorrelation.Summary, "same impact")

	// Blast radius for app.example sees the linked IP and its two chains.
	require.NotEmpty(t, chainGraph.BlastRadius)
	top := chainGraph.BlastRadius[0]
	require.Equal(t, appAssetID, top.AssetID)
	require.Equal(t, 2, top.ConfirmedFindings)
	require.Equal(t, 1, top.ReachableAssets)
	require.Equal(t, string(SeverityHigh), top.MaxSeverity)
	require.NotEmpty(t, top.Impacts)

	markdown := RenderChainGraphMarkdown(chainGraph)
	require.Contains(t, markdown, "# Attack-chain graph")
	require.Contains(t, markdown, "Reflected XSS in search")
	require.Contains(t, markdown, "## Correlations")
	require.Contains(t, markdown, "## Blast radius")
	require.LessOrEqual(t, len(chainGraph.Chains), maxChains)

	// The API finding is confirmed too; its chain is the third one.
	foundAPI := false
	for _, chain := range chainGraph.Chains {
		if len(chain.FindingKeys) > 0 && chain.FindingKeys[0] == apiKey {
			foundAPI = true
		}
	}
	require.True(t, foundAPI)
}
