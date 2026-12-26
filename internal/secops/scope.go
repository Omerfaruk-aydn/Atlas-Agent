package secops

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxTargets      = 512
	maxTargetLength = 512
)

var (
	hostnamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
	tagPattern      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$`)
	portsPattern    = regexp.MustCompile(`^[0-9]{1,5}(?:-[0-9]{1,5})?(?:,[0-9]{1,5}(?:-[0-9]{1,5})?)*$`)
)

type ruleKind int

const (
	ruleDomain ruleKind = iota
	ruleWildcard
	ruleIP
	ruleCIDR
)

type scopeRule struct {
	kind    ruleKind
	host    string
	port    string
	ip      net.IP
	network *net.IPNet
}

// TargetRef is the parsed host/port identity of a target.
type TargetRef struct {
	Host string
	Port string
	IP   net.IP
}

// ParseTarget extracts the host and port from a URL, host:port or bare host.
// Targets may contain a path or query; only the authority is used for scope
// matching. Userinfo, control characters and wildcards are rejected.
func ParseTarget(raw string) (TargetRef, error) {
	if strings.ContainsAny(raw, "\x00\r\n") {
		return TargetRef{}, fmt.Errorf("%w: target contains control characters", ErrInvalidTarget)
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return TargetRef{}, fmt.Errorf("%w: target is empty", ErrInvalidTarget)
	}
	if len(s) > maxTargetLength {
		return TargetRef{}, fmt.Errorf("%w: target is too long", ErrInvalidTarget)
	}
	if strings.ContainsAny(s, "\t ") {
		return TargetRef{}, fmt.Errorf("%w: target contains whitespace", ErrInvalidTarget)
	}
	if strings.Contains(s, "*") {
		return TargetRef{}, fmt.Errorf("%w: wildcards belong in scope rules, not targets", ErrInvalidTarget)
	}
	scheme := ""
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return TargetRef{}, fmt.Errorf("%w: %q is not a valid URL", ErrInvalidTarget, raw)
		}
		if u.User != nil {
			return TargetRef{}, fmt.Errorf("%w: credentials are not allowed in targets", ErrInvalidTarget)
		}
		scheme = strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return TargetRef{}, fmt.Errorf("%w: only http and https URLs are supported", ErrInvalidTarget)
		}
		s = u.Host
	} else if i := strings.IndexAny(s, "/?#"); i >= 0 {
		if strings.Contains(s[:i], ":") {
			// A bare host:port with a trailing path — keep parsing the authority.
			s = s[:i]
		} else {
			return TargetRef{}, fmt.Errorf("%w: include a scheme for URLs with paths", ErrInvalidTarget)
		}
	}
	host, port, err := splitHostPort(s)
	if err != nil {
		return TargetRef{}, err
	}
	if port != "" {
		p, convErr := strconv.Atoi(port)
		if convErr != nil || p < 1 || p > 65535 {
			return TargetRef{}, fmt.Errorf("%w: invalid port %q", ErrInvalidTarget, port)
		}
	} else {
		switch scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	ip := net.ParseIP(host)
	if ip == nil && !hostnamePattern.MatchString(host) {
		return TargetRef{}, fmt.Errorf("%w: %q is not a valid host", ErrInvalidTarget, host)
	}
	return TargetRef{Host: host, Port: port, IP: ip}, nil
}

func splitHostPort(s string) (host, port string, err error) {
	if s == "" {
		return "", "", fmt.Errorf("%w: host is empty", ErrInvalidTarget)
	}
	if strings.HasPrefix(s, "[") {
		if strings.HasSuffix(s, "]") {
			h := strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
			if ip := net.ParseIP(h); ip == nil || ip.To4() != nil {
				return "", "", fmt.Errorf("%w: %q is not an IPv6 address", ErrInvalidTarget, s)
			}
			return strings.ToLower(h), "", nil
		}
		h, p, splitErr := net.SplitHostPort(s)
		if splitErr != nil {
			return "", "", fmt.Errorf("%w: %q is not a valid host:port", ErrInvalidTarget, s)
		}
		ip := net.ParseIP(h)
		if ip == nil || ip.To4() != nil {
			return "", "", fmt.Errorf("%w: %q is not an IPv6 address", ErrInvalidTarget, h)
		}
		return strings.ToLower(h), p, nil
	}
	colons := strings.Count(s, ":")
	if colons > 1 {
		if ip := net.ParseIP(s); ip != nil && ip.To4() == nil {
			return strings.ToLower(s), "", nil
		}
		return "", "", fmt.Errorf("%w: %q is not a valid host", ErrInvalidTarget, s)
	}
	if colons == 1 {
		h, p, splitErr := net.SplitHostPort(s)
		if splitErr != nil || h == "" || p == "" {
			return "", "", fmt.Errorf("%w: %q is not a valid host:port", ErrInvalidTarget, s)
		}
		s, port = h, p
	}
	host = strings.ToLower(strings.TrimSuffix(s, "."))
	if host == "" {
		return "", "", fmt.Errorf("%w: host is empty", ErrInvalidTarget)
	}
	if numericHost(host) && net.ParseIP(host) == nil {
		return "", "", fmt.Errorf("%w: %q is not a valid IP address", ErrInvalidTarget, host)
	}
	return host, port, nil
}

func numericHost(host string) bool {
	if host == "" {
		return false
	}
	for _, r := range host {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

// ParseScopeTarget validates and canonicalizes one scope target. URLs keep
// only their authority; wildcards, IPs and CIDRs are normalized.
func ParseScopeTarget(input string) (string, error) {
	if strings.ContainsAny(input, "\x00\r\n") {
		return "", fmt.Errorf("%w: target contains control characters", ErrInvalidScope)
	}
	raw := strings.TrimSpace(input)
	if raw == "" {
		return "", fmt.Errorf("%w: target is empty", ErrInvalidScope)
	}
	if len(raw) > maxTargetLength {
		return "", fmt.Errorf("%w: target is too long", ErrInvalidScope)
	}
	if strings.ContainsAny(raw, "\t ") {
		return "", fmt.Errorf("%w: target contains whitespace", ErrInvalidScope)
	}
	if _, network, err := net.ParseCIDR(raw); err == nil {
		return network.String(), nil
	}
	if strings.HasPrefix(raw, "*.") {
		rest := strings.TrimPrefix(raw, "*.")
		rest = strings.TrimSuffix(rest, ".")
		if !hostnamePattern.MatchString(strings.ToLower(rest)) {
			return "", fmt.Errorf("%w: %q is not a valid wildcard domain", ErrInvalidScope, raw)
		}
		return "*." + strings.ToLower(rest), nil
	}
	if strings.Contains(raw, "://") || strings.ContainsAny(raw, "/?#") {
		ref, err := ParseTarget(raw)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidScope, err)
		}
		if ref.Host == "" {
			return "", fmt.Errorf("%w: %q has no host", ErrInvalidScope, raw)
		}
		return hostWithPort(ref.Host, ref.Port, raw), nil
	}
	host, port, err := splitHostPort(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidScope, err)
	}
	if port != "" {
		p, convErr := strconv.Atoi(port)
		if convErr != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("%w: invalid port %q", ErrInvalidScope, port)
		}
	}
	if net.ParseIP(host) == nil && !hostnamePattern.MatchString(host) {
		return "", fmt.Errorf("%w: %q is not a valid host", ErrInvalidScope, raw)
	}
	return hostWithPort(host, port, raw), nil
}

func hostWithPort(host, port, raw string) string {
	if port == "" {
		return host
	}
	// URL schemes imply a default port in ParseTarget, but a scope rule
	// entered as https://example.com must keep matching any port.
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil && u.Port() == "" {
			return host
		}
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]:" + port
	}
	return host + ":" + port
}

func parseScopeRule(raw string) (scopeRule, error) {
	canonical, err := ParseScopeTarget(raw)
	if err != nil {
		return scopeRule{}, err
	}
	if _, network, cidrErr := net.ParseCIDR(canonical); cidrErr == nil {
		return scopeRule{kind: ruleCIDR, network: network}, nil
	}
	if strings.HasPrefix(canonical, "*.") {
		return scopeRule{kind: ruleWildcard, host: strings.TrimPrefix(canonical, "*.")}, nil
	}
	host, port, splitErr := splitHostPort(canonical)
	if splitErr != nil {
		return scopeRule{}, splitErr
	}
	if ip := net.ParseIP(host); ip != nil {
		return scopeRule{kind: ruleIP, host: host, port: port, ip: ip}, nil
	}
	return scopeRule{kind: ruleDomain, host: host, port: port}, nil
}

func (r scopeRule) matches(ref TargetRef) bool {
	if r.port != "" {
		// A rule with an explicit port only matches that port. A bare
		// target without a scheme has no port, so it cannot match.
		if ref.Port == "" || ref.Port != r.port {
			return false
		}
	}
	switch r.kind {
	case ruleDomain:
		return ref.Host == r.host || strings.HasSuffix(ref.Host, "."+r.host)
	case ruleWildcard:
		return strings.HasSuffix(ref.Host, "."+r.host) && ref.Host != r.host
	case ruleIP:
		return ref.IP != nil && ref.IP.Equal(r.ip)
	case ruleCIDR:
		return ref.IP != nil && r.network.Contains(ref.IP)
	}
	return false
}

// Validate checks the scope's target syntax, limits and counters.
func (s Scope) Validate() error {
	if len(s.Targets) > maxTargets {
		return fmt.Errorf("%w: at most %d targets are allowed", ErrInvalidScope, maxTargets)
	}
	if s.RateLimit < 0 || s.RateLimit > 1000 {
		return fmt.Errorf("%w: rate_limit must be between 0 and 1000", ErrInvalidScope)
	}
	if s.TimeoutSeconds < 0 || s.TimeoutSeconds > MaxTimeoutSeconds {
		return fmt.Errorf("%w: timeout_seconds must be between 0 and %d", ErrInvalidScope, MaxTimeoutSeconds)
	}
	if len(s.Note) > 2000 {
		return fmt.Errorf("%w: note is too long", ErrInvalidScope)
	}
	if len(s.AuthorizedBy) > 200 || strings.ContainsAny(s.AuthorizedBy, "\x00\r\n") {
		return fmt.Errorf("%w: authorized_by is invalid or too long", ErrInvalidScope)
	}
	if !s.ExpiresAt.IsZero() && !s.AuthorizedAt.IsZero() && !s.ExpiresAt.After(s.AuthorizedAt) {
		return fmt.Errorf("%w: expires_at must be after authorized_at", ErrInvalidScope)
	}
	if len(s.Exclude) > maxTargets {
		return fmt.Errorf("%w: at most %d excluded targets are allowed", ErrInvalidScope, maxTargets)
	}
	for _, target := range s.Targets {
		if _, err := parseScopeRule(target); err != nil {
			return err
		}
	}
	for _, target := range s.Exclude {
		if _, err := parseScopeRule(target); err != nil {
			return fmt.Errorf("%w: excluded target %q: %v", ErrInvalidScope, target, err)
		}
	}
	return nil
}

func (s Scope) matchesExclude(ref TargetRef) bool {
	for _, raw := range s.Exclude {
		rule, err := parseScopeRule(raw)
		if err != nil {
			continue
		}
		if rule.matches(ref) {
			return true
		}
	}
	return false
}

// Check verifies that target is covered by the scope. It returns a canonical
// description of the target and whether it matched.
func (s Scope) Check(target string) error {
	if !s.AuthorizationValid(time.Now().UTC()) {
		return fmt.Errorf("%w: authorization window expired at %s", ErrOutOfScope, s.ExpiresAt.UTC().Format(time.RFC3339))
	}
	ref, err := ParseTarget(target)
	if err != nil {
		return err
	}
	if len(s.Targets) == 0 {
		return fmt.Errorf("%w: add the target to the workspace security scope first", ErrScopeEmpty)
	}
	for _, raw := range s.Targets {
		rule, parseErr := parseScopeRule(raw)
		if parseErr != nil {
			continue
		}
		if rule.matches(ref) {
			shown := ref.Host
			if ref.Port != "" && !strings.Contains(target, "://") {
				shown += ":" + ref.Port
			}
			if s.matchesExclude(ref) {
				return fmt.Errorf("%w: %s is explicitly excluded from the authorized scope", ErrOutOfScope, shown)
			}
			return nil
		}
	}
	shown := ref.Host
	if ref.Port != "" && !strings.Contains(target, "://") {
		shown += ":" + ref.Port
	}
	return fmt.Errorf("%w: %s is not covered by any authorized target", ErrOutOfScope, shown)
}

// AddExclude validates and adds a target exclusion rule.
func (s *Scope) AddExclude(target string) (bool, error) {
	canonical, err := ParseScopeTarget(target)
	if err != nil {
		return false, err
	}
	for _, existing := range s.Exclude {
		if strings.EqualFold(existing, canonical) {
			return false, nil
		}
	}
	if len(s.Exclude) >= maxTargets {
		return false, fmt.Errorf("%w: at most %d excluded targets are allowed", ErrInvalidScope, maxTargets)
	}
	s.Exclude = append(s.Exclude, canonical)
	s.UpdatedAt = time.Now().UTC()
	return true, nil
}

// RemoveExclude validates and removes a target exclusion rule.
func (s *Scope) RemoveExclude(target string) (bool, error) {
	canonical, err := ParseScopeTarget(target)
	if err != nil {
		return false, err
	}
	for i, existing := range s.Exclude {
		if strings.EqualFold(existing, canonical) {
			s.Exclude = append(s.Exclude[:i], s.Exclude[i+1:]...)
			if len(s.Exclude) == 0 {
				s.Exclude = nil
			}
			s.UpdatedAt = time.Now().UTC()
			return true, nil
		}
	}
	return false, nil
}

// Add validates and adds a target to the scope. It reports whether the target
// was newly added.
func (s *Scope) Add(target string) (bool, error) {
	canonical, err := ParseScopeTarget(target)
	if err != nil {
		return false, err
	}
	for _, existing := range s.Targets {
		if strings.EqualFold(existing, canonical) {
			return false, nil
		}
	}
	if len(s.Targets) >= maxTargets {
		return false, fmt.Errorf("%w: at most %d targets are allowed", ErrInvalidScope, maxTargets)
	}
	if s.Targets == nil {
		s.Targets = []string{}
	}
	s.Targets = append(s.Targets, canonical)
	s.UpdatedAt = time.Now().UTC()
	return true, nil
}

// Remove validates and removes a target from the scope. Matching is against
// the canonical form, so users can pass either a raw or normalized spelling.
func (s *Scope) Remove(target string) (bool, error) {
	canonical, err := ParseScopeTarget(target)
	if err != nil {
		return false, err
	}
	for i, existing := range s.Targets {
		if strings.EqualFold(existing, canonical) {
			s.Targets = append(s.Targets[:i], s.Targets[i+1:]...)
			if s.Targets == nil {
				s.Targets = []string{}
			}
			s.UpdatedAt = time.Now().UTC()
			return true, nil
		}
	}
	return false, nil
}

// CanRun validates the active flag against the scope.
func (s Scope) CanRun(active bool) error {
	if !s.AuthorizationValid(time.Now().UTC()) {
		return fmt.Errorf("%w: authorization window expired at %s", ErrInvalidRun, s.ExpiresAt.UTC().Format(time.RFC3339))
	}
	if active && !s.AllowActive {
		return fmt.Errorf("%w: active scanning requires allow_active on the workspace scope", ErrInvalidRun)
	}
	return nil
}

// ValidateTags accepts adapter tag filters (at most 32).
func ValidateTags(tags []string) ([]string, error) {
	if len(tags) > 32 {
		return nil, fmt.Errorf("at most 32 tags are allowed")
	}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		t := strings.TrimSpace(tag)
		if t == "" {
			continue
		}
		if !tagPattern.MatchString(t) {
			return nil, fmt.Errorf("invalid tag %q", tag)
		}
		out = append(out, t)
	}
	return out, nil
}

// ValidateSeverities normalizes severity filters.
func ValidateSeverities(values []string) ([]Severity, error) {
	if len(values) > 5 {
		return nil, fmt.Errorf("at most 5 severities are allowed")
	}
	out := make([]Severity, 0, len(values))
	seen := map[Severity]bool{}
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			sev, err := ParseSeverity(part)
			if err != nil {
				return nil, err
			}
			if !seen[sev] {
				seen[sev] = true
				out = append(out, sev)
			}
		}
	}
	return out, nil
}

// ValidatePorts checks an nmap -p expression.
func ValidatePorts(ports string) error {
	ports = strings.TrimSpace(ports)
	if ports == "" {
		return nil
	}
	if len(ports) > 256 || !portsPattern.MatchString(ports) {
		return fmt.Errorf("invalid ports expression %q", ports)
	}
	for _, part := range strings.Split(ports, ",") {
		bounds := strings.SplitN(part, "-", 2)
		lo, err := strconv.Atoi(bounds[0])
		if err != nil || lo < 1 || lo > 65535 {
			return fmt.Errorf("invalid port in %q", ports)
		}
		if len(bounds) == 2 {
			hi, err := strconv.Atoi(bounds[1])
			if err != nil || hi < lo || hi > 65535 {
				return fmt.Errorf("invalid port range in %q", ports)
			}
		}
	}
	return nil
}
