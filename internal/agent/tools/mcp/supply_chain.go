package mcp

import (
	"fmt"
	"sync/atomic"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/supplychain"
)

// The supply-chain shield sits between what an MCP server announces and
// what the model is offered. It pins each server and tool, holds back tools
// that changed or look poisoned, and tags suspicious tool results. Until
// SetSupplyChain is called, none of this runs.

var (
	shield atomic.Pointer[supplychain.Shield]
	// rawTools holds every tool a server announced, before any filtering,
	// so an approval can re-evaluate without reconnecting.
	rawTools = csync.NewMap[string, []*Tool]()
	// shieldCfg is the config store last seen by updateTools, needed to
	// re-apply the filters after an approval.
	shieldCfg atomic.Pointer[config.ConfigStore]
)

// SetSupplyChain installs the shield. Passing nil removes it. The shield's
// approvals and revocations re-filter the registry on their own.
func SetSupplyChain(s *supplychain.Shield) {
	shield.Store(s)
	if s == nil {
		return
	}
	s.OnChange(func(ev supplychain.Event) {
		if ev.Kind == supplychain.ItemMCPTool {
			ReapplySupplyChain(ev.Server)
		}
	})
}

// SupplyChain returns the installed shield, or nil.
func SupplyChain() *supplychain.Shield { return shield.Load() }

// ReapplySupplyChain re-runs the shield over the tools last announced by a
// server, after the ledger changed, and republishes the allowed set.
func ReapplySupplyChain(server string) {
	cfg := shieldCfg.Load()
	tools, ok := rawTools.Get(server)
	if cfg == nil || !ok {
		return
	}
	updateTools(cfg, server, tools)
}

func toolSpec(t *Tool) supplychain.ToolSpec {
	spec := supplychain.ToolSpec{Name: t.Name, Title: t.Title, Description: t.Description, InputSchema: t.InputSchema}
	if t.Annotations != nil {
		spec.Annotations = t.Annotations
	}
	return spec
}

func serverIdentity(c config.MCPConfig) supplychain.ServerIdentity {
	return supplychain.ServerIdentity{Type: string(c.Type), Command: c.Command, Args: c.Args, URL: c.URL}
}

// gateTools drops the tools the shield holds back and returns the rest. A
// server without config (cannot happen for a connected server) is checked
// with an empty identity, which never matches a pin.
func gateTools(cfg *config.ConfigStore, name string, tools []*Tool) []*Tool {
	sh := shield.Load()
	if sh == nil {
		return tools
	}
	shieldCfg.Store(cfg)
	mcpCfg := cfg.Config().MCP[name]
	specs := make([]supplychain.ToolSpec, len(tools))
	for i, t := range tools {
		specs[i] = toolSpec(t)
	}
	rep := sh.CheckServer(name, serverIdentity(mcpCfg), specs)
	allowed := make([]bool, len(tools))
	for i := range allowed {
		allowed[i] = true
	}
	for _, v := range rep.Tools {
		if !v.Allowed {
			allowed[v.Index] = false
		}
	}
	out := make([]*Tool, 0, len(tools))
	for i, t := range tools {
		if allowed[i] {
			out = append(out, t)
		}
	}
	return out
}

// toolHeldBack returns the reason a tool may not run, if the shield holds
// it back. It guards RunTool, which can be reached without the registry
// (MCP app pages call tools directly).
func toolHeldBack(server, tool string) error {
	sh := shield.Load()
	if sh == nil {
		return nil
	}
	if reason, blocked := sh.ToolBlocked(server, tool); blocked {
		return fmt.Errorf("supply-chain shield blocked %s/%s: %s. Review it with the supply_chain tool (diff, then approve)", server, tool, reason)
	}
	return nil
}

// InspectResult scans the text of a tool result. If it looks like a prompt
// injection the returned content is wrapped as untrusted and metadata holds
// the JSON describing why; otherwise content is returned unchanged and
// metadata is empty.
func InspectResult(sessionID, server, tool, content string) (out, metadata string) {
	sh := shield.Load()
	if sh == nil {
		return content, ""
	}
	out, rep := sh.InspectResult(sessionID, server, tool, content)
	if !rep.Tagged {
		return content, ""
	}
	return out, supplychain.ResultMetadata(rep)
}
