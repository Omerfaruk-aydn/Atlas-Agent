package secops

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	portScanWorkers       = 32
	portScanDialTimeout   = 700 * time.Millisecond
	maxPortsPerNativeScan = 1024
)

// defaultTopPorts is the built-in port list used when Request.Ports is empty.
var defaultTopPorts = []int{
	21, 22, 23, 25, 53, 80, 110, 111, 135, 139, 143, 443, 445,
	993, 995, 1433, 1521, 2049, 2375, 2376, 3000, 3306, 3389, 5432,
	5672, 6379, 8080, 8443, 9200, 11211, 27017,
}

var commonServiceNames = map[int]string{
	21: "ftp", 22: "ssh", 23: "telnet", 25: "smtp", 53: "dns", 80: "http",
	110: "pop3", 111: "rpcbind", 135: "msrpc", 139: "netbios-ssn", 143: "imap",
	443: "https", 445: "microsoft-ds", 993: "imaps", 995: "pop3s", 1433: "mssql",
	1521: "oracle", 2049: "nfs", 2375: "docker", 2376: "docker-tls", 3000: "http-alt",
	3306: "mysql", 3389: "rdp", 5432: "postgresql", 5672: "amqp", 6379: "redis",
	8080: "http-alt", 8443: "https-alt", 9200: "elasticsearch", 11211: "memcached", 27017: "mongodb",
}

type portsAdapter struct{}

func (portsAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "ports",
		Name:        "Atlas Port Scan",
		Description: "Built-in TCP connect port scan without external binaries: checks a bounded port list (default top 31 or the requested --ports expression) and records open ports as inventory findings.",
		Category:    "network",
		Binary:      "built-in",
		Active:      true,
		Native:      true,
	}
}

func (portsAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }

func (portsAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, fmt.Errorf("ports is a built-in adapter and does not accept command output")
}

// parsePortExpression expands "80,443" or "1-1024" into a bounded sorted port
// list. It returns the defaults when expr is empty.
func parsePortExpression(expr string) ([]int, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		out := append([]int(nil), defaultTopPorts...)
		sort.Ints(out)
		return out, nil
	}
	if err := ValidatePorts(expr); err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	for _, part := range strings.Split(expr, ",") {
		bounds := strings.SplitN(part, "-", 2)
		lo, err := strconv.Atoi(bounds[0])
		if err != nil || lo < 1 || lo > 65535 {
			return nil, fmt.Errorf("invalid port in %q", expr)
		}
		hi := lo
		if len(bounds) == 2 {
			hi, err = strconv.Atoi(bounds[1])
			if err != nil || hi < lo || hi > 65535 {
				return nil, fmt.Errorf("invalid port range in %q", expr)
			}
		}
		if hi-lo+1 > maxPortsPerNativeScan {
			return nil, fmt.Errorf("port expression selects more than %d ports", maxPortsPerNativeScan)
		}
		for p := lo; p <= hi; p++ {
			seen[p] = true
			if len(seen) > maxPortsPerNativeScan {
				return nil, fmt.Errorf("port expression selects more than %d ports", maxPortsPerNativeScan)
			}
		}
	}
	out := make([]int, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Ints(out)
	return out, nil
}

func (portsAdapter) Execute(ctx context.Context, req Request, authorize func(string) error) (Result, error) {
	ref, err := ParseTarget(req.Target)
	if err != nil {
		return Result{}, err
	}
	ports, err := parsePortExpression(req.Ports)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidRun, err)
	}
	if authorize != nil {
		if err := authorize(req.Target); err != nil {
			return Result{}, err
		}
	}
	host := ref.Host
	var (
		mu       sync.Mutex
		findings []Finding
		evidence []Evidence
		authErr  error
		rateC    <-chan time.Time
		stopTick chan struct{}
	)
	if req.RateLimit > 0 {
		interval := time.Second / time.Duration(req.RateLimit)
		if interval < time.Millisecond {
			interval = time.Millisecond
		}
		ticker := time.NewTicker(interval)
		rateC = ticker.C
		stopTick = make(chan struct{})
		defer func() {
			close(stopTick)
			ticker.Stop()
		}()
	}
	sem := make(chan struct{}, portScanWorkers)
	var wg sync.WaitGroup
	for _, port := range ports {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			addr := net.JoinHostPort(host, strconv.Itoa(port))
			if authorize != nil {
				if err := authorize(addr); err != nil {
					mu.Lock()
					if authErr == nil {
						authErr = err
					}
					mu.Unlock()
					return
				}
			}
			if rateC != nil {
				select {
				case <-ctx.Done():
					return
				case <-rateC:
				case <-stopTick:
					return
				}
			}
			dialer := net.Dialer{Timeout: portScanDialTimeout}
			conn, dialErr := dialer.DialContext(ctx, "tcp", addr)
			if dialErr != nil {
				return
			}
			_ = conn.Close()
			service := commonServiceNames[port]
			title := fmt.Sprintf("Open TCP port %d", port)
			if service != "" {
				title += " (" + service + ")"
			}
			records := map[string]any{"host": host, "port": port, "protocol": "tcp", "service": service, "address": addr}
			excerpt, _ := json.MarshalIndent(records, "", "  ")
			ev := newEvidence("port-open", "ports", fmt.Sprintf("Open TCP port %d on %s", port, host), string(excerpt))
			finding := Finding{
				Title:       title,
				Severity:    SeverityInfo,
				Status:      StatusUnconfirmed,
				Category:    "network",
				Tool:        "ports",
				Template:    fmt.Sprintf("ports:%d/tcp", port),
				Target:      req.Target,
				MatchedAt:   addr,
				Description: fmt.Sprintf("A TCP connection to %s succeeded. Open ports expand the attack surface; confirm the service is expected and reachable only where intended.", addr),
				Remediation: "Close unused ports and restrict reachable services with firewalls or security groups.",
				Tags:        []string{"port", "network", "tcp"},
				EvidenceIDs: []string{ev.ID},
			}
			mu.Lock()
			evidence = append(evidence, ev)
			findings = append(findings, finding)
			mu.Unlock()
		}(port)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if len(findings) == 0 && authErr != nil {
		return Result{}, authErr
	}
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].MatchedAt < findings[j].MatchedAt })
	sort.SliceStable(evidence, func(i, j int) bool { return evidence[i].Summary < evidence[j].Summary })
	return Result{Findings: findings, Evidence: evidence}, nil
}
