package plancore

import (
	"fmt"
	"slices"
	"strings"
)

// Graph is the dependency analysis of a plan's items.
type Graph struct {
	// Order is the items in topological order (tie-broken by plan order).
	Order []string
	// Cycle is one dependency cycle as item IDs, empty when the graph is acyclic.
	Cycle []string
	// Layers groups items whose dependencies are all satisfied by earlier layers.
	Layers [][]string
	// CriticalPath is the longest dependency chain, weighted by estimate.
	CriticalPath []string
}

// Analyze builds the dependency graph of a plan.
func Analyze(p *Plan) Graph {
	if p == nil {
		return Graph{}
	}
	index := make(map[string]int, len(p.Items))
	for i, it := range p.Items {
		if _, dup := index[it.ID]; !dup {
			index[it.ID] = i
		}
	}
	// Kahn's algorithm over distinct item IDs, preserving plan order.
	indegree := map[string]int{}
	adj := map[string][]string{}
	for _, it := range p.Items {
		if _, ok := indegree[it.ID]; ok {
			continue
		}
		indegree[it.ID] = 0
	}
	for _, it := range p.Items {
		for _, dep := range it.DependsOn {
			if _, ok := indegree[dep]; !ok || dep == it.ID {
				continue
			}
			adj[dep] = append(adj[dep], it.ID)
			indegree[it.ID]++
		}
	}
	var order []string
	var layers [][]string
	remaining := map[string]bool{}
	for id := range indegree {
		remaining[id] = true
	}
	// Distinct ordered ids.
	ids := make([]string, 0, len(p.Items))
	seen := map[string]bool{}
	for _, it := range p.Items {
		if !seen[it.ID] {
			seen[it.ID] = true
			ids = append(ids, it.ID)
		}
	}
	for len(remaining) > 0 {
		var layer []string
		for _, id := range ids {
			if remaining[id] && indegree[id] == 0 {
				layer = append(layer, id)
			}
		}
		if len(layer) == 0 {
			// The remaining nodes form or depend on a cycle.
			G := Graph{Order: order, Cycle: findCycle(ids, adj, remaining)}
			G.CriticalPath = criticalPath(p, G.Order)
			return G
		}
		layers = append(layers, layer)
		for _, id := range layer {
			delete(remaining, id)
			order = append(order, id)
			for _, next := range adj[id] {
				indegree[next]--
			}
		}
	}
	G := Graph{Order: order, Layers: layers}
	G.CriticalPath = criticalPath(p, order)
	return G
}

func findCycle(ids []string, adj map[string][]string, remaining map[string]bool) []string {
	state := map[string]int{} // 0 unvisited, 1 visiting, 2 done
	var stack []string
	var cycle []string
	var visit func(id string) bool
	visit = func(id string) bool {
		state[id] = 1
		stack = append(stack, id)
		for _, next := range adj[id] {
			if !remaining[next] {
				continue
			}
			switch state[next] {
			case 0:
				if visit(next) {
					return true
				}
			case 1:
				at := slices.Index(stack, next)
				if at >= 0 {
					cycle = append(append([]string{}, stack[at:]...), next)
				} else {
					cycle = []string{next, next}
				}
				return true
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
		return false
	}
	for _, id := range ids {
		if remaining[id] && state[id] == 0 {
			if visit(id) {
				return cycle
			}
		}
	}
	return nil
}

func estimateWeight(it Item) int {
	switch strings.ToUpper(strings.TrimSpace(it.Estimate)) {
	case "S":
		return 1
	case "L":
		return 3
	case "M":
		return 2
	default:
		return 1
	}
}

func criticalPath(p *Plan, order []string) []string {
	byID := map[string]Item{}
	for _, it := range p.Items {
		if _, ok := byID[it.ID]; !ok {
			byID[it.ID] = it
		}
	}
	dist := map[string]int{}
	prev := map[string]string{}
	bestID, best := "", 0
	for _, id := range order {
		it, ok := byID[id]
		if !ok {
			continue
		}
		weight := estimateWeight(it)
		dist[id] = weight
		for _, dep := range it.DependsOn {
			if dep == id || !slices.Contains(order, dep) {
				continue
			}
			if d := dist[dep] + weight; d > dist[id] {
				dist[id] = d
				prev[id] = dep
			}
		}
		if dist[id] > best {
			best, bestID = dist[id], id
		}
	}
	var path []string
	for id := bestID; id != ""; id = prev[id] {
		path = append([]string{id}, path...)
	}
	return path
}

// ReadyItems lists pending items whose dependencies are all done or skipped,
// in plan order.
func ReadyItems(p *Plan) []Item {
	if p == nil {
		return nil
	}
	status := map[string]ItemStatus{}
	for _, it := range p.Items {
		if _, ok := status[it.ID]; !ok {
			status[it.ID] = it.Status
		}
	}
	var out []Item
	for _, it := range p.Items {
		if it.Status != "" && it.Status != ItemPending {
			continue
		}
		if depsSatisfied(it, status) {
			out = append(out, it)
		}
	}
	return out
}

func depsSatisfied(it Item, status map[string]ItemStatus) bool {
	for _, dep := range it.DependsOn {
		if dep == it.ID {
			return false
		}
		st, ok := status[dep]
		if !ok {
			// Unknown dependencies are reported by lint; they cannot be
			// treated as done.
			return false
		}
		if st != ItemDone && st != ItemSkipped {
			return false
		}
	}
	return true
}

// PlanWaves schedules every item into dependency waves, chunked by capacity
// (default 4) and never placing two items that own overlapping paths in the
// same chunk.
func PlanWaves(p *Plan, capacity int) [][]string {
	if p == nil {
		return nil
	}
	if capacity <= 0 {
		capacity = defaultCapacity(p)
	}
	g := Analyze(p)
	if len(g.Cycle) > 0 {
		return nil
	}
	byID := map[string]Item{}
	for _, it := range p.Items {
		if _, ok := byID[it.ID]; !ok {
			byID[it.ID] = it
		}
	}
	var out [][]string
	for _, layer := range g.Layers {
		var current []string
		var owned []string
		for _, id := range layer {
			it := byID[id]
			conflict := false
			for _, path := range it.OwnedPaths {
				for _, used := range owned {
					if pathsOverlap(path, used) {
						conflict = true
						break
					}
				}
				if conflict {
					break
				}
			}
			if len(current) >= capacity || conflict {
				if len(current) > 0 {
					out = append(out, current)
				}
				current, owned = nil, nil
			}
			current = append(current, id)
			owned = append(owned, it.OwnedPaths...)
		}
		if len(current) > 0 {
			out = append(out, current)
		}
	}
	return out
}

// NextWaves lists ready items grouped into non-conflicting chunks of at most
// capacity, considering only work that is still pending.
func NextWaves(p *Plan, capacity int) [][]string {
	if p == nil {
		return nil
	}
	if capacity <= 0 {
		capacity = defaultCapacity(p)
	}
	status := map[string]ItemStatus{}
	for _, it := range p.Items {
		if _, ok := status[it.ID]; !ok {
			status[it.ID] = it.Status
		}
	}
	var ready []Item
	for _, it := range p.Items {
		if it.Status == "" || it.Status == ItemPending {
			if depsSatisfied(it, status) {
				ready = append(ready, it)
			}
		}
	}
	var out [][]string
	var current, owned []string
	for _, it := range ready {
		conflict := false
		for _, path := range it.OwnedPaths {
			for _, used := range owned {
				if pathsOverlap(path, used) {
					conflict = true
					break
				}
			}
			if conflict {
				break
			}
		}
		if len(current) >= capacity || conflict {
			if len(current) > 0 {
				out = append(out, current)
			}
			current, owned = nil, nil
		}
		current = append(current, it.ID)
		owned = append(owned, it.OwnedPaths...)
	}
	if len(current) > 0 {
		out = append(out, current)
	}
	return out
}

func defaultCapacity(p *Plan) int {
	if p != nil && p.Budget.MaxAgents > 0 {
		return min(p.Budget.MaxAgents, 16)
	}
	return 4
}

// pathsOverlap reports whether two project-relative paths name the same file
// or one is a directory prefix of the other.
func pathsOverlap(a, b string) bool {
	a, b = normalizePath(a), normalizePath(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func normalizePath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	return p
}

// Progress summarizes plan completion.
type Progress struct {
	Total               int `json:"total"`
	Done                int `json:"done"`
	Skipped             int `json:"skipped"`
	InProgress          int `json:"in_progress"`
	Blocked             int `json:"blocked"`
	Pending             int `json:"pending"`
	Open                int `json:"open"`
	RequirementsTotal   int `json:"requirements_total"`
	RequirementsCovered int `json:"requirements_covered"`
	RequirementsDone    int `json:"requirements_done"`
}

// ProgressOf computes plan progress from item and requirement status.
func ProgressOf(p *Plan) Progress {
	var pr Progress
	if p == nil {
		return pr
	}
	for _, it := range p.Items {
		pr.Total++
		switch it.Status {
		case ItemDone:
			pr.Done++
		case ItemSkipped:
			pr.Skipped++
		case ItemInProgress:
			pr.InProgress++
		case ItemBlocked:
			pr.Blocked++
		default:
			pr.Pending++
		}
	}
	pr.Open = pr.Total - pr.Done - pr.Skipped
	pr.RequirementsTotal = len(p.Requirements)
	for _, cov := range Coverage(p) {
		if cov.Covered {
			pr.RequirementsCovered++
		}
		if cov.Satisfied {
			pr.RequirementsDone++
		}
	}
	return pr
}

// RequirementCoverage maps one requirement to the items that implement it.
type RequirementCoverage struct {
	Requirement Requirement `json:"requirement"`
	Items       []string    `json:"items"`
	DoneItems   []string    `json:"done_items"`
	Covered     bool        `json:"covered"`
	Satisfied   bool        `json:"satisfied"`
}

// Coverage returns the requirement-to-item coverage matrix.
func Coverage(p *Plan) []RequirementCoverage {
	if p == nil {
		return nil
	}
	byID := map[string]Item{}
	for _, it := range p.Items {
		if _, ok := byID[it.ID]; !ok {
			byID[it.ID] = it
		}
	}
	out := make([]RequirementCoverage, 0, len(p.Requirements))
	for _, req := range p.Requirements {
		cov := RequirementCoverage{Requirement: req}
		for _, id := range req.ItemIDs {
			it, ok := byID[id]
			if !ok {
				continue
			}
			cov.Items = append(cov.Items, id)
			if it.Status == ItemDone {
				cov.DoneItems = append(cov.DoneItems, id)
			}
		}
		cov.Covered = len(cov.Items) > 0
		cov.Satisfied = len(cov.DoneItems) > 0
		out = append(out, cov)
	}
	return out
}

// FiringTrigger is an armed replan condition that currently holds.
type FiringTrigger struct {
	Trigger Trigger `json:"trigger"`
	Reason  string  `json:"reason"`
}

// deterministicTrigger reports whether FiringTriggers can evaluate a kind
// without asking the agent.
func deterministicTrigger(kind string) bool {
	switch kind {
	case TriggerBlocked, TriggerCheckFailed, TriggerBudget, TriggerAssumptionRefuted:
		return true
	default:
		return false
	}
}

// ArmedQualitativeTriggers lists the armed triggers the harness cannot
// evaluate. They stay armed as watch conditions until the agent replans or
// dismisses them with a reason, and finish requires them to be resolved.
func ArmedQualitativeTriggers(p *Plan) []Trigger {
	if p == nil {
		return nil
	}
	var out []Trigger
	for _, t := range p.Triggers {
		if t.Status == TriggerFired || t.Status == TriggerDismissed || deterministicTrigger(t.Kind) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// FiringTriggers evaluates the deterministic trigger kinds. Qualitative
// kinds (manual, source_drift, scope_change, risk) stay armed until the
// agent replans or dismisses them.
func FiringTriggers(p *Plan) []FiringTrigger {
	if p == nil {
		return nil
	}
	var out []FiringTrigger
	for _, t := range p.Triggers {
		if t.Status == TriggerFired || t.Status == TriggerDismissed {
			continue
		}
		switch t.Kind {
		case TriggerBlocked:
			var blocked []string
			for _, it := range p.Items {
				if it.Status == ItemBlocked {
					blocked = append(blocked, it.ID)
				}
			}
			if len(blocked) > 0 {
				out = append(out, FiringTrigger{Trigger: t, Reason: "blocked item(s): " + strings.Join(blocked, ", ")})
			}
		case TriggerCheckFailed:
			var failed []string
			for _, it := range p.Items {
				for _, ev := range it.Evidence {
					if ev.Result == ResultFail {
						failed = append(failed, it.ID+"/"+ev.ID)
					}
				}
			}
			for _, ev := range p.ContractProof {
				if ev.Result == ResultFail {
					failed = append(failed, "contract/"+ev.ID)
				}
			}
			if len(failed) > 0 {
				out = append(out, FiringTrigger{Trigger: t, Reason: "failed evidence: " + strings.Join(failed, ", ")})
			}
		case TriggerAssumptionRefuted:
			var refuted []string
			for _, a := range p.Assumptions {
				if a.Status == AssumeRefuted {
					refuted = append(refuted, a.ID)
				}
			}
			if len(refuted) > 0 {
				out = append(out, FiringTrigger{Trigger: t, Reason: "refuted assumption(s): " + strings.Join(refuted, ", ")})
			}
		case TriggerBudget:
			var reasons []string
			if p.Budget.MaxItems > 0 && len(p.Items) > p.Budget.MaxItems {
				reasons = append(reasons, fmt.Sprintf("%d items exceed budget %d", len(p.Items), p.Budget.MaxItems))
			}
			if p.Budget.MaxFiles > 0 {
				if n := len(OwnedPaths(p)); n > p.Budget.MaxFiles {
					reasons = append(reasons, fmt.Sprintf("%d owned paths exceed budget %d", n, p.Budget.MaxFiles))
				}
			}
			if len(reasons) > 0 {
				out = append(out, FiringTrigger{Trigger: t, Reason: strings.Join(reasons, "; ")})
			}
		}
	}
	return out
}

// OwnedPaths lists the distinct normalized owned paths across items.
func OwnedPaths(p *Plan) []string {
	if p == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, it := range p.Items {
		for _, raw := range it.OwnedPaths {
			path := normalizePath(raw)
			if path == "" || seen[path] {
				continue
			}
			seen[path] = true
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// overlapsWithinLayer reports pairs of independent items that own the same
// path, as "A/B: path" strings.
func overlapsWithinLayer(p *Plan, layers [][]string) []string {
	byID := map[string]Item{}
	for _, it := range p.Items {
		if _, ok := byID[it.ID]; !ok {
			byID[it.ID] = it
		}
	}
	var out []string
	for _, layer := range layers {
		for i := 0; i < len(layer); i++ {
			a := byID[layer[i]]
			for j := i + 1; j < len(layer); j++ {
				b := byID[layer[j]]
				for _, pa := range a.OwnedPaths {
					for _, pb := range b.OwnedPaths {
						if pathsOverlap(pa, pb) {
							out = append(out, fmt.Sprintf("%s/%s: %s", a.ID, b.ID, normalizePath(pa)))
							break
						}
					}
				}
			}
		}
	}
	return out
}
