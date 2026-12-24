package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

func (c *controllerV1) handleGetSecurityProgram(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	program, err := service.Store().LoadProgram()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	scope, err := service.Store().LoadScope()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"program": program, "scope": scope, "program_file": service.Store().ProgramPath()})
}

func (c *controllerV1) handlePutSecurityProgram(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var program secops.Program
	if err := decodeSecurityJSON(w, r, &program); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	program.UpdatedAt = program.UpdatedAt.UTC()
	if err := service.Store().SaveProgram(program); err != nil {
		writeSecurityError(w, err)
		return
	}
	var scope *secops.Scope
	if r.URL.Query().Get("sync") == "1" || r.URL.Query().Get("sync") == "true" {
		loaded, err := service.Store().LoadScope()
		if err != nil {
			writeSecurityError(w, err)
			return
		}
		loaded = secops.ApplyProgramToScope(loaded, program)
		if err := service.Store().SaveScope(loaded); err != nil {
			writeSecurityError(w, err)
			return
		}
		scope = &loaded
	}
	loadedProgram, err := service.Store().LoadProgram()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	if scope == nil {
		current, scopeErr := service.Store().LoadScope()
		if scopeErr == nil {
			scope = &current
		}
	}
	jsonEncode(w, map[string]any{"program": loadedProgram, "scope": scope, "program_file": service.Store().ProgramPath()})
}

func (c *controllerV1) handlePostSecurityProgramSync(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	program, err := service.Store().LoadProgram()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	if len(program.InScope) == 0 {
		jsonError(w, http.StatusBadRequest, "program has no in-scope assets; add assets before syncing")
		return
	}
	scope, err := service.Store().LoadScope()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	scope = secops.ApplyProgramToScope(scope, program)
	if err := service.Store().SaveScope(scope); err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"program": program, "scope": scope})
}

func (c *controllerV1) handleGetSecurityRunFindings(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	run, err := service.Store().LoadRun(r.PathValue("rid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	views, err := service.Store().ViewFindings(run)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, views)
}

func (c *controllerV1) handleGetSecurityTriage(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	records, err := service.Store().ListTriage()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if status != "" {
		if _, statusErr := secops.ParseTriageStatus(status); statusErr != nil {
			writeSecurityError(w, statusErr)
			return
		}
		filtered := make([]secops.TriageRecord, 0, len(records))
		for _, record := range records {
			if string(record.Status) == status {
				filtered = append(filtered, record)
			}
		}
		records = filtered
	}
	jsonEncode(w, records)
}

func (c *controllerV1) handlePutSecurityTriage(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var update secops.TriageUpdate
	if err := decodeSecurityJSON(w, r, &update); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	update.Key = r.PathValue("key")
	record, err := service.UpdateTriage(r.Context(), update)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, record)
}

func (c *controllerV1) handlePutSecurityFindingTriage(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var update secops.TriageUpdate
	if err := decodeSecurityJSON(w, r, &update); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	update.RunID = r.PathValue("rid")
	update.FindingID = r.PathValue("fid")
	update.Key = ""
	record, err := service.UpdateTriage(r.Context(), update)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, record)
}

func (c *controllerV1) handlePostSecurityValidateFinding(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var req secops.ValidateRequest
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.RunID = r.PathValue("rid")
	req.FindingID = r.PathValue("fid")
	req.Key = ""
	outcome, err := service.ValidateFinding(r.Context(), req)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, outcome)
}

func (c *controllerV1) handlePostSecurityRetest(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var req secops.RetestRequest
	if err := decodeSecurityJSON(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.RunID = r.PathValue("rid")
	result, err := service.Retest(r.Context(), req)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, result)
}

func (c *controllerV1) handleGetSecurityScripts(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	scripts, err := service.Store().ListScripts()
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"directory": service.Store().ScriptsDir(), "scripts": scripts})
}

func (c *controllerV1) handlePutSecurityScript(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeSecurityJSON(w, r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := service.Store().SaveScript(r.PathValue("name"), []byte(body.Content))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, info)
}

func (c *controllerV1) handleDeleteSecurityScript(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	if err := service.Store().DeleteScript(r.PathValue("name")); err != nil {
		writeSecurityError(w, err)
		return
	}
	scripts, _ := service.Store().ListScripts()
	jsonEncode(w, map[string]any{"removed": r.PathValue("name"), "scripts": scripts})
}

func (c *controllerV1) handleGetSecurityTraffic(w http.ResponseWriter, r *http.Request) {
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
	logs, err := service.Store().ListTrafficLogs(limit)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, logs)
}

func (c *controllerV1) handleGetSecurityTrafficLog(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	log, err := service.Store().LoadTrafficLog(r.PathValue("tid"))
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, log)
}

func (c *controllerV1) handleDeleteSecurityTrafficLog(w http.ResponseWriter, r *http.Request) {
	service, ok := c.securityService(w, r)
	if !ok {
		return
	}
	if err := service.Store().DeleteTrafficLog(r.PathValue("tid")); err != nil {
		writeSecurityError(w, err)
		return
	}
	jsonEncode(w, map[string]any{"removed": r.PathValue("tid")})
}
