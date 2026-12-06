package autopsy

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codegraph"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/rehearsal"
)

// ReproRunResult is the raw outcome of executing a reproduction candidate
// inside an isolated rehearsal copy.
type ReproRunResult struct {
	ExitCode   int
	TimedOut   bool
	Output     string
	DurationMs int64
}

// ReproRunner executes a reproduction candidate inside an isolated rehearsal
// copy of repoRoot without mutating the real repository.
type ReproRunner interface {
	Run(ctx context.Context, repoRoot string, candidate ReproCandidate) (ReproRunResult, error)
}

// ReproGenerator produces a minimal failing reproduction candidate for an
// incident, given any prior failed attempts so it can iterate.
type ReproGenerator interface {
	Generate(ctx context.Context, inc Incident, previous []ReproAttempt) (ReproCandidate, error)
}

// RehearsalReproRunner runs reproduction candidates through internal/rehearsal
// so every attempt executes inside a disposable copy of the repository.
type RehearsalReproRunner struct {
	DataDir        string
	CommandTimeout time.Duration
	MaxCopyBytes   int64
	CommandRunner  rehearsal.CommandRunner
}

// Run executes candidate inside a fresh rehearsal copy of repoRoot.
func (r *RehearsalReproRunner) Run(ctx context.Context, repoRoot string, candidate ReproCandidate) (ReproRunResult, error) {
	if strings.TrimSpace(candidate.Command) == "" {
		return ReproRunResult{}, errors.New("reproduction candidate has an empty command")
	}
	dataDir := r.DataDir
	if dataDir == "" {
		dataDir = filepath.Join(repoRoot, ".atlas")
	}
	store := rehearsal.NewStore(dataDir)
	var files []rehearsal.File
	if strings.TrimSpace(candidate.File.Path) != "" {
		files = append(files, candidate.File)
	}
	rep, err := rehearsal.Run(ctx, rehearsal.Options{
		Root:           repoRoot,
		Store:          store,
		Task:           "incident-autopsy reproduction: " + candidate.Description,
		Files:          files,
		Steps:          []string{candidate.Command},
		SkipBaseline:   true,
		CommandTimeout: r.CommandTimeout,
		MaxCopyBytes:   r.MaxCopyBytes,
		Run:            r.CommandRunner,
	})
	if err != nil {
		return ReproRunResult{}, err
	}
	// Find the step result (or write failure if the repro file path was invalid).
	for i := len(rep.Commands) - 1; i >= 0; i-- {
		c := rep.Commands[i]
		if c.Phase == "step" || (c.Phase == "write" && c.ExitCode != 0) {
			return ReproRunResult{
				ExitCode:   c.ExitCode,
				TimedOut:   c.TimedOut,
				Output:     c.Output,
				DurationMs: c.Millis,
			}, nil
		}
	}
	return ReproRunResult{}, errors.New("rehearsal completed without executing reproduction step")
}

// ReproduceOptions configures the bounded reproduction loop.
type ReproduceOptions struct {
	RepoRoot    string
	Graph       *codegraph.CodeGraph
	MaxAttempts int
	Generator   ReproGenerator
	Runner      ReproRunner
	Now         func() time.Time
}

// Reproduce iterates up to MaxAttempts to generate and verify a minimal
// failing reproduction inside a rehearsal copy. Every attempt is recorded.
// Reproduction is verified ONLY when the command exits non-zero AND its
// observed error signature matches the incident's signature.
func Reproduce(ctx context.Context, inc Incident, opts ReproduceOptions) (ReproductionSummary, error) {
	maxAttempts := opts.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if maxAttempts > 10 {
		maxAttempts = 10
	}
	if opts.Generator == nil {
		return ReproductionSummary{}, errors.New("reproduction requires a generator")
	}
	if opts.Runner == nil {
		return ReproductionSummary{}, errors.New("reproduction requires a runner")
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	summary := ReproductionSummary{
		MaxAttempts: maxAttempts,
		Attempts:    make([]ReproAttempt, 0, maxAttempts),
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		cand, err := opts.Generator.Generate(ctx, inc, summary.Attempts)
		rec := ReproAttempt{
			Attempt:   attempt,
			ReproFile: cand.File,
			Command:   cand.Command,
			Timestamp: nowFn(),
		}
		if err != nil {
			rec.Error = err.Error()
			rec.SignatureMatch = SignatureMatchResult{
				Matched: false,
				Reason:  "failed to generate reproduction candidate: " + err.Error(),
			}
			summary.Attempts = append(summary.Attempts, rec)
			continue
		}

		res, runErr := opts.Runner.Run(ctx, opts.RepoRoot, cand)
		rec.ExitCode = res.ExitCode
		rec.TimedOut = res.TimedOut
		rec.Output = res.Output
		rec.DurationMs = res.DurationMs
		if runErr != nil {
			rec.Error = runErr.Error()
			rec.SignatureMatch = SignatureMatchResult{
				Matched: false,
				Reason:  "reproduction runner failed: " + runErr.Error(),
			}
			summary.Attempts = append(summary.Attempts, rec)
			continue
		}

		if res.ExitCode == 0 {
			rec.SignatureMatch = SignatureMatchResult{
				Matched: false,
				Reason:  "reproduction command exited 0; failure did not reproduce",
			}
			summary.Attempts = append(summary.Attempts, rec)
			continue
		}

		// Parse the observed failure output and map its frames against the repo
		// so we can verify both error type and top in-repo frame.
		observed := ParseIncident(res.Output)
		if opts.RepoRoot != "" {
			_ = MapFrames(ctx, opts.RepoRoot, opts.Graph, &observed)
		}
		rec.ObservedSignature = observed.Signature
		rec.SignatureMatch = MatchSignatures(inc.Signature, observed.Signature)
		if rec.SignatureMatch.Matched {
			rec.Verified = true
			summary.Attempts = append(summary.Attempts, rec)
			summary.Verified = true
			summary.VerifiedAttempt = attempt
			summary.ReproFilePath = cand.File.Path
			summary.Command = cand.Command
			return summary, nil
		}

		summary.Attempts = append(summary.Attempts, rec)
	}

	return summary, nil
}

// StaticReproGenerator returns an explicit caller-supplied reproduction
// candidate (or a language-appropriate fallback scaffold when none is supplied).
type StaticReproGenerator struct {
	Candidate *ReproCandidate
}

// Generate returns the configured candidate or synthesizes a deterministic
// minimal repro script/test scaffold from the incident metadata.
func (g *StaticReproGenerator) Generate(_ context.Context, inc Incident, _ []ReproAttempt) (ReproCandidate, error) {
	if g != nil && g.Candidate != nil && strings.TrimSpace(g.Candidate.Command) != "" {
		return *g.Candidate, nil
	}
	if inc.Request != nil && inc.Request.URL != "" {
		method := inc.Request.Method
		if method == "" {
			method = "GET"
		}
		var b strings.Builder
		b.WriteString("#!/usr/bin/env sh\nset -eu\n")
		fmt.Fprintf(&b, "curl --fail-with-body -sS -X %s %q", method, inc.Request.URL)
		if inc.Request.Body != "" {
			fmt.Fprintf(&b, " -d %q", inc.Request.Body)
		}
		b.WriteString("\n")
		return ReproCandidate{
			File: rehearsal.File{
				Path:    "autopsy_repro.sh",
				Content: b.String(),
			},
			Command:     "sh autopsy_repro.sh",
			Description: "replay failing HTTP request from incident",
		}, nil
	}
	if top, ok := inc.TopRepoFrame(); ok {
		dir := filepath.ToSlash(filepath.Dir(top.RepoPath))
		if dir == "." {
			dir = ""
		}
		if strings.HasSuffix(top.RepoPath, ".go") {
			pkgDir := "./"
			if dir != "" {
				pkgDir = "./" + dir
			}
			return ReproCandidate{
				Command:     "go test -count=1 " + pkgDir,
				Description: "run Go tests for failing package " + pkgDir,
			}, nil
		}
		if strings.HasSuffix(top.RepoPath, ".py") {
			return ReproCandidate{
				Command:     "pytest " + dir,
				Description: "run pytest for failing module " + top.RepoPath,
			}, nil
		}
		if strings.HasSuffix(top.RepoPath, ".js") || strings.HasSuffix(top.RepoPath, ".ts") {
			return ReproCandidate{
				Command:     "npm test",
				Description: "run JS/TS test suite for failing file " + top.RepoPath,
			}, nil
		}
	}
	return ReproCandidate{}, errors.New("no reproduction command or generator configured for this incident")
}
