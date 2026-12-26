package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

func (c *controllerV1) securityStore(w http.ResponseWriter, r *http.Request) (*secops.Store, bool) {
	service, ok := c.securityService(w, r)
	if !ok {
		return nil, false
	}
	return service.Store(), true
}

// handleGetSecurityPlaybooks returns the adaptive playbook library, outcome
// memory, selection history and candidates.
func (c *controllerV1) handleGetSecurityPlaybooks(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	library, err := store.LoadPlaybookLibrary()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	state, err := store.LoadPlaybookState()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	candidates, err := store.LoadPlaybookCandidates()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{
		"library":    library,
		"stats":      state.Stats,
		"contexts":   state.Contexts,
		"selections": state.Selections,
		"candidates": candidates,
	})
}

// handlePostSecurityPlaybookSelect ranks playbooks for a context with UCB1.
func (c *controllerV1) handlePostSecurityPlaybookSelect(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var opts secops.PlaybookSelectOptions
	if err := decodeSecurityJSON(w, r, &opts); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts.RecordHistory = true
	selections, err := store.SelectPlaybooks(opts)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"selections": selections})
}

// handlePostSecurityPlaybookFeedback records one playbook outcome.
func (c *controllerV1) handlePostSecurityPlaybookFeedback(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var outcome secops.PlaybookOutcome
	if err := decodeSecurityJSON(w, r, &outcome); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	stat, err := store.RecordPlaybookOutcome(outcome)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, stat)
}

// handlePostSecurityPlaybookSave creates or updates a workspace custom playbook.
func (c *controllerV1) handlePostSecurityPlaybookSave(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var playbook secops.Playbook
	if err := decodeSecurityJSON(w, r, &playbook); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := store.SaveCustomPlaybook(playbook)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, saved)
}

// handleGetSecurityPlaybookCandidates lists generated candidates.
func (c *controllerV1) handleGetSecurityPlaybookCandidates(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	candidates, err := store.LoadPlaybookCandidates()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, candidates)
}

// handlePostSecurityPlaybookCandidatePromote promotes a passing candidate.
func (c *controllerV1) handlePostSecurityPlaybookCandidatePromote(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	saved, err := store.PromotePlaybookCandidate(r.PathValue("cid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, saved)
}

// handlePostSecurityPlaybookCandidateReject rejects a candidate.
func (c *controllerV1) handlePostSecurityPlaybookCandidateReject(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := store.RejectPlaybookCandidate(r.PathValue("cid"), req.Reason); err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"status": secops.CandidateStatusRejected})
}

// handlePostSecurityPlaybookRollback restores an archived custom playbook version.
func (c *controllerV1) handlePostSecurityPlaybookRollback(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var req struct {
		Version int `json:"version"`
	}
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	restored, err := store.RollbackCustomPlaybook(r.PathValue("pid"), req.Version)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, restored)
}

// handleGetSecurityPlaybooksEvolve returns failure-analysis suggestions.
func (c *controllerV1) handleGetSecurityPlaybooksEvolve(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	limit := 10
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	suggestions, err := store.EvolutionSuggestions(limit)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, suggestions)
}

// handleGetSecurityPlaybookBenchmark runs the deterministic selection benchmark.
func (c *controllerV1) handleGetSecurityPlaybookBenchmark(w http.ResponseWriter, r *http.Request) {
	cfg := secops.DefaultPlaybookBenchmarkConfig()
	if raw := strings.TrimSpace(r.URL.Query().Get("rounds")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			cfg.Rounds = parsed
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("seed")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
			cfg.Seed = parsed
		}
	}
	result, err := secops.RunPlaybookBenchmark(cfg)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, result)
}

// handleGetSecurityOpplan ensures, refreshes and returns the engagement plan.
func (c *controllerV1) handleGetSecurityOpplan(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	if _, err := store.EnsureOpplan(""); err != nil {
		writeSecurityError(w, err)
		return
	}
	plan, err := store.RefreshOpplan()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, plan)
}

// handlePostSecurityOpplanBuild rebuilds the engagement plan from workspace state.
func (c *controllerV1) handlePostSecurityOpplanBuild(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var req struct {
		Goal string `json:"goal"`
	}
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	plan, err := store.BuildOpplan(req.Goal)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, plan)
}

// handlePostSecurityOpplanRefresh recomputes plan progress and returns it.
func (c *controllerV1) handlePostSecurityOpplanRefresh(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	plan, err := store.RefreshOpplan()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, plan)
}

// handlePostSecurityOpplanUpdate sets a manual objective status and evidence.
func (c *controllerV1) handlePostSecurityOpplanUpdate(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var req struct {
		ObjectiveID string `json:"objective_id"`
		Status      string `json:"status"`
		Evidence    string `json:"evidence"`
	}
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	plan, err := store.UpdateOpplanObjective(req.ObjectiveID, req.Status, req.Evidence)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, plan)
}

// handleGetSecurityChains returns the derived attack-chain graph.
func (c *controllerV1) handleGetSecurityChains(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	graph, err := store.BuildChainGraph()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, graph)
}

// handleGetSecurityAudit returns the newest audit events.
func (c *controllerV1) handleGetSecurityAudit(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	events, err := store.ListAudit(limit)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, events)
}

// handleGetSecurityKillSwitch reports the kill-switch state.
func (c *controllerV1) handleGetSecurityKillSwitch(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	jsonEncode(w, map[string]any{"active": store.KillSwitchActive(), "path": store.KillSwitchPath()})
}

// handlePostSecurityKillSwitch engages or releases the workspace kill switch.
func (c *controllerV1) handlePostSecurityKillSwitch(w http.ResponseWriter, r *http.Request) {
	store, ok := c.securityStore(w, r)
	if !ok {
		return
	}
	var req struct {
		Active *bool `json:"active"`
	}
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Active == nil {
		jsonError(w, http.StatusBadRequest, "active is required")
		return
	}
	if err := store.SetKillSwitch(*req.Active); err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"active": store.KillSwitchActive(), "path": store.KillSwitchPath()})
}
