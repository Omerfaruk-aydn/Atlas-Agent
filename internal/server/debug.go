package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
)

const maxDebugBody = 2 << 20

type debugOverview struct {
	Overview debugops.Overview `json:"overview"`
	StoreDir string            `json:"store_dir"`
}

func writeDebugError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not found"):
		status = http.StatusNotFound
	case strings.Contains(msg, "already has"), strings.Contains(msg, "limit"), strings.Contains(msg, "uncommitted"), strings.Contains(msg, "bisect is already"):
		status = http.StatusConflict
	}
	jsonError(w, status, msg)
}

func (c *controllerV1) debugService(w http.ResponseWriter, r *http.Request) (*debugops.Service, bool) {
	root, err := c.backend.GetWorkingDir(r.PathValue("id"))
	if err != nil {
		c.handleError(w, r, err)
		return nil, false
	}
	return debugops.NewService(root), true
}

func decodeDebugJSON(w http.ResponseWriter, r *http.Request, out any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxDebugBody)
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxDebugBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("invalid debug request: %v", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("invalid debug request: trailing data")
	}
	return nil
}

func debugLimit(r *http.Request, def, max int) int {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func (c *controllerV1) handleGetDebugOverview(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	overview, err := svc.Overview()
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, debugOverview{Overview: overview, StoreDir: svc.Store().Dir()})
}

func (c *controllerV1) handleGetDebugCases(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	limit := debugLimit(r, 100, debugops.MaxCasesList)
	cases, err := svc.Store().ListCases(limit)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	q := r.URL.Query()
	cases = debugops.FilterCases(cases, q.Get("status"), q.Get("severity"), q.Get("component"), q.Get("q"))
	jsonEncode(w, cases)
}

func (c *controllerV1) handlePostDebugCase(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var input debugops.CaseInput
	if err := decodeDebugJSON(w, r, &input); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := svc.CreateCase(input)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(created)
}

func (c *controllerV1) handleGetDebugCase(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	loaded, err := svc.Store().LoadCase(r.PathValue("cid"))
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, loaded)
}

func (c *controllerV1) handlePutDebugCase(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var update debugops.CaseUpdate
	if err := decodeDebugJSON(w, r, &update); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := svc.UpdateCase(r.PathValue("cid"), update)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, updated)
}

func (c *controllerV1) handleDeleteDebugCase(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	id := r.PathValue("cid")
	if err := svc.DeleteCase(id); err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"removed": id})
}

func (c *controllerV1) handlePostDebugNote(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeDebugJSON(w, r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := svc.AddNote(r.PathValue("cid"), body.Text)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, updated)
}

func (c *controllerV1) handlePostDebugEvidence(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var input debugops.EvidenceInput
	if err := decodeDebugJSON(w, r, &input); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, ev, err := svc.AddEvidence(r.PathValue("cid"), input)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"case": updated, "evidence": ev})
}

func (c *controllerV1) handlePostDebugHypothesis(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var input debugops.HypothesisInput
	if err := decodeDebugJSON(w, r, &input); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, hypothesis, err := svc.AddHypothesis(r.PathValue("cid"), input)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"case": updated, "hypothesis": hypothesis})
}

func (c *controllerV1) handlePutDebugHypothesis(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var decision debugops.HypothesisDecision
	if err := decodeDebugJSON(w, r, &decision); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, hypothesis, err := svc.DecideHypothesis(r.PathValue("cid"), r.PathValue("hid"), decision)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"case": updated, "hypothesis": hypothesis})
}

func (c *controllerV1) handlePutDebugRootCause(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var input debugops.RootCauseInput
	if err := decodeDebugJSON(w, r, &input); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, rc, err := svc.SetRootCause(r.PathValue("cid"), input)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"case": updated, "root_cause": rc})
}

func (c *controllerV1) handlePutDebugFix(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var input debugops.FixInput
	if err := decodeDebugJSON(w, r, &input); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, fix, err := svc.SetFix(r.PathValue("cid"), input)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"case": updated, "fix": fix})
}

func (c *controllerV1) handlePostDebugRun(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	var req debugops.RunRequest
	if err := decodeDebugJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if cid := strings.TrimSpace(r.PathValue("cid")); cid != "" {
		req.CaseID = cid
	}
	outcome, err := svc.Run(r.Context(), req)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, outcome)
}

func (c *controllerV1) handleGetDebugRuns(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	caseID := strings.TrimSpace(r.URL.Query().Get("case_id"))
	if strings.EqualFold(caseID, "latest") {
		if loaded, err := svc.Store().LoadCase("latest"); err == nil {
			caseID = loaded.ID
		}
	}
	runs, err := svc.Store().ListRuns(caseID, debugLimit(r, 30, 200))
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, runs)
}

func (c *controllerV1) handleGetDebugRun(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	run, err := svc.Store().LoadRun(r.PathValue("rid"))
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, run)
}

func (c *controllerV1) handleGetDebugReport(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "md"
	}
	rendered, err := svc.Report(r.PathValue("cid"), format)
	if err != nil {
		writeDebugError(w, err)
		return
	}
	contentType := "text/markdown; charset=utf-8"
	if format == "json" {
		contentType = "application/json"
	} else if format == "html" {
		contentType = "text/html; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", r.PathValue("cid")+"-debug."+format))
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, rendered)
}

func (c *controllerV1) handleGetDebugSimilar(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.debugService(w, r)
	if !ok {
		return
	}
	cases, err := svc.SimilarCases(r.PathValue("cid"), debugLimit(r, 10, 100))
	if err != nil {
		writeDebugError(w, err)
		return
	}
	jsonEncode(w, cases)
}

func (c *controllerV1) handleGetDebugReference(w http.ResponseWriter, r *http.Request) {
	limit := debugLimit(r, 20, 100)
	query := r.URL.Query().Get("q")
	if query == "" {
		query = r.URL.Query().Get("query")
	}
	jsonEncode(w, debugops.SearchTopics(query, limit))
}

func (c *controllerV1) handleGetDebugReferenceTopic(w http.ResponseWriter, r *http.Request) {
	topic, ok := debugops.FindTopic(r.PathValue("topic"))
	if !ok {
		jsonError(w, http.StatusNotFound, fmt.Sprintf("unknown debug reference topic %q", r.PathValue("topic")))
		return
	}
	jsonEncode(w, topic)
}

func (c *controllerV1) handleGetDebugDAP(w http.ResponseWriter, r *http.Request) {
	root, err := c.backend.GetWorkingDir(r.PathValue("id"))
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, debugops.DAPInvestigations(root))
}
