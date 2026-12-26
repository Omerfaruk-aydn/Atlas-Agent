package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

const maxSecurityBody = 256 << 10

type securityOverview struct {
	Scope          secops.Scope        `json:"scope"`
	Tools          []secops.ToolInfo   `json:"tools"`
	Runs           []secops.RunSummary `json:"runs"`
	ReferenceCount int                 `json:"reference_count"`
}

func writeSecurityError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, secops.ErrOutOfScope), errors.Is(err, secops.ErrKillSwitchActive):
		status = http.StatusForbidden
	case errors.Is(err, secops.ErrToolMissing):
		status = http.StatusConflict
	case strings.Contains(err.Error(), "not found"):
		status = http.StatusNotFound
	case strings.Contains(err.Error(), "not running"), strings.Contains(err.Error(), "already running"):
		status = http.StatusConflict
	}
	jsonError(w, status, err.Error())
}

func (c *controllerV1) securityService(w http.ResponseWriter, r *http.Request) (*secops.Service, bool) {
	root, err := c.backend.GetWorkingDir(r.PathValue("id"))
	if err != nil {
		c.handleError(w, r, err)
		return nil, false
	}
	return secops.NewService(root), true
}

// handleGetSecurityOverview returns the workspace scope, adapter availability,
// recent runs and reference library size for the Security panel.
func (c *controllerV1) handleGetSecurityOverview(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	scope, err := service.Store().LoadScope()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	runs, err := service.Store().ListRuns(30)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, securityOverview{
		Scope:          scope,
		Tools:          service.Tools(),
		Runs:           runs,
		ReferenceCount: len(secops.Topics()),
	})
}

// handlePutSecurityScope validates and replaces the workspace scope.
func (c *controllerV1) handlePutSecurityScope(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var scope secops.Scope
	if err := decodeSecurityJSON(w, r, &scope); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	scope.UpdatedAt = time.Time{}
	if err := service.Store().SaveScope(scope); err != nil {
		writeSecurityError(w, err)
		return
	}
	saved, err := service.Store().LoadScope()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, saved)
}

// handlePostSecurityRun validates a run request and starts it in the
// background, returning the queued run immediately so HTTP timeouts never
// abort a long scan.
func (c *controllerV1) handlePostSecurityRun(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var req secops.Request
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := service.Start(req)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(run)
}

// handleGetSecurityRun returns one persisted run with findings and evidence.
func (c *controllerV1) handleGetSecurityRun(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	run, err := service.Store().LoadRun(r.PathValue("rid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, run)
}

// handleGetSecurityReport renders a run report in markdown, json or sarif.
func (c *controllerV1) handleGetSecurityReport(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	run, err := service.Store().LoadRun(r.PathValue("rid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	var (
		data        []byte
		contentType = "text/markdown; charset=utf-8"
	)
	switch format {
	case "", "md", "markdown":
		data = []byte(secops.RenderMarkdown(run))
	case "json":
		contentType = "application/json"
		data, err = secops.RenderJSON(run)
	case "sarif":
		contentType = "application/sarif+json"
		data, err = secops.RenderSARIF(run)
	case "html":
		contentType = "text/html; charset=utf-8"
		data = []byte(secops.RenderHTML(run))
	case "pdf":
		contentType = "application/pdf"
		data, err = secops.RenderPDF(run)
	case "bounty", "bounty-html":
		program, loadErr := service.Store().LoadProgram()
		if loadErr != nil {
			err = loadErr
			break
		}
		records, loadErr := service.Store().LoadTriage()
		if loadErr != nil {
			err = loadErr
			break
		}
		if format == "bounty" {
			data = []byte(secops.RenderBountyMarkdown(run, program, records))
		} else {
			contentType = "text/html; charset=utf-8"
			var rendered string
			rendered, err = secops.RenderBountyHTML(run, program, records)
			data = []byte(rendered)
		}
	default:
		jsonError(w, http.StatusBadRequest, fmt.Sprintf("unknown report format %q (use md, json, sarif, html, pdf, bounty or bounty-html)", format))
		return
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// handleCancelSecurityRun stops an asynchronous run owned by this server
// process. The run record is updated by the runner as canceled/failed.
func (c *controllerV1) handleCancelSecurityRun(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	rid := r.PathValue("rid")
	if err := service.Cancel(rid); err != nil {
		writeSecurityError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"run_id": rid, "status": "canceling"})
}

// handleGetSecurityDiff compares two persisted runs by finding identity.
func (c *controllerV1) handleGetSecurityDiff(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	baseID := strings.TrimSpace(r.URL.Query().Get("base"))
	targetID := strings.TrimSpace(r.URL.Query().Get("target"))
	if baseID == "" || targetID == "" {
		jsonError(w, http.StatusBadRequest, "base and target run ids are required")
		return
	}
	base, err := service.Store().LoadRun(baseID)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	target, err := service.Store().LoadRun(targetID)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, secops.DiffRuns(base, target))
}

// handleGetSecurityGraph returns the persistent asset and exploration graph.
func (c *controllerV1) handleGetSecurityGraph(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var (
		graph secops.Graph
		err   error
	)
	if r.URL.Query().Get("rebuild") == "1" {
		graph, err = service.Store().RebuildGraph()
	} else {
		graph, err = service.Store().LoadGraph()
	}
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, graph)
}

// handleGetSecurityCoverage returns the adapter coverage matrix for the scope.
func (c *controllerV1) handleGetSecurityCoverage(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	report, err := service.Coverage()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, report)
}

// handleGetSecurityTemplates lists built-in and workspace-native templates.
func (c *controllerV1) handleGetSecurityTemplates(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	templates, err := service.Templates()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, templates)
}

// handleListSecurityPlans returns recent persisted plans.
func (c *controllerV1) handleListSecurityPlans(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}
	plans, err := service.Store().ListPlans(limit)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, plans)
}

// handlePostSecurityPlan validates and persists a pending plan.
func (c *controllerV1) handlePostSecurityPlan(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var req secops.PlanRequest
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	plan, err := service.CreatePlan(req)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(plan)
}

// handleGetSecurityPlan returns one plan with step statuses and run ids.
func (c *controllerV1) handleGetSecurityPlan(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	plan, err := service.Store().LoadPlan(r.PathValue("pid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, plan)
}

// handlePostSecurityPlanRun starts or resumes a plan in the background.
func (c *controllerV1) handlePostSecurityPlanRun(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	plan, err := service.StartPlan(r.PathValue("pid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(plan)
}

// handleCancelSecurityPlan cancels a plan running in this server process.
func (c *controllerV1) handleCancelSecurityPlan(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	pid := r.PathValue("pid")
	if err := service.CancelPlan(pid); err != nil {
		writeSecurityError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"plan_id": pid, "status": "canceling"})
}

// handleGetSecurityReference searches or lists built-in security topics.
func (c *controllerV1) handleGetSecurityReference(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 50 {
			limit = parsed
		}
	}
	topics := secops.SearchTopics(r.URL.Query().Get("q"), limit)
	jsonEncode(w, topics)
}

// handleGetSecurityReferenceTopic returns one built-in security topic.
func (c *controllerV1) handleGetSecurityReferenceTopic(w http.ResponseWriter, r *http.Request) {
	topic, ok := secops.FindTopic(r.PathValue("topic"))
	if !ok {
		jsonError(w, http.StatusNotFound, "security reference topic not found")
		return
	}
	jsonEncode(w, topic)
}

// handleGetSecurityIntegrations returns notification targets (URLs and
// secrets masked) and the OOB callback settings.
func (c *controllerV1) handleGetSecurityIntegrations(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	cfg, err := service.Store().LoadIntegrations()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, cfg.Sanitized())
}

// handleUpsertSecurityNotification validates and adds/replaces one target.
func (c *controllerV1) handleUpsertSecurityNotification(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var target secops.NotificationTarget
	if err := decodeSecurityJSON(w, r, &target); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := service.Store().UpsertNotification(target)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, cfg.Sanitized())
}

// handleDeleteSecurityNotification removes a notification target.
func (c *controllerV1) handleDeleteSecurityNotification(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	cfg, err := service.Store().RemoveNotification(r.PathValue("nid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, cfg.Sanitized())
}

func (c *controllerV1) handleToggleSecurityNotification(enable bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		service, ok := c.securityService(w, r)
		if !ok {
			return
		}
		cfg, err := service.Store().UpdateNotification(r.PathValue("nid"), func(target *secops.NotificationTarget) error {
			target.Disabled = !enable
			return nil
		})
		if err != nil {
			writeSecurityError(w, err)
			return
		}
		jsonEncode(w, cfg.Sanitized())
	}
}

// handleTestSecurityNotification sends a test message to one target.
func (c *controllerV1) handleTestSecurityNotification(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	result, err := service.SendTestNotification(r.Context(), r.PathValue("nid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, result)
}

// handlePutSecurityOOB validates and saves the OOB callback settings.
func (c *controllerV1) handlePutSecurityOOB(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var oob secops.OOBConfig
	if err := decodeSecurityJSON(w, r, &oob); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := service.Store().SetOOB(oob)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, cfg.OOB.Normalized())
}

func decodeSecurityJSON(w http.ResponseWriter, r *http.Request, out any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxSecurityBody)
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxSecurityBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("invalid security request: %v", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("invalid security request: trailing data")
	}
	return nil
}
