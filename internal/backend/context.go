package backend

import (
	"context"
	"os"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
)

// ContextPayload returns the raw system and tool content of the last request
// recorded for a session.
func (b *Backend) ContextPayload(ctx context.Context, workspaceID, sessionID string) (engineering.ContextPayload, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return engineering.ContextPayload{}, err
	}
	cfg := ws.Cfg
	if cfg == nil || cfg.Config().Options == nil || cfg.Config().Options.DataDirectory == "" {
		return engineering.ContextPayload{}, os.ErrNotExist
	}
	store := engineering.NewStore(cfg.Config().Options.DataDirectory)
	return store.ReadContextPayload(ctx, sessionID)
}
