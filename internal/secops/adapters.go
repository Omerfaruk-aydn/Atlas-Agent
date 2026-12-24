package secops

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Adapter turns a request into argv and parses the bounded command output.
type Adapter interface {
	Info() ToolInfo
	BuildArgs(req Request, workDir string) ([]string, error)
	Parse(ctx context.Context, req Request, workDir string, stdout, stderr []byte) (Result, error)
}

// NativeAdapter executes inside the Atlas process without an external
// binary. authorize must be called before every outbound request (including
// redirects), so scope rules remain enforced for built-in checks too.
type NativeAdapter interface {
	Adapter
	Execute(ctx context.Context, req Request, authorize func(string) error) (Result, error)
}

// ExecResult is the bounded outcome of a child command.
type ExecResult struct {
	Stdout    []byte
	Stderr    []byte
	ExitCode  int
	Truncated bool
}

// Runner executes a tool binary. Tests substitute it to exercise the full
// run pipeline without installing nuclei, nmap or ffuf.
type Runner struct {
	LookPath func(string) (string, error)
	Exec     func(ctx context.Context, binary string, args []string, dir string) (ExecResult, error)
	Now      func() time.Time
}

func defaultRunner() *Runner {
	return &Runner{
		LookPath: exec.LookPath,
		Now:      time.Now,
		Exec: func(ctx context.Context, binary string, args []string, dir string) (ExecResult, error) {
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = dir
			out := &limitedBuffer{limit: MaxOutputBytes}
			errOut := &limitedBuffer{limit: 1 << 20}
			cmd.Stdout = out
			cmd.Stderr = errOut
			err := cmd.Run()
			res := ExecResult{
				Stdout:    out.Bytes(),
				Stderr:    errOut.Bytes(),
				Truncated: out.truncated || errOut.truncated,
			}
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			if err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok {
					res.ExitCode = exitErr.ExitCode()
					return res, nil
				}
				return res, err
			}
			return res, nil
		},
	}
}

type limitedBuffer struct {
	buf       []byte
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	remaining := b.limit - len(b.buf)
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf = append(b.buf, p[:remaining]...)
		b.truncated = true
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte { return b.buf }

// adapters returns the built-in registry in display order.
func builtinAdapters(root string) (map[string]Adapter, []string) {
	list := []Adapter{
		nucleiAdapter{}, nmapAdapter{}, ffufAdapter{}, gobusterAdapter{},
		subfinderAdapter{}, httpxAdapter{}, katanaAdapter{},
		whatwebAdapter{}, niktoAdapter{},
		webAdapter{}, templatesAdapter{root: root}, crawlAdapter{}, portsAdapter{}, dnsAdapter{},
		browserAdapter{root: root}, scriptAdapter{root: root},
	}
	byID := make(map[string]Adapter, len(list))
	order := make([]string, 0, len(list))
	for _, adapter := range list {
		id := strings.ToLower(adapter.Info().ID)
		byID[id] = adapter
		order = append(order, id)
	}
	sort.Strings(order)
	return byID, order
}

// adapterUsesWordlist reports whether the runner must prepare a wordlist path
// for the adapter before BuildArgs is called.
func adapterUsesWordlist(adapterID string) bool {
	return adapterID == "ffuf" || adapterID == "gobuster"
}

// newEvidence creates one evidence item with a deterministic content ID.
func newEvidence(kind, source, summary, excerpt string) Evidence {
	excerpt = truncateText(RedactSecrets(excerpt), MaxEvidenceBytes)
	hash := HashString(excerpt)
	return Evidence{
		ID:      "E-" + hash[:10],
		Kind:    kind,
		Source:  source,
		Summary: summary,
		Excerpt: excerpt,
		SHA256:  hash,
	}
}

func findingID(tool, template, matchedAt string, index int) string {
	return "F-" + ShortHash(fmt.Sprintf("%s|%s|%s|%d", tool, template, matchedAt, index), 10)
}

func normalizeFindings(adapterID, target string, now time.Time, raw []Finding, evidence []Evidence) ([]Finding, []Evidence) {
	seenEvidence := map[string]bool{}
	cleanEvidence := make([]Evidence, 0, len(evidence))
	for _, ev := range evidence {
		if ev.Excerpt == "" {
			continue
		}
		ev.Excerpt = truncateText(RedactSecrets(ev.Excerpt), MaxEvidenceBytes)
		if ev.Excerpt == "" {
			continue
		}
		if ev.ID == "" {
			ev.ID = "E-" + ShortHash(ev.Source+"|"+ev.Summary+"|"+ev.Excerpt, 10)
		}
		if seenEvidence[ev.ID] {
			continue
		}
		seenEvidence[ev.ID] = true
		ev.SHA256 = HashString(ev.Excerpt)
		if ev.CreatedAt.IsZero() {
			ev.CreatedAt = now
		}
		cleanEvidence = append(cleanEvidence, ev)
	}

	seenFindings := map[string]bool{}
	cleanFindings := make([]Finding, 0, len(raw))
	for i, f := range raw {
		if f.Severity == "" || !f.Severity.Valid() {
			f.Severity = SeverityInfo
		}
		if f.Status == "" {
			f.Status = StatusUnconfirmed
		}
		if f.Tool == "" {
			f.Tool = adapterID
		}
		if f.Target == "" {
			f.Target = target
		}
		if strings.TrimSpace(f.Title) == "" {
			f.Title = "Finding"
		}
		key := f.Tool + "|" + f.Template + "|" + f.Title + "|" + f.MatchedAt
		if seenFindings[key] {
			continue
		}
		seenFindings[key] = true
		if f.ID == "" {
			f.ID = findingID(f.Tool, f.TemplateOrTitle(), f.MatchedAt, i)
		}
		if len(cleanFindings) >= MaxFindingsPerRun {
			break
		}
		cleanFindings = append(cleanFindings, f)
	}
	return cleanFindings, cleanEvidence
}

// TemplateOrTitle returns the template or title used for finding identity.
func (f Finding) TemplateOrTitle() string {
	if f.Template != "" {
		return f.Template
	}
	return f.Title
}
