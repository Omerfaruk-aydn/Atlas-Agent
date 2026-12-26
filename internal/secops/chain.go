package secops

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	chainVersion = 1
	maxChainRuns = 100
	maxChains    = 500
)

// ChainNodeKind values.
const (
	ChainNodeAsset    = "asset"
	ChainNodeFinding  = "finding"
	ChainNodeWeakness = "weakness"
	ChainNodeImpact   = "impact"
)

// ChainNode is one node of the finding/asset/weakness/impact graph.
type ChainNode struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Label         string `json:"label"`
	Severity      string `json:"severity,omitempty"`
	Status        string `json:"status,omitempty"`
	AssetKind     string `json:"asset_kind,omitempty"`
	Target        string `json:"target,omitempty"`
	FindingKey    string `json:"finding_key,omitempty"`
	CWE           string `json:"cwe,omitempty"`
	EvidenceCount int    `json:"evidence_count,omitempty"`
}

// ChainEdge connects two chain nodes.
type ChainEdge struct {
	ID    string `json:"id"`
	From  string `json:"from"`
	To    string `json:"to"`
	Kind  string `json:"kind"`
	Label string `json:"label,omitempty"`
}

// AttackChain is one evidence-backed path from an exposed asset through a
// weakness to a concrete impact, built only from confirmed or fixed
// findings. Unconfirmed observations stay nodes in the graph but never
// become chains.
type AttackChain struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Severity    string   `json:"severity"`
	Confidence  string   `json:"confidence"`
	Nodes       []string `json:"nodes"`
	Steps       []string `json:"steps,omitempty"`
	FindingKeys []string `json:"finding_keys"`
	Assets      []string `json:"assets"`
	CWEs        []string `json:"cwes,omitempty"`
	Impact      string   `json:"impact,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
	Score       float64  `json:"score"`
}

// ChainCorrelation groups confirmed findings that share an asset or impact
// so an operator can see where weaknesses combine.
type ChainCorrelation struct {
	Kind        string   `json:"kind"`
	Key         string   `json:"key"`
	Summary     string   `json:"summary"`
	FindingKeys []string `json:"finding_keys"`
	Assets      []string `json:"assets,omitempty"`
	Severities  []string `json:"severities,omitempty"`
	MaxSeverity string   `json:"max_severity"`
}

// AssetBlastRadius summarizes the reach of an asset through observed graph
// edges and its confirmed findings.
type AssetBlastRadius struct {
	AssetID           string   `json:"asset_id"`
	Value             string   `json:"value"`
	ReachableAssets   int      `json:"reachable_assets"`
	ConfirmedFindings int      `json:"confirmed_findings"`
	MaxSeverity       string   `json:"max_severity"`
	Impacts           []string `json:"impacts,omitempty"`
}

// ChainStats summarizes the chain graph.
type ChainStats struct {
	Findings   int            `json:"findings"`
	Confirmed  int            `json:"confirmed"`
	Assets     int            `json:"assets"`
	Chains     int            `json:"chains"`
	BySeverity map[string]int `json:"by_severity,omitempty"`
}

// ChainGraph is the derived attack-chain view of the workspace's persisted
// runs, triage records and asset graph.
type ChainGraph struct {
	Version      int                `json:"version"`
	GeneratedAt  time.Time          `json:"generated_at"`
	Nodes        []ChainNode        `json:"nodes"`
	Edges        []ChainEdge        `json:"edges"`
	Chains       []AttackChain      `json:"chains"`
	Correlations []ChainCorrelation `json:"correlations,omitempty"`
	BlastRadius  []AssetBlastRadius `json:"blast_radius,omitempty"`
	Stats        ChainStats         `json:"stats"`
}

// cweImpacts maps common weakness classes to a concise impact statement.
var cweImpacts = map[string]string{
	"CWE-89":   "Data tampering or disclosure through SQL injection",
	"CWE-943":  "Data tampering or disclosure through NoSQL injection",
	"CWE-79":   "Client-side script execution in a victim browser",
	"CWE-352":  "State-changing actions performed as a victim",
	"CWE-918":  "Requests sent to internal or metadata services",
	"CWE-22":   "Arbitrary file read or write outside the intended directory",
	"CWE-98":   "Arbitrary file inclusion or code execution",
	"CWE-78":   "Operating-system command execution",
	"CWE-611":  "Local file disclosure or internal service access",
	"CWE-502":  "Untrusted data deserialized into code execution",
	"CWE-639":  "Cross-tenant or cross-user data access",
	"CWE-862":  "Privileged actions reachable without authorization",
	"CWE-287":  "Authentication bypass or account takeover",
	"CWE-347":  "Forged or unsigned tokens accepted",
	"CWE-384":  "Session fixation or hijacking",
	"CWE-434":  "Unrestricted file upload leading to execution or hosting",
	"CWE-798":  "Stored credentials exposed to anyone with the artifact",
	"CWE-327":  "Broken cryptography exposes protected data",
	"CWE-307":  "Credential or OTP brute force and enumeration",
	"CWE-601":  "Users redirected to an attacker-controlled destination",
	"CWE-942":  "Cross-origin data theft through permissive CORS",
	"CWE-90":   "Directory or expression injection exposing data",
	"CWE-1321": "Prototype pollution influencing later logic or execution",
	"CWE-1336": "Server-side template injection leading to code execution",
	"CWE-444":  "Request smuggling desynchronizing proxy and server",
}

func impactForCWEs(cwes []string, severity Severity) string {
	for _, cwe := range cwes {
		if impact, ok := cweImpacts[strings.ToUpper(strings.TrimSpace(cwe))]; ok && impact != "" {
			return impact
		}
	}
	switch severity {
	case SeverityCritical, SeverityHigh:
		return "High-impact security failure on a reachable path"
	case SeverityMedium:
		return "Context-dependent security weakness"
	default:
		return "Low-impact or informational security weakness"
	}
}

type chainFinding struct {
	key          string
	runID        string
	finding      Finding
	target       string
	severity     Severity
	status       TriageStatus
	confirmed    bool
	cwes         []string
	evidenceRefs []string
}

func (s *Store) collectChainFindings() ([]chainFinding, error) {
	summaries, err := s.ListRuns(maxChainRuns)
	if err != nil {
		return nil, err
	}
	triage, err := s.LoadTriage()
	if err != nil {
		return nil, err
	}
	var out []chainFinding
	seen := map[string]bool{}
	for _, summary := range summaries {
		if summary.Findings == 0 {
			continue
		}
		run, loadErr := s.LoadRun(summary.ID)
		if loadErr != nil {
			return nil, loadErr
		}
		for _, finding := range run.Findings {
			key := FindingKey(run.Target, finding)
			if seen[key] {
				continue
			}
			seen[key] = true
			cf := chainFinding{
				key: key, runID: run.ID, finding: finding, target: run.Target,
				severity: finding.Severity, status: triageStatusFromFinding(finding.Status),
			}
			if record, ok := triage[key]; ok {
				if record.Severity.Valid() {
					cf.severity = record.Severity
				}
				if record.Status != "" {
					cf.status = record.Status
				}
				cf.cwes = append(cf.cwes, record.CWE...)
				for _, validation := range record.Validations {
					if validation.EvidenceID != "" {
						cf.evidenceRefs = append(cf.evidenceRefs, validation.EvidenceID+" ("+validation.Status+")")
					}
				}
			}
			cf.cwes = uniqueUpperStrings(append(cf.cwes, finding.CWE...))
			if len(cf.cwes) == 0 {
				cf.cwes = []string{"CWE-UNCLASSIFIED"}
			}
			cf.confirmed = cf.status == TriageConfirmed || cf.status == TriageFixed
			out = append(out, cf)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].severity.Rank() != out[j].severity.Rank() {
			return out[i].severity.Rank() > out[j].severity.Rank()
		}
		return out[i].key < out[j].key
	})
	return out, nil
}

func triageStatusFromFinding(status FindingStatus) TriageStatus {
	switch status {
	case StatusConfirmed:
		return TriageConfirmed
	case StatusRejected:
		return TriageRejected
	case StatusFixed:
		return TriageFixed
	default:
		return TriageUnconfirmed
	}
}

func uniqueUpperStrings(items []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.ToUpper(strings.TrimSpace(item))
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

// BuildChainGraph derives the attack-chain graph from persisted runs,
// triage records and the workspace asset graph. It is deterministic and
// never mutations engagement data.
func (s *Store) BuildChainGraph() (ChainGraph, error) {
	findings, err := s.collectChainFindings()
	if err != nil {
		return ChainGraph{}, err
	}
	assetGraph, err := s.LoadGraph()
	if err != nil {
		return ChainGraph{}, err
	}
	now := time.Now().UTC()
	out := ChainGraph{
		Version: chainVersion, GeneratedAt: now,
		Nodes: []ChainNode{}, Edges: []ChainEdge{}, Chains: []AttackChain{},
		Stats: ChainStats{Findings: len(findings), BySeverity: map[string]int{}},
	}

	nodes := map[string]*ChainNode{}
	edges := map[string]ChainEdge{}
	addNode := func(node ChainNode) {
		if existing, ok := nodes[node.ID]; ok {
			if len(node.Label) > len(existing.Label) && node.Kind == ChainNodeAsset {
				existing.Label = node.Label
			}
			if node.EvidenceCount > existing.EvidenceCount {
				existing.EvidenceCount = node.EvidenceCount
			}
			return
		}
		copyNode := node
		nodes[node.ID] = &copyNode
	}
	addEdge := func(edge ChainEdge) {
		if edge.From == "" || edge.To == "" || edge.From == edge.To {
			return
		}
		if edge.ID == "" {
			edge.ID = "E-" + ShortHash(edge.From+"|"+edge.To+"|"+edge.Kind, 10)
		}
		edges[edge.ID] = edge
	}

	assetByValue := map[string]Asset{}
	for _, asset := range assetGraph.Assets {
		assetByValue[strings.ToLower(strings.TrimSpace(asset.Value))] = asset
		addNode(ChainNode{
			ID: asset.ID, Kind: ChainNodeAsset, Label: asset.Value,
			Severity: maxAssetSeverity(asset), AssetKind: asset.Kind,
			EvidenceCount: asset.Findings,
		})
	}
	for _, edge := range assetGraph.Edges {
		if _, ok := nodes[edge.From]; !ok {
			continue
		}
		if _, ok := nodes[edge.To]; !ok {
			continue
		}
		addEdge(ChainEdge{ID: edge.ID, From: edge.From, To: edge.To, Kind: "asset_relation", Label: edge.Kind})
	}

	chainForFinding := func(cf chainFinding) AttackChain {
		assetID := resolveChainAsset(cf, assetByValue, addNode)
		findingNodeID := cf.key
		addNode(ChainNode{
			ID: findingNodeID, Kind: ChainNodeFinding, Label: cf.finding.Title,
			Severity: string(cf.severity), Status: string(cf.status), Target: cf.target,
			FindingKey: cf.key, EvidenceCount: len(cf.finding.EvidenceIDs) + len(cf.evidenceRefs),
		})
		addEdge(ChainEdge{From: assetID, To: findingNodeID, Kind: "observed_on", Label: cf.target})

		weaknessIDs := make([]string, 0, len(cf.cwes))
		for _, cwe := range cf.cwes {
			weaknessID := "W-" + cwe
			addNode(ChainNode{ID: weaknessID, Kind: ChainNodeWeakness, Label: cwe, CWE: cwe})
			addEdge(ChainEdge{From: findingNodeID, To: weaknessID, Kind: "has_weakness"})
			weaknessIDs = append(weaknessIDs, weaknessID)
		}
		impact := impactForCWEs(cf.cwes, cf.severity)
		impactID := "I-" + ShortHash(impact, 8)
		addNode(ChainNode{ID: impactID, Kind: ChainNodeImpact, Label: impact, Severity: string(cf.severity)})
		if len(weaknessIDs) > 0 {
			addEdge(ChainEdge{From: weaknessIDs[0], To: impactID, Kind: "leads_to"})
		}
		steps := []string{
			fmt.Sprintf("Exposure: %s on %s", labelForAsset(nodes[assetID]), cf.target),
			fmt.Sprintf("Finding [%s] %s (%s)", cf.severity, cf.finding.Title, cf.key),
			fmt.Sprintf("Weakness: %s", strings.Join(cf.cwes, ", ")),
			fmt.Sprintf("Impact: %s", impact),
		}
		chainNodes := []string{assetID, findingNodeID}
		chainNodes = append(chainNodes, weaknessIDs...)
		chainNodes = append(chainNodes, impactID)
		severity := cf.severity
		if severity == "" {
			severity = SeverityMedium
		}
		score := float64(severity.Rank())*2 + float64(len(cf.evidenceRefs)) + float64(len(cf.finding.EvidenceIDs))*0.5
		return AttackChain{
			ID: "CH-" + ShortHash(assetID+"|"+cf.key, 10), Title: cf.finding.Title + " on " + labelForAsset(nodes[assetID]),
			Severity: string(severity), Confidence: "confirmed", Nodes: chainNodes, Steps: steps,
			FindingKeys: []string{cf.key}, Assets: []string{assetID}, CWEs: cf.cwes,
			Impact: impact, Evidence: append([]string(nil), cf.evidenceRefs...), Score: round3(score),
		}
	}

	for _, cf := range findings {
		if cf.confirmed {
			if len(out.Chains) >= maxChains {
				break
			}
			out.Chains = append(out.Chains, chainForFinding(cf))
			out.Stats.Confirmed++
			out.Stats.BySeverity[string(cf.severity)]++
		} else {
			// Unconfirmed findings stay in the graph as nodes without a
			// chain: an observation is not an attack path until confirmed.
			resolveChainAsset(cf, assetByValue, addNode)
			addNode(ChainNode{
				ID: cf.key, Kind: ChainNodeFinding, Label: cf.finding.Title,
				Severity: string(cf.severity), Status: string(cf.status), Target: cf.target,
				FindingKey: cf.key, EvidenceCount: len(cf.finding.EvidenceIDs),
			})
			weaknessID := "W-" + cf.cwes[0]
			addNode(ChainNode{ID: weaknessID, Kind: ChainNodeWeakness, Label: cf.cwes[0], CWE: cf.cwes[0]})
			addEdge(ChainEdge{From: cf.key, To: weaknessID, Kind: "has_weakness"})
		}
	}
	sort.Slice(out.Chains, func(i, j int) bool {
		a, b := out.Chains[i], out.Chains[j]
		ra, rb := Severity(a.Severity).Rank(), Severity(b.Severity).Rank()
		if ra != rb {
			return ra > rb
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.ID < b.ID
	})
	out.Stats.Chains = len(out.Chains)
	out.Correlations = correlateChains(out.Chains)
	out.BlastRadius = computeBlastRadius(out, nodes, edges)
	out.Stats.Assets = 0
	for _, node := range nodes {
		if node.Kind == ChainNodeAsset {
			out.Stats.Assets++
		}
		out.Nodes = append(out.Nodes, *node)
	}
	for _, edge := range edges {
		out.Edges = append(out.Edges, edge)
	}
	sort.Slice(out.Nodes, func(i, j int) bool {
		if out.Nodes[i].Kind != out.Nodes[j].Kind {
			return out.Nodes[i].Kind < out.Nodes[j].Kind
		}
		return out.Nodes[i].ID < out.Nodes[j].ID
	})
	sort.Slice(out.Edges, func(i, j int) bool {
		if out.Edges[i].Kind != out.Edges[j].Kind {
			return out.Edges[i].Kind < out.Edges[j].Kind
		}
		if out.Edges[i].From != out.Edges[j].From {
			return out.Edges[i].From < out.Edges[j].From
		}
		return out.Edges[i].To < out.Edges[j].To
	})
	return out, nil
}

func resolveChainAsset(cf chainFinding, byValue map[string]Asset, addNode func(ChainNode)) string {
	for _, candidate := range []string{cf.finding.MatchedAt, cf.target} {
		key := strings.ToLower(strings.TrimSpace(candidate))
		if asset, ok := byValue[key]; ok {
			return asset.ID
		}
	}
	host := strings.TrimSpace(cf.target)
	if parsed, err := url.Parse(host); err == nil && parsed.Host != "" {
		host = parsed.Host
	} else if ref, err := ParseTarget(host); err == nil {
		host = ref.Host
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		host = "unknown-target"
	}
	id := assetID("host", host)
	addNode(ChainNode{ID: id, Kind: ChainNodeAsset, Label: host, AssetKind: "host"})
	return id
}

func labelForAsset(node *ChainNode) string {
	if node == nil || node.Label == "" {
		return "asset"
	}
	return node.Label
}

func maxAssetSeverity(asset Asset) string {
	best := ""
	bestRank := 0
	for severity := range asset.BySeverity {
		if rank := Severity(severity).Rank(); rank > bestRank {
			bestRank = rank
			best = severity
		}
	}
	return best
}

func correlateChains(chains []AttackChain) []ChainCorrelation {
	byAsset := map[string][]AttackChain{}
	byImpact := map[string][]AttackChain{}
	for _, chain := range chains {
		for _, asset := range chain.Assets {
			byAsset[asset] = append(byAsset[asset], chain)
		}
		if chain.Impact != "" {
			byImpact[chain.Impact] = append(byImpact[chain.Impact], chain)
		}
	}
	var out []ChainCorrelation
	appendGroup := func(kind, key string, group []AttackChain) {
		if len(group) < 2 {
			return
		}
		corr := ChainCorrelation{Kind: kind, Key: key, MaxSeverity: string(SeverityInfo)}
		seenKeys := map[string]bool{}
		seenAssets := map[string]bool{}
		for _, chain := range group {
			for _, findingKey := range chain.FindingKeys {
				if !seenKeys[findingKey] {
					seenKeys[findingKey] = true
					corr.FindingKeys = append(corr.FindingKeys, findingKey)
				}
			}
			for _, asset := range chain.Assets {
				if !seenAssets[asset] {
					seenAssets[asset] = true
					corr.Assets = append(corr.Assets, asset)
				}
			}
			corr.Severities = append(corr.Severities, chain.Severity)
			if Severity(chain.Severity).Rank() > Severity(corr.MaxSeverity).Rank() {
				corr.MaxSeverity = chain.Severity
			}
		}
		sort.Strings(corr.FindingKeys)
		sort.Strings(corr.Assets)
		if kind == "asset" {
			corr.Summary = fmt.Sprintf("%d confirmed findings share asset %s", len(corr.FindingKeys), key)
		} else {
			corr.Summary = fmt.Sprintf("%d confirmed findings converge on the same impact: %s", len(corr.FindingKeys), key)
		}
		out = append(out, corr)
	}
	for asset, group := range byAsset {
		appendGroup("asset", asset, group)
	}
	for impact, group := range byImpact {
		appendGroup("impact", impact, group)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if len(out[i].FindingKeys) != len(out[j].FindingKeys) {
			return len(out[i].FindingKeys) > len(out[j].FindingKeys)
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func computeBlastRadius(graph ChainGraph, nodes map[string]*ChainNode, edges map[string]ChainEdge) []AssetBlastRadius {
	adjacency := map[string][]string{}
	for _, edge := range edges {
		if edge.Kind != "asset_relation" {
			continue
		}
		adjacency[edge.From] = append(adjacency[edge.From], edge.To)
		adjacency[edge.To] = append(adjacency[edge.To], edge.From)
	}
	assetFindings := map[string][]string{} // asset id -> finding keys
	assetImpacts := map[string][]string{}
	assetSeverity := map[string]Severity{}
	for _, chain := range graph.Chains {
		if len(chain.Assets) == 0 {
			continue
		}
		asset := chain.Assets[0]
		assetFindings[asset] = append(assetFindings[asset], chain.FindingKeys...)
		if chain.Impact != "" {
			assetImpacts[asset] = append(assetImpacts[asset], chain.Impact)
		}
		if Severity(chain.Severity).Rank() > assetSeverity[asset].Rank() {
			assetSeverity[asset] = Severity(chain.Severity)
		}
	}
	var out []AssetBlastRadius
	for id, node := range nodes {
		if node.Kind != ChainNodeAsset {
			continue
		}
		confirmed := len(assetFindings[id])
		if confirmed == 0 {
			continue
		}
		visited := map[string]bool{id: true}
		queue := []string{id}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			for _, next := range adjacency[current] {
				if !visited[next] {
					visited[next] = true
					queue = append(queue, next)
				}
			}
		}
		impacts := assetImpacts[id]
		sort.Strings(impacts)
		out = append(out, AssetBlastRadius{
			AssetID: id, Value: node.Label, ReachableAssets: len(visited) - 1,
			ConfirmedFindings: confirmed, MaxSeverity: string(assetSeverity[id]),
			Impacts: uniqueStrings(impacts),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ReachableAssets != out[j].ReachableAssets {
			return out[i].ReachableAssets > out[j].ReachableAssets
		}
		if out[i].ConfirmedFindings != out[j].ConfirmedFindings {
			return out[i].ConfirmedFindings > out[j].ConfirmedFindings
		}
		ra, rb := Severity(out[i].MaxSeverity).Rank(), Severity(out[j].MaxSeverity).Rank()
		if ra != rb {
			return ra > rb
		}
		return out[i].AssetID < out[j].AssetID
	})
	return out
}

// RenderChainGraphMarkdown formats the attack-chain graph for terminals and
// tool output.
func RenderChainGraphMarkdown(graph ChainGraph) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Attack-chain graph\n\n")
	fmt.Fprintf(&b, "- **Findings:** %d total, %d confirmed/fixed\n", graph.Stats.Findings, graph.Stats.Confirmed)
	fmt.Fprintf(&b, "- **Assets:** %d | **Chains:** %d\n", graph.Stats.Assets, graph.Stats.Chains)
	if len(graph.Stats.BySeverity) > 0 {
		b.WriteString("- **Chains by severity:**")
		for _, sev := range []string{"critical", "high", "medium", "low", "info"} {
			if count := graph.Stats.BySeverity[sev]; count > 0 {
				fmt.Fprintf(&b, " %s=%d", sev, count)
			}
		}
		b.WriteString("\n")
	}
	if len(graph.Chains) == 0 {
		b.WriteString("\nNo confirmed attack chains yet; confirm findings with evidence-backed validation and triage.\n")
	}
	for _, chain := range graph.Chains {
		fmt.Fprintf(&b, "\n## [%s] %s (%s)\n\n", strings.ToUpper(chain.Severity), chain.Title, chain.ID)
		for _, step := range chain.Steps {
			fmt.Fprintf(&b, "- %s\n", step)
		}
		if len(chain.Evidence) > 0 {
			fmt.Fprintf(&b, "- Evidence: %s\n", strings.Join(chain.Evidence, ", "))
		}
	}
	if len(graph.Correlations) > 0 {
		b.WriteString("\n## Correlations\n\n")
		for _, corr := range graph.Correlations {
			fmt.Fprintf(&b, "- [%s] %s (max severity %s)\n", corr.Kind, corr.Summary, corr.MaxSeverity)
		}
	}
	if len(graph.BlastRadius) > 0 {
		b.WriteString("\n## Blast radius\n\n")
		for _, blast := range graph.BlastRadius {
			fmt.Fprintf(&b, "- %s: %d confirmed finding(s), %d reachable asset(s), max severity %s\n",
				blast.Value, blast.ConfirmedFindings, blast.ReachableAssets, blast.MaxSeverity)
			for _, impact := range blast.Impacts {
				fmt.Fprintf(&b, "  impact: %s\n", impact)
			}
		}
	}
	return b.String()
}
