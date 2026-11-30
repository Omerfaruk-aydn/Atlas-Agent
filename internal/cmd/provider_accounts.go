package cmd

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/spf13/cobra"
)

var providerAccountsCmd = &cobra.Command{
	Use:   "accounts [provider]",
	Short: "List the accounts of each provider and which ones are out of quota",
	Long: "List, for every provider with more than one account, its accounts in the order Atlas uses " +
		"them, which one answers now, and which are waiting for their quota or rate limit to reset. " +
		"Add an account with `atlas-agent login <platform> --add`. Does not contact any provider; " +
		"keys and tokens are never printed.",
	Example: `
# Show every provider's accounts
atlas-agent provider accounts

# Try every Antigravity account again now, ignoring recorded limits
atlas-agent provider accounts antigravity --reset

# Make the second Antigravity account the first one
atlas-agent provider accounts antigravity --primary account-2

# Remove the third Antigravity account
atlas-agent provider accounts antigravity --remove account-3`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProviderAccounts,
}

func init() {
	providerAccountsCmd.Flags().Bool("json", false, "output in JSON format")
	providerAccountsCmd.Flags().Bool("reset", false, "forget recorded quota and rate limits so every account is tried again")
	providerAccountsCmd.Flags().String("primary", "", "make the account in this slot the first one: its plan decides the model list and new sessions start on it")
	providerAccountsCmd.Flags().String("remove", "", "remove the account in this slot (not the first account; sign out of it with logout)")
	providerAccountsCmd.Flags().String("disable", "", "leave the account in this slot out without removing it")
	providerAccountsCmd.Flags().String("enable", "", "use the account in this slot again")
	providerCmd.AddCommand(providerAccountsCmd)
}

type jsonProviderAccount struct {
	Slot        string    `json:"slot"`
	Label       string    `json:"label,omitempty"`
	Plan        string    `json:"plan,omitempty"`
	Kind        string    `json:"kind"`
	Primary     bool      `json:"primary,omitempty"`
	Active      bool      `json:"active"`
	Disabled    bool      `json:"disabled,omitempty"`
	Unavailable string    `json:"unavailable,omitempty"`
	Until       time.Time `json:"until,omitzero"`
	Model       string    `json:"model,omitempty"`
}

type jsonProviderAccounts struct {
	Provider string                `json:"provider"`
	Strategy string                `json:"strategy"`
	Accounts []jsonProviderAccount `json:"accounts"`
}

func runProviderAccounts(cmd *cobra.Command, args []string) error {
	dataDir, _ := cmd.Flags().GetString("data-dir")
	debug, _ := cmd.Flags().GetBool("debug")
	cfg, err := config.Init("", dataDir, debug)
	if err != nil {
		return fmt.Errorf("failed to initialize config: %w", err)
	}
	var name string
	if len(args) == 1 {
		name = args[0]
	}
	return providerAccounts(cmd, cfg, name)
}

func providerAccounts(cmd *cobra.Command, cfg *config.ConfigStore, name string) error {
	statePath := filepath.Join(cfg.Config().Options.DataDirectory, credentials.AccountStateFileName)
	out := cmd.OutOrStdout()
	var action, slot string
	for _, a := range []string{config.AccountActionPrimary, config.AccountActionRemove, config.AccountActionDisable, config.AccountActionEnable} {
		if v, _ := cmd.Flags().GetString(a); v != "" {
			if action != "" {
				return fmt.Errorf("use one of --primary, --remove, --disable and --enable at a time")
			}
			action, slot = a, v
		}
	}
	if action != "" {
		if name == "" {
			return fmt.Errorf("name the provider, e.g. provider accounts antigravity --%s account-2", action)
		}
		if _, ok := cfg.Config().Providers.Get(name); !ok {
			return fmt.Errorf("provider %s is not configured", name)
		}
		var label string
		if pc, _ := cfg.Config().Providers.Get(name); pc.Accounts[slot].Label != "" {
			label = " (" + pc.Accounts[slot].Label + ")"
		}
		if err := cfg.ChangeProviderAccount(config.ScopeGlobal, name, slot, action); err != nil {
			return err
		}
		switch action {
		case config.AccountActionPrimary:
			fmt.Fprintf(out, "%s%s is now the first account of %s; the earlier first account moved to %s.\n", slot, label, name, slot)
		case config.AccountActionRemove:
			fmt.Fprintf(out, "Removed %s%s from %s.\n", slot, label, name)
		default:
			fmt.Fprintf(out, "Updated %s%s of %s.\n", slot, label, name)
		}
		return nil
	}
	if reset, _ := cmd.Flags().GetBool("reset"); reset {
		credentials.ResetAccountState(statePath, name)
		if name == "" {
			fmt.Fprintln(out, "Every account of every provider will be tried again.")
		} else {
			fmt.Fprintf(out, "Every account of %s will be tried again.\n", name)
		}
		return nil
	}

	state := credentials.ReadAccountState(statePath)
	now := time.Now()
	var names []string
	for id := range cfg.Config().Providers.Seq2() {
		names = append(names, id)
	}
	sort.Strings(names)
	var all []jsonProviderAccounts
	for _, id := range names {
		if name != "" && id != name {
			continue
		}
		pc, _ := cfg.Config().Providers.Get(id)
		creds := pc.Credentials()
		if len(creds) < 2 && len(pc.Accounts) == 0 && name == "" {
			continue
		}
		entry := jsonProviderAccounts{Provider: id, Strategy: pc.AccountStrategy}
		if entry.Strategy == "" {
			entry.Strategy = config.AccountStrategySticky
		}
		active := state.Active[id]
		if active == "" && len(creds) > 0 {
			active = creds[0].Slot
		}
		listed := map[string]bool{}
		for _, cred := range creds {
			listed[cred.Slot] = true
			a := jsonProviderAccount{Slot: cred.Slot, Label: cred.Label, Plan: cred.Plan, Kind: "key", Active: cred.Slot == active, Primary: cred.Slot == config.PrimaryAccountSlot}
			if cred.OAuthToken != nil {
				a.Kind = "sign-in"
			}
			for _, cd := range state.Cooldowns[id][cred.Slot] {
				if cd.Until.After(now) && cd.Until.After(a.Until) {
					a.Unavailable, a.Until, a.Model = cd.Reason, cd.Until, cd.Model
				}
			}
			entry.Accounts = append(entry.Accounts, a)
		}
		for _, slot := range config.AccountSlots(pc.Accounts) {
			if !listed[slot] {
				acc := pc.Accounts[slot]
				a := jsonProviderAccount{Slot: slot, Label: acc.Label, Kind: "key", Disabled: true}
				if acc.OAuthToken != nil {
					a.Kind = "sign-in"
					a.Plan = config.PlanTag(acc.OAuthToken.PlanType)
					if a.Label == "" {
						a.Label = acc.OAuthToken.Email
					}
				}
				entry.Accounts = append(entry.Accounts, a)
			}
		}
		all = append(all, entry)
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(all)
	}
	if len(all) == 0 {
		fmt.Fprintln(out, "No provider has more than one account. Add one with: atlas-agent login <platform> --add")
		return nil
	}
	for _, p := range all {
		fmt.Fprintf(out, "%s (%s)\n", p.Provider, p.Strategy)
		for _, a := range p.Accounts {
			mark := " "
			if a.Active {
				mark = "*"
			}
			label := a.Label
			if label == "" {
				label = "-"
			}
			status := "ready"
			switch {
			case a.Disabled:
				status = "disabled"
			case a.Unavailable != "":
				status = fmt.Sprintf("%s until %s", accountReasonText(a.Unavailable), a.Until.Local().Format("Jan 2 15:04"))
				if a.Model != "" {
					status += " for " + a.Model
				}
			}
			plan := a.Plan
			if plan == "" {
				plan = "-"
			}
			if a.Primary {
				status += " (first account)"
			}
			fmt.Fprintf(out, "  %s %-10s %-8s %-10s %-32s %s\n", mark, a.Slot, a.Kind, plan, label, status)
		}
	}
	return nil
}

func accountReasonText(reason string) string {
	switch reason {
	case credentials.ReasonQuota:
		return "out of quota"
	case credentials.ReasonRateLimit:
		return "rate-limited"
	case credentials.ReasonAuth:
		return "sign-in failed"
	case credentials.ReasonUnsupported:
		return "model not in plan"
	}
	return reason
}
