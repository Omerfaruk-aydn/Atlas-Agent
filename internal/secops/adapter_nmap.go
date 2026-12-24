package secops

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

type nmapAdapter struct{}

func (nmapAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "nmap",
		Name:        "Nmap",
		Description: "TCP connect port and service discovery. Works without raw-socket privileges; active scanning must be explicitly allowed for the target.",
		Category:    "recon",
		Binary:      "nmap",
		InstallHint: "Install Nmap from https://nmap.org/download.html (Windows installer includes Zenmap and Ncat).",
		Active:      true,
	}
}

func (nmapAdapter) BuildArgs(req Request, _ string) ([]string, error) {
	args := []string{"-sT", "-Pn", "-sV", "--version-light", "-T4"}
	ports := strings.TrimSpace(req.Ports)
	if ports != "" {
		if err := ValidatePorts(ports); err != nil {
			return nil, err
		}
		args = append(args, "-p", ports)
	} else {
		args = append(args, "--top-ports", "100")
	}
	if req.RateLimit > 0 {
		// nmap's --max-rate is packets/seconds; keep it bounded.
		args = append(args, "--max-rate", strconv.Itoa(req.RateLimit))
	}
	args = append(args, "-oX", "-", req.Target)
	return args, nil
}

type nmapRun struct {
	Hosts []nmapHost `xml:"host"`
}

type nmapHost struct {
	Status    nmapHostStatus `xml:"status"`
	Addresses []nmapAddress  `xml:"address"`
	Hostnames []struct {
		Name string `xml:"name,attr"`
	} `xml:"hostnames>hostname"`
	Ports []nmapPort `xml:"ports>port"`
}

type nmapHostStatus struct {
	State string `xml:"state,attr"`
}

type nmapAddress struct {
	Addr     string `xml:"addr,attr"`
	AddrType string `xml:"addrtype,attr"`
}

type nmapPort struct {
	Protocol string `xml:"protocol,attr"`
	PortID   int    `xml:"portid,attr"`
	State    struct {
		State string `xml:"state,attr"`
	} `xml:"state"`
	Service struct {
		Name      string `xml:"name,attr"`
		Product   string `xml:"product,attr"`
		Version   string `xml:"version,attr"`
		ExtraInfo string `xml:"extrainfo,attr"`
		Tunnel    string `xml:"tunnel,attr"`
	} `xml:"service"`
	Scripts []struct {
		ID     string `xml:"id,attr"`
		Output string `xml:"output,attr"`
	} `xml:"script"`
}

func (nmapAdapter) Parse(_ context.Context, req Request, _ string, stdout, stderr []byte) (Result, error) {
	var doc nmapRun
	if err := xml.Unmarshal(stdout, &doc); err != nil {
		if len(strings.TrimSpace(string(stderr))) > 0 {
			return Result{}, fmt.Errorf("nmap produced no valid XML output: %v; stderr: %s", err, truncateText(strings.TrimSpace(string(stderr)), 400))
		}
		return Result{}, fmt.Errorf("parsing nmap XML output: %w", err)
	}
	var result Result
	for _, host := range doc.Hosts {
		if host.Status.State != "" && host.Status.State != "up" {
			continue
		}
		hostAddr := ""
		for _, addr := range host.Addresses {
			if addr.Addr != "" && (addr.AddrType == "ipv4" || addr.AddrType == "ipv6" || hostAddr == "") {
				hostAddr = addr.Addr
				if addr.AddrType == "ipv4" || addr.AddrType == "ipv6" {
					break
				}
			}
		}
		hostName := ""
		if len(host.Hostnames) > 0 {
			hostName = host.Hostnames[0].Name
		}
		for _, port := range host.Ports {
			if port.State.State != "open" && port.State.State != "open|filtered" {
				continue
			}
			service := strings.TrimSpace(port.Service.Name)
			versionParts := []string{}
			if port.Service.Product != "" {
				versionParts = append(versionParts, port.Service.Product)
			}
			if port.Service.Version != "" {
				versionParts = append(versionParts, port.Service.Version)
			}
			if port.Service.ExtraInfo != "" {
				versionParts = append(versionParts, port.Service.ExtraInfo)
			}
			detail := strings.Join(versionParts, " ")
			title := fmt.Sprintf("Open %s/%d", port.Protocol, port.PortID)
			if service != "" {
				title += " (" + service + ")"
			}
			description := fmt.Sprintf("Host %s exposes %s port %d.", hostDisplay(hostName, hostAddr, req.Target), port.Protocol, port.PortID)
			if service != "" {
				description += " Service: " + service + "."
			}
			if detail != "" {
				description += " Version: " + detail + "."
			}
			if len(port.Scripts) > 0 {
				scripts := make([]string, 0, len(port.Scripts))
				for _, script := range port.Scripts {
					scripts = append(scripts, script.ID+": "+script.Output)
				}
				description += " Scripts: " + strings.Join(scripts, "; ")
			}
			excerptBytes, _ := json.MarshalIndent(map[string]any{
				"host":     hostDisplay(hostName, hostAddr, req.Target),
				"protocol": port.Protocol,
				"port":     port.PortID,
				"state":    port.State.State,
				"service":  port.Service,
				"scripts":  port.Scripts,
			}, "", "  ")
			summary := fmt.Sprintf("nmap %s %d/%s open on %s", serviceLabel(service), port.PortID, port.Protocol, hostDisplay(hostName, hostAddr, req.Target))
			ev := newEvidence("tool-output", "nmap", summary, string(excerptBytes))
			result.Evidence = append(result.Evidence, ev)
			matchedAt := hostDisplay(hostName, hostAddr, req.Target)
			if port.Protocol != "" {
				matchedAt = fmt.Sprintf("%s:%d/%s", hostDisplay(hostName, hostAddr, req.Target), port.PortID, port.Protocol)
			}
			result.Findings = append(result.Findings, Finding{
				Title:       title,
				Severity:    SeverityInfo,
				Status:      StatusUnconfirmed,
				Category:    "service",
				Tool:        "nmap",
				Template:    fmt.Sprintf("%s/%d", port.Protocol, port.PortID),
				Target:      req.Target,
				MatchedAt:   matchedAt,
				Description: description,
				Tags:        []string{"port", port.Protocol, serviceLabel(service)},
				EvidenceIDs: []string{ev.ID},
			})
		}
	}
	if len(doc.Hosts) == 0 && len(strings.TrimSpace(string(stderr))) > 0 {
		return Result{}, fmt.Errorf("nmap reported no hosts: %s", truncateText(strings.TrimSpace(string(stderr)), 400))
	}
	return result, nil
}

func hostDisplay(hostName, hostAddr, fallback string) string {
	switch {
	case hostName != "" && hostAddr != "":
		return hostName + " (" + hostAddr + ")"
	case hostName != "":
		return hostName
	case hostAddr != "":
		return hostAddr
	default:
		return fallback
	}
}

func serviceLabel(service string) string {
	if service == "" {
		return "service"
	}
	return service
}
