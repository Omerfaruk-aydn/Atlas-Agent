package service

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/localserver"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/voice"
)

// atlasSwarmLister discovers active swarms on the local Atlas server through
// the shared localserver.SwarmClient using the active-swarms endpoint.
type atlasSwarmLister struct{}

func (atlasSwarmLister) ListActiveSwarms(ctx context.Context) ([]voice.SwarmSnapshot, error) {
	c, err := localserver.DefaultSwarmClient()
	if err != nil {
		return nil, err
	}
	workspaces, err := c.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	var out []voice.SwarmSnapshot
	for _, ws := range workspaces {
		swarms, err := c.ListActiveSwarms(ctx, ws.ID)
		if err != nil {
			continue
		}
		for _, sw := range swarms {
			if !sw.Status.Active {
				continue
			}
			out = append(out, protoToSwarmSnapshot(ws, sw.SessionID, sw.Status))
		}
	}
	return out, nil
}

func (atlasSwarmLister) GetSwarm(ctx context.Context, workspaceID, sessionID string) (voice.SwarmSnapshot, error) {
	c, err := localserver.DefaultSwarmClient()
	if err != nil {
		return voice.SwarmSnapshot{}, err
	}
	ws := proto.Workspace{ID: workspaceID}
	if got, err := c.GetWorkspace(ctx, workspaceID); err == nil && got.ID != "" {
		ws = got
	}
	st, err := c.GetSwarm(ctx, workspaceID, sessionID)
	if err != nil {
		return voice.SwarmSnapshot{}, err
	}
	return protoToSwarmSnapshot(ws, sessionID, st), nil
}

func protoToSwarmSnapshot(ws proto.Workspace, sessionID string, st proto.SwarmStatus) voice.SwarmSnapshot {
	name := ws.ID
	if p := strings.TrimSpace(ws.Path); p != "" {
		if base := filepath.Base(p); base != "" && base != "." && base != string(filepath.Separator) {
			name = base
		} else {
			name = p
		}
	}
	snap := voice.SwarmSnapshot{
		WorkspaceID:   ws.ID,
		WorkspaceName: name,
		SessionID:     sessionID,
		Active:        st.Active,
		Task:          st.Task,
		StartedAt:     st.StartedAt,
		Alerts:        st.Alerts,
	}
	for _, w := range st.Workers {
		snap.Workers = append(snap.Workers, voice.SwarmWorkerInfo{
			ID:      w.ID,
			Label:   w.Label,
			State:   w.State,
			Kind:    w.Kind,
			Verdict: w.Verdict,
		})
	}
	for _, m := range st.Messages {
		if strings.Contains(strings.ToLower(m.Text), "[done]") {
			snap.HasDoneMessage = true
			break
		}
	}
	if st.Budget != nil {
		snap.Budget = &voice.SwarmBudgetInfo{
			SpentUSD:    st.Budget.SpentUSD,
			LimitUSD:    st.Budget.LimitUSD,
			Tokens:      st.Budget.Tokens,
			LimitTokens: st.Budget.LimitTokens,
			Warning:     st.Budget.Warning,
			Exhausted:   st.Budget.Exhausted,
		}
	}
	return snap
}
