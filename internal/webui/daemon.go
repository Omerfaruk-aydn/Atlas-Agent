package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/daemon"
)

func decodeStrictJSON(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("body must contain a single JSON object")
	}
	return nil
}

const daemonGatewayBody = 2 << 20

// registerDaemon exposes the local daemon's Mission Control API through the
// authenticated gateway. The gateway never holds daemon state; each request
// resolves the loopback endpoint from the daemon state file.
func (g *Gateway) registerDaemon(api *http.ServeMux) {
	api.HandleFunc("GET /api/daemon/status", g.handleDaemonStatus)
	api.HandleFunc("GET /api/daemon/jobs", g.handleDaemonListJobs)
	api.HandleFunc("POST /api/daemon/jobs", g.handleDaemonSubmitJob)
	api.HandleFunc("GET /api/daemon/jobs/{jid}", g.handleDaemonGetJob)
	api.HandleFunc("GET /api/daemon/jobs/{jid}/events", g.handleDaemonEvents)
	api.HandleFunc("GET /api/daemon/jobs/{jid}/logs", g.handleDaemonLogs)
	api.HandleFunc("POST /api/daemon/jobs/{jid}/cancel", g.handleDaemonJobAction("cancel"))
	api.HandleFunc("POST /api/daemon/jobs/{jid}/pause", g.handleDaemonJobAction("pause"))
	api.HandleFunc("POST /api/daemon/jobs/{jid}/resume", g.handleDaemonJobAction("resume"))
	api.HandleFunc("POST /api/daemon/jobs/{jid}/retry", g.handleDaemonJobAction("retry"))
	api.HandleFunc("DELETE /api/daemon/jobs/{jid}", g.handleDaemonDeleteJob)
}

func (g *Gateway) daemonClient() (*daemon.Client, error) {
	return daemon.ClientForDir("")
}

func writeDaemonGatewayError(w http.ResponseWriter, err error) {
	var apiErr *daemon.APIError
	switch {
	case errors.As(err, &apiErr):
		status := apiErr.Status
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		writeError(w, status, apiErr.Message)
	case errors.Is(err, daemon.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusServiceUnavailable, err.Error())
	}
}

func (g *Gateway) handleDaemonStatus(w http.ResponseWriter, r *http.Request) {
	client, err := g.daemonClient()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err := client.Health(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "daemon is not reachable")
		return
	}
	stats, err := client.Stats(r.Context())
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"running": true, "addr": client.Addr, "stats": stats,
	})
}

func (g *Gateway) handleDaemonListJobs(w http.ResponseWriter, r *http.Request) {
	client, err := g.daemonClient()
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	q := r.URL.Query()
	filter := daemon.ListFilter{Workspace: q.Get("workspace")}
	if raw := strings.TrimSpace(q.Get("status")); raw != "" {
		filter.Status = daemon.Status(strings.ToLower(raw))
		if !filter.Status.Valid() {
			writeError(w, http.StatusBadRequest, "unknown status filter")
			return
		}
	}
	if raw := q.Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			filter.Limit = n
		}
	}
	if raw := q.Get("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			filter.Offset = n
		}
	}
	jobs, err := client.ListJobs(r.Context(), filter)
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "count": len(jobs)})
}

func (g *Gateway) handleDaemonSubmitJob(w http.ResponseWriter, r *http.Request) {
	client, err := g.daemonClient()
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, daemonGatewayBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid job request")
		return
	}
	var req daemon.SubmitRequest
	if err := decodeStrictJSON(data, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid job request: "+err.Error())
		return
	}
	job, created, err := client.Submit(r.Context(), req)
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"job": job, "created": created})
}

func (g *Gateway) handleDaemonGetJob(w http.ResponseWriter, r *http.Request) {
	client, err := g.daemonClient()
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	job, err := client.GetJob(r.Context(), r.PathValue("jid"))
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (g *Gateway) handleDaemonEvents(w http.ResponseWriter, r *http.Request) {
	client, err := g.daemonClient()
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	events, err := client.Events(r.Context(), r.PathValue("jid"), limit)
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (g *Gateway) handleDaemonLogs(w http.ResponseWriter, r *http.Request) {
	client, err := g.daemonClient()
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	tail := 64 << 10
	if raw := r.URL.Query().Get("tail"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			tail = n
		}
	}
	logs, err := client.Logs(r.Context(), r.PathValue("jid"), tail)
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, logs)
}

func (g *Gateway) handleDaemonJobAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		client, err := g.daemonClient()
		if err != nil {
			writeDaemonGatewayError(w, err)
			return
		}
		id := r.PathValue("jid")
		var job daemon.Job
		switch action {
		case "cancel":
			var body struct {
				Reason string `json:"reason"`
			}
			if r.ContentLength != 0 {
				data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
				if err != nil {
					writeError(w, http.StatusBadRequest, "invalid cancel request")
					return
				}
				if len(strings.TrimSpace(string(data))) > 0 {
					if err := decodeStrictJSON(data, &body); err != nil {
						writeError(w, http.StatusBadRequest, "invalid cancel request: "+err.Error())
						return
					}
				}
			}
			job, err = client.Cancel(r.Context(), id, body.Reason)
		case "pause":
			job, err = client.Pause(r.Context(), id)
		case "resume":
			job, err = client.Resume(r.Context(), id)
		case "retry":
			job, err = client.Retry(r.Context(), id)
		default:
			writeError(w, http.StatusNotFound, "unknown daemon action")
			return
		}
		if err != nil {
			writeDaemonGatewayError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"job": job})
	}
}

func (g *Gateway) handleDaemonDeleteJob(w http.ResponseWriter, r *http.Request) {
	client, err := g.daemonClient()
	if err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	if err := client.Delete(r.Context(), r.PathValue("jid")); err != nil {
		writeDaemonGatewayError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
