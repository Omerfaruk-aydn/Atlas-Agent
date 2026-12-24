package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
)

const (
	desktopPlanRelayMaxBytes = 2 << 20
	desktopPlanRelayMaxEvent = 64 << 10
)

// handleDesktopPlan is registered by the parent behind withHub and the
// gateway's existing session/CSRF checks. No credentials are sent to the UI.
func (g *Gateway) handleDesktopPlan(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), agent.DesktopPlanTimeout)
	defer cancel()
	rc := http.NewResponseController(w)
	if deadline, ok := ctx.Deadline(); ok {
		_ = rc.SetReadDeadline(deadline)
	}
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST is required")
		return
	}
	if r.ContentLength > agent.DesktopPlanMaxBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "desktop plan request is too large")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agent.DesktopPlanMaxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "desktop plan request is too large")
		} else {
			writeError(w, http.StatusBadRequest, "invalid desktop plan request")
		}
		return
	}
	var req struct {
		Prompt string `json:"prompt"`
		Image  string `json:"image"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid desktop plan request")
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF || len(req.Prompt) > agent.DesktopPlanMaxPromptBytes || strings.TrimSpace(req.Prompt) == "" || req.Image == "" || len(req.Image) > base64.StdEncoding.EncodedLen(agent.DesktopPlanMaxImageBytes) {
		writeError(w, http.StatusBadRequest, "invalid desktop plan request")
		return
	}
	rsp, err := g.opts.Upstream.Do(ctx, http.MethodPost, upstreamPath(r, h, "/sessions/{sid}/desktop-plan"), nil, bytes.NewReader(data), http.Header{
		"Content-Type": {"application/json"},
		"Accept":       {"text/event-stream"},
	})
	if err != nil || rsp == nil || rsp.Body == nil {
		if rsp != nil && rsp.Body != nil {
			_ = rsp.Body.Close()
		}
		writeError(w, http.StatusBadGateway, "desktop planner is unreachable")
		return
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusOK {
		status, safe := desktopPlanUpstreamError(rsp.StatusCode)
		// Never forward upstream error bodies, headers, URLs, or credentials.
		writeError(w, status, safe)
		return
	}
	ct, _, err := mime.ParseMediaType(rsp.Header.Get("Content-Type"))
	if err != nil || ct != "text/event-stream" {
		writeError(w, http.StatusBadGateway, "desktop planner returned an invalid stream")
		return
	}
	if ctx.Err() != nil {
		return
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = rc.SetWriteDeadline(deadline)
	}
	streamStopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(streamStopped)
		_ = rc.SetWriteDeadline(time.Now())
		_ = rsp.Body.Close()
	})
	defer func() {
		if !stop() {
			<-streamStopped
		}
		_ = rc.SetWriteDeadline(time.Time{})
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return
	}
	buf := make([]byte, 4096)
	total, eventBytes, emptyReads := 0, 0, 0
	var previous byte
	for ctx.Err() == nil {
		n, readErr := rsp.Body.Read(buf)
		if ctx.Err() != nil {
			return
		}
		if n > 0 {
			emptyReads = 0
			total += n
			if total > desktopPlanRelayMaxBytes {
				return
			}
			// Track blank-line event boundaries across chunks, including CRLF.
			// Forward raw bytes only; never buffer an unbounded upstream event.
			for _, b := range buf[:n] {
				eventBytes++
				if eventBytes > desktopPlanRelayMaxEvent {
					return
				}
				if b == '\n' && previous == '\n' {
					eventBytes = 0
				}
				if b != '\r' {
					previous = b
				}
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		} else if readErr == nil {
			emptyReads++
			if emptyReads >= 16 {
				return
			}
		}
		if readErr != nil {
			return
		}
	}
}

func desktopPlanUpstreamError(status int) (int, string) {
	switch status {
	case http.StatusPaymentRequired:
		return status, agent.ErrDesktopPlanBudget.Error()
	case http.StatusForbidden:
		return status, "computer-use must be explicitly enabled before desktop planning"
	case http.StatusNotFound:
		return status, "workspace or session was not found"
	case http.StatusBadRequest:
		return status, "invalid desktop plan request"
	case http.StatusRequestEntityTooLarge:
		return status, "desktop plan request is too large"
	case http.StatusUnprocessableEntity:
		return status, "the selected Atlas model cannot plan from images"
	case http.StatusConflict:
		return status, "desktop planner is not available while the workspace is closing"
	case http.StatusTooManyRequests:
		return status, "desktop planner is temporarily unavailable"
	case http.StatusGatewayTimeout:
		return status, "desktop planning timed out"
	case http.StatusServiceUnavailable:
		return status, "desktop planner is unavailable"
	default:
		return http.StatusBadGateway, "desktop planning failed; check the selected Atlas account"
	}
}
