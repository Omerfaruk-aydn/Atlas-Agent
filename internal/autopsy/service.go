package autopsy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codegraph"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
)

// StartRequest describes one incident_autopsy start invocation.
type StartRequest struct {
	SessionID         string
	SwarmSessionID    string
	IncidentText      string
	IncidentFile      string
	ReproCandidate    *ReproCandidate
	ExistingTests     []string
	AllowedScope      []string
	MaxReproAttempts  int
	HypothesisWorkers int
	StartSwarm        bool
}

// Service manages incident autopsy runs, persistence under
// .atlas/autopsy/<id>/, reproduction via rehearsal, and root-cause swarm
// launches via SwarmBridge.
type Service struct {
	RepoRoot string
	DataDir  string
	Options  config.IncidentAutopsyOptions
	Graph    *codegraph.CodeGraph
	Gen      ReproGenerator
	Runner   ReproRunner
	Swarm    SwarmBridge
	Now      func() time.Time

	mu     sync.Mutex
	runs   map[string]*Report
	cancel map[string]context.CancelFunc
}

// NewService constructs a Service with safe defaults.
func NewService(repoRoot, dataDir string, opts config.IncidentAutopsyOptions) *Service {
	return &Service{
		RepoRoot: repoRoot,
		DataDir:  dataDir,
		Options:  opts,
		Now:      func() time.Time { return time.Now().UTC() },
		runs:     map[string]*Report{},
		cancel:   map[string]context.CancelFunc{},
	}
}

// SetOptions updates the service's configuration options safely for
// concurrent access.
func (s *Service) SetOptions(opts config.IncidentAutopsyOptions) {
	s.mu.Lock()
	s.Options = opts
	s.mu.Unlock()
}

func (s *Service) options() config.IncidentAutopsyOptions {
	s.mu.Lock()
	opts := s.Options
	s.mu.Unlock()
	return opts
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Start parses the incident, maps stack frames to repository files, runs the
// bounded reproduction loop in an isolated rehearsal copy, optionally launches
// the root-cause swarm via SwarmBridge, and persists the report under
// .atlas/autopsy/<id>/.
func (s *Service) Start(ctx context.Context, req StartRequest) (*Report, error) {
	raw, err := s.loadIncidentPayload(req)
	if err != nil {
		return nil, err
	}
	id, err := newAutopsyID(s.now())
	if err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithCancel(ctx)
	now := s.now()
	rep := &Report{
		ID:        id,
		SessionID: req.SessionID,
		RepoRoot:  s.RepoRoot,
		Status:    StatusParsing,
		CreatedAt: now,
		UpdatedAt: now,
	}
	rep.Timeline = append(rep.Timeline, TimelineEvent{
		Timestamp: now,
		Phase:     "start",
		Summary:   "Autopsy started",
	})

	s.mu.Lock()
	if s.runs == nil {
		s.runs = map[string]*Report{}
	}
	if s.cancel == nil {
		s.cancel = map[string]context.CancelFunc{}
	}
	s.runs[id] = rep
	s.cancel[id] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.cancel, id)
		s.mu.Unlock()
		cancel()
	}()

	// 1. Parse incident and map frames to repo files/lines.
	inc := ParseIncident(raw)
	graph := s.Graph
	if graph == nil && s.RepoRoot != "" {
		graph, _ = BuildGoCodeGraph(runCtx, s.RepoRoot)
	}
	if s.RepoRoot != "" {
		if err := MapFrames(runCtx, s.RepoRoot, graph, &inc); err != nil {
			inc.ParseWarnings = append(inc.ParseWarnings, "Frame mapping partial: "+err.Error())
		}
	}
	rep.Incident = inc
	rep.UpdatedAt = s.now()
	rep.Timeline = append(rep.Timeline, TimelineEvent{
		Timestamp: rep.UpdatedAt,
		Phase:     "parse",
		Summary:   fmt.Sprintf("Parsed incident format=%s flagged=%t frames=%d", inc.Format, inc.Flagged, len(inc.Frames)),
		Details:   inc.Signature.Canonical,
	})
	_ = SaveReport(s.RepoRoot, rep)

	// 2. Bounded reproduction in isolated rehearsal copy.
	opts := s.options()
	rep.Status = StatusReproducing
	maxAttempts := req.MaxReproAttempts
	if maxAttempts <= 0 {
		maxAttempts = opts.EffectiveMaxReproAttempts()
	}
	gen := s.Gen
	if gen == nil || req.ReproCandidate != nil {
		gen = &StaticReproGenerator{Candidate: req.ReproCandidate}
	}
	runner := s.Runner
	if runner == nil {
		runner = &RehearsalReproRunner{
			DataDir:        s.DataDir,
			CommandTimeout: opts.EffectiveCommandTimeout(),
		}
	}

	reproSummary, err := Reproduce(runCtx, inc, ReproduceOptions{
		RepoRoot:    s.RepoRoot,
		Graph:       graph,
		MaxAttempts: maxAttempts,
		Generator:   gen,
		Runner:      runner,
		Now:         s.now,
	})
	rep.Reproduction = reproSummary
	rep.UpdatedAt = s.now()

	if errors.Is(err, context.Canceled) {
		rep.Status = StatusCancelled
		rep.Error = "autopsy cancelled during reproduction"
		rep.Timeline = append(rep.Timeline, TimelineEvent{
			Timestamp: rep.UpdatedAt,
			Phase:     "cancel",
			Summary:   "Autopsy cancelled",
		})
		_ = SaveReport(s.RepoRoot, rep)
		return rep, nil
	}
	if err != nil {
		rep.Status = StatusFailed
		rep.Error = err.Error()
		rep.Timeline = append(rep.Timeline, TimelineEvent{
			Timestamp: rep.UpdatedAt,
			Phase:     "reproduce",
			Summary:   "Reproduction failed with error",
			Details:   err.Error(),
		})
		_ = SaveReport(s.RepoRoot, rep)
		return rep, err
	}

	if !reproSummary.Verified {
		rep.Status = StatusFailed
		rep.Error = fmt.Sprintf("reproduction could not be verified after %d attempt(s)", len(reproSummary.Attempts))
		rep.Timeline = append(rep.Timeline, TimelineEvent{
			Timestamp: rep.UpdatedAt,
			Phase:     "reproduce",
			Summary:   "Reproduction unverified",
			Details:   rep.Error,
		})
		_ = SaveReport(s.RepoRoot, rep)
		return rep, nil
	}

	rep.Status = StatusReproduced
	rep.RegressionTest = RegressionTest{
		Path:    reproSummary.ReproFilePath,
		Command: reproSummary.Command,
		Passed:  false,
	}
	rep.Timeline = append(rep.Timeline, TimelineEvent{
		Timestamp: rep.UpdatedAt,
		Phase:     "reproduce",
		Summary:   fmt.Sprintf("Reproduction VERIFIED on attempt %d", reproSummary.VerifiedAttempt),
		Details:   reproSummary.Command,
	})

	// 3. Launch root-cause swarm via existing StartSwarm if requested and wired.
	if req.StartSwarm && s.Swarm != nil {
		swarmSID := req.SwarmSessionID
		if swarmSID == "" {
			swarmSID = req.SessionID
		}
		if swarmSID == "" {
			swarmSID = id
		}
		allowedScope := req.AllowedScope
		if len(allowedScope) == 0 {
			allowedScope = AllowedScopeFromIncident(inc, reproSummary.ReproFilePath)
		}
		existingTests := req.ExistingTests
		if len(existingTests) == 0 {
			existingTests = opts.DefaultTestCommands
		}
		workers := req.HypothesisWorkers
		if workers <= 0 {
			workers = opts.EffectiveHypothesisWorkers()
		}
		task := BuildSwarmTask(inc, reproSummary, SwarmTaskOptions{
			AutopsyID:         id,
			HypothesisWorkers: workers,
			ExistingTests:     existingTests,
			AllowedScope:      allowedScope,
		})
		if err := s.Swarm.StartSwarm(runCtx, swarmSID, task); err != nil {
			rep.Status = StatusFailed
			rep.Error = "failed to start root-cause swarm: " + err.Error()
			rep.Timeline = append(rep.Timeline, TimelineEvent{
				Timestamp: s.now(),
				Phase:     "swarm",
				Summary:   "Swarm launch failed",
				Details:   err.Error(),
			})
			_ = SaveReport(s.RepoRoot, rep)
			return rep, err
		}
		rep.SwarmSessionID = swarmSID
		rep.Status = StatusSwarmActive
		rep.UpdatedAt = s.now()
		rep.Timeline = append(rep.Timeline, TimelineEvent{
			Timestamp: rep.UpdatedAt,
			Phase:     "swarm",
			Summary:   fmt.Sprintf("Started root-cause swarm (%d hypothesis workers + fixer + verifier)", workers),
			Details:   swarmSID,
		})
	}

	if err := SaveReport(s.RepoRoot, rep); err != nil {
		return rep, err
	}
	return rep, nil
}

// Finalize evaluates the completion gate, extracts swarm board findings when
// available, persists the final report, and stores verified lessons to
// errmemory.
func (s *Service) Finalize(id string, gateIn GateInput, fixDiff string) (*Report, error) {
	rep, err := s.Status(id)
	if err != nil {
		return nil, err
	}
	if s.Swarm != nil && rep.SwarmSessionID != "" {
		st := s.Swarm.SwarmStatus(rep.SwarmSessionID)
		if gateIn.SwarmStatus == nil {
			gateIn.SwarmStatus = &st
		}
		hyps, rc, risks := ExtractBoardFindings(st.Messages)
		if len(hyps) > 0 {
			rep.Hypotheses = hyps
		}
		if rc.Summary != "" {
			rep.RootCause = rc
		}
		if len(risks) > 0 {
			rep.ResidualRisk = risks
		}
	}
	if gateIn.ReproFilePath == "" {
		gateIn.ReproFilePath = rep.Reproduction.ReproFilePath
	}
	if len(gateIn.AllowedScopePrefixes) == 0 {
		gateIn.AllowedScopePrefixes = AllowedScopeFromIncident(rep.Incident, gateIn.ReproFilePath)
	}

	gate := EvaluateGate(gateIn)
	rep.Gate = gate
	rep.FixDiff = fixDiff
	rep.ChangedFiles = gateIn.ChangedFiles
	rep.RegressionTest.Passed = gate.ReproPassed

	now := s.now()
	rep.UpdatedAt = now
	if gate.Passed {
		rep.Status = StatusCompleted
		rep.CompletedAt = &now
		rep.Timeline = append(rep.Timeline, TimelineEvent{
			Timestamp: now,
			Phase:     "verify",
			Summary:   "Completion gate PASSED",
		})
		if s.options().EffectiveStoreLessons() {
			if err := StoreLessons(s.RepoRoot, rep); err != nil {
				rep.ResidualRisk = append(rep.ResidualRisk, "Failed to persist lesson to errmemory: "+err.Error())
			}
		}
	} else {
		rep.Status = StatusFailed
		rep.Error = strings.Join(gate.Reasons, "; ")
		rep.Timeline = append(rep.Timeline, TimelineEvent{
			Timestamp: now,
			Phase:     "verify",
			Summary:   "Completion gate FAILED",
			Details:   rep.Error,
		})
	}
	if err := SaveReport(s.RepoRoot, rep); err != nil {
		return rep, err
	}
	return rep, nil
}

// Status returns the current state of an autopsy run, refreshing swarm board
// findings if a swarm is attached.
func (s *Service) Status(id string) (*Report, error) {
	s.mu.Lock()
	rep := s.runs[id]
	s.mu.Unlock()
	if rep == nil {
		loaded, err := LoadReport(s.RepoRoot, id)
		if err != nil {
			return nil, err
		}
		rep = loaded
		s.mu.Lock()
		if s.runs == nil {
			s.runs = map[string]*Report{}
		}
		s.runs[id] = rep
		s.mu.Unlock()
	}
	if s.Swarm != nil && rep.SwarmSessionID != "" && rep.Status == StatusSwarmActive {
		st := s.Swarm.SwarmStatus(rep.SwarmSessionID)
		hyps, rc, risks := ExtractBoardFindings(st.Messages)
		if len(hyps) > 0 {
			rep.Hypotheses = hyps
		}
		if rc.Summary != "" {
			rep.RootCause = rc
		}
		if len(risks) > 0 {
			rep.ResidualRisk = risks
		}
		rep.UpdatedAt = s.now()
		_ = SaveReport(s.RepoRoot, rep)
	}
	return rep, nil
}

// Cancel stops an in-progress autopsy run and its attached swarm, if any.
func (s *Service) Cancel(ctx context.Context, id string) (*Report, error) {
	s.mu.Lock()
	cancelFn := s.cancel[id]
	delete(s.cancel, id)
	s.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}

	rep, err := s.Status(id)
	if err != nil {
		return nil, err
	}
	if s.Swarm != nil && rep.SwarmSessionID != "" {
		_ = s.Swarm.StopSwarm(ctx, rep.SwarmSessionID)
	}
	now := s.now()
	rep.Status = StatusCancelled
	rep.UpdatedAt = now
	rep.Timeline = append(rep.Timeline, TimelineEvent{
		Timestamp: now,
		Phase:     "cancel",
		Summary:   "Autopsy cancelled by caller",
	})
	if err := SaveReport(s.RepoRoot, rep); err != nil {
		return rep, err
	}
	return rep, nil
}

func (s *Service) loadIncidentPayload(req StartRequest) (string, error) {
	if strings.TrimSpace(req.IncidentText) != "" {
		return req.IncidentText, nil
	}
	if strings.TrimSpace(req.IncidentFile) != "" {
		path := req.IncidentFile
		if !filepath.IsAbs(path) && s.RepoRoot != "" {
			path = filepath.Join(s.RepoRoot, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read incident file %q: %w", req.IncidentFile, err)
		}
		return string(data), nil
	}
	return "", errors.New("either incident_text or incident_file is required")
}

func newAutopsyID(now time.Time) (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "autopsy-" + now.Format("20060102-150405") + "-" + hex.EncodeToString(b), nil
}
