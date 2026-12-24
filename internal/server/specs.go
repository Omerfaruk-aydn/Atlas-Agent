package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
)

// specBodyLimit bounds one specification document plus envelope fields.
const specBodyLimit = speccore.MaxSpecBytes + 64<<10

func (c *controllerV1) specWorkspacePath(r *http.Request) (string, error) {
	ws, err := c.backend.GetWorkspace(r.PathValue("id"))
	if err != nil {
		return "", err
	}
	return ws.Path, nil
}

func decodeSpecBody(w http.ResponseWriter, r *http.Request, dst any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, specBodyLimit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func specSurface(root string, spec *speccore.Spec, withDrift bool) map[string]any {
	if spec == nil {
		return map[string]any{}
	}
	out := map[string]any{
		"spec":     spec,
		"summary":  speccore.Summary(spec),
		"problems": speccore.Lint(spec),
		"markdown": speccore.RenderMarkdown(spec),
	}
	if withDrift {
		if drift, err := speccore.Drift(root, spec); err == nil {
			out["drift"] = drift
		} else {
			out["drift_error"] = err.Error()
		}
	}
	return out
}

func (c *controllerV1) specWriteError(w http.ResponseWriter, r *http.Request, err error) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "does not exist"), strings.Contains(msg, "not found"):
		jsonError(w, http.StatusNotFound, msg)
	case strings.Contains(msg, "must be"), strings.Contains(msg, "is required"), strings.Contains(msg, "unknown"), strings.Contains(msg, "invalid"), strings.Contains(msg, "cannot"):
		jsonError(w, http.StatusBadRequest, msg)
	default:
		jsonError(w, http.StatusConflict, msg)
	}
}

func (c *controllerV1) handleGetWorkspaceSpecs(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	specs, err := speccore.List(root)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	withDrift := r.URL.Query().Get("drift") == "1"
	items := make([]map[string]any, 0, len(specs))
	for _, spec := range specs {
		if withDrift {
			items = append(items, specSurface(root, spec, true))
			continue
		}
		items = append(items, map[string]any{
			"spec": spec, "summary": speccore.Summary(spec), "problems": speccore.Lint(spec),
		})
	}
	jsonEncode(w, map[string]any{"specs": items, "count": len(items)})
}

func (c *controllerV1) handlePostWorkspaceSpec(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	var req struct {
		Spec    *speccore.Spec `json:"spec"`
		Replace bool           `json:"replace"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid specification request: "+err.Error())
		return
	}
	if req.Spec == nil {
		jsonError(w, http.StatusBadRequest, "spec is required")
		return
	}
	spec, err := speccore.Create(root, *req.Spec, req.Replace)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	jsonEncode(w, specSurface(root, spec, true))
}

func (c *controllerV1) handleGetWorkspaceSpec(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	spec, err := speccore.Load(root, r.PathValue("sid"))
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	if spec == nil {
		jsonError(w, http.StatusNotFound, "specification not found")
		return
	}
	jsonEncode(w, specSurface(root, spec, true))
}

func (c *controllerV1) handlePutWorkspaceSpec(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	id := r.PathValue("sid")
	var req struct {
		Spec   *speccore.Spec `json:"spec"`
		Reason string         `json:"reason"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid specification request: "+err.Error())
		return
	}
	if req.Spec == nil {
		jsonError(w, http.StatusBadRequest, "spec is required")
		return
	}
	current, err := speccore.Load(root, id)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	if current == nil {
		jsonError(w, http.StatusNotFound, "specification not found")
		return
	}
	var spec *speccore.Spec
	if current.Status != speccore.StatusDraft && current.Status != speccore.StatusInReview && strings.TrimSpace(req.Reason) != "" {
		spec, err = speccore.Revise(root, id, *req.Spec, req.Reason)
	} else {
		spec, err = speccore.Update(root, id, *req.Spec)
	}
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, true))
}

func (c *controllerV1) handlePostWorkspaceSpecReview(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	var req struct {
		Digest   string   `json:"digest"`
		Verdict  string   `json:"verdict"`
		Findings []string `json:"findings"`
		Reviewer string   `json:"reviewer"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid review request: "+err.Error())
		return
	}
	spec, err := speccore.RecordReview(root, r.PathValue("sid"), req.Digest, req.Verdict, req.Findings, req.Reviewer)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, false))
}

func (c *controllerV1) handlePostWorkspaceSpecApprove(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	var req struct {
		Digest string `json:"digest"`
		By     string `json:"by"`
		Mode   string `json:"mode"`
		Note   string `json:"note"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid approval request: "+err.Error())
		return
	}
	if strings.TrimSpace(req.By) == "" {
		req.By = "user"
	}
	spec, err := speccore.Approve(root, r.PathValue("sid"), req.Digest, req.By, req.Mode, req.Note)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, false))
}

func (c *controllerV1) handlePostWorkspaceSpecImplement(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	spec, err := speccore.Implement(root, r.PathValue("sid"))
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, false))
}

func (c *controllerV1) handlePostWorkspaceSpecVerify(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	var req struct {
		Evidence []speccore.Evidence `json:"evidence"`
		Note     string              `json:"note"`
		By       string              `json:"by"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid verification request: "+err.Error())
		return
	}
	if strings.TrimSpace(req.By) == "" {
		req.By = "api"
	}
	spec, err := speccore.Verify(root, r.PathValue("sid"), req.Evidence, req.Note, req.By)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, true))
}

func (c *controllerV1) handlePostWorkspaceSpecRevise(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	var req struct {
		Spec   *speccore.Spec `json:"spec"`
		Reason string         `json:"reason"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid revision request: "+err.Error())
		return
	}
	if req.Spec == nil {
		jsonError(w, http.StatusBadRequest, "spec is required")
		return
	}
	spec, err := speccore.Revise(root, r.PathValue("sid"), *req.Spec, req.Reason)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, false))
}

func (c *controllerV1) handlePostWorkspaceSpecSupersede(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	var req struct {
		ByID string `json:"by_id"`
		Note string `json:"note"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid supersede request: "+err.Error())
		return
	}
	spec, err := speccore.Supersede(root, r.PathValue("sid"), req.ByID, req.Note)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, false))
}

func (c *controllerV1) handlePostWorkspaceSpecDeprecate(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decodeSpecBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid deprecate request: "+err.Error())
		return
	}
	spec, err := speccore.Deprecate(root, r.PathValue("sid"), req.Reason)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, specSurface(root, spec, false))
}

func (c *controllerV1) handleGetWorkspaceSpecDrift(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	spec, err := speccore.Load(root, r.PathValue("sid"))
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	if spec == nil {
		jsonError(w, http.StatusNotFound, "specification not found")
		return
	}
	report, err := speccore.Drift(root, spec)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, map[string]any{"report": report, "text": speccore.RenderDrift(report)})
}

func (c *controllerV1) handleGetWorkspaceSpecTrace(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	spec, err := speccore.Load(root, r.PathValue("sid"))
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	if spec == nil {
		jsonError(w, http.StatusNotFound, "specification not found")
		return
	}
	plan, err := plancore.Load(root)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, speccore.Trace(spec, plan))
}

func (c *controllerV1) handleGetWorkspaceSpecHistory(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	id := r.PathValue("sid")
	spec, err := speccore.Load(root, id)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	if spec == nil {
		jsonError(w, http.StatusNotFound, "specification not found")
		return
	}
	if raw := r.URL.Query().Get("version"); raw != "" {
		version, err := strconv.Atoi(raw)
		if err != nil || version < 1 {
			jsonError(w, http.StatusBadRequest, "version must be a positive integer")
			return
		}
		old, err := speccore.LoadVersion(root, id, version)
		if err != nil {
			c.specWriteError(w, r, err)
			return
		}
		jsonEncode(w, specSurface(root, old, false))
		return
	}
	versions, err := speccore.History(root, id)
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	jsonEncode(w, map[string]any{"current_version": spec.Version, "archived_versions": versions})
}

func (c *controllerV1) handleGetWorkspaceSpecSeedPlan(w http.ResponseWriter, r *http.Request) {
	root, err := c.specWorkspacePath(r)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	spec, err := speccore.Load(root, r.PathValue("sid"))
	if err != nil {
		c.specWriteError(w, r, err)
		return
	}
	if spec == nil {
		jsonError(w, http.StatusNotFound, "specification not found")
		return
	}
	jsonEncode(w, map[string]any{"spec_id": spec.ID, "plan": speccore.SeedPlan(spec)})
}
