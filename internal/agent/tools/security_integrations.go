package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

// SecurityNotificationParams describes a notification target for notify_add.
type SecurityNotificationParams struct {
	ID          string   `json:"id,omitempty" description:"Target id (lowercase letters, digits, dots, dashes, underscores)."`
	Kind        string   `json:"kind,omitempty" description:"webhook (default), slack or discord."`
	URL         string   `json:"url,omitempty" description:"Webhook URL; stored only in .atlas/security/integrations.json and masked in outputs."`
	Events      []string `json:"events,omitempty" description:"Events: run.completed, run.failed, plan.completed, plan.partial, plan.failed, plan.canceled; empty means all."`
	MinSeverity string   `json:"min_severity,omitempty" description:"Only notify when a completed run/plan has a finding at or above this severity."`
	Secret      string   `json:"secret,omitempty" description:"Optional HMAC-SHA256 signing secret for generic webhooks."`
	Note        string   `json:"note,omitempty" description:"Optional note."`
	Disabled    bool     `json:"disabled,omitempty" description:"Create the target disabled."`
}

// SecurityOOBParams configures the out-of-band callback listener.
type SecurityOOBParams struct {
	Listen     string `json:"listen,omitempty" description:"Callback listen address host:port (default 127.0.0.1:0)."`
	PublicBase string `json:"public_base,omitempty" description:"Public base URL that forwards to the listener."`
	WaitMS     int    `json:"wait_ms,omitempty" description:"Callback wait window in milliseconds (100-5000, default 1500)."`
}

func runSecurityIntegrationAction(ctx context.Context, perms permission.Service, root string, store *secops.Store, action string, p SecurityScopeParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	readOnly := action == "notifications" || action == "oob_show"
	changed := false
	if !readOnly {
		ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   GetSessionFromContext(ctx),
			Path:        root,
			ToolCallID:  call.ID,
			ToolName:    SecurityScopeToolName,
			Action:      "write",
			Description: fmt.Sprintf("Update workspace security integrations (%s)", action),
			Params:      p,
		})
		if permErr != nil {
			return fantasy.ToolResponse{}, permErr
		}
		if !ok {
			return NewPermissionDeniedResponse(perms), nil
		}
	}
	var (
		payload any
		err     error
	)
	switch action {
	case "notifications":
		var cfg secops.IntegrationConfig
		cfg, err = store.LoadIntegrations()
		payload = cfg.Sanitized()
	case "notify_add":
		if p.Notification == nil {
			return fantasy.NewTextErrorResponse("notification is required for notify_add"), nil
		}
		cfg, upsertErr := store.UpsertNotification(secops.NotificationTarget{
			ID: p.Notification.ID, Kind: p.Notification.Kind, URL: p.Notification.URL,
			Events: p.Notification.Events, MinSeverity: p.Notification.MinSeverity,
			Secret: p.Notification.Secret, Note: p.Notification.Note, Disabled: p.Notification.Disabled,
		})
		err = upsertErr
		payload = cfg.Sanitized()
		changed = err == nil
	case "notify_remove":
		if p.Notification == nil || strings.TrimSpace(p.Notification.ID) == "" {
			return fantasy.NewTextErrorResponse("notification.id is required for notify_remove"), nil
		}
		cfg, removeErr := store.RemoveNotification(p.Notification.ID)
		err = removeErr
		payload = cfg.Sanitized()
		changed = err == nil
	case "notify_enable", "notify_disable":
		if p.Notification == nil || strings.TrimSpace(p.Notification.ID) == "" {
			return fantasy.NewTextErrorResponse("notification.id is required for " + action), nil
		}
		enable := action == "notify_enable"
		cfg, updateErr := store.UpdateNotification(p.Notification.ID, func(target *secops.NotificationTarget) error {
			target.Disabled = !enable
			return nil
		})
		err = updateErr
		payload = cfg.Sanitized()
		changed = err == nil
	case "notify_test":
		if p.Notification == nil || strings.TrimSpace(p.Notification.ID) == "" {
			return fantasy.NewTextErrorResponse("notification.id is required for notify_test"), nil
		}
		var result secops.DeliveryResult
		result, err = secops.NewService(root).SendTestNotification(ctx, p.Notification.ID)
		payload = result
		changed = err == nil
	case "oob_show":
		var cfg secops.IntegrationConfig
		cfg, err = store.LoadIntegrations()
		payload = cfg.OOB.Normalized()
	case "oob_set":
		if p.OOB == nil {
			return fantasy.NewTextErrorResponse("oob is required for oob_set"), nil
		}
		cfg, setErr := store.SetOOB(secops.OOBConfig{Listen: p.OOB.Listen, PublicBase: p.OOB.PublicBase, WaitMS: p.OOB.WaitMS})
		err = setErr
		payload = cfg.OOB.Normalized()
		changed = err == nil
	}
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	data, marshalErr := json.MarshalIndent(payload, "", "  ")
	if marshalErr != nil {
		return fantasy.ToolResponse{}, marshalErr
	}
	meta := SecurityScopeResponseMetadata{Changed: changed, ChangedAction: action}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(string(data)), meta), nil
}
