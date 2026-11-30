package cmd

import (
	"fmt"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workspace"
)

// accountAddingWorkspace saves a sign-in or key as a further account of
// the provider instead of replacing the signed-in one (login --add). A
// sign-in with an account that is already saved updates that account.
type accountAddingWorkspace struct {
	workspace.Workspace
	// saved is the slot the last credential went to, and providerID its
	// provider.
	saved      string
	providerID string
}

func (w *accountAddingWorkspace) SetProviderAPIKey(scope config.Scope, providerID string, apiKey any) error {
	var pc config.ProviderConfig
	if cfg := w.Config(); cfg != nil {
		pc, _ = cfg.Providers.Get(providerID)
	}
	w.providerID = providerID
	slot, primary, account := config.PlanAccountWrite(pc, apiKey)
	if primary {
		return w.record(slot, w.Workspace.SetProviderAPIKey(scope, providerID, apiKey))
	}
	return w.record(slot, w.SetConfigField(scope, fmt.Sprintf("providers.%s.accounts.%s", providerID, slot), account))
}

func (w *accountAddingWorkspace) record(slot string, err error) error {
	if err == nil {
		w.saved = slot
	}
	return err
}

// describeSavedAccount tells the user where login --add put the account.
func describeSavedAccount(w *accountAddingWorkspace) {
	providerID := w.providerID
	switch w.saved {
	case "":
		return
	case config.PrimaryAccountSlot:
		fmt.Printf("Saved as the first account of %s.\n", providerID)
	default:
		total := 0
		if cfg := w.Config(); cfg != nil {
			if pc, ok := cfg.Providers.Get(providerID); ok {
				total = len(pc.Credentials())
			}
		}
		fmt.Printf("Saved as %s of %s (%d accounts). When one runs out of quota, Atlas moves to the next.\n", w.saved, providerID, total)
		fmt.Printf("See them with: atlas-agent provider accounts %s\n", providerID)
	}
}
