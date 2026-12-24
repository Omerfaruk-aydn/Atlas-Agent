package secops

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"
)

// dnsResolver is the subset of net.Resolver used by the built-in DNS check.
// Tests substitute a deterministic fake resolver.
type dnsResolver interface {
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupMX(ctx context.Context, host string) ([]*net.MX, error)
	LookupNS(ctx context.Context, host string) ([]*net.NS, error)
	LookupTXT(ctx context.Context, host string) ([]string, error)
}

type dnsAdapter struct {
	resolver dnsResolver
}

func (dnsAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "dns",
		Name:        "Atlas DNS Check",
		Description: "Built-in DNS baseline without external binaries: address, mail, name-server and TXT records plus SPF and DMARC policy review.",
		Category:    "recon",
		Binary:      "built-in",
		Active:      false,
		Native:      true,
	}
}

func (dnsAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }

func (dnsAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, fmt.Errorf("dns is a built-in adapter and does not accept command output")
}

func (a dnsAdapter) Execute(ctx context.Context, req Request, _ func(string) error) (Result, error) {
	ref, err := ParseTarget(req.Target)
	if err != nil {
		return Result{}, err
	}
	if ref.IP != nil {
		return Result{}, fmt.Errorf("dns adapter requires a domain name, not an IP address")
	}
	host := strings.ToLower(strings.TrimSuffix(ref.Host, "."))
	resolver := a.resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}

	var result Result
	add := func(ev Evidence, f Finding) {
		result.Evidence = append(result.Evidence, ev)
		f.Status = StatusUnconfirmed
		f.Tool = "dns"
		f.Target = req.Target
		f.MatchedAt = host
		f.EvidenceIDs = append([]string{ev.ID}, f.EvidenceIDs...)
		result.Findings = append(result.Findings, f)
	}

	// Address records are the reachability baseline; failure to resolve any
	// address fails the run instead of reporting a misleading empty result.
	addrs, ipErr := resolver.LookupIP(ctx, "ip", host)
	var v4, v6 []string
	for _, ip := range addrs {
		if ip == nil {
			continue
		}
		if v4ip := ip.To4(); v4ip != nil {
			v4 = append(v4, v4ip.String())
		} else {
			v6 = append(v6, ip.String())
		}
	}
	sort.Strings(v4)
	sort.Strings(v6)
	if len(v4) == 0 && len(v6) == 0 && ipErr != nil {
		return Result{}, fmt.Errorf("resolving %s: %w", host, ipErr)
	}
	if len(v4) > 0 || len(v6) > 0 {
		records := map[string]any{"type": "A/AAAA", "host": host, "ipv4": v4, "ipv6": v6}
		excerpt, _ := json.MarshalIndent(records, "", "  ")
		ev := newEvidence("dns-records", "dns", fmt.Sprintf("DNS addresses for %s", host), string(excerpt))
		parts := make([]string, 0, 2)
		if len(v4) > 0 {
			parts = append(parts, "A: "+strings.Join(v4, ", "))
		}
		if len(v6) > 0 {
			parts = append(parts, "AAAA: "+strings.Join(v6, ", "))
		}
		add(ev, Finding{
			Title: "DNS address records", Severity: SeverityInfo, Category: "asset",
			Template: "dns:address", Description: strings.Join(parts, "; "),
			Tags: []string{"dns", "a", "aaaa"},
		})
	}

	if cname, err := resolver.LookupCNAME(ctx, host); err == nil {
		cname = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(cname)), ".")
		if cname != "" && cname != host {
			excerpt, _ := json.MarshalIndent(map[string]any{"type": "CNAME", "host": host, "target": cname}, "", "  ")
			ev := newEvidence("dns-records", "dns", fmt.Sprintf("CNAME %s -> %s", host, cname), string(excerpt))
			add(ev, Finding{
				Title: "DNS CNAME record", Severity: SeverityInfo, Category: "asset",
				Template: "dns:cname", Description: host + " is an alias for " + cname + ".",
				Tags: []string{"dns", "cname"},
			})
		}
	}

	if mx, err := resolver.LookupMX(ctx, host); err == nil && len(mx) > 0 {
		sort.SliceStable(mx, func(i, j int) bool {
			if mx[i].Pref != mx[j].Pref {
				return mx[i].Pref < mx[j].Pref
			}
			return mx[i].Host < mx[j].Host
		})
		records := make([]map[string]any, 0, len(mx))
		labels := make([]string, 0, len(mx))
		for _, entry := range mx {
			mxHost := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry.Host)), ".")
			records = append(records, map[string]any{"preference": entry.Pref, "host": mxHost})
			labels = append(labels, fmt.Sprintf("%d %s", entry.Pref, mxHost))
		}
		excerpt, _ := json.MarshalIndent(map[string]any{"type": "MX", "host": host, "records": records}, "", "  ")
		ev := newEvidence("dns-records", "dns", fmt.Sprintf("MX records for %s", host), string(excerpt))
		add(ev, Finding{
			Title: "DNS mail exchangers", Severity: SeverityInfo, Category: "asset",
			Template: "dns:mx", Description: strings.Join(labels, "; "),
			Tags: []string{"dns", "mx", "email"},
		})
	}

	if ns, err := resolver.LookupNS(ctx, host); err == nil && len(ns) > 0 {
		names := make([]string, 0, len(ns))
		for _, entry := range ns {
			names = append(names, strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry.Host)), "."))
		}
		sort.Strings(names)
		excerpt, _ := json.MarshalIndent(map[string]any{"type": "NS", "host": host, "records": names}, "", "  ")
		ev := newEvidence("dns-records", "dns", fmt.Sprintf("Name servers for %s", host), string(excerpt))
		add(ev, Finding{
			Title: "DNS name servers", Severity: SeverityInfo, Category: "asset",
			Template: "dns:ns", Description: strings.Join(names, ", "),
			Tags: []string{"dns", "ns"},
		})
	}

	txtRecords, _ := resolver.LookupTXT(ctx, host)
	if len(txtRecords) > 0 {
		excerpt, _ := json.MarshalIndent(map[string]any{"type": "TXT", "host": host, "records": txtRecords}, "", "  ")
		ev := newEvidence("dns-records", "dns", fmt.Sprintf("TXT records for %s", host), string(excerpt))
		add(ev, Finding{
			Title: "DNS TXT records", Severity: SeverityInfo, Category: "asset",
			Template: "dns:txt", Description: fmt.Sprintf("%d TXT record(s) published; inspect verification and policy values manually.", len(txtRecords)),
			Tags: cleanTags([]string{"dns", "txt"}), EvidenceIDs: []string{},
		})
	}

	// Email authentication baseline: SPF in the apex TXT records and DMARC
	// under _dmarc.<host>.
	spf := ""
	for _, record := range txtRecords {
		trimmed := strings.TrimSpace(record)
		if strings.HasPrefix(strings.ToLower(trimmed), "v=spf1") {
			spf = trimmed
			break
		}
	}
	if spf == "" {
		excerpt, _ := json.MarshalIndent(map[string]any{"host": host, "spf": nil, "txt_records": len(txtRecords)}, "", "  ")
		ev := newEvidence("dns-policy", "dns", fmt.Sprintf("No SPF record on %s", host), string(excerpt))
		add(ev, Finding{
			Title: "Missing SPF record", Severity: SeverityLow, Category: "email",
			Template: "dns:spf-missing", Description: "No v=spf1 TXT record was found; this weakens sender authentication for mail from the domain.",
			Remediation: "Publish an SPF policy listing only authorized senders and ending with -all or ~all.",
			Tags:        []string{"dns", "spf", "email"},
			CWE:         []string{"CWE-16"},
		})
	} else if strings.Contains(strings.ToLower(spf), "+all") {
		excerpt, _ := json.MarshalIndent(map[string]any{"host": host, "spf": spf}, "", "  ")
		ev := newEvidence("dns-policy", "dns", fmt.Sprintf("Permissive SPF policy on %s", host), string(excerpt))
		add(ev, Finding{
			Title: "Permissive SPF policy (+all)", Severity: SeverityMedium, Category: "email",
			Template: "dns:spf-permissive", Description: "SPF ends with +all, which authorizes every host to send mail for the domain.",
			Remediation: "Replace +all with -all (or ~all during rollout) and list authorized senders explicitly.",
			Tags:        []string{"dns", "spf", "email"},
			CWE:         []string{"CWE-16"},
		})
	}

	dmarcRecords, _ := resolver.LookupTXT(ctx, "_dmarc."+host)
	dmarc := ""
	for _, record := range dmarcRecords {
		trimmed := strings.TrimSpace(record)
		if strings.HasPrefix(strings.ToLower(trimmed), "v=dmarc1") {
			dmarc = trimmed
			break
		}
	}
	if dmarc == "" {
		excerpt, _ := json.MarshalIndent(map[string]any{"host": "_dmarc." + host, "dmarc": nil}, "", "  ")
		ev := newEvidence("dns-policy", "dns", fmt.Sprintf("No DMARC record on _dmarc.%s", host), string(excerpt))
		add(ev, Finding{
			Title: "Missing DMARC record", Severity: SeverityLow, Category: "email",
			Template: "dns:dmarc-missing", Description: "No v=DMARC1 TXT record was found at _dmarc." + host + "; spoofed mail is not governed by a DMARC policy.",
			Remediation: "Start with p=none to monitor, then move to p=quarantine or p=reject with reporting addresses.",
			Tags:        []string{"dns", "dmarc", "email"},
			CWE:         []string{"CWE-16"},
		})
	} else if strings.Contains(strings.ToLower(dmarc), "p=none") {
		excerpt, _ := json.MarshalIndent(map[string]any{"host": "_dmarc." + host, "dmarc": dmarc}, "", "  ")
		ev := newEvidence("dns-policy", "dns", fmt.Sprintf("DMARC monitor-only policy on %s", host), string(excerpt))
		add(ev, Finding{
			Title: "DMARC policy is monitor-only (p=none)", Severity: SeverityLow, Category: "email",
			Template: "dns:dmarc-none", Description: "DMARC uses p=none, so receivers only report failures and do not quarantine or reject spoofed mail.",
			Remediation: "After reviewing reports, enforce p=quarantine or p=reject.",
			Tags:        []string{"dns", "dmarc", "email"},
			CWE:         []string{"CWE-16"},
		})
	}
	return result, nil
}
