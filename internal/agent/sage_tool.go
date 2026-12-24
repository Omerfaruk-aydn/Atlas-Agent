package agent

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
)

// SageControlToolName is the tool the model uses to inspect or toggle Sage
// mode for its session.
const SageControlToolName = "sage_control"

//go:embed templates/sage_control_tool.md
var sageControlToolDescription string

// SageControlParams are the input arguments for sage_control.
type SageControlParams struct {
	Action   string   `json:"action" enum:"status,list,on,off,pin,reset" description:"Action to perform: status, list, on, off, pin, or reset."`
	Personas []string `json:"personas,omitempty" description:"Persona names to pin for this session (on/pin). Empty on pin clears session pins."`
	Reason   string   `json:"reason,omitempty" description:"Short explanation shown to the user when toggling Sage."`
}

// sageControlTool builds the sage_control tool for the main session.
func (c *coordinator) sageControlTool() fantasy.AgentTool {
	return fantasy.NewAgentTool(
		SageControlToolName,
		sageControlToolDescription,
		func(ctx context.Context, p SageControlParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			sessionID := sessionIDFromContext(ctx)
			action := strings.ToLower(strings.TrimSpace(p.Action))
			switch action {
			case "status":
				return fantasy.NewTextResponse(c.sageStatusText(sessionID)), nil
			case "list":
				return fantasy.NewTextResponse(c.sageListText(sessionID)), nil
			case "on":
				return c.handleSageOn(sessionID, p), nil
			case "off":
				return c.handleSageOff(sessionID, p), nil
			case "pin":
				return c.handleSagePin(sessionID, p), nil
			case "reset":
				c.ensureSageRouter().SetOverride(sessionID, nil)
				c.ensureSageRouter().SetPinned(sessionID, nil)
				return fantasy.NewTextResponse("Sage session overrides cleared; the saved configuration applies again.\n" + c.sageStatusText(sessionID)), nil
			default:
				return fantasy.NewTextErrorResponse("action must be one of status, list, on, off, pin, or reset"), nil
			}
		},
	)
}

func (c *coordinator) handleSageOn(sessionID string, p SageControlParams) fantasy.ToolResponse {
	pinned, err := c.validateSagePersonas(p.Personas)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	c.ensureSageRouter().SetOverride(sessionID, boolPtr(true))
	if len(pinned) > 0 {
		c.ensureSageRouter().SetPinned(sessionID, pinned)
	}
	reason := strings.TrimSpace(p.Reason)
	if reason == "" {
		reason = "requested by agent"
	}
	c.notifySage(sessionID, fmt.Sprintf("Sage mode turned on (%s)", reason))
	/* Select with an empty prompt so status shows the starting persona set;
	   the real selection refreshes on the next step with the user's prompt. */
	c.sageSelectTurn(sessionID, "")
	msg := "Sage mode is on for this session. Persona selection and the evidence protocol apply from the next step.\n" + c.sageStatusText(sessionID)
	return fantasy.NewTextResponse(msg)
}

func (c *coordinator) handleSageOff(sessionID string, p SageControlParams) fantasy.ToolResponse {
	c.ensureSageRouter().SetOverride(sessionID, boolPtr(false))
	reason := strings.TrimSpace(p.Reason)
	if reason == "" {
		reason = "requested by agent"
	}
	c.notifySage(sessionID, fmt.Sprintf("Sage mode turned off (%s)", reason))
	return fantasy.NewTextResponse("Sage mode is off for this session. The saved configuration is unchanged.\n" + c.sageStatusText(sessionID))
}

func (c *coordinator) handleSagePin(sessionID string, p SageControlParams) fantasy.ToolResponse {
	pinned, err := c.validateSagePersonas(p.Personas)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	c.ensureSageRouter().SetPinned(sessionID, pinned)
	if len(pinned) == 0 {
		return fantasy.NewTextResponse("Session persona pins cleared; automatic selection applies again.\n" + c.sageStatusText(sessionID))
	}
	return fantasy.NewTextResponse("Pinned personas for this session: " + strings.Join(pinned, ", ") + ".\n" + c.sageStatusText(sessionID))
}

func (c *coordinator) validateSagePersonas(names []string) ([]string, error) {
	list := c.discoverSagePersonas()
	out := make([]string, 0, len(names))
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		p, ok := sage.Find(list, name)
		if !ok {
			return nil, fmt.Errorf("unknown Sage persona %q; use action list to see the available personas", raw)
		}
		if !containsFold(out, p.Name) {
			out = append(out, p.Name)
		}
	}
	return out, nil
}

func (c *coordinator) sageStatusText(sessionID string) string {
	status := c.SageStatus(sessionID)
	var b strings.Builder
	if status.Enabled {
		b.WriteString("Sage: ON")
		if status.Override != nil {
			b.WriteString(" (session override)")
		} else {
			b.WriteString(" (saved configuration)")
		}
		if len(status.Active) > 0 {
			b.WriteString("\nActive personas: " + strings.Join(status.Active, ", "))
		} else {
			b.WriteString("\nActive personas: selected on the next step")
		}
	} else {
		b.WriteString("Sage: OFF")
		if status.Override != nil {
			b.WriteString(" (session override)")
		}
	}
	if len(status.Pinned) > 0 {
		b.WriteString("\nPinned personas: " + strings.Join(status.Pinned, ", "))
	}
	disabled := c.sageSettings().DisabledPersonas
	if len(disabled) > 0 {
		b.WriteString("\nDisabled personas: " + strings.Join(disabled, ", "))
	}
	fmt.Fprintf(&b, "\nQuality gates: %s; decision record: %s; reasoning boost: %s",
		onOff(status.EvidenceGates), onOff(status.DecisionRecord), onOff(status.ReasoningBoost))
	return b.String()
}

func (c *coordinator) sageListText(sessionID string) string {
	list := c.discoverSagePersonas()
	settings := c.sageSettings()
	status := c.SageStatus(sessionID)
	var b strings.Builder
	if status.Enabled {
		b.WriteString("Sage is ON for this session.\n\n")
	} else {
		b.WriteString("Sage is OFF for this session.\n\n")
	}
	b.WriteString("Available personas:\n")
	for _, p := range list {
		origin := "custom"
		if p.Builtin {
			origin = "builtin"
		}
		note := ""
		if settings.Disabled(p.Name) {
			note = " [disabled]"
		} else if containsFold(status.Pinned, p.Name) {
			note = " [pinned]"
		}
		fmt.Fprintf(&b, "- %s (%s%s) — %s: %s\n", p.Name, origin, note, p.Title, strings.TrimSpace(p.Summary))
	}
	return strings.TrimSpace(b.String())
}

func (c *coordinator) notifySage(sessionID, message string) {
	if c.notify == nil {
		return
	}
	c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
		SessionID: sessionID,
		Type:      notify.TypeCapabilityNotice,
		Message:   message,
	})
}

func boolPtr(v bool) *bool { return &v }

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}
