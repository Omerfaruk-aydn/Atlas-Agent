package proof

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/outcome"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

// testRun is one command run against the certified tree.
type testRun struct {
	id       string
	command  string
	reasons  []string
	evidence Evidence
	result   Result
	note     string
}

// TestData is the data of a test claim.
type TestData struct {
	Command string   `json:"command"`
	Reasons []string `json:"reasons"`
}

// RequirementData is the data of a requirement claim.
type RequirementData struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Acceptance  string `json:"acceptance,omitempty"`
	Verify      string `json:"verify,omitempty"`
	// Source is "work_plan", "trace" or "work_plan+trace".
	Source string `json:"source"`
	// Done is the work plan's done flag; nil for a declared trace.
	Done     *bool              `json:"done,omitempty"`
	Tests    []string           `json:"tests"`
	Files    []string           `json:"files"`
	RedGreen []RedGreenRecord   `json:"red_green,omitempty"`
	Missing  []string           `json:"missing_files,omitempty"`
	Commands []RequirementCheck `json:"commands"`
}

// RequirementCheck is one command bound to a requirement and its outcome.
type RequirementCheck struct {
	Command string `json:"command"`
	Test    string `json:"test,omitempty"`
	Result  Result `json:"result"`
}

// RedGreenRecord is a failing check that later passed after an edit, as
// recorded by the session that made the change.
type RedGreenRecord struct {
	Command       string `json:"command"`
	RedSequence   int    `json:"red_sequence"`
	EditSequence  int    `json:"edit_sequence"`
	GreenSequence int    `json:"green_sequence,omitempty"`
}

// AcceptanceData is the data of the acceptance contract claim.
type AcceptanceData struct {
	Goal         string             `json:"goal,omitempty"`
	Checks       []RequirementCheck `json:"checks"`
	Features     int                `json:"features"`
	FeaturesDone int                `json:"features_done"`
	Open         []string           `json:"open,omitempty"`
	Problems     []string           `json:"problems,omitempty"`
	Outcome      *outcome.Report    `json:"outcome,omitempty"`
}

func normalizeCommand(command string) string {
	return strings.Join(strings.Fields(command), " ")
}

// collectContract runs the test commands and derives the test,
// requirement and acceptance claims.
func (c *collector) collectContract() error {
	root := c.snap.root
	plan, _, planErr := workplan.Load(root)
	if planErr != nil {
		c.notes = append(c.notes, "The work plan could not be read: "+planErr.Error())
	}
	var planArtifact *Evidence
	if plan != nil {
		if data, err := os.ReadFile(filepath.Join(root, workplan.Dir, workplan.PlanFile)); err == nil {
			planArtifact = &Evidence{Type: EvidenceArtifact, Path: workplan.Dir + "/" + workplan.PlanFile, Source: "work plan", Digest: DigestBytes(data)}
		}
	}

	var runs []*testRun
	byKey := map[string]*testRun{}
	want := func(command, reason string) {
		key := normalizeCommand(command)
		if key == "" {
			return
		}
		if run, ok := byKey[key]; ok {
			if !slices.Contains(run.reasons, reason) {
				run.reasons = append(run.reasons, reason)
			}
			return
		}
		run := &testRun{command: strings.TrimSpace(command), reasons: []string{reason}}
		byKey[key] = run
		runs = append(runs, run)
	}
	for _, command := range c.opts.Commands {
		want(command, "requested")
	}
	if plan != nil {
		for _, req := range plan.Requirements() {
			for reason := range strings.SplitSeq(req.Reason, "; ") {
				want(req.Command, reason)
			}
		}
	}
	for _, trace := range c.opts.Trace {
		for _, command := range trace.Tests {
			want(command, "requirement "+trace.ID)
		}
	}

	for i, run := range runs {
		run.id = fmt.Sprintf("test:%d", i+1)
		evidence, err := runCommand(c.ctx, c.opts.Runner, root, "", run.command, c.opts.CommandTimeout)
		if err != nil {
			if c.ctx.Err() != nil {
				return c.ctx.Err()
			}
			run.evidence = Evidence{Type: EvidenceCommand, Command: run.command}
			run.result, run.note = ResultFail, err.Error()
		} else {
			run.evidence = evidence
			run.result = ResultPass
			if *evidence.ExitCode != 0 {
				run.result = ResultFail
			}
		}
		claim := Claim{
			ID:        run.id,
			Kind:      KindTest,
			Statement: fmt.Sprintf("`%s` exits 0 on the certified tree", run.command),
			Result:    run.result,
			Data:      mustJSON(TestData{Command: run.command, Reasons: run.reasons}),
			Evidence:  []Evidence{run.evidence},
		}
		if run.note != "" {
			claim.Notes = []string{run.note}
		}
		c.add(claim)
	}

	c.collectRequirements(plan, planArtifact, runs)
	c.collectAcceptance(plan, planArtifact, runs)
	return nil
}

// findRun returns the run that satisfies a required command.
func findRun(runs []*testRun, required string) *testRun {
	for _, run := range runs {
		if workplan.Satisfies(run.command, required) || normalizeCommand(run.command) == normalizeCommand(required) {
			return run
		}
	}
	return nil
}

func (c *collector) collectRequirements(plan *workplan.Plan, planArtifact *Evidence, runs []*testRun) {
	traces := map[string]TraceInput{}
	var traceOrder []string
	for _, t := range c.opts.Trace {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			continue
		}
		if _, seen := traces[id]; !seen {
			traceOrder = append(traceOrder, id)
		}
		traces[id] = t
	}
	state := workplan.LoadSessionState(c.snap.root, c.opts.SessionID)

	var features []workplan.Feature
	if plan != nil {
		features = plan.Features
	}
	handled := map[string]bool{}
	for _, feature := range features {
		trace, hasTrace := traces[feature.ID]
		handled[feature.ID] = true
		data := RequirementData{
			ID: feature.ID, Title: feature.Title, Acceptance: feature.Acceptance, Verify: feature.Verify,
			Source: "work_plan",
		}
		done := feature.Done
		data.Done = &done
		var commands []string
		if feature.Verify != "" {
			commands = append(commands, feature.Verify)
		}
		if hasTrace {
			data.Source = "work_plan+trace"
			data.Description = trace.Description
			commands = append(commands, trace.Tests...)
		}
		c.addRequirement(data, commands, trace.Files, hasTrace, planArtifact, runs, state.RedEvidence)
	}
	for _, id := range traceOrder {
		if handled[id] {
			continue
		}
		trace := traces[id]
		data := RequirementData{ID: id, Description: trace.Description, Source: "trace"}
		c.addRequirement(data, trace.Tests, trace.Files, true, nil, runs, state.RedEvidence)
	}
}

func (c *collector) addRequirement(data RequirementData, commands, declaredFiles []string, declared bool, planArtifact *Evidence, runs []*testRun, redGreen []workplan.RedEvidence) {
	var evidence []Evidence
	var notes []string
	failed, missingRun := false, false
	data.Tests, data.Commands = []string{}, []RequirementCheck{}
	for _, command := range commands {
		check := RequirementCheck{Command: command, Result: ResultFail}
		if run := findRun(runs, command); run != nil {
			check.Test, check.Result = run.id, run.result
			if !slices.Contains(data.Tests, run.id) {
				data.Tests = append(data.Tests, run.id)
				evidence = append(evidence, run.evidence)
			}
		} else {
			missingRun = true
		}
		if check.Result == ResultFail {
			failed = true
		}
		data.Commands = append(data.Commands, check)
	}

	present := c.snap.present()
	files := map[string]bool{}
	if declared && len(declaredFiles) > 0 {
		for _, f := range declaredFiles {
			f = path.Clean(filepath.ToSlash(strings.TrimSpace(f)))
			if c.changed(f) {
				files[f] = true
			} else {
				data.Missing = append(data.Missing, f)
			}
		}
	} else {
		for _, command := range commands {
			for _, f := range relatedFiles(c, command, present) {
				files[f] = true
			}
		}
	}
	data.Files = sortedKeys(files)

	for _, record := range redGreen {
		if slices.Contains(record.RequirementIDs, data.ID) {
			data.RedGreen = append(data.RedGreen, RedGreenRecord{Command: record.Command, RedSequence: record.RedSequence, EditSequence: record.EditSequence, GreenSequence: record.GreenSequence})
		}
	}
	if len(data.RedGreen) > 0 {
		digest, err := DigestValue(data.RedGreen)
		if err == nil {
			evidence = append(evidence, Evidence{Type: EvidenceArtifact, Source: "session red-to-green records", Digest: digest})
		}
	}
	if planArtifact != nil {
		evidence = append(evidence, *planArtifact)
	}

	result := ResultPass
	label := data.ID
	if data.Title != "" {
		label += " (" + data.Title + ")"
	}
	statement := "Requirement " + label + " is satisfied by the change"
	switch {
	case failed && !missingRun:
		result = ResultFail
		notes = append(notes, "a bound test command failed")
	case missingRun:
		result = ResultFail
		notes = append(notes, "a bound test command was not run")
	case data.Done != nil && !*data.Done:
		result = ResultWarn
		statement = "Requirement " + label + " is not marked done in the work plan"
	case len(commands) == 0:
		result = ResultWarn
		notes = append(notes, "no test command is bound to this requirement; completion is self-reported")
	}
	if len(data.Missing) > 0 {
		if result == ResultPass {
			result = ResultWarn
		}
		notes = append(notes, "declared files not changed by this change: "+strings.Join(data.Missing, ", "))
	}
	c.add(Claim{
		ID:        "requirement:" + data.ID,
		Kind:      KindRequirement,
		Statement: statement,
		Result:    result,
		Subjects:  data.Files,
		Data:      mustJSON(data),
		Evidence:  evidence,
		Notes:     notes,
	})
}

func (c *collector) changed(p string) bool {
	return slices.ContainsFunc(c.snap.files, func(f File) bool { return f.Path == p })
}

var runFlag = regexp.MustCompile(`-run[= ]+['"]?([^'"\s]+)`)

// relatedFiles maps a test command to the changed files it exercises: files
// under the package paths the command names, and the changed test files that
// declare the test functions selected with -run, together with the changed
// sources beside them. A command over the whole tree ("./...") names no
// particular files.
func relatedFiles(c *collector, command string, present []File) []string {
	out := map[string]bool{}
	for _, token := range strings.Fields(command) {
		token = strings.Trim(token, `"'`)
		token = filepath.ToSlash(token)
		token = strings.TrimPrefix(token, "./")
		token = strings.TrimSuffix(token, "/...")
		token = strings.TrimSuffix(token, "...")
		token = strings.TrimSuffix(token, "/")
		if token == "" || token == "." || strings.HasPrefix(token, "-") || !strings.Contains(token, "/") && !strings.Contains(token, ".") {
			continue
		}
		for _, f := range present {
			if f.Path == token || strings.HasPrefix(f.Path, token+"/") {
				out[f.Path] = true
			}
		}
	}
	if m := runFlag.FindStringSubmatch(command); m != nil {
		var names []string
		for name := range strings.SplitSeq(m[1], "|") {
			name = strings.Trim(name, "^$()")
			if i := strings.IndexByte(name, '/'); i >= 0 {
				name = name[:i]
			}
			if name != "" {
				names = append(names, name)
			}
		}
		for _, f := range present {
			if !strings.HasSuffix(f.Path, "_test.go") || len(names) == 0 {
				continue
			}
			content, err := blobContent(c.ctx, c.snap.root, f.Blob)
			if err != nil {
				continue
			}
			text := string(content)
			if !slices.ContainsFunc(names, func(n string) bool { return strings.Contains(text, "func "+n+"(") }) {
				continue
			}
			out[f.Path] = true
			dir := path.Dir(f.Path)
			for _, g := range present {
				if path.Dir(g.Path) == dir {
					out[g.Path] = true
				}
			}
		}
	}
	return sortedKeys(out)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (c *collector) collectAcceptance(plan *workplan.Plan, planArtifact *Evidence, runs []*testRun) {
	if plan == nil && c.opts.Outcome == nil {
		return
	}
	data := AcceptanceData{Checks: []RequirementCheck{}, Outcome: c.opts.Outcome}
	var evidence []Evidence
	failed, warn := false, false
	var notes []string
	if plan != nil {
		data.Goal = plan.Goal
		data.Problems = plan.CheckProblems()
		for _, check := range plan.Verify {
			result := ResultFail
			rc := RequirementCheck{Command: check.Command}
			if run := findRun(runs, check.Command); run != nil {
				result, rc.Test = run.result, run.id
				evidence = append(evidence, run.evidence)
			}
			rc.Result = result
			if result == ResultFail {
				failed = true
			}
			data.Checks = append(data.Checks, rc)
		}
		data.Features = len(plan.Features)
		data.FeaturesDone = len(plan.DoneIDs())
		for _, feature := range plan.Open() {
			data.Open = append(data.Open, feature.ID)
		}
		if len(data.Open) > 0 {
			warn = true
			notes = append(notes, fmt.Sprintf("%d of %d features are not done", len(data.Open), data.Features))
		}
		if len(plan.Verify) == 0 {
			warn = true
			notes = append(notes, "the work plan has no contract checks")
		}
		if len(data.Problems) > 0 {
			warn = true
			notes = append(notes, "the work plan has checks that cannot run")
		}
		if planArtifact != nil {
			evidence = append(evidence, *planArtifact)
		}
	}
	if report := c.opts.Outcome; report != nil {
		if len(report.Failed)+len(report.Unknown) > 0 {
			failed = true
			notes = append(notes, "the session recorded failed or unknown outcomes")
		} else if !report.Complete() {
			warn = true
			notes = append(notes, "the session's outcome report is not complete")
		}
		if digest, err := DigestValue(report); err == nil {
			evidence = append(evidence, Evidence{Type: EvidenceArtifact, Source: "session outcome report", Digest: digest})
		}
	}
	result := ResultPass
	switch {
	case failed:
		result = ResultFail
	case warn:
		result = ResultWarn
	}
	c.add(Claim{
		ID:        "acceptance",
		Kind:      KindAcceptance,
		Statement: "The acceptance contract holds for the certified tree",
		Result:    result,
		Data:      mustJSON(data),
		Evidence:  evidence,
		Notes:     notes,
	})
}
