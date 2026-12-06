package harnesstune

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/evaluation"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
)

// CaseSource supplies the recorded requests a corpus is built from. The
// built-in source is the repository's failure corpus; a source that adds
// completed sessions with a verifiable outcome (a commit and the checks that
// judged it) only has to return cases in the same shape.
type CaseSource func(ctx context.Context) ([]harnessmetrics.Case, error)

// FailureCorpusSource reads the failure corpus saved under dataDir.
func FailureCorpusSource(dataDir string) CaseSource {
	return func(context.Context) ([]harnessmetrics.Case, error) {
		return harnessmetrics.LoadCases(dataDir)
	}
}

// CorpusOptions control BuildCorpus.
type CorpusOptions struct {
	// WorkDir is the repository being tuned. Only cases recorded for it are
	// used. It is never run against: tasks are replayed from git objects into
	// disposable copies under SuiteDir.
	WorkDir string
	// DataDir is the project's Atlas data directory; it holds the error
	// memory used to rank cases.
	DataDir string
	// SuiteDir receives the replayable tasks.
	SuiteDir string
	// MaxTasks caps the corpus; zero selects the configured default.
	MaxTasks int
	// Source supplies the cases; nil selects the failure corpus of DataDir.
	Source CaseSource
	// Runner runs the red-at-start checks; nil runs the real commands in a
	// scratch copy. Tests inject a fake.
	Runner evaluation.CommandRunner
}

// Corpus is the outcome of building the task set.
type Corpus struct {
	// Tasks are the IDs of the valid tasks, hardest first.
	Tasks []string `json:"tasks"`
	// Considered counts the cases of this repository that were examined.
	Considered int `json:"considered"`
	// OtherRepository counts cases skipped because they belong to another
	// working directory.
	OtherRepository int `json:"other_repository"`
	// Unreplayable counts cases without a commit or without any check.
	Unreplayable int `json:"unreplayable"`
	// Rejected lists why examined cases were dropped.
	Rejected []string `json:"rejected,omitempty"`
}

// ErrUnsafeSandbox reports a sandbox location that would overlap the live
// working tree.
var ErrUnsafeSandbox = errors.New("the tuning sandbox must not be the working tree or contain it")

// EnsureSandbox refuses a sandbox directory that is the working tree itself
// or a parent of it. Disposable copies are always created below the sandbox,
// so this keeps every evaluation away from the user's live files.
func EnsureSandbox(workDir, sandbox string) error {
	w, err := filepath.Abs(workDir)
	if err != nil {
		return err
	}
	s, err := filepath.Abs(sandbox)
	if err != nil {
		return err
	}
	if sameDir(w, s) {
		return ErrUnsafeSandbox
	}
	if rel, err := filepath.Rel(s, w); err == nil && filepath.IsLocal(rel) {
		return ErrUnsafeSandbox
	}
	return nil
}

func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if ea, err := filepath.EvalSymlinks(a); err == nil {
		a = ea
	}
	if eb, err := filepath.EvalSymlinks(b); err == nil {
		b = eb
	}
	return strings.EqualFold(a, b)
}

// BuildCorpus turns this repository's recorded requests into replayable bench
// tasks. A case becomes a task only if it has a commit to replay from and a
// check that judges it, and only if that check fails on the starting files, so
// every task measures real remaining work. The result is deterministic for a
// given set of cases.
func BuildCorpus(ctx context.Context, o CorpusOptions) (Corpus, error) {
	var c Corpus
	if o.WorkDir == "" || o.SuiteDir == "" {
		return c, errors.New("a working directory and a suite directory are required")
	}
	if err := EnsureSandbox(o.WorkDir, o.SuiteDir); err != nil {
		return c, err
	}
	source := o.Source
	if source == nil {
		source = FailureCorpusSource(o.DataDir)
	}
	all, err := source(ctx)
	if err != nil {
		return c, fmt.Errorf("read the case corpus: %w", err)
	}
	var cases []harnessmetrics.Case
	for _, cs := range all {
		switch {
		case !sameDir(cs.WorkingDir, o.WorkDir):
			c.OtherRepository++
		case cs.Commit == "" || len(cs.Checks) == 0 || strings.TrimSpace(cs.Request) == "":
			c.Unreplayable++
			c.Rejected = append(c.Rejected, cs.ID+": no commit, request or check to replay")
		default:
			cases = append(cases, cs)
		}
	}
	c.Considered = len(cases) + c.Unreplayable
	if len(cases) == 0 {
		return c, nil
	}
	if err := os.MkdirAll(o.SuiteDir, 0o755); err != nil {
		return c, err
	}
	mined, err := evaluation.MineCorpus(ctx, cases, o.SuiteDir, evaluation.MineOptions{
		// Any case qualifies; hardness only orders them.
		MinHardness: -1,
		MaxTasks:    o.MaxTasks,
		Recurring:   evaluation.RecurringSignatures(o.DataDir),
		Runner:      o.Runner,
	})
	for _, m := range mined {
		if m.Valid {
			c.Tasks = append(c.Tasks, m.ID)
		} else {
			c.Rejected = append(c.Rejected, m.ID+": "+m.Rejected)
		}
	}
	return c, err
}
