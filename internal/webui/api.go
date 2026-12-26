package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/google/uuid"
)

// Request size limits. Prompts may carry attachments, which arrive base64
// encoded, so their limit is larger than the encoded total allowed below.
const (
	maxJSONBody          = 1 << 20
	maxPromptBody        = 80 << 20
	maxPromptChars       = 1 << 20
	maxAttachments       = 10
	maxAttachmentBytes   = 25 << 20
	maxAttachmentsTotal  = 50 << 20
	upstreamTimeout      = 30 * time.Second
	heartbeatInterval    = 15 * time.Second
	defaultFileReadBytes = 512 << 10
)

// Handler returns the gateway's HTTP handler.
func (g *Gateway) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/bootstrap", g.handleBootstrap)
	api.HandleFunc("POST /api/auth/signout", g.handleSignOut)
	api.HandleFunc("GET /api/projects", g.handleProjects)
	api.HandleFunc("GET /api/workspaces", g.handleListWorkspaces)
	api.HandleFunc("POST /api/workspaces", g.handleOpenWorkspace)
	api.HandleFunc("GET /api/workspaces/{id}", g.withHub(g.handleGetWorkspace))
	api.HandleFunc("DELETE /api/workspaces/{id}", g.handleCloseWorkspace)
	api.HandleFunc("GET /api/workspaces/{id}/events", g.withHub(g.handleEvents))
	api.HandleFunc("GET /api/workspaces/{id}/status", g.withHub(g.handleStatus))
	api.HandleFunc("GET /api/workspaces/{id}/sessions", g.withHub(g.handleListSessions))
	api.HandleFunc("POST /api/workspaces/{id}/sessions", g.withHub(g.handleCreateSession))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}", g.withHub(g.relayGet("/sessions/{sid}")))
	api.HandleFunc("PATCH /api/workspaces/{id}/sessions/{sid}", g.withHub(g.handleRenameSession))
	api.HandleFunc("DELETE /api/workspaces/{id}/sessions/{sid}", g.withHub(g.relayDelete("/sessions/{sid}")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/messages", g.withHub(g.relayGet("/sessions/{sid}/messages")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/context", g.withHub(g.relayGet("/sessions/{sid}/context")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/history", g.withHub(g.relayGet("/sessions/{sid}/history")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/agents", g.withHub(g.relayGet("/sessions/{sid}/agenthub")))
	api.HandleFunc("GET /api/workspaces/{id}/commands", g.withHub(g.handleListCommands))
	api.HandleFunc("POST /api/workspaces/{id}/commands/expand", g.withHub(g.handleExpandCommand))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/workflow", g.withHub(g.handleWorkflow))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/desktop-plan", g.withHub(g.handleDesktopPlan))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/prompt", g.withHub(g.handlePrompt))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/cancel", g.withHub(g.relayPost("/agent/sessions/{sid}/cancel")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/queue", g.withHub(g.relayGet("/agent/sessions/{sid}/prompts/list")))
	api.HandleFunc("DELETE /api/workspaces/{id}/sessions/{sid}/queue", g.withHub(g.relayPost("/agent/sessions/{sid}/prompts/clear")))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/shell", g.withHub(g.handleShell))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/summarize", g.withHub(g.relayPost("/agent/sessions/{sid}/summarize")))
	api.HandleFunc("GET /api/workspaces/{id}/pending", g.withHub(g.handlePending))
	api.HandleFunc("POST /api/workspaces/{id}/permissions/{pid}", g.withHub(g.handlePermission))
	api.HandleFunc("GET /api/workspaces/{id}/mcp-app", g.withHub(g.handleMCPApp))
	api.HandleFunc("GET /api/workspaces/{id}/mcp-app/page", g.withHub(g.handleMCPAppPage))
	api.HandleFunc("POST /api/workspaces/{id}/mcp-app/call", g.withHub(g.handleMCPAppCall))
	api.HandleFunc("POST /api/workspaces/{id}/questions/{qid}/answer", g.withHub(g.handleAnswer))
	api.HandleFunc("POST /api/workspaces/{id}/questions/{qid}/cancel", g.withHub(g.handleCancelQuestion))
	api.HandleFunc("GET /api/workspaces/{id}/models", g.withHub(g.handleModels))
	api.HandleFunc("POST /api/workspaces/{id}/models", g.withHub(g.handleSelectModel))
	api.HandleFunc("GET /api/workspaces/{id}/settings", g.withHub(g.handleSettings))
	api.HandleFunc("GET /api/workspaces/{id}/computer-use", g.withHub(g.handleGetComputerUse))
	api.HandleFunc("POST /api/workspaces/{id}/computer-use", g.withHub(g.handlePostComputerUse))
	api.HandleFunc("DELETE /api/workspaces/{id}/computer-use", g.withHub(g.handleDeleteComputerUse))
	api.HandleFunc("POST /api/workspaces/{id}/mcp/{name}", g.withHub(g.handleMCPEnabled))
	api.HandleFunc("GET /api/workspaces/{id}/mcp/{name}/auth", g.withHub(g.handleMCPAuthURL))
	api.HandleFunc("POST /api/workspaces/{id}/mcp/{name}/auth", g.withHub(g.handleMCPAuth))
	api.HandleFunc("GET /api/workspaces/{id}/speech", g.withHub(g.handleSpeechStatus))
	api.HandleFunc("POST /api/workspaces/{id}/speech", g.withHub(g.handleSpeechTranscribe))
	api.HandleFunc("GET /api/workspaces/{id}/connections", g.withHub(g.relayGet("/connections")))
	api.HandleFunc("POST /api/workspaces/{id}/connections/{connection}", g.withHub(g.relayConnection))
	api.HandleFunc("POST /api/workspaces/{id}/connections/{connection}/test", g.withHub(g.relayPost("/connections/{connection}/test")))
	api.HandleFunc("POST /api/workspaces/{id}/connections/{connection}/oauth", g.withHub(g.relayConnectionOAuth))
	api.HandleFunc("POST /api/workspaces/{id}/permission-mode", g.withHub(g.handlePermissionMode))
	api.HandleFunc("POST /api/workspaces/{id}/compaction", g.withHub(g.handleCompaction))
	api.HandleFunc("POST /api/workspaces/{id}/session-mode", g.withHub(g.handleSessionMode))
	api.HandleFunc("POST /api/workspaces/{id}/audit-mode", g.withHub(g.handleAuditMode))
	api.HandleFunc("GET /api/workspaces/{id}/files", g.withHub(g.relayGet("/files")))
	api.HandleFunc("GET /api/workspaces/{id}/files/content", g.withHub(g.handleFileContent))
	api.HandleFunc("GET /api/workspaces/{id}/security", g.withHub(g.relaySecurity(http.MethodGet, "/security")))
	api.HandleFunc("PUT /api/workspaces/{id}/security/scope", g.withHub(g.relaySecurity(http.MethodPut, "/security/scope")))
	api.HandleFunc("POST /api/workspaces/{id}/security/run", g.withHub(g.relaySecurity(http.MethodPost, "/security/run")))
	api.HandleFunc("GET /api/workspaces/{id}/security/runs/{rid}", g.withHub(g.relaySecurity(http.MethodGet, "/security/runs/{rid}")))
	api.HandleFunc("POST /api/workspaces/{id}/security/runs/{rid}/cancel", g.withHub(g.relaySecurity(http.MethodPost, "/security/runs/{rid}/cancel")))
	api.HandleFunc("GET /api/workspaces/{id}/security/runs/{rid}/report", g.withHub(g.relaySecurity(http.MethodGet, "/security/runs/{rid}/report")))
	api.HandleFunc("GET /api/workspaces/{id}/security/diff", g.withHub(g.relaySecurity(http.MethodGet, "/security/diff")))
	api.HandleFunc("GET /api/workspaces/{id}/security/graph", g.withHub(g.relaySecurity(http.MethodGet, "/security/graph")))
	api.HandleFunc("GET /api/workspaces/{id}/security/coverage", g.withHub(g.relaySecurity(http.MethodGet, "/security/coverage")))
	api.HandleFunc("GET /api/workspaces/{id}/security/templates", g.withHub(g.relaySecurity(http.MethodGet, "/security/templates")))
	api.HandleFunc("GET /api/workspaces/{id}/security/plans", g.withHub(g.relaySecurity(http.MethodGet, "/security/plans")))
	api.HandleFunc("POST /api/workspaces/{id}/security/plans", g.withHub(g.relaySecurity(http.MethodPost, "/security/plans")))
	api.HandleFunc("GET /api/workspaces/{id}/security/plans/{pid}", g.withHub(g.relaySecurity(http.MethodGet, "/security/plans/{pid}")))
	api.HandleFunc("POST /api/workspaces/{id}/security/plans/{pid}/run", g.withHub(g.relaySecurity(http.MethodPost, "/security/plans/{pid}/run")))
	api.HandleFunc("POST /api/workspaces/{id}/security/plans/{pid}/cancel", g.withHub(g.relaySecurity(http.MethodPost, "/security/plans/{pid}/cancel")))
	api.HandleFunc("GET /api/workspaces/{id}/security/integrations", g.withHub(g.relaySecurity(http.MethodGet, "/security/integrations")))
	api.HandleFunc("POST /api/workspaces/{id}/security/notifications", g.withHub(g.relaySecurity(http.MethodPost, "/security/notifications")))
	api.HandleFunc("DELETE /api/workspaces/{id}/security/notifications/{nid}", g.withHub(g.relaySecurity(http.MethodDelete, "/security/notifications/{nid}")))
	api.HandleFunc("POST /api/workspaces/{id}/security/notifications/{nid}/enable", g.withHub(g.relaySecurity(http.MethodPost, "/security/notifications/{nid}/enable")))
	api.HandleFunc("POST /api/workspaces/{id}/security/notifications/{nid}/disable", g.withHub(g.relaySecurity(http.MethodPost, "/security/notifications/{nid}/disable")))
	api.HandleFunc("POST /api/workspaces/{id}/security/notifications/{nid}/test", g.withHub(g.relaySecurity(http.MethodPost, "/security/notifications/{nid}/test")))
	api.HandleFunc("PUT /api/workspaces/{id}/security/oob", g.withHub(g.relaySecurity(http.MethodPut, "/security/oob")))
	api.HandleFunc("GET /api/workspaces/{id}/security/reference", g.withHub(g.relaySecurity(http.MethodGet, "/security/reference")))
	api.HandleFunc("GET /api/workspaces/{id}/security/reference/{topic}", g.withHub(g.relaySecurity(http.MethodGet, "/security/reference/{topic}")))
	api.HandleFunc("GET /api/workspaces/{id}/security/program", g.withHub(g.relaySecurity(http.MethodGet, "/security/program")))
	api.HandleFunc("PUT /api/workspaces/{id}/security/program", g.withHub(g.relaySecurity(http.MethodPut, "/security/program")))
	api.HandleFunc("POST /api/workspaces/{id}/security/program/sync", g.withHub(g.relaySecurity(http.MethodPost, "/security/program/sync")))
	api.HandleFunc("GET /api/workspaces/{id}/security/runs/{rid}/findings", g.withHub(g.relaySecurity(http.MethodGet, "/security/runs/{rid}/findings")))
	api.HandleFunc("GET /api/workspaces/{id}/security/triage", g.withHub(g.relaySecurity(http.MethodGet, "/security/triage")))
	api.HandleFunc("PUT /api/workspaces/{id}/security/triage/{key}", g.withHub(g.relaySecurity(http.MethodPut, "/security/triage/{key}")))
	api.HandleFunc("PUT /api/workspaces/{id}/security/runs/{rid}/findings/{fid}/triage", g.withHub(g.relaySecurity(http.MethodPut, "/security/runs/{rid}/findings/{fid}/triage")))
	api.HandleFunc("POST /api/workspaces/{id}/security/runs/{rid}/findings/{fid}/validate", g.withHub(g.relaySecurity(http.MethodPost, "/security/runs/{rid}/findings/{fid}/validate")))
	api.HandleFunc("POST /api/workspaces/{id}/security/runs/{rid}/retest", g.withHub(g.relaySecurity(http.MethodPost, "/security/runs/{rid}/retest")))
	api.HandleFunc("GET /api/workspaces/{id}/security/scripts", g.withHub(g.relaySecurity(http.MethodGet, "/security/scripts")))
	api.HandleFunc("PUT /api/workspaces/{id}/security/scripts/{name}", g.withHub(g.relaySecurity(http.MethodPut, "/security/scripts/{name}")))
	api.HandleFunc("DELETE /api/workspaces/{id}/security/scripts/{name}", g.withHub(g.relaySecurity(http.MethodDelete, "/security/scripts/{name}")))
	api.HandleFunc("GET /api/workspaces/{id}/security/traffic", g.withHub(g.relaySecurity(http.MethodGet, "/security/traffic")))
	api.HandleFunc("GET /api/workspaces/{id}/security/traffic/{tid}", g.withHub(g.relaySecurity(http.MethodGet, "/security/traffic/{tid}")))
	api.HandleFunc("DELETE /api/workspaces/{id}/security/traffic/{tid}", g.withHub(g.relaySecurity(http.MethodDelete, "/security/traffic/{tid}")))
	api.HandleFunc("GET /api/workspaces/{id}/security/playbooks", g.withHub(g.relaySecurity(http.MethodGet, "/security/playbooks")))
	api.HandleFunc("POST /api/workspaces/{id}/security/playbooks/select", g.withHub(g.relaySecurity(http.MethodPost, "/security/playbooks/select")))
	api.HandleFunc("POST /api/workspaces/{id}/security/playbooks/feedback", g.withHub(g.relaySecurity(http.MethodPost, "/security/playbooks/feedback")))
	api.HandleFunc("POST /api/workspaces/{id}/security/playbooks/save", g.withHub(g.relaySecurity(http.MethodPost, "/security/playbooks/save")))
	api.HandleFunc("GET /api/workspaces/{id}/security/playbooks/evolve", g.withHub(g.relaySecurity(http.MethodGet, "/security/playbooks/evolve")))
	api.HandleFunc("GET /api/workspaces/{id}/security/playbooks/benchmark", g.withHub(g.relaySecurity(http.MethodGet, "/security/playbooks/benchmark")))
	api.HandleFunc("GET /api/workspaces/{id}/security/playbooks/candidates", g.withHub(g.relaySecurity(http.MethodGet, "/security/playbooks/candidates")))
	api.HandleFunc("POST /api/workspaces/{id}/security/playbooks/candidates/{cid}/promote", g.withHub(g.relaySecurity(http.MethodPost, "/security/playbooks/candidates/{cid}/promote")))
	api.HandleFunc("POST /api/workspaces/{id}/security/playbooks/candidates/{cid}/reject", g.withHub(g.relaySecurity(http.MethodPost, "/security/playbooks/candidates/{cid}/reject")))
	api.HandleFunc("POST /api/workspaces/{id}/security/playbooks/{pid}/rollback", g.withHub(g.relaySecurity(http.MethodPost, "/security/playbooks/{pid}/rollback")))
	api.HandleFunc("GET /api/workspaces/{id}/security/opplan", g.withHub(g.relaySecurity(http.MethodGet, "/security/opplan")))
	api.HandleFunc("POST /api/workspaces/{id}/security/opplan/build", g.withHub(g.relaySecurity(http.MethodPost, "/security/opplan/build")))
	api.HandleFunc("POST /api/workspaces/{id}/security/opplan/refresh", g.withHub(g.relaySecurity(http.MethodPost, "/security/opplan/refresh")))
	api.HandleFunc("POST /api/workspaces/{id}/security/opplan/update", g.withHub(g.relaySecurity(http.MethodPost, "/security/opplan/update")))
	api.HandleFunc("GET /api/workspaces/{id}/security/chains", g.withHub(g.relaySecurity(http.MethodGet, "/security/chains")))
	api.HandleFunc("GET /api/workspaces/{id}/security/audit", g.withHub(g.relaySecurity(http.MethodGet, "/security/audit")))
	api.HandleFunc("GET /api/workspaces/{id}/security/kill-switch", g.withHub(g.relaySecurity(http.MethodGet, "/security/kill-switch")))
	api.HandleFunc("POST /api/workspaces/{id}/security/kill-switch", g.withHub(g.relaySecurity(http.MethodPost, "/security/kill-switch")))
	api.HandleFunc("GET /api/workspaces/{id}/debug", g.withHub(g.relayDebug(http.MethodGet, "/debug")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/cases", g.withHub(g.relayDebug(http.MethodGet, "/debug/cases")))
	api.HandleFunc("POST /api/workspaces/{id}/debug/cases", g.withHub(g.relayDebug(http.MethodPost, "/debug/cases")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/cases/{cid}", g.withHub(g.relayDebug(http.MethodGet, "/debug/cases/{cid}")))
	api.HandleFunc("PUT /api/workspaces/{id}/debug/cases/{cid}", g.withHub(g.relayDebug(http.MethodPut, "/debug/cases/{cid}")))
	api.HandleFunc("DELETE /api/workspaces/{id}/debug/cases/{cid}", g.withHub(g.relayDebug(http.MethodDelete, "/debug/cases/{cid}")))
	api.HandleFunc("POST /api/workspaces/{id}/debug/cases/{cid}/notes", g.withHub(g.relayDebug(http.MethodPost, "/debug/cases/{cid}/notes")))
	api.HandleFunc("POST /api/workspaces/{id}/debug/cases/{cid}/evidence", g.withHub(g.relayDebug(http.MethodPost, "/debug/cases/{cid}/evidence")))
	api.HandleFunc("POST /api/workspaces/{id}/debug/cases/{cid}/hypotheses", g.withHub(g.relayDebug(http.MethodPost, "/debug/cases/{cid}/hypotheses")))
	api.HandleFunc("PUT /api/workspaces/{id}/debug/cases/{cid}/hypotheses/{hid}", g.withHub(g.relayDebug(http.MethodPut, "/debug/cases/{cid}/hypotheses/{hid}")))
	api.HandleFunc("PUT /api/workspaces/{id}/debug/cases/{cid}/root-cause", g.withHub(g.relayDebug(http.MethodPut, "/debug/cases/{cid}/root-cause")))
	api.HandleFunc("PUT /api/workspaces/{id}/debug/cases/{cid}/fix", g.withHub(g.relayDebug(http.MethodPut, "/debug/cases/{cid}/fix")))
	api.HandleFunc("POST /api/workspaces/{id}/debug/cases/{cid}/runs", g.withHub(g.relayDebug(http.MethodPost, "/debug/cases/{cid}/runs")))
	api.HandleFunc("POST /api/workspaces/{id}/debug/runs", g.withHub(g.relayDebug(http.MethodPost, "/debug/runs")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/cases/{cid}/report", g.withHub(g.relayDebug(http.MethodGet, "/debug/cases/{cid}/report")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/cases/{cid}/similar", g.withHub(g.relayDebug(http.MethodGet, "/debug/cases/{cid}/similar")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/runs", g.withHub(g.relayDebug(http.MethodGet, "/debug/runs")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/runs/{rid}", g.withHub(g.relayDebug(http.MethodGet, "/debug/runs/{rid}")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/reference", g.withHub(g.relayDebug(http.MethodGet, "/debug/reference")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/reference/{topic}", g.withHub(g.relayDebug(http.MethodGet, "/debug/reference/{topic}")))
	api.HandleFunc("GET /api/workspaces/{id}/debug/dap", g.withHub(g.relayDebug(http.MethodGet, "/debug/dap")))
	api.HandleFunc("GET /api/workspaces/{id}/jobs", g.withHub(g.relayGet("/jobs")))
	api.HandleFunc("GET /api/workspaces/{id}/jobs/{jid}/output", g.withHub(g.handleJobOutput))
	api.HandleFunc("DELETE /api/workspaces/{id}/jobs/{jid}", g.withHub(g.relayDelete("/jobs/{jid}")))
	g.registerSessionActions(api)
	g.registerRemote(api)
	g.registerFileRevert(api)
	g.registerDesign(api)
	g.registerReviews(api)
	g.registerAppActions(api)
	g.registerSpecs(api)
	g.registerDaemon(api)
	g.registerManage(api)
	g.registerDots(api)
	g.registerDotsAutomation(api)
	g.registerDotsExtras(api)
	api.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "unknown API endpoint")
	})

	root := http.NewServeMux()
	root.Handle("/api/", g.requireSession(api))
	root.HandleFunc("GET /auth/launch", g.handleLaunch)
	root.HandleFunc("POST /control/launch", g.handleControlLaunch)
	root.HandleFunc("GET /control/ping", g.handleControlPing)
	g.registerDotHook(root)
	root.Handle("/", g.staticHandler())
	return g.secure(root)
}

// secure applies the checks every request passes, signed in or not.
func (g *Gateway) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.hostAllowed(r.Host) {
			writeError(w, http.StatusMisdirectedRequest, "unrecognized Host header")
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy keeps the client to its own origin. Inline styles
// are allowed for syntax highlighting; scripts are not. connect-src admits
// blob: and data: because attached images are read back from those URLs;
// neither reaches the network.
const contentSecurityPolicy = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' blob: data:; worker-src 'self' blob:; " +
	"media-src 'self' blob: https://storage.googleapis.com; " +
	"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// withHub resolves the {id} path value to an open workspace and rewrites
// it to the workspace's current server ID.
func (g *Gateway) withHub(next func(http.ResponseWriter, *http.Request, *hub)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := g.hubFor(r.PathValue("id"))
		if h == nil {
			writeError(w, http.StatusNotFound, "workspace is not open in this web session")
			return
		}
		next(w, r, h)
	}
}

// upstreamPath expands {name} placeholders from the request's path values
// under the workspace prefix.
func upstreamPath(r *http.Request, h *hub, suffix string) string {
	out := "/workspaces/" + url.PathEscape(h.workspaceID()) + suffix
	for _, name := range []string{"sid", "jid", "rid", "connection", "topic", "cid", "hid", "name", "lsp"} {
		out = strings.ReplaceAll(out, "{"+name+"}", url.PathEscape(r.PathValue(name)))
	}
	return out
}

func (g *Gateway) relayGet(suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		q := url.Values{}
		if p := r.URL.Query().Get("path"); p != "" {
			q.Set("path", p)
		}
		g.relay(w, r, http.MethodGet, upstreamPath(r, h, suffix), q, nil)
	}
}

func (g *Gateway) relayPost(suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		g.relay(w, r, http.MethodPost, upstreamPath(r, h, suffix), nil, nil)
	}
}

func (g *Gateway) relayConnectionOAuth(w http.ResponseWriter, r *http.Request, h *hub) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid OAuth request")
		return
	}
	g.relay(w, r, http.MethodPost, upstreamPath(r, h, "/connections/{connection}/oauth"), nil, bytes.NewReader(data))
}

func (g *Gateway) relayConnection(w http.ResponseWriter, r *http.Request, h *hub) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid connection settings")
		return
	}
	g.relay(w, r, http.MethodPost, upstreamPath(r, h, "/connections/{connection}"), nil, bytes.NewReader(data))
}

func (g *Gateway) relayDelete(suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		g.relay(w, r, http.MethodDelete, upstreamPath(r, h, suffix), nil, nil)
	}
}

// relay forwards one request and streams the answer back. Only responses
// that carry no configuration or environment are relayed this way.
func (g *Gateway) relay(w http.ResponseWriter, r *http.Request, method, path string, q url.Values, body io.Reader) {
	g.relayWithTimeout(w, r, method, path, q, body, upstreamTimeout)
}

func (g *Gateway) relayWithTimeout(w http.ResponseWriter, r *http.Request, method, path string, q url.Values, body io.Reader, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	headers := http.Header{}
	if body != nil {
		headers.Set("Content-Type", "application/json")
	}
	rsp, err := g.opts.Upstream.Do(ctx, method, path, q, body, headers)
	if err != nil {
		writeError(w, http.StatusBadGateway, "the Atlas server is unreachable")
		return
	}
	defer rsp.Body.Close()
	if rsp.StatusCode >= 400 {
		writeError(w, rsp.StatusCode, upstreamMessage(rsp))
		return
	}
	if ct := rsp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(rsp.StatusCode)
	_, _ = io.Copy(w, rsp.Body)
}

// writeUpstreamError reports a failed server call to the browser.
func writeUpstreamError(w http.ResponseWriter, err error) {
	var ue *upstreamError
	if errors.As(err, &ue) {
		status := ue.Status
		if status < 400 {
			status = http.StatusBadGateway
		}
		writeError(w, status, ue.Message)
		return
	}
	writeError(w, http.StatusBadGateway, err.Error())
}

// --- Workspaces ---

// workspaceView is the browser's view of a workspace: no configuration,
// credentials or environment variables, which the server's own workspace
// object carries.
type workspaceView struct {
	ID             string `json:"id"`
	Path           string `json:"path"`
	Name           string `json:"name"`
	Connected      bool   `json:"connected"`
	ServerVersion  string `json:"server_version,omitempty"`
	UsageProfile   string `json:"usage_profile,omitempty"`
	AgentReady     bool   `json:"agent_ready"`
	Configured     bool   `json:"configured"`
	PermissionMode string `json:"permission_mode,omitempty"`
}

func (g *Gateway) describe(ctx context.Context, h *hub) (workspaceView, error) {
	id := h.workspaceID()
	var ws proto.Workspace
	if err := g.getJSON(ctx, "/workspaces/"+url.PathEscape(id), nil, &ws); err != nil {
		return workspaceView{}, err
	}
	view := workspaceView{
		ID:            id,
		Path:          h.path,
		Name:          baseName(h.path),
		ServerVersion: ws.Version,
		UsageProfile:  ws.UsageProfile,
		Configured:    ws.Config != nil && ws.Config.IsConfigured(),
	}
	h.mu.Lock()
	view.Connected = h.connected
	h.mu.Unlock()
	var info proto.AgentInfo
	if err := g.getJSON(ctx, "/workspaces/"+url.PathEscape(id)+"/agent", nil, &info); err == nil {
		view.AgentReady = info.IsReady
	}
	var mode proto.PermissionModeRequest
	if err := g.getJSON(ctx, "/workspaces/"+url.PathEscape(id)+"/permissions/mode", nil, &mode); err == nil {
		view.PermissionMode = mode.Mode
	}
	return view, nil
}

func (g *Gateway) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	s, _ := g.browserSessionFor(r)
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var server proto.VersionInfo
	serverErr := g.getJSON(ctx, "/version", nil, &server)
	workspaces := []workspaceView{}
	for _, h := range g.openHubs() {
		if v, err := g.describe(ctx, h); err == nil {
			workspaces = append(workspaces, v)
		}
	}
	out := map[string]any{
		"csrf":       s.csrf,
		"instance":   g.instance,
		"version":    g.opts.Version,
		"started_at": g.startedAt.UnixMilli(),
		"server": map[string]any{
			"address":   g.opts.ServerAddress,
			"reachable": serverErr == nil,
			"version":   server.Version,
			"platform":  server.Platform,
		},
		"workspaces": workspaces,
	}
	writeJSON(w, http.StatusOK, out)
}

func (g *Gateway) handleProjects(w http.ResponseWriter, _ *http.Request) {
	projects := []Project{}
	if g.opts.RecentProjects != nil {
		projects = append(projects, g.opts.RecentProjects()...)
	}
	writeJSON(w, http.StatusOK, projects)
}

func (g *Gateway) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	out := []workspaceView{}
	for _, h := range g.openHubs() {
		if v, err := g.describe(ctx, h); err == nil {
			out = append(out, v)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (g *Gateway) handleOpenWorkspace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	h, err := g.openWorkspace(ctx, strings.TrimSpace(req.Path))
	if err != nil {
		var ue *upstreamError
		if errors.As(err, &ue) {
			writeUpstreamError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	view, err := g.describe(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (g *Gateway) handleGetWorkspace(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	view, err := g.describe(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (g *Gateway) handleCloseWorkspace(w http.ResponseWriter, r *http.Request) {
	if !g.closeWorkspace(r.PathValue("id")) {
		writeError(w, http.StatusNotFound, "workspace is not open in this web session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Events ---

func (g *Gateway) handleStatus(w http.ResponseWriter, _ *http.Request, h *hub) {
	writeJSON(w, http.StatusOK, h.status())
}

func (g *Gateway) handleEvents(w http.ResponseWriter, r *http.Request, h *hub) {
	rc := http.NewResponseController(w)
	var after uint64
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		after, _ = strconv.ParseUint(v, 10, 64)
	} else if v := r.URL.Query().Get("after"); v != "" {
		after, _ = strconv.ParseUint(v, 10, 64)
	}
	if inst := r.URL.Query().Get("instance"); inst != "" && inst != g.instance {
		// The tab's sequence numbers came from another gateway process.
		after = ^uint64(0)
	}
	sub, replay, resync, seq := h.subscribe(after)
	defer h.unsubscribe(sub)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	var frame bytes.Buffer
	write := func(ev hubEvent, withID bool) bool {
		data := ev.jsonBytes()
		frame.Reset()
		if withID {
			fmt.Fprintf(&frame, "id: %d\n", ev.Seq)
		}
		frame.WriteString("data: ")
		frame.Write(data)
		frame.WriteString("\n\n")
		if _, err := w.Write(frame.Bytes()); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	hello := hubEvent{Seq: seq, Type: "hello"}
	hello.Payload, _ = json.Marshal(map[string]any{"instance": g.instance, "seq": seq, "workspace_id": h.workspaceID(), "resync": resync})
	if !write(hello, false) {
		return
	}
	sideChats := wantsSideChats(r)
	for _, ev := range replay {
		if !sideChats && isSideChatEvent(ev) {
			continue
		}
		if !write(ev, true) {
			return
		}
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-g.ctx.Done():
			return
		case <-sub.done:
			// Dropped for falling behind; the browser reconnects and
			// resumes from the ring.
			return
		case <-heartbeat.C:
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		case ev := <-sub.ch:
			if !sideChats && isSideChatEvent(ev) {
				continue
			}
			if !write(ev, true) {
				return
			}
		}
	}
}

// --- Sessions ---

func (g *Gateway) handleListSessions(w http.ResponseWriter, r *http.Request, h *hub) {
	// The desktop app shows side chats in its side panel and asks for them;
	// the web client, Dots and the terminal never see them.
	var include url.Values
	if wantsSideChats(r) {
		include = url.Values{"include_side": []string{"1"}}
	}
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		query := url.Values{"q": []string{q}}
		if include != nil {
			query.Set("include_side", "1")
		}
		g.relay(w, r, http.MethodGet, upstreamPath(r, h, "/sessions/search"), query, nil)
		return
	}
	g.relay(w, r, http.MethodGet, upstreamPath(r, h, "/sessions"), include, nil)
}

func (g *Gateway) handleCreateSession(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		Title string `json:"title"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "New Session"
	}
	body, _ := json.Marshal(map[string]string{"title": truncateRunes(title, 200)})
	g.relay(w, r, http.MethodPost, upstreamPath(r, h, "/sessions"), nil, bytes.NewReader(body))
}

func (g *Gateway) handleRenameSession(w http.ResponseWriter, r *http.Request, h *hub) {
	var req proto.SessionRename
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	body, _ := json.Marshal(req)
	g.relay(w, r, http.MethodPost, upstreamPath(r, h, "/sessions/{sid}/title"), nil, bytes.NewReader(body))
}

func (g *Gateway) handleWorkflow(w http.ResponseWriter, r *http.Request, h *hub) {
	q := url.Values{"client_id": []string{g.opts.Upstream.ClientID()}}
	g.relay(w, r, http.MethodGet, upstreamPath(r, h, "/sessions/{sid}/workflow"), q, nil)
}

// promptRequest is a prompt from the browser. RunID makes it idempotent:
// a client that lost the acknowledgement retries with the same RunID and
// the server starts the run once.
//
// FollowUp sends a message written while the session's turn is running
// into that turn, as the terminal does, instead of queueing it as a turn of
// its own. It carries no RunID: the server folds only prompts without one
// into the active turn. With no turn running it simply starts one.
type promptRequest struct {
	Prompt      string             `json:"prompt"`
	RunID       string             `json:"run_id"`
	FollowUp    bool               `json:"follow_up,omitempty"`
	Attachments []proto.Attachment `json:"attachments,omitempty"`
}

func (g *Gateway) handlePrompt(w http.ResponseWriter, r *http.Request, h *hub) {
	var req promptRequest
	if !decodeJSON(w, r, maxPromptBody, &req) {
		return
	}
	if strings.TrimSpace(req.Prompt) == "" && len(req.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "prompt is empty")
		return
	}
	if utf8.RuneCountInString(req.Prompt) > maxPromptChars {
		writeError(w, http.StatusRequestEntityTooLarge, "prompt is too long")
		return
	}
	if req.FollowUp {
		req.RunID = ""
	} else if _, err := uuid.Parse(req.RunID); err != nil {
		writeError(w, http.StatusBadRequest, "run_id must be a UUID")
		return
	}
	if len(req.Attachments) > maxAttachments {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("at most %d attachments per message", maxAttachments))
		return
	}
	total := 0
	for i, a := range req.Attachments {
		if len(a.Content) > maxAttachmentBytes {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("%s is larger than %d MB", a.FileName, maxAttachmentBytes>>20))
			return
		}
		total += len(a.Content)
		// The browser has no path on the computer running Atlas; the name
		// is all it can honestly supply.
		name := baseName(a.FileName)
		if name == "" {
			name = "attachment"
		}
		mimeType := message.NormalizeAttachmentMime(a.MimeType, name)
		if !message.AllowedAttachment(mimeType, name) || message.IsExecutableContent(a.Content) {
			writeError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("%s: executable files and active SVG cannot be attached", name))
			return
		}
		req.Attachments[i].FileName = name
		req.Attachments[i].FilePath = name
		req.Attachments[i].MimeType = mimeType
	}
	if total > maxAttachmentsTotal {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("attachments exceed %d MB in total", maxAttachmentsTotal>>20))
		return
	}
	body, err := json.Marshal(proto.AgentMessage{
		SessionID:   r.PathValue("sid"),
		RunID:       req.RunID,
		Prompt:      req.Prompt,
		Attachments: req.Attachments,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	rsp, err := g.opts.Upstream.Do(ctx, http.MethodPost, upstreamPath(r, h, "/agent"), nil, bytes.NewReader(body), http.Header{"Content-Type": []string{"application/json"}})
	if err != nil {
		writeError(w, http.StatusBadGateway, "the Atlas server is unreachable")
		return
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusAccepted {
		writeError(w, rsp.StatusCode, upstreamMessage(rsp))
		return
	}
	h.scheduleStatus(r.PathValue("sid"))
	writeJSON(w, http.StatusAccepted, map[string]any{
		"run_id":    req.RunID,
		"duplicate": rsp.Header.Get("X-Atlas-Run-Duplicate") == "1",
	})
}

func (g *Gateway) handleShell(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		Command string `json:"command"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if strings.TrimSpace(req.Command) == "" {
		writeError(w, http.StatusBadRequest, "command is empty")
		return
	}
	body, _ := json.Marshal(proto.ShellCommandRequest{Command: req.Command, TermWidth: 120})
	// A command may legitimately run for a while; it is bounded by the
	// server's own shell timeout rather than the usual relay timeout.
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	rsp, err := g.opts.Upstream.Do(ctx, http.MethodPost, upstreamPath(r, h, "/agent/sessions/{sid}/shell"), nil, bytes.NewReader(body), http.Header{"Content-Type": []string{"application/json"}})
	if err != nil {
		writeError(w, http.StatusBadGateway, "the Atlas server is unreachable")
		return
	}
	defer rsp.Body.Close()
	if rsp.StatusCode >= 400 {
		writeError(w, rsp.StatusCode, upstreamMessage(rsp))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rsp.StatusCode)
	_, _ = io.Copy(w, rsp.Body)
}

// --- Permissions and questions ---

func (g *Gateway) handlePending(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	id := url.PathEscape(h.workspaceID())
	permissions := []proto.PermissionRequest{}
	questions := []proto.QuestionRequest{}
	if err := g.getJSON(ctx, "/workspaces/"+id+"/permissions/pending", nil, &permissions); err != nil {
		writeUpstreamError(w, err)
		return
	}
	if err := g.getJSON(ctx, "/workspaces/"+id+"/questions/pending", nil, &questions); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissions": permissions, "questions": questions})
}

// handlePermission resolves a pending permission request. The request is
// looked up on the server by ID instead of being taken from the browser,
// so the browser can only decide on what is actually pending.
func (g *Gateway) handlePermission(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		Action string `json:"action"`
		// Feedback is the comment sent with a deny: what to change.
		Feedback string `json:"feedback"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	action := proto.PermissionAction(req.Action)
	switch action {
	case proto.PermissionAllow, proto.PermissionAllowForSession, proto.PermissionDeny:
	default:
		writeError(w, http.StatusBadRequest, "action must be allow, allow_session or deny")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	id := url.PathEscape(h.workspaceID())
	var pending []proto.PermissionRequest
	if err := g.getJSON(ctx, "/workspaces/"+id+"/permissions/pending", nil, &pending); err != nil {
		writeUpstreamError(w, err)
		return
	}
	var target *proto.PermissionRequest
	for i := range pending {
		if pending[i].ID == r.PathValue("pid") {
			target = &pending[i]
		}
	}
	if target == nil {
		// Answered elsewhere, or withdrawn because its run ended.
		writeJSON(w, http.StatusOK, map[string]any{"resolved": false})
		return
	}
	var out proto.PermissionGrantResponse
	if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+id+"/permissions/grant", nil, proto.PermissionGrant{Permission: *target, Action: action, Feedback: req.Feedback}, &out); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resolved": out.Resolved})
}

func (g *Gateway) handleAnswer(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		Responses []proto.QuestionResponse `json:"responses"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var out proto.QuestionAnswerResponse
	answer := proto.QuestionAnswer{BatchRequestID: r.PathValue("qid"), Responses: req.Responses}
	if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+url.PathEscape(h.workspaceID())+"/questions/answer", nil, answer, &out); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resolved": out.Resolved})
}

func (g *Gateway) handleCancelQuestion(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var out proto.QuestionAnswerResponse
	body := proto.QuestionCancel{BatchRequestID: r.PathValue("qid")}
	if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+url.PathEscape(h.workspaceID())+"/questions/cancel", nil, body, &out); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resolved": out.Resolved})
}

// handleJobOutput relays a background job's output. The server only shows
// it to an attached client, which the gateway is.
func (g *Gateway) handleJobOutput(w http.ResponseWriter, r *http.Request, h *hub) {
	q := url.Values{"client_id": []string{g.opts.Upstream.ClientID()}}
	g.relay(w, r, http.MethodGet, upstreamPath(r, h, "/jobs/{jid}/output"), q, nil)
}

// --- Files ---

func (g *Gateway) handleFileContent(w http.ResponseWriter, r *http.Request, h *hub) {
	q := url.Values{"path": []string{r.URL.Query().Get("path")}}
	maxBytes := defaultFileReadBytes
	if v := r.URL.Query().Get("max_bytes"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxBytes = n
		}
	}
	q.Set("max_bytes", strconv.Itoa(maxBytes))
	g.relay(w, r, http.MethodGet, upstreamPath(r, h, "/files/content"), q, nil)
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, proto.Error{Message: msg})
}

// decodeJSON reads a bounded JSON body, answering the request itself on
// failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "malformed JSON body")
		return false
	}
	return true
}

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func baseName(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func equalFoldPath(a, b string) bool { return strings.EqualFold(a, b) }

// wantsSideChats reports whether the client is the desktop app, which shows
// side chats in its side panel and says so with side=1.
func wantsSideChats(r *http.Request) bool {
	return r.URL.Query().Get("side") == "1"
}

// isSideChatEvent reports whether an event is about a side chat's session.
func isSideChatEvent(ev hubEvent) bool {
	if ev.Type != "session" {
		return false
	}
	var env struct {
		Payload struct {
			Tags []string `json:"tags"`
		} `json:"payload"`
	}
	if json.Unmarshal(ev.Payload, &env) != nil {
		return false
	}
	return session.IsSideChat(session.Session{Tags: env.Payload.Tags})
}

// handleMCPApp relays the page an MCP tool offers. Only the tool name is
// forwarded.
func (g *Gateway) handleMCPApp(w http.ResponseWriter, r *http.Request, h *hub) {
	tool := r.URL.Query().Get("tool")
	if tool == "" || len(tool) > 256 {
		writeError(w, http.StatusBadRequest, "tool is required")
		return
	}
	g.relay(w, r, http.MethodGet, upstreamPath(r, h, "/mcp/app"), url.Values{"tool": {tool}}, nil)
}

// handleMCPAppCall relays a page's tool call. The body is bounded and only the
// three known fields are forwarded.
func (g *Gateway) handleMCPAppCall(w http.ResponseWriter, r *http.Request, h *hub) {
	var req proto.MCPAppCall
	if !decodeJSON(w, r, 128<<10, &req) {
		return
	}
	if req.Tool == "" || req.Call == "" {
		writeError(w, http.StatusBadRequest, "tool and call are required")
		return
	}
	data, err := json.Marshal(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	g.relay(w, r, http.MethodPost, upstreamPath(r, h, "/mcp/app/call"), nil, bytes.NewReader(data))
}
