package config

import (
	"fmt"
	"strings"
)

// SupplyChain configures the MCP and skill supply-chain shield
// (internal/supplychain): pinning of MCP servers, tools, skills and modes,
// the poisoning scanner, and the scan of MCP tool results. It is on by
// default; every field is optional.
type SupplyChain struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Pin MCP servers\\, tools\\, skills and modes\\, block changed or poisoned ones until the user approves\\, and scan MCP tool results for prompt injection.,default=true"`
	// Unpinned decides what happens to an item that is not in the pin ledger.
	Unpinned string `json:"unpinned,omitempty" jsonschema:"description=What to do with MCP servers\\, tools\\, skills and modes that are not pinned yet. allow: load them unpinned. prompt: hold them until the user approves them with the supply_chain tool. pin: record a new MCP server and its tools as pinned on first use (tools a server adds later and any skill or mode still need approval under prompt and are never pinned silently).,enum=allow,enum=prompt,enum=pin,default=pin"`
	// BlockSeverity is the lowest scanner severity that blocks an item.
	BlockSeverity string `json:"block_severity,omitempty" jsonschema:"description=Lowest scanner finding severity that blocks an MCP tool\\, skill or mode until the user approves it. off never blocks on findings.,enum=off,enum=low,enum=medium,enum=high,default=high"`
	// ScanResults turns the MCP tool result scan on or off.
	ScanResults *bool `json:"scan_results,omitempty" jsonschema:"description=Scan MCP tool results for prompt-injection markers and wrap suspicious ones as untrusted.,default=true"`
	// ResultTagSeverity is the lowest severity that tags a result.
	ResultTagSeverity string `json:"result_tag_severity,omitempty" jsonschema:"description=Lowest scanner severity at which an MCP tool result is tagged as untrusted and the session is marked as having read suspicious output. off never tags.,enum=off,enum=low,enum=medium,enum=high,default=medium"`
	// TrustProjectAcks lets the project ledger acknowledge scanner findings.
	TrustProjectAcks *bool `json:"trust_project_acknowledgements,omitempty" jsonschema:"description=Honour finding acknowledgements stored in the project ledger (.atlas/supply-chain/pins.json). Off by default so a cloned repository cannot silence the scanner for its own content; acknowledgements are normally kept in the user ledger.,default=false"`
}

// SupplyChainResolved is a SupplyChain with every default applied. Severity
// names are validated by Validate and parsed by the caller (internal/
// supplychain), which this package must not import.
type SupplyChainResolved struct {
	Enabled           bool
	Unpinned          string
	BlockSeverity     string
	ScanResults       bool
	ResultTagSeverity string
	TrustProjectAcks  bool
}

// Defaults of the supply-chain shield.
const (
	DefaultSupplyChainUnpinned          = "pin"
	DefaultSupplyChainBlockSeverity     = "high"
	DefaultSupplyChainResultTagSeverity = "medium"
)

// Resolved applies the defaults; it is safe on a nil receiver.
func (c *SupplyChain) Resolved() SupplyChainResolved {
	out := SupplyChainResolved{
		Enabled: true, Unpinned: DefaultSupplyChainUnpinned, BlockSeverity: DefaultSupplyChainBlockSeverity,
		ScanResults: true, ResultTagSeverity: DefaultSupplyChainResultTagSeverity,
	}
	if c == nil {
		return out
	}
	if c.Enabled != nil {
		out.Enabled = *c.Enabled
	}
	if v := strings.ToLower(strings.TrimSpace(c.Unpinned)); v != "" {
		out.Unpinned = v
	}
	if v := strings.ToLower(strings.TrimSpace(c.BlockSeverity)); v != "" {
		out.BlockSeverity = v
	}
	if c.ScanResults != nil {
		out.ScanResults = *c.ScanResults
	}
	if v := strings.ToLower(strings.TrimSpace(c.ResultTagSeverity)); v != "" {
		out.ResultTagSeverity = v
	}
	if c.TrustProjectAcks != nil {
		out.TrustProjectAcks = *c.TrustProjectAcks
	}
	return out
}

// Validate rejects unknown policy and severity names.
func (c *SupplyChain) Validate() error {
	if c == nil {
		return nil
	}
	r := c.Resolved()
	switch r.Unpinned {
	case "allow", "prompt", "pin":
	default:
		return fmt.Errorf("supply_chain.unpinned %q must be allow, prompt or pin", c.Unpinned)
	}
	for name, v := range map[string]string{"supply_chain.block_severity": r.BlockSeverity, "supply_chain.result_tag_severity": r.ResultTagSeverity} {
		switch v {
		case "off", "none", "low", "medium", "high":
		default:
			return fmt.Errorf("%s %q must be off, low, medium or high", name, v)
		}
	}
	return nil
}
