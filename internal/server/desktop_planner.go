package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/backend"
)

// handlePostWorkspaceDesktopPlan serves the externally authenticated route
// POST /v1/workspaces/{id}/sessions/{sid}/desktop-plan. Route registration is
// deliberately left to the parent router.
func (c *controllerV1) handlePostWorkspaceDesktopPlan(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), agent.DesktopPlanTimeout)
	defer cancel()
	rc := http.NewResponseController(w)
	if deadline, ok := ctx.Deadline(); ok {
		_ = rc.SetReadDeadline(deadline)
	}
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		jsonError(w, http.StatusMethodNotAllowed, "POST is required")
		return
	}
	if r.ContentLength > agent.DesktopPlanMaxBodyBytes {
		jsonError(w, http.StatusRequestEntityTooLarge, "desktop plan request is too large")
		return
	}
	var req struct {
		Prompt string `json:"prompt"`
		Image  string `json:"image"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, agent.DesktopPlanMaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		desktopPlanBodyError(w, err)
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		desktopPlanBodyError(w, err)
		return
	}
	if len(req.Image) > base64.StdEncoding.EncodedLen(agent.DesktopPlanMaxImageBytes) || strings.ContainsAny(req.Image, " \t\r\n") {
		jsonError(w, http.StatusBadRequest, "image must be bounded base64 JPEG data")
		return
	}
	image, err := base64.StdEncoding.Strict().DecodeString(req.Image)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "image must be base64 JPEG data")
		return
	}
	if err := agent.ValidateDesktopPlanInput(req.Prompt, image); err != nil {
		jsonError(w, http.StatusBadRequest, agent.ErrDesktopPlanInput.Error())
		return
	}
	id, sid := r.PathValue("id"), r.PathValue("sid")
	if err := c.backend.PreflightDesktopPlan(ctx, id, sid); err != nil {
		status, safe := desktopPlanError(err)
		jsonError(w, status, safe)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = rc.SetWriteDeadline(deadline)
	}
	writeStopped := make(chan struct{})
	stopWrite := context.AfterFunc(ctx, func() {
		defer close(writeStopped)
		_ = rc.SetWriteDeadline(time.Now())
	})
	defer func() {
		if !stopWrite() {
			<-writeStopped
		}
		_ = rc.SetWriteDeadline(time.Time{})
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return
	}
	writeEvent := func(event any) error {
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return err
		}
		return rc.Flush()
	}
	var sent int
	err = c.backend.StreamDesktopPlan(ctx, id, sid, req.Prompt, image, func(text string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !utf8.ValidString(text) || len(text) > agent.DesktopPlanMaxTextBytes-sent {
			return agent.ErrDesktopPlanOutputLimit
		}
		sent += len(text)
		// Bound individual SSE events independently of provider chunk size.
		for text != "" {
			n := min(len(text), 4096)
			for n < len(text) && !utf8.RuneStart(text[n]) {
				n--
			}
			if err := writeEvent(struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}{"text", text[:n]}); err != nil {
				cancel()
				return err
			}
			text = text[n:]
		}
		return nil
	})
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		_, safe := desktopPlanError(err)
		_ = writeEvent(struct {
			Type  string `json:"type"`
			Error string `json:"error"`
		}{"error", safe})
		return
	}
	_ = writeEvent(struct {
		Type string `json:"type"`
	}{"done"})
}

func desktopPlanBodyError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		jsonError(w, http.StatusRequestEntityTooLarge, "desktop plan request is too large")
		return
	}
	jsonError(w, http.StatusBadRequest, "invalid desktop plan request")
}

// Only fixed, allowlisted diagnostics cross the provider-to-client boundary.
func desktopPlanError(err error) (int, string) {
	switch {
	case errors.Is(err, backend.ErrDesktopPlanDisabled):
		return http.StatusForbidden, backend.ErrDesktopPlanDisabled.Error()
	case errors.Is(err, backend.ErrWorkspaceNotFound), errors.Is(err, backend.ErrDesktopPlanSession):
		return http.StatusNotFound, "workspace or session was not found"
	case errors.Is(err, backend.ErrWorkspaceClosing):
		return http.StatusConflict, "workspace is closing"
	case errors.Is(err, agent.ErrDesktopPlanImages):
		return http.StatusUnprocessableEntity, agent.ErrDesktopPlanImages.Error()
	case errors.Is(err, agent.ErrDesktopPlanUnavailable):
		return http.StatusServiceUnavailable, agent.ErrDesktopPlanUnavailable.Error()
	case errors.Is(err, agent.ErrDesktopPlanInput):
		return http.StatusBadRequest, agent.ErrDesktopPlanInput.Error()
	case errors.Is(err, agent.ErrDesktopPlanToolCall):
		return http.StatusBadGateway, agent.ErrDesktopPlanToolCall.Error()
	case errors.Is(err, agent.ErrDesktopPlanOutputLimit):
		return http.StatusBadGateway, agent.ErrDesktopPlanOutputLimit.Error()
	case errors.Is(err, agent.ErrDesktopPlanBudget):
		return http.StatusPaymentRequired, agent.ErrDesktopPlanBudget.Error()
	case errors.Is(err, agent.ErrDesktopPlanTransport):
		return http.StatusUnprocessableEntity, agent.ErrDesktopPlanTransport.Error()
	case errors.Is(err, agent.ErrDesktopPlanUsage):
		return http.StatusBadGateway, agent.ErrDesktopPlanUsage.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "desktop planning timed out"
	case errors.Is(err, context.Canceled):
		return http.StatusRequestTimeout, "desktop planning canceled"
	default:
		return http.StatusBadGateway, agent.ErrDesktopPlanFailed.Error()
	}
}
