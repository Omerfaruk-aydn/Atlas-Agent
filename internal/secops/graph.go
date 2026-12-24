package secops

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const graphVersion = 1

// Asset is a host, IP, URL or service port observed in security runs.
type Asset struct {
	ID             string         `json:"id"`
	Kind           string         `json:"kind"`
	Value          string         `json:"value"`
	Host           string         `json:"host,omitempty"`
	Port           string         `json:"port,omitempty"`
	Scheme         string         `json:"scheme,omitempty"`
	Attributes     map[string]any `json:"attributes,omitempty"`
	Tags           []string       `json:"tags,omitempty"`
	Sources        []string       `json:"sources,omitempty"`
	RunIDs         []string       `json:"run_ids,omitempty"`
	Findings       int            `json:"findings"`
	BySeverity     map[string]int `json:"by_severity,omitempty"`
	FirstSeen      time.Time      `json:"first_seen,omitempty"`
	LastSeen       time.Time      `json:"last_seen,omitempty"`
	LastObservedBy string         `json:"last_observed_by,omitempty"`
}

// GraphEdge connects two assets discovered together, such as a host and one
// of its IP addresses or a URL and the endpoint it redirects to.
type GraphEdge struct {
	ID        string    `json:"id"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Kind      string    `json:"kind"`
	Label     string    `json:"label,omitempty"`
	Sources   []string  `json:"sources,omitempty"`
	FirstSeen time.Time `json:"first_seen,omitempty"`
	LastSeen  time.Time `json:"last_seen,omitempty"`
}

// Graph is the workspace's persistent asset and exploration graph. It is
// updated after every completed run and can be rebuilt from run history.
type Graph struct {
	Version       int         `json:"version"`
	UpdatedAt     time.Time   `json:"updated_at,omitempty"`
	ProcessedRuns []string    `json:"processed_runs,omitempty"`
	Assets        []Asset     `json:"assets"`
	Edges         []GraphEdge `json:"edges"`
}

// AdapterCoverage is the latest execution summary for one adapter on a target.
type AdapterCoverage struct {
	Adapter    string         `json:"adapter"`
	LastRunID  string         `json:"last_run_id,omitempty"`
	Status     RunStatus      `json:"status,omitempty"`
	Active     bool           `json:"active,omitempty"`
	Findings   int            `json:"findings"`
	BySeverity map[string]int `json:"by_severity,omitempty"`
	LastRunAt  time.Time      `json:"last_run_at,omitempty"`
}

// CoverageRow is the coverage matrix entry for one target.
type CoverageRow struct {
	Target  string            `json:"target"`
	Cells   []AdapterCoverage `json:"cells"`
	Missing []string          `json:"missing,omitempty"`
}

// CoverageReport summarizes which adapters have run against each target and
// which authorized targets have never been tested.
type CoverageReport struct {
	GeneratedAt time.Time     `json:"generated_at"`
	Targets     []CoverageRow `json:"targets"`
	Uncovered   []string      `json:"uncovered,omitempty"`
	TotalRuns   int           `json:"total_runs"`
}

// GraphPath returns the file holding the persisted graph.
func (s *Store) GraphPath() string {
	return filepath.Join(s.Dir(), "graph.json")
}

func newGraph() Graph {
	return Graph{Version: graphVersion, Assets: []Asset{}, Edges: []GraphEdge{}}
}

func (s *Store) loadGraphLocked() (Graph, error) {
	data, err := os.ReadFile(s.GraphPath())
	if err != nil {
		return Graph{}, err
	}
	graph := newGraph()
	if err := json.Unmarshal(data, &graph); err != nil {
		return Graph{}, err
	}
	if graph.Assets == nil {
		graph.Assets = []Asset{}
	}
	if graph.Edges == nil {
		graph.Edges = []GraphEdge{}
	}
	return graph, nil
}

func (s *Store) saveGraphLocked(graph Graph) error {
	graph.Version = graphVersion
	if graph.Assets == nil {
		graph.Assets = []Asset{}
	}
	if graph.Edges == nil {
		graph.Edges = []GraphEdge{}
	}
	sortGraph(&graph)
	data, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.GraphPath(), append(data, '\n'))
}

// LoadGraph returns the persisted graph. When the graph file is missing or
// unreadable, it is rebuilt from the persisted run history and saved.
func (s *Store) LoadGraph() (Graph, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	graph, err := s.loadGraphLocked()
	if err == nil {
		return graph, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		// A corrupt graph is rebuilt from run history rather than blocking
		// operators and agents.
		graph = newGraph()
	} else {
		graph = newGraph()
	}
	runs, runErr := s.loadAllRunsLocked()
	if runErr != nil {
		return Graph{}, runErr
	}
	now := time.Now().UTC()
	for _, run := range runs {
		mergeRunIntoGraph(&graph, run, now)
	}
	graph.UpdatedAt = now
	if saveErr := s.saveGraphLocked(graph); saveErr != nil {
		return graph, nil
	}
	return graph, nil
}

// RebuildGraph discards the cached graph and rebuilds it from every run.
func (s *Store) RebuildGraph() (Graph, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	runs, err := s.loadAllRunsLocked()
	if err != nil {
		return Graph{}, err
	}
	graph := newGraph()
	now := time.Now().UTC()
	for _, run := range runs {
		mergeRunIntoGraph(&graph, run, now)
	}
	graph.UpdatedAt = now
	if err := s.saveGraphLocked(graph); err != nil {
		return Graph{}, err
	}
	return graph, nil
}

func (s *Store) applyRunToGraph(run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	graph, err := s.loadGraphLocked()
	if err != nil {
		graph = newGraph()
	}
	now := time.Now().UTC()
	if !mergeRunIntoGraph(&graph, run, now) {
		return nil
	}
	graph.UpdatedAt = now
	return s.saveGraphLocked(graph)
}

// loadAllRunsLocked reads every run record oldest-first.
func (s *Store) loadAllRunsLocked() ([]Run, error) {
	entries, err := os.ReadDir(s.RunsDir())
	if errors.Is(err, os.ErrNotExist) {
		return []Run{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing security runs: %w", err)
	}
	runs := make([]Run, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(s.RunsDir(), entry.Name()))
		if readErr != nil {
			continue
		}
		var run Run
		if unmarshalErr := json.Unmarshal(data, &run); unmarshalErr != nil || run.ID == "" {
			continue
		}
		if run.Findings == nil {
			run.Findings = []Finding{}
		}
		runs = append(runs, run)
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].StartedAt.Equal(runs[j].StartedAt) {
			return runs[i].ID < runs[j].ID
		}
		return runs[i].StartedAt.Before(runs[j].StartedAt)
	})
	return runs, nil
}

type graphBuilder struct {
	assets map[string]*Asset
	edges  map[string]*GraphEdge
}

func newGraphBuilder(graph *Graph) *graphBuilder {
	b := &graphBuilder{assets: map[string]*Asset{}, edges: map[string]*GraphEdge{}}
	for i := range graph.Assets {
		asset := graph.Assets[i]
		b.assets[asset.ID] = &asset
	}
	for i := range graph.Edges {
		edge := graph.Edges[i]
		b.edges[edge.ID] = &edge
	}
	return b
}

func (b *graphBuilder) finish(graph *Graph) {
	graph.Assets = graph.Assets[:0]
	for _, asset := range b.assets {
		graph.Assets = append(graph.Assets, *asset)
	}
	graph.Edges = graph.Edges[:0]
	for _, edge := range b.edges {
		graph.Edges = append(graph.Edges, *edge)
	}
	sortGraph(graph)
}

func sortGraph(graph *Graph) {
	sort.SliceStable(graph.Assets, func(i, j int) bool {
		if graph.Assets[i].Kind != graph.Assets[j].Kind {
			return graph.Assets[i].Kind < graph.Assets[j].Kind
		}
		return graph.Assets[i].Value < graph.Assets[j].Value
	})
	sort.SliceStable(graph.Edges, func(i, j int) bool {
		if graph.Edges[i].From != graph.Edges[j].From {
			return graph.Edges[i].From < graph.Edges[j].From
		}
		if graph.Edges[i].Kind != graph.Edges[j].Kind {
			return graph.Edges[i].Kind < graph.Edges[j].Kind
		}
		return graph.Edges[i].To < graph.Edges[j].To
	})
	sort.Strings(graph.ProcessedRuns)
}

func mergeRunIntoGraph(graph *Graph, run Run, now time.Time) bool {
	if run.ID == "" {
		return false
	}
	for _, id := range graph.ProcessedRuns {
		if id == run.ID {
			return false
		}
	}
	graph.ProcessedRuns = append(graph.ProcessedRuns, run.ID)
	if run.Status != RunCompleted && run.Status != RunFailed {
		return true
	}
	if run.Status == RunFailed && len(run.Findings) == 0 {
		return true
	}

	b := newGraphBuilder(graph)
	seen := run.FinishedAt
	if seen.IsZero() {
		seen = run.StartedAt
	}
	if seen.IsZero() {
		seen = now
	}
	source := run.Adapter
	runID := run.ID

	var targetHostID string
	if ref, err := ParseTarget(run.Target); err == nil {
		if ref.IP != nil {
			targetHostID = b.addAsset("ip", ref.IP.String(), source, runID, seen, map[string]any{"role": "target"}, nil)
		} else {
			targetHostID = b.addAsset("host", ref.Host, source, runID, seen, map[string]any{"role": "target"}, nil)
		}
		if run.Adapter != "web" && run.Adapter != "templates" && ref.Host != "" && ref.IP == nil {
			// Keep the target asset available for links found in findings.
			_ = targetHostID
		}
	}

	for _, finding := range run.Findings {
		touched := map[string]bool{}
		evidenceByID := make(map[string]Evidence, len(run.Evidence))
		for _, ev := range run.Evidence {
			evidenceByID[ev.ID] = ev
		}
		touch := func(id string) {
			if id != "" {
				touched[id] = true
			}
		}

		if targetHostID != "" {
			touch(targetHostID)
		}

		// Direct location fields.
		for _, raw := range []string{finding.Target, finding.MatchedAt} {
			for _, ref := range b.addLocation(raw, source, runID, seen, nil) {
				touch(ref)
			}
		}

		// Adapter-specific structured findings.
		switch {
		case finding.Tool == "nmap" || strings.HasPrefix(finding.Template, "tcp/") || strings.HasPrefix(finding.Template, "udp/"):
			hosts, ips, portValue, proto, port := parseNmapLocation(finding.MatchedAt)
			var hostID string
			for _, host := range hosts {
				id := b.addAsset("host", host, source, runID, seen, map[string]any{"role": "target"}, nil)
				touch(id)
				if hostID == "" {
					hostID = id
				}
			}
			for _, ip := range ips {
				id := b.addAsset("ip", ip, source, runID, seen, map[string]any{"role": "target"}, nil)
				touch(id)
				if hostID == "" {
					hostID = id
				}
				for _, host := range hosts {
					hostAsset := b.findByValue("host", host)
					if hostAsset != nil {
						b.addEdge(hostAsset.ID, id, "resolves_to", "", source, seen)
					}
				}
			}
			if portValue != "" {
				attrs := map[string]any{"port": port, "protocol": proto}
				if finding.Category == "service" {
					attrs["role"] = "service"
				}
				portID := b.addAsset("port", portValue, source, runID, seen, attrs, finding.Tags)
				touch(portID)
				if hostID != "" {
					b.addEdge(hostID, portID, "exposes", proto, source, seen)
				}
			}
		case strings.HasPrefix(finding.Template, "web:redirect"):
			for _, edge := range parseRedirectEdges(finding) {
				from := b.addAsset("url", edge.from, source, runID, seen, nil, nil)
				to := b.addAsset("url", edge.to, source, runID, seen, nil, nil)
				touch(from)
				touch(to)
				b.addEdge(from, to, "redirects_to", edge.label, source, seen)
			}
		}

		// Structured evidence (dns records and probe JSON).
		for _, eid := range finding.EvidenceIDs {
			ev, ok := evidenceByID[eid]
			if !ok {
				continue
			}
			for _, ref := range b.addEvidence(ev, source, runID, seen) {
				touch(ref)
			}
		}

		// Attributes from probe tags (httpx carries technologies as tags).
		if finding.Tool == "httpx" || finding.Tool == "whatweb" || finding.Tool == "templates" {
			if asset := b.findByValue("url", finding.MatchedAt); asset != nil {
				for _, tag := range finding.Tags {
					tag = strings.ToLower(strings.TrimSpace(tag))
					if tag == "" || tag == "http" || tag == "https" || tag == "asset" || tag == "endpoint" {
						continue
					}
					if _, err := fmt.Sscanf(tag, "%d", new(int)); err == nil {
						continue
					}
					asset.Tags = appendUnique(asset.Tags, tag)
				}
			}
		}

		for id := range touched {
			asset, ok := b.assets[id]
			if !ok {
				continue
			}
			asset.Findings++
			if finding.Severity.Valid() {
				if asset.BySeverity == nil {
					asset.BySeverity = map[string]int{}
				}
				asset.BySeverity[string(finding.Severity)]++
			}
			if finding.Title != "" && finding.Category == "asset" && finding.Severity == SeverityInfo {
				if asset.Attributes == nil {
					asset.Attributes = map[string]any{}
				}
				if _, exists := asset.Attributes["title"]; !exists && finding.Description != "" {
					asset.Attributes["title"] = truncateText(finding.Description, 160)
				}
			}
		}
	}
	b.finish(graph)
	return true
}

func (b *graphBuilder) findByValue(kind, value string) *Asset {
	id := assetID(kind, value)
	return b.assets[id]
}

func (b *graphBuilder) addAsset(kind, value, source, runID string, seen time.Time, attrs map[string]any, tags []string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = assetCanonicalValue(kind, value)
	if value == "" {
		return ""
	}
	id := assetID(kind, value)
	asset, ok := b.assets[id]
	if !ok {
		asset = &Asset{ID: id, Kind: kind, Value: value, FirstSeen: seen}
		b.assets[id] = asset
	}
	if asset.FirstSeen.IsZero() || (!seen.IsZero() && seen.Before(asset.FirstSeen)) {
		asset.FirstSeen = seen
	}
	if seen.After(asset.LastSeen) {
		asset.LastSeen = seen
		asset.LastObservedBy = source
	}
	if source != "" {
		asset.Sources = appendUnique(asset.Sources, source)
	}
	if runID != "" {
		asset.RunIDs = appendBoundedUnique(asset.RunIDs, runID, 20)
	}
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag != "" && tag != "port" && tag != "tcp" && tag != "udp" {
			asset.Tags = appendUnique(asset.Tags, tag)
		}
	}
	if kind == "url" {
		if u, err := url.Parse(value); err == nil {
			asset.Scheme = u.Scheme
			asset.Host = strings.ToLower(u.Hostname())
		}
	}
	if kind == "port" {
		if ref, ok := parsePortValue(value); ok {
			asset.Host = ref.host
			asset.Port = ref.port
			if attrs == nil {
				attrs = map[string]any{}
			}
			if _, exists := attrs["protocol"]; !exists && ref.proto != "" {
				attrs["protocol"] = ref.proto
			}
		}
	}
	if attrs != nil {
		if asset.Attributes == nil {
			asset.Attributes = map[string]any{}
		}
		for key, val := range attrs {
			if _, exists := asset.Attributes[key]; !exists || val != nil {
				asset.Attributes[key] = val
			}
		}
	}
	return id
}

func (b *graphBuilder) addEdge(from, to, kind, label, source string, seen time.Time) {
	if from == "" || to == "" || from == to {
		return
	}
	id := "G-" + ShortHash(from+"|"+kind+"|"+to, 10)
	edge, ok := b.edges[id]
	if !ok {
		edge = &GraphEdge{ID: id, From: from, To: to, Kind: kind, FirstSeen: seen}
		b.edges[id] = edge
	}
	if edge.FirstSeen.IsZero() || (!seen.IsZero() && seen.Before(edge.FirstSeen)) {
		edge.FirstSeen = seen
	}
	if seen.After(edge.LastSeen) {
		edge.LastSeen = seen
	}
	if label != "" && edge.Label == "" {
		edge.Label = label
	}
	if source != "" {
		edge.Sources = appendUnique(edge.Sources, source)
	}
}

func assetID(kind, value string) string {
	return "A-" + ShortHash(kind+"|"+value, 10)
}

func assetCanonicalValue(kind, value string) string {
	switch kind {
	case "host":
		value = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
		if net.ParseIP(value) != nil {
			return value
		}
		if !hostnamePattern.MatchString(value) {
			return ""
		}
		return value
	case "ip":
		ip := net.ParseIP(strings.TrimSpace(value))
		if ip == nil {
			return ""
		}
		return ip.String()
	case "url":
		return canonicalAssetURL(value)
	case "port":
		value = strings.ToLower(strings.TrimSpace(value))
		return value
	}
	return strings.TrimSpace(value)
}

func canonicalAssetURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	u.RawQuery = ""
	if u.Path == "" {
		u.Path = "/"
	}
	if u.Path != "/" {
		u.Path = strings.TrimRight(u.Path, "/")
	}
	return u.String()
}

type portRef struct {
	host  string
	port  string
	proto string
}

func parsePortValue(value string) (portRef, bool) {
	proto := ""
	if idx := strings.LastIndex(value, "/"); idx > 0 {
		proto = value[idx+1:]
		value = value[:idx]
	}
	host := ""
	port := ""
	if strings.HasPrefix(value, "[") {
		if h, p, err := net.SplitHostPort(value); err == nil {
			host, port = h, p
		}
	} else if idx := strings.LastIndex(value, ":"); idx > 0 {
		host, port = value[:idx], value[idx+1:]
	}
	if host == "" || port == "" {
		return portRef{}, false
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return portRef{}, false
		}
	}
	if port == "" {
		return portRef{}, false
	}
	return portRef{host: host, port: port, proto: proto}, true
}

// addLocation parses a target, URL, host:port or IP and registers assets.
func (b *graphBuilder) addLocation(raw, source, runID string, seen time.Time, attrs map[string]any) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var ids []string
	addHostOrIP := func(host string) string {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if host == "" {
			return ""
		}
		if ip := net.ParseIP(host); ip != nil {
			id := b.addAsset("ip", ip.String(), source, runID, seen, attrs, nil)
			ids = append(ids, id)
			return id
		}
		if hostnamePattern.MatchString(host) {
			id := b.addAsset("host", host, source, runID, seen, attrs, nil)
			ids = append(ids, id)
			return id
		}
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return nil
		}
		urlID := b.addAsset("url", raw, source, runID, seen, attrs, nil)
		if urlID != "" {
			ids = append(ids, urlID)
		}
		hostID := addHostOrIP(u.Hostname())
		if urlID != "" && hostID != "" {
			b.addEdge(hostID, urlID, "serves", u.Scheme, source, seen)
		}
		if port := u.Port(); port != "" {
			portID := b.addAsset("port", net.JoinHostPort(strings.ToLower(u.Hostname()), port), source, runID, seen, map[string]any{"port": port}, nil)
			if portID != "" {
				ids = append(ids, portID)
				if hostID != "" {
					b.addEdge(hostID, portID, "exposes", "", source, seen)
				}
			}
		}
		return uniqueStrings(ids)
	}
	if ip := net.ParseIP(raw); ip != nil {
		addHostOrIP(raw)
		return uniqueStrings(ids)
	}
	// host:port[/proto]
	candidate := raw
	if idx := strings.IndexAny(candidate, " /"); idx > 0 {
		candidate = candidate[:idx]
	}
	if host, port, err := net.SplitHostPort(candidate); err == nil && host != "" && port != "" {
		hostID := addHostOrIP(host)
		proto := ""
		portOnly := port
		if h, p, splitErr := net.SplitHostPort(candidate); splitErr == nil {
			_ = h
			portOnly = p
		}
		portID := b.addAsset("port", net.JoinHostPort(strings.ToLower(host), portOnly), source, runID, seen, map[string]any{"port": portOnly}, nil)
		if portID != "" {
			ids = append(ids, portID)
			if hostID != "" {
				b.addEdge(hostID, portID, "exposes", proto, source, seen)
			}
		}
		return uniqueStrings(ids)
	}
	// Nmap style: "name (ip):22/tcp".
	if hosts, ips, portValue, proto, port := parseNmapLocation(raw); portValue != "" {
		for _, host := range hosts {
			addHostOrIP(host)
		}
		for _, ip := range ips {
			addHostOrIP(ip)
		}
		portID := b.addAsset("port", portValue, source, runID, seen, map[string]any{"port": port, "protocol": proto}, nil)
		if portID != "" {
			ids = append(ids, portID)
		}
		return uniqueStrings(ids)
	}
	addHostOrIP(raw)
	return uniqueStrings(ids)
}

func (b *graphBuilder) addEvidence(ev Evidence, source, runID string, seen time.Time) []string {
	var doc map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(ev.Excerpt)), &doc); err != nil {
		return nil
	}
	var ids []string
	host := strings.ToLower(strings.TrimSuffix(stringField(doc, "host"), "."))
	hostID := ""
	if host != "" {
		if ip := net.ParseIP(host); ip != nil {
			hostID = b.addAsset("ip", ip.String(), source, runID, seen, nil, nil)
		} else if hostnamePattern.MatchString(host) {
			hostID = b.addAsset("host", host, source, runID, seen, map[string]any{"role": "target"}, nil)
		}
		if hostID != "" {
			ids = append(ids, hostID)
		}
	}
	if urlValue := stringField(doc, "url"); urlValue != "" {
		ids = append(ids, b.addAsset("url", urlValue, source, runID, seen, nil, nil))
	}
	if ip := stringField(doc, "ip"); ip != "" {
		ipID := b.addAsset("ip", ip, source, runID, seen, nil, nil)
		if ipID != "" {
			ids = append(ids, ipID)
			if hostID != "" {
				b.addEdge(hostID, ipID, "resolves_to", "", source, seen)
			}
		}
	}
	if hostID != "" {
		for _, field := range []string{"ipv4", "ipv6"} {
			for _, rawIP := range stringSliceField(doc, field) {
				ipID := b.addAsset("ip", rawIP, source, runID, seen, nil, nil)
				if ipID != "" {
					ids = append(ids, ipID)
					b.addEdge(hostID, ipID, "resolves_to", "", source, seen)
				}
			}
		}
	}
	if target := stringField(doc, "target"); target != "" && hostID != "" {
		targetID := b.addAsset("host", target, source, runID, seen, nil, nil)
		if targetID != "" && targetID != hostID {
			ids = append(ids, targetID)
			b.addEdge(hostID, targetID, "cname", "", source, seen)
		}
	}
	if strings.HasPrefix(ev.Summary, "DNS name servers") || ev.Summary == "Name servers for "+host {
		for _, rawHost := range stringSliceField(doc, "records") {
			nsID := b.addAsset("host", rawHost, source, runID, seen, map[string]any{"role": "nameserver"}, nil)
			if nsID != "" && hostID != "" {
				ids = append(ids, nsID)
				b.addEdge(hostID, nsID, "nameserver", "", source, seen)
			}
		}
	}
	if records, ok := doc["records"].([]any); ok {
		for _, rawRecord := range records {
			record, ok := rawRecord.(map[string]any)
			if !ok {
				continue
			}
			if mxHost := stringField(record, "host"); mxHost != "" {
				mxID := b.addAsset("host", mxHost, source, runID, seen, map[string]any{"role": "mail"}, nil)
				if mxID != "" && hostID != "" {
					ids = append(ids, mxID)
					b.addEdge(hostID, mxID, "mail", "", source, seen)
				}
			}
		}
	}
	if title := stringField(doc, "title"); title != "" {
		if urlID := b.addAsset("url", stringField(doc, "url"), source, runID, seen, nil, nil); urlID != "" {
			if asset := b.assets[urlID]; asset != nil && asset.Attributes == nil {
				asset.Attributes = map[string]any{"title": title}
			}
		}
	}
	return uniqueStrings(ids)
}

func stringField(doc map[string]any, key string) string {
	if value, ok := doc[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func stringSliceField(doc map[string]any, key string) []string {
	raw, ok := doc[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if value, ok := item.(string); ok && strings.TrimSpace(value) != "" {
			out = append(out, strings.TrimSpace(value))
		}
	}
	return out
}

var nmapLocationPattern = regexp.MustCompile(`^(.+?):(\d+)/(tcp|udp)$`)

func parseNmapLocation(raw string) (hosts, ips []string, portValue, proto, port string) {
	raw = strings.TrimSpace(raw)
	match := nmapLocationPattern.FindStringSubmatch(raw)
	if len(match) != 4 {
		return nil, nil, "", "", ""
	}
	hostPart, port, proto := match[1], match[2], match[3]
	// "demo.example.com (192.0.2.10)" or a bare host/IP.
	if idx := strings.Index(hostPart, "("); idx >= 0 {
		name := strings.TrimSpace(hostPart[:idx])
		ipPart := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(hostPart[idx+1:]), ")"))
		if name != "" {
			hosts = append(hosts, strings.ToLower(name))
		}
		if ip := net.ParseIP(ipPart); ip != nil {
			ips = append(ips, ip.String())
		}
	} else {
		hostPart = strings.TrimSpace(hostPart)
		if ip := net.ParseIP(hostPart); ip != nil {
			ips = append(ips, ip.String())
		} else if hostPart != "" {
			hosts = append(hosts, strings.ToLower(hostPart))
		}
	}
	primary := ""
	if len(hosts) > 0 {
		primary = hosts[0]
	} else if len(ips) > 0 {
		primary = ips[0]
	}
	if primary == "" {
		return hosts, ips, "", proto, port
	}
	return hosts, ips, primary + ":" + port + "/" + proto, proto, port
}

type redirectEdge struct {
	from  string
	to    string
	label string
}

var redirectTargetPattern = regexp.MustCompile(`Redirects to (https?://\S+?)\.?\s*$`)

func parseRedirectEdges(finding Finding) []redirectEdge {
	match := redirectTargetPattern.FindStringSubmatch(strings.TrimSpace(finding.Description))
	if len(match) != 2 {
		return nil
	}
	from := canonicalAssetURL(finding.MatchedAtOrTarget())
	to := canonicalAssetURL(strings.TrimRight(match[1], ".,)"))
	if from == "" || to == "" || from == to {
		return nil
	}
	return []redirectEdge{{from: from, to: to, label: finding.Template}}
}

func appendUnique(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func appendBoundedUnique(values []string, value string, max int) []string {
	values = appendUnique(values, value)
	if max > 0 && len(values) > max {
		values = values[len(values)-max:]
	}
	return values
}

// BuildCoverage computes the coverage matrix from persisted runs and scope.
// installed lists adapter IDs that are available; missing adapter hints are
// derived from it.
func (s *Service) Coverage() (CoverageReport, error) {
	store := s.store
	store.mu.Lock()
	runs, err := store.loadAllRunsLocked()
	scope, scopeErr := store.loadScopeLocked()
	store.mu.Unlock()
	if err != nil {
		return CoverageReport{}, err
	}
	if scopeErr != nil {
		return CoverageReport{}, scopeErr
	}
	installed := make([]string, 0)
	for _, tool := range s.Tools() {
		if tool.Installed {
			installed = append(installed, tool.ID)
		}
	}
	return buildCoverage(runs, scope, installed), nil
}

func buildCoverage(runs []Run, scope Scope, installed []string) CoverageReport {
	report := CoverageReport{
		GeneratedAt: time.Now().UTC(),
		Targets:     []CoverageRow{},
		Uncovered:   []string{},
		TotalRuns:   len(runs),
	}
	type targetState struct {
		row   CoverageRow
		cells map[string]*AdapterCoverage
	}
	rows := map[string]*targetState{}
	rowFor := func(target string) *targetState {
		key := strings.ToLower(strings.TrimSpace(target))
		state, ok := rows[key]
		if !ok {
			state = &targetState{row: CoverageRow{Target: strings.TrimSpace(target), Cells: []AdapterCoverage{}}, cells: map[string]*AdapterCoverage{}}
			rows[key] = state
		}
		return state
	}
	for _, run := range runs {
		state := rowFor(run.Target)
		at := run.FinishedAt
		if at.IsZero() {
			at = run.StartedAt
		}
		cell, ok := state.cells[run.Adapter]
		if !ok {
			cell = &AdapterCoverage{Adapter: run.Adapter}
			state.cells[run.Adapter] = cell
		}
		if at.After(cell.LastRunAt) || cell.LastRunID == "" {
			cell.LastRunID = run.ID
			cell.Status = run.Status
			cell.Active = run.Active
			cell.Findings = len(run.Findings)
			cell.LastRunAt = at
			cell.BySeverity = run.Summarize().BySeverity
		}
	}
	for _, scopeTarget := range scope.Targets {
		covered := false
		for key := range rows {
			ruleScope := Scope{Targets: []string{scopeTarget}}
			if err := ruleScope.Check(key); err == nil {
				covered = true
				break
			}
		}
		if !covered {
			rowFor(scopeTarget)
			report.Uncovered = append(report.Uncovered, scopeTarget)
		}
	}
	for _, state := range rows {
		sort.SliceStable(state.row.Cells, func(i, j int) bool { return state.row.Cells[i].Adapter < state.row.Cells[j].Adapter })
		cells := make([]AdapterCoverage, 0, len(state.cells))
		for _, cell := range state.cells {
			cells = append(cells, *cell)
		}
		sort.SliceStable(cells, func(i, j int) bool { return cells[i].Adapter < cells[j].Adapter })
		state.row.Cells = cells
		// Suggest installed adapters that have not run against this target.
		ipTarget := false
		if ref, err := ParseTarget(state.row.Target); err == nil && ref.IP != nil {
			ipTarget = true
		}
		for _, adapter := range installed {
			if (adapter == "dns" || adapter == "subfinder") && ipTarget {
				continue
			}
			found := false
			for _, cell := range state.cells {
				if cell.Adapter == adapter {
					found = true
					break
				}
			}
			if !found {
				state.row.Missing = append(state.row.Missing, adapter)
			}
		}
		sort.Strings(state.row.Missing)
		report.Targets = append(report.Targets, state.row)
	}
	sort.SliceStable(report.Targets, func(i, j int) bool {
		return strings.ToLower(report.Targets[i].Target) < strings.ToLower(report.Targets[j].Target)
	})
	sort.Strings(report.Uncovered)
	return report
}

// RenderGraphMarkdown renders an inventory summary for operators and agents.
func RenderGraphMarkdown(graph Graph, limit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Asset graph\n\n")
	fmt.Fprintf(&b, "- **Assets:** %d\n- **Edges:** %d\n- **Processed runs:** %d\n", len(graph.Assets), len(graph.Edges), len(graph.ProcessedRuns))
	if !graph.UpdatedAt.IsZero() {
		fmt.Fprintf(&b, "- **Updated:** %s\n", graph.UpdatedAt.UTC().Format(time.RFC3339))
	}
	b.WriteString("\n## Assets\n\n")
	if len(graph.Assets) == 0 {
		b.WriteString("No assets observed yet.\n")
		return b.String()
	}
	shown := len(graph.Assets)
	if limit > 0 && shown > limit {
		shown = limit
	}
	for _, asset := range graph.Assets[:shown] {
		var extras []string
		if asset.Findings > 0 {
			extras = append(extras, fmt.Sprintf("findings=%d", asset.Findings))
		}
		if len(asset.Sources) > 0 {
			extras = append(extras, "sources="+strings.Join(asset.Sources, ","))
		}
		if len(asset.Tags) > 0 {
			extras = append(extras, "tags="+strings.Join(asset.Tags, ","))
		}
		suffix := ""
		if len(extras) > 0 {
			suffix = " — " + strings.Join(extras, "; ")
		}
		fmt.Fprintf(&b, "- `%s` %s (%s)%s\n", asset.Kind, asset.Value, asset.ID, suffix)
	}
	if shown < len(graph.Assets) {
		fmt.Fprintf(&b, "… and %d more asset(s).\n", len(graph.Assets)-shown)
	}
	if len(graph.Edges) > 0 {
		b.WriteString("\n## Edges\n\n")
		edgeShown := len(graph.Edges)
		if limit > 0 && edgeShown > limit {
			edgeShown = limit
		}
		assetByID := make(map[string]Asset, len(graph.Assets))
		for _, asset := range graph.Assets {
			assetByID[asset.ID] = asset
		}
		for _, edge := range graph.Edges[:edgeShown] {
			from, to := edge.From, edge.To
			if asset, ok := assetByID[edge.From]; ok {
				from = asset.Value
			}
			if asset, ok := assetByID[edge.To]; ok {
				to = asset.Value
			}
			label := ""
			if edge.Label != "" {
				label = " (" + edge.Label + ")"
			}
			fmt.Fprintf(&b, "- %s -%s-> %s%s\n", from, edge.Kind, to, label)
		}
		if edgeShown < len(graph.Edges) {
			fmt.Fprintf(&b, "… and %d more edge(s).\n", len(graph.Edges)-edgeShown)
		}
	}
	return b.String()
}

// RenderCoverageMarkdown renders the coverage matrix for operators and agents.
func RenderCoverageMarkdown(report CoverageReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Coverage matrix\n\n")
	fmt.Fprintf(&b, "- **Runs:** %d\n- **Targets:** %d\n", report.TotalRuns, len(report.Targets))
	if len(report.Uncovered) > 0 {
		fmt.Fprintf(&b, "- **Uncovered scope targets:** %s\n", strings.Join(report.Uncovered, ", "))
	}
	b.WriteString("\n")
	if len(report.Targets) == 0 {
		b.WriteString("No targets have been tested or authorized yet.\n")
		return b.String()
	}
	for _, row := range report.Targets {
		fmt.Fprintf(&b, "## %s\n\n", row.Target)
		if len(row.Cells) == 0 {
			b.WriteString("No runs recorded yet.\n")
		} else {
			for _, cell := range row.Cells {
				detail := fmt.Sprintf("- %s: %s (%d finding(s))", cell.Adapter, cell.Status, cell.Findings)
				if cell.LastRunID != "" {
					detail += " — " + cell.LastRunID
				}
				if len(cell.BySeverity) > 0 {
					parts := make([]string, 0, len(cell.BySeverity))
					for _, sev := range []string{"critical", "high", "medium", "low", "info"} {
						if n := cell.BySeverity[sev]; n > 0 {
							parts = append(parts, fmt.Sprintf("%s:%d", sev, n))
						}
					}
					if len(parts) > 0 {
						detail += " (" + strings.Join(parts, ", ") + ")"
					}
				}
				b.WriteString(detail + "\n")
			}
		}
		if len(row.Missing) > 0 {
			fmt.Fprintf(&b, "- Not yet run (installed): %s\n", strings.Join(row.Missing, ", "))
		}
		b.WriteString("\n")
	}
	return b.String()
}
