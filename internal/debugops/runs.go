package debugops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Run executes one diagnostic run, attaches its evidence and artifacts to
// the case and persists the updated records.
func (s *Service) Run(ctx context.Context, req RunRequest) (RunOutcome, error) {
	kind, err := NormalizeRunKind(req.Kind)
	if err != nil {
		return RunOutcome{}, err
	}
	started := time.Now().UTC()
	run := Run{
		ID:        NewRunID(started),
		CaseID:    strings.TrimSpace(req.CaseID),
		Kind:      kind,
		Status:    RunCompleted,
		StartedAt: started.Format(time.RFC3339),
	}
	run.FinishedAt = started.Format(time.RFC3339)
	finish := func() {
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		if run.DurationMS == 0 {
			run.DurationMS = time.Since(started).Milliseconds()
		}
	}
	// Commands and git operations carry their own measured durations.
	defer finish()

	switch kind {
	case RunAnalyze:
		return s.runAnalyze(req, run, started)
	case RunLogs:
		return s.runLogs(req, run, started)
	case RunCommand, RunRepro:
		return s.runCommandOrRepro(ctx, req, run, kind, started)
	case RunVerify:
		return s.runVerify(ctx, req, run, started)
	case RunGit:
		return s.runGit(ctx, req, run, started)
	case RunBisect:
		return s.runBisect(ctx, req, run, started)
	case RunScan:
		return s.runScan(ctx, req, run, started)
	case RunEnvironment:
		return s.runEnvironment(ctx, req, run, started)
	case RunDAP:
		return s.runDAP(req, run, started)
	case RunSymbolize:
		return s.runSymbolize(req, run, started)
	case RunMinidump:
		return s.runMinidump(req, run, started)
	default:
		return RunOutcome{}, fmt.Errorf("unsupported run kind %q", kind)
	}
}

func (s *Service) runAnalyze(req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	text, label, err := s.readInputText(req, MaxAnalysisInput)
	if err != nil {
		return RunOutcome{}, err
	}
	language := req.Language
	if language == "" && req.File != "" {
		language = LanguageFromFile(req.File)
		if language == "log" {
			language = ""
		}
	}
	analysis := Analyze(s.Root(), language, text)
	if analysis.Category == "" {
		analysis.Category = "unknown"
	}
	run.Language = analysis.Language
	run.Signature = analysis.Signature
	run.Target = label
	run.Analysis = &analysis
	run.Summary = analysisRunSummary(&analysis)
	if analysis.Signature == "" && len(analysis.ErrorLines) > 0 {
		run.Signature = ComputeSignature(AnalysisResult{Language: analysis.Language, Message: analysis.ErrorLines[0]})
	}

	caseID := run.CaseID
	if caseID == "" {
		title := deriveAnalysisTitle(analysis, label)
		created, createErr := s.CreateCase(CaseInput{
			Title:    title,
			Summary:  analysisRunSummary(&analysis),
			Severity: analysisSeverity(analysis),
			Language: analysis.Language,
			Error:    Excerpt(text, 8000),
			Actual:   firstAnalysisLine(analysis),
		})
		if createErr != nil {
			return RunOutcome{}, createErr
		}
		caseID = created.ID
		run.CaseID = created.ID
	}
	run.CaseID = caseID

	var artifacts []Artifact
	evidence := EvidenceInput{
		Kind:    EvidenceStack,
		Source:  "analyze:" + label,
		Summary: analysisRunSummary(&analysis),
		Excerpt: Excerpt(text, MaxEvidenceExcerpt),
	}
	if analysis.Exception == "" && len(analysis.Frames) == 0 && len(analysis.Signals) == 0 {
		evidence.Kind = EvidenceNote
	}
	if len(Excerpt(text, MaxEvidenceExcerpt)) < len(strings.TrimSpace(Redact(text))) {
		if art, artErr := s.saveRunArtifact(caseID, run.ID, run.ID+"-analysis-input.txt", []byte(Redact(text)), "text/plain"); artErr == nil && art.Path != "" {
			artifacts = append(artifacts, art)
			evidence.Artifact = art.Path
		}
	}
	run.Artifacts = artifacts
	run.DurationMS = time.Since(started).Milliseconds()
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, artifacts, func(c *Case, ids []string) error {
		if c.Language == "" && analysis.Language != "" {
			c.Language = analysis.Language
		}
		if c.Error == "" && analysis.Signature != "" && run.Signature != "" {
			c.Signature = run.Signature
			c.Error = boundText(firstAnalysisLine(analysis), 4000)
		}
		if c.Status == CaseOpen && len(ids) > 0 {
			c.Status = CaseInvestigating
			c.ClosedAt = ""
		}
		if c.Links.Files == nil {
			c.Links.Files = []string{}
		}
		for _, frame := range analysis.ProjectFrames {
			if frame.File != "" {
				c.Links.Files = appendUnique(c.Links.Files, filepath.ToSlash(frame.File))
			}
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runLogs(req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	text, label, err := s.readInputText(req, 4<<20)
	if err != nil {
		return RunOutcome{}, err
	}
	analysis := AnalyzeLogs(text, req.Language)
	run.Language = NormalizeLanguage(req.Language)
	run.Signature = analysis.Signature
	run.Target = label
	run.Logs = &analysis
	run.Summary = analysis.Summary

	caseID := run.CaseID
	if caseID == "" {
		title := "Log analysis: " + label
		if len(analysis.Errors) > 0 && analysis.Errors[0].Template != "" {
			title = "Log error: " + truncateRunes(analysis.Errors[0].Template, 120)
		}
		created, createErr := s.CreateCase(CaseInput{
			Title:    title,
			Summary:  analysis.Summary,
			Severity: SeverityMedium,
			Language: run.Language,
		})
		if createErr != nil {
			return RunOutcome{}, createErr
		}
		caseID = created.ID
		run.CaseID = created.ID
	}
	run.CaseID = caseID

	var artifacts []Artifact
	evidence := EvidenceInput{
		Kind:    EvidenceLog,
		Source:  "logs:" + label,
		Summary: analysis.Summary,
		Excerpt: Excerpt(text, MaxEvidenceExcerpt),
	}
	if len(Excerpt(text, MaxEvidenceExcerpt)) < len(strings.TrimSpace(Redact(text))) {
		if art, artErr := s.saveRunArtifact(caseID, run.ID, run.ID+"-logs-input.txt", []byte(Redact(text)), "text/plain"); artErr == nil && art.Path != "" {
			artifacts = append(artifacts, art)
			evidence.Artifact = art.Path
			evidence.Excerpt = excerptLogTop(&analysis)
		}
	}
	run.Artifacts = artifacts
	run.DurationMS = time.Since(started).Milliseconds()
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, artifacts, func(c *Case, ids []string) error {
		hadError := strings.TrimSpace(c.Error) != ""
		if c.Language == "" && run.Language != "" {
			c.Language = run.Language
		}
		if c.Error == "" && analysis.FirstError != "" {
			c.Error = boundText(analysis.FirstError, 4000)
		}
		if !hadError && run.Signature != "" {
			c.Signature = run.Signature
		}
		if c.Status == CaseOpen && len(ids) > 0 {
			c.Status = CaseInvestigating
			c.ClosedAt = ""
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runCommandOrRepro(ctx context.Context, req RunRequest, run Run, kind string, started time.Time) (RunOutcome, error) {
	if len(req.Argv) == 0 && strings.TrimSpace(req.Shell) == "" {
		return RunOutcome{}, fmt.Errorf("%s requires argv or a shell command", kind)
	}
	if len(req.Argv) > 64 {
		return RunOutcome{}, fmt.Errorf("command accepts at most 64 argv entries")
	}
	for _, arg := range req.Argv {
		if len(arg) > 32<<10 || strings.ContainsRune(arg, 0) {
			return RunOutcome{}, fmt.Errorf("invalid or oversized command argument")
		}
	}
	display := strings.TrimSpace(req.Shell)
	if len(req.Argv) > 0 {
		display = formatCommand(req.Argv)
	}
	if len(display) > 16<<10 {
		return RunOutcome{}, fmt.Errorf("command is too long")
	}
	displayRedacted := redactOneLine(display)

	caseObj, autoCreated, err := s.ensureRunCase(req.CaseID, CaseInput{
		Title:        commandCaseTitle(kind, displayRedacted),
		ReproCommand: boundText(displayRedacted, 2000),
		Severity:     SeverityMedium,
	})
	if err != nil {
		return RunOutcome{}, err
	}
	run.CaseID = caseObj.ID
	run.Target = boundText(displayRedacted, 2000)

	res, cmdErr := runCommand(ctx, s.Root(), req.Argv, req.Shell, req.Stdin, req.Env, req.TimeoutSeconds)
	run.DurationMS = res.DurationMS
	run.Truncated = res.Truncated
	exitCode := res.ExitCode
	run.ExitCode = &exitCode

	if cmdErr != nil {
		run.Status = RunFailed
		run.Error = oneLineError(cmdErr)
		run.Summary = "Command could not run: " + run.Error
		run.Analysis = &AnalysisResult{}
		evidence := EvidenceInput{
			Kind:    EvidenceCommand,
			Source:  "command:" + displayRedacted,
			Summary: "Command failed to start: " + run.Error,
			Excerpt: redactOneLine(cmdErr.Error()),
		}
		updated, finalizeErr := s.finalizeRun(&run, []EvidenceInput{evidence}, nil, func(c *Case, _ []string) error {
			if c.Status == CaseOpen {
				c.Status = CaseInvestigating
			}
			return nil
		})
		if finalizeErr != nil {
			return RunOutcome{}, finalizeErr
		}
		return RunOutcome{Run: run, Case: updated}, nil
	}

	redactedOutput := Redact(res.Output)
	run.Output = ""
	if bounded, cut := TruncateText(redactedOutput, 48<<10); true {
		run.Output = bounded
		run.Truncated = run.Truncated || cut
	}
	analysis := Analyze(s.Root(), caseObj.Language, redactedOutput)
	if analysis.Exception == "" && analysis.Signature == "" && len(analysis.Signals) == 0 && len(analysis.Frames) == 0 {
		run.Analysis = nil
	} else {
		run.Analysis = &analysis
		run.Language = analysis.Language
		run.Signature = analysis.Signature
	}
	if run.Signature == "" && res.ExitCode != 0 {
		firstLine := firstNonEmptyLine(strings.Split(redactedOutput, "\n"))
		if firstLine == "" {
			firstLine = "command exited " + itoa(res.ExitCode)
		}
		run.Signature = ComputeSignature(AnalysisResult{Language: analysis.Language, Message: firstLine})
	}

	var artifacts []Artifact
	if strings.TrimSpace(redactedOutput) != "" {
		if art, artErr := s.saveRunArtifact(caseObj.ID, run.ID, run.ID+"-output.txt", []byte(redactedOutput), "text/plain"); artErr == nil && art.Path != "" {
			artifacts = append(artifacts, art)
		}
	}
	run.Artifacts = artifacts

	evidenceSummary := ""
	excerptCore := redactedOutput
	if strings.TrimSpace(excerptCore) == "" {
		excerptCore = fmt.Sprintf("(no output)\nexit code: %d\nduration: %dms", res.ExitCode, res.DurationMS)
	}
	evidenceKind := EvidenceCommand
	if kind == RunRepro {
		reproduced := false
		reason := ""
		switch {
		case res.TimedOut:
			reason = fmt.Sprintf("timed out after %dms", res.DurationMS)
			if req.ExpectedExit != nil && *req.ExpectedExit == res.ExitCode {
				reproduced = true
			}
		case req.ExpectedExit != nil && res.ExitCode != *req.ExpectedExit:
			reason = fmt.Sprintf("exit code %d did not match expected %d", res.ExitCode, *req.ExpectedExit)
		case req.ExpectedExit == nil && res.ExitCode == 0:
			reason = "command exited 0 (no failure observed)"
		default:
			reproduced = true
		}
		marker := strings.TrimSpace(req.FailureMarker)
		if marker != "" {
			if strings.Contains(res.Output, marker) {
				if !res.TimedOut {
					reproduced = true
				}
			} else {
				reproduced = false
				if reason == "" {
					reason = "failure marker was not found in the output"
				} else {
					reason += "; failure marker was not found in the output"
				}
			}
		}
		run.Reproduced = &reproduced
		if reproduced {
			run.Summary = fmt.Sprintf("Reproduced (exit %d in %dms)", res.ExitCode, res.DurationMS)
			if marker != "" {
				run.Summary += " — failure marker matched"
			}
			if res.TimedOut {
				run.Summary = fmt.Sprintf("Reproduced as timeout (exit %d in %dms)", res.ExitCode, res.DurationMS)
			}
		} else {
			run.Summary = fmt.Sprintf("Not reproduced (exit %d in %dms): %s", res.ExitCode, res.DurationMS, reason)
		}
		evidenceSummary = run.Summary
		evidenceKind = EvidenceCommand
	} else {
		if res.TimedOut {
			run.Summary = fmt.Sprintf("Command timed out after %dms (exit %d)", res.DurationMS, res.ExitCode)
		} else {
			run.Summary = fmt.Sprintf("Command exited %d in %dms", res.ExitCode, res.DurationMS)
		}
		if run.Signature != "" {
			run.Summary += "; failure signature " + run.Signature
		}
		evidenceSummary = run.Summary
		if strings.Contains(run.Summary, "timed out") {
			evidenceSummary = run.Summary
		}
	}
	evidence := EvidenceInput{
		Kind:    evidenceKind,
		Source:  "command:" + displayRedacted,
		Summary: evidenceSummary,
		Excerpt: Excerpt(excerptCore, MaxEvidenceExcerpt),
	}
	if len(artifacts) > 0 {
		evidence.Artifact = artifacts[0].Path
	}
	_ = autoCreated
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, artifacts, func(c *Case, ids []string) error {
		if c.ReproCommand == "" {
			c.ReproCommand = boundText(displayRedacted, 2000)
		}
		if c.Language == "" && analysis.Language != "" {
			c.Language = analysis.Language
		}
		if c.Error == "" && run.Signature != "" {
			c.Signature = run.Signature
			c.Error = boundText(firstErrorLine(redactedOutput), 4000)
			if c.Error == "" {
				c.Error = boundText(truncateRunes(firstNonEmptyLine(strings.Split(redactedOutput, "\n")), 500), 4000)
			}
		}
		if c.Status == CaseOpen && len(ids) > 0 {
			c.Status = CaseInvestigating
			c.ClosedAt = ""
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runVerify(ctx context.Context, req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	if strings.TrimSpace(req.CaseID) == "" {
		return RunOutcome{}, fmt.Errorf("verify requires case_id")
	}
	if len(req.Argv) == 0 && strings.TrimSpace(req.Shell) == "" {
		return RunOutcome{}, fmt.Errorf("verify requires argv or a shell command")
	}
	c, err := s.Store().LoadCase(req.CaseID)
	if err != nil {
		return RunOutcome{}, err
	}
	run.CaseID = c.ID
	display := strings.TrimSpace(req.Shell)
	if len(req.Argv) > 0 {
		display = formatCommand(req.Argv)
	}
	displayRedacted := redactOneLine(display)
	run.Target = boundText(displayRedacted, 2000)
	res, cmdErr := runCommand(ctx, s.Root(), req.Argv, req.Shell, req.Stdin, req.Env, req.TimeoutSeconds)
	run.DurationMS = res.DurationMS
	run.Truncated = res.Truncated
	exitCode := res.ExitCode
	run.ExitCode = &exitCode
	redactedOutput := Redact(res.Output)
	run.Output, _ = TruncateText(redactedOutput, 48<<10)
	analysis := Analyze(s.Root(), c.Language, redactedOutput)
	if analysis.Signature != "" || analysis.Exception != "" {
		run.Analysis = &analysis
		run.Signature = analysis.Signature
	}

	passed := cmdErr == nil && !res.TimedOut
	reasons := []string{}
	if cmdErr != nil {
		passed = false
		reasons = append(reasons, "command failed to start: "+oneLineError(cmdErr))
	}
	if res.TimedOut {
		passed = false
		reasons = append(reasons, "timed out")
	}
	expectedExit := 0
	if req.ExpectedExit != nil {
		expectedExit = *req.ExpectedExit
	}
	if cmdErr == nil && !res.TimedOut && res.ExitCode != expectedExit {
		passed = false
		reasons = append(reasons, fmt.Sprintf("exit code %d != expected %d", res.ExitCode, expectedExit))
	}
	if marker := strings.TrimSpace(req.FailureMarker); marker != "" {
		if strings.Contains(res.Output, marker) {
			passed = false
			reasons = append(reasons, "failure marker still present in output")
		}
	}
	if c.Signature != "" && analysis.Signature != "" && analysis.Signature == c.Signature {
		passed = false
		reasons = append(reasons, "failure signature "+c.Signature+" is still present in the output")
	}
	status := VerificationPassed
	summary := "Verification passed"
	if !passed {
		status = VerificationFailed
		summary = "Verification failed"
		if len(reasons) > 0 {
			summary += ": " + strings.Join(reasons, "; ")
		}
	}
	reproduced := !passed
	run.Reproduced = &reproduced
	run.Summary = summary
	now := nowUTC()
	verification := Verification{
		Status:     status,
		Command:    boundText(displayRedacted, 2000),
		Summary:    boundText(summary, 2000),
		RunID:      run.ID,
		VerifiedAt: now,
	}
	run.Verification = &verification

	var artifacts []Artifact
	if strings.TrimSpace(redactedOutput) != "" {
		if art, artErr := s.saveRunArtifact(c.ID, run.ID, run.ID+"-verify-output.txt", []byte(redactedOutput), "text/plain"); artErr == nil && art.Path != "" {
			artifacts = append(artifacts, art)
		}
	}
	run.Artifacts = artifacts
	evidenceSummary := summary
	if cmdErr != nil {
		evidenceSummary = "Verify command could not start: " + oneLineError(cmdErr)
	}
	evidence := EvidenceInput{
		Kind:    EvidenceTest,
		Source:  "verify:" + displayRedacted,
		Summary: evidenceSummary,
		Excerpt: Excerpt(redactedOutput, MaxEvidenceExcerpt),
	}
	if strings.TrimSpace(evidence.Excerpt) == "" {
		evidence.Excerpt = fmt.Sprintf("(no output)\nexit code: %d\nduration: %dms\n%s", res.ExitCode, res.DurationMS, summary)
	}
	if len(artifacts) > 0 {
		evidence.Artifact = artifacts[0].Path
	}
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, artifacts, func(c *Case, ids []string) error {
		verification.EvidenceIDs = ids
		run.Verification = &verification
		c.Verification = &verification
		if passed {
			c.Status = CaseVerified
			c.ClosedAt = now
		} else {
			if c.Status == CaseVerified || c.Status == CaseFixed {
				c.Status = CaseInvestigating
				c.ClosedAt = ""
			}
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runGit(ctx context.Context, req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	if strings.TrimSpace(req.CaseID) == "" {
		return RunOutcome{}, fmt.Errorf("git requires case_id; analyze or create a case first")
	}
	c, err := s.Store().LoadCase(req.CaseID)
	if err != nil {
		return RunOutcome{}, err
	}
	run.CaseID = c.ID
	result, gitErr := GitSuspects(ctx, s.Root(), c, req)
	if gitErr != nil {
		return RunOutcome{}, gitErr
	}
	run.Git = &result
	run.Summary = result.Summary
	run.Target = "git"
	run.DurationMS = time.Since(started).Milliseconds()
	excerpt := formatGitEvidence(&result)
	evidence := EvidenceInput{
		Kind:    EvidenceGit,
		Source:  "git:suspects",
		Summary: result.Summary,
		Excerpt: excerpt,
	}
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, nil, func(c *Case, ids []string) error {
		for _, file := range result.Files {
			c.Links.Files = appendUnique(c.Links.Files, file)
		}
		for i, commit := range result.Commits {
			if i >= 10 {
				break
			}
			c.Links.Commits = appendUnique(c.Links.Commits, commit.Hash)
		}
		if len(result.Blames) > 0 {
			c.Links.Commits = appendUnique(c.Links.Commits, result.Blames[0].Commit)
		}
		if c.Status == CaseOpen && len(ids) > 0 {
			c.Status = CaseInvestigating
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runBisect(ctx context.Context, req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	if strings.TrimSpace(req.CaseID) == "" {
		return RunOutcome{}, fmt.Errorf("bisect requires case_id")
	}
	c, err := s.Store().LoadCase(req.CaseID)
	if err != nil {
		return RunOutcome{}, err
	}
	run.CaseID = c.ID
	result, bisectErr := GitBisect(ctx, s.Root(), req)
	if bisectErr != nil {
		return RunOutcome{}, bisectErr
	}
	run.Bisect = &result
	run.Summary = result.Summary
	run.Target = result.Command
	run.DurationMS = time.Since(started).Milliseconds()
	excerpt := formatBisectEvidence(&result)
	evidence := EvidenceInput{
		Kind:    EvidenceBisect,
		Source:  "git:bisect",
		Summary: result.Summary,
		Excerpt: excerpt,
	}
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, nil, func(c *Case, ids []string) error {
		if result.Culprit != "" {
			c.Links.Commits = appendUnique(c.Links.Commits, result.Culprit)
			if c.RootCause != nil && c.RootCause.Commit == "" {
				c.RootCause.Commit = result.Culprit
			}
		}
		for _, file := range result.CulpritFiles {
			c.Links.Files = appendUnique(c.Links.Files, file)
		}
		if c.Status == CaseOpen && len(ids) > 0 {
			c.Status = CaseInvestigating
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runScan(ctx context.Context, req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	result, scanErr := ScanSource(ctx, s.Root(), req.Categories, NormalizeLanguage(req.Language))
	if scanErr != nil {
		return RunOutcome{}, scanErr
	}
	run.Scan = &result
	run.Summary = result.Summary
	run.Target = "workspace"
	run.DurationMS = time.Since(started).Milliseconds()
	caseID := run.CaseID
	if caseID == "" {
		title := fmt.Sprintf("Source scan: %d lead(s)", len(result.Findings))
		created, createErr := s.CreateCase(CaseInput{
			Title:    title,
			Summary:  result.Summary,
			Severity: SeverityLow,
			Language: NormalizeLanguage(req.Language),
		})
		if createErr != nil {
			return RunOutcome{}, createErr
		}
		caseID = created.ID
		run.CaseID = created.ID
	}
	evidence := EvidenceInput{
		Kind:    EvidenceScan,
		Source:  "scan:workspace",
		Summary: result.Summary,
		Excerpt: formatScanEvidence(&result),
	}
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, nil, func(c *Case, ids []string) error {
		if c.Status == CaseOpen && len(result.Findings) > 0 && c.RootCause == nil {
			c.Status = CaseInvestigating
		}
		for i, f := range result.Findings {
			if i >= 12 {
				break
			}
			c.Links.Files = appendUnique(c.Links.Files, f.File)
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runEnvironment(ctx context.Context, req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	env := CollectEnvironment(ctx, s.Root())
	run.Env = &env
	run.Summary = env.Summary
	run.Target = "environment"
	run.DurationMS = time.Since(started).Milliseconds()
	caseID := run.CaseID
	if caseID == "" {
		created, createErr := s.CreateCase(CaseInput{
			Title:    "Environment snapshot",
			Summary:  env.Summary,
			Severity: SeverityInfo,
			Language: inferLanguageFromManifests(env.Manifests),
		})
		if createErr != nil {
			return RunOutcome{}, createErr
		}
		caseID = created.ID
		run.CaseID = created.ID
	}
	evidence := EvidenceInput{
		Kind:    EvidenceEnv,
		Source:  "environment",
		Summary: env.Summary,
		Excerpt: formatEnvEvidence(&env),
	}
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, nil, func(c *Case, ids []string) error {
		if c.Language == "" {
			if lang := inferLanguageFromManifests(env.Manifests); lang != "" {
				c.Language = lang
			}
		}
		if c.Revision == "" && env.Repo.Available {
			c.Revision = env.Repo.Commit
		}
		if c.Environment == "" {
			c.Environment = env.OS + "/" + env.Arch + "; " + fmtRepoState(env.Repo)
		}
		if c.Links.Commits == nil {
			c.Links.Commits = []string{}
		}
		if env.Repo.Commit != "" {
			c.Links.Commits = appendUnique(c.Links.Commits, env.Repo.Commit)
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runDAP(req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	inv, err := LoadDAPInvestigation(s.Root(), req.InvestigationID)
	if err != nil {
		return RunOutcome{}, err
	}
	symbolizedFrames := s.symbolizeDAPFrames(req, inv)
	run.Target = inv.ID
	run.Language = dapLanguage(inv.Language)
	caseID := run.CaseID
	if caseID == "" {
		title := strings.TrimSpace(inv.Title)
		if title == "" {
			title = strings.TrimSpace(inv.Goal)
		}
		if title == "" {
			title = "DAP investigation " + inv.ID
		}
		outcome, conclusion := dapVerdictSummary(inv)
		summary := strings.TrimSpace(inv.Goal)
		if conclusion != "" {
			if summary != "" {
				summary += "\n\n"
			}
			summary += "DAP verdict (" + outcome + "): " + conclusion
		}
		created, createErr := s.CreateCase(CaseInput{
			Title:        truncateRunes(title, 200),
			Summary:      boundText(redactOneLine(summary), 8000),
			Severity:     SeverityMedium,
			Language:     run.Language,
			ReproCommand: boundText(redactOneLine(inv.Target), 2000),
			Error:        Excerpt(inv.ProgramOutput, 8000),
		})
		if createErr != nil {
			return RunOutcome{}, createErr
		}
		caseID = created.ID
		run.CaseID = created.ID
	} else {
		run.CaseID = caseID
	}

	evidenceByObs := map[string]string{}
	var evidenceIDs []string
	remaining := MaxEvidencePerCase
	if existing, loadErr := s.Store().LoadCase(caseID); loadErr == nil {
		remaining -= len(existing.Evidence)
	}
	for _, obs := range inv.Observations {
		if obs == nil || len(evidenceIDs) >= MaxEvidencePerCase || remaining <= 0 {
			break
		}
		summary, excerpt := dapObservationExcerpt(inv, obs)
		updated, ev, addErr := s.AddEvidence(caseID, EvidenceInput{
			Kind:    EvidenceDAP,
			Source:  "dap:" + inv.ID + ":" + obs.ID,
			Summary: summary,
			Excerpt: excerpt,
			RunID:   run.ID,
		})
		if addErr != nil {
			return RunOutcome{}, addErr
		}
		_ = updated
		if ev != nil {
			if existingID, ok := evidenceByObs[obs.ID]; !ok || existingID == "" {
				evidenceByObs[obs.ID] = ev.ID
			}
			if !containsString(evidenceIDs, ev.ID) {
				evidenceIDs = append(evidenceIDs, ev.ID)
				remaining--
			}
		}
	}

	for _, h := range inv.Hypotheses {
		if h == nil || strings.TrimSpace(h.Statement) == "" {
			continue
		}
		_, created, addErr := s.AddHypothesis(caseID, HypothesisInput{
			Statement:  h.Statement,
			Prediction: "Imported from DAP investigation " + inv.ID + ".",
			TestPlan:   "Inspect the linked DAP observations and verify the conclusion against a fresh reproduction.",
		})
		if addErr != nil {
			return RunOutcome{}, addErr
		}
		status := dapHypothesisStatus(h.Status)
		if status == HypothesisOpen {
			continue
		}
		var mappedEvidence []string
		for _, oldEv := range h.Evidence {
			if newEv := evidenceByObs[oldEv]; newEv != "" {
				mappedEvidence = appendUnique(mappedEvidence, newEv)
			}
		}
		for _, obs := range inv.Observations {
			if obs == nil {
				continue
			}
			for _, hid := range obs.HypothesisIDs {
				if hid == h.ID {
					if newEv := evidenceByObs[obs.ID]; newEv != "" {
						mappedEvidence = appendUnique(mappedEvidence, newEv)
					}
				}
			}
		}
		if status == HypothesisSupported || status == HypothesisRefuted {
			if len(mappedEvidence) == 0 {
				status = HypothesisInconclusive
			}
		}
		summary := strings.TrimSpace(h.Summary)
		if summary == "" {
			summary = "Imported DAP hypothesis verdict."
		}
		confidence := 40
		switch status {
		case HypothesisSupported, HypothesisRefuted:
			confidence = 75
		case HypothesisInconclusive:
			confidence = 30
		}
		decision := HypothesisDecision{Status: status, Confidence: &confidence, Summary: summary, EvidenceIDs: mappedEvidence}
		if _, _, decideErr := s.DecideHypothesis(caseID, created.ID, decision); decideErr != nil {
			// A verdict without valid evidence is kept open rather than
			// overstated; attach a note through the run summary.
			continue
		}
	}

	outcome, conclusion := dapVerdictSummary(inv)
	if outcome == debuggerOutcomeRootCause && conclusion != "" {
		var rcEvidence []string
		var verdictEv []string
		if inv.Verdict != nil {
			for _, oldID := range inv.Verdict.Evidence {
				if newID := evidenceByObs[oldID]; newID != "" {
					verdictEv = appendUnique(verdictEv, newID)
				}
			}
		}
		if len(verdictEv) > 0 {
			rcEvidence = verdictEv
		} else {
			rcEvidence = evidenceIDs
		}
		if len(rcEvidence) > 0 {
			rcInput := RootCauseInput{Summary: truncateRunes(conclusion, 1800), Mechanism: conclusion, Confirmed: true, EvidenceIDs: rcEvidence}
			for _, obs := range inv.Observations {
				if obs != nil && obs.File != "" {
					rcInput.File = obs.File
					rcInput.Line = obs.Line
					rcInput.Function = obs.Func
					break
				}
			}
			_, _, rcErr := s.SetRootCause(caseID, rcInput)
			if rcErr != nil {
				_ = rcErr
			}
		}
	} else if conclusion != "" {
		_, _ = s.AddNote(caseID, "DAP verdict ("+outcome+"): "+conclusion)
	}

	var files []string
	for _, obs := range inv.Observations {
		if obs != nil && obs.File != "" {
			files = appendUnique(files, filepath.ToSlash(obs.File))
		}
		if obs != nil {
			for _, f := range obs.Frames {
				if f.File != "" {
					files = appendUnique(files, filepath.ToSlash(f.File))
				}
			}
		}
	}
	_ = s.mutateCase(caseID, func(c *Case, now string) error {
		c.Links.InvestigationIDs = appendUnique(c.Links.InvestigationIDs, inv.ID)
		for _, file := range files {
			c.Links.Files = appendUnique(c.Links.Files, file)
		}
		return nil
	})

	importResult := &DAPImportResult{
		InvestigationID: inv.ID,
		Title:           inv.Title,
		Outcome:         outcome,
		Conclusion:      conclusion,
		Hypotheses:      len(inv.Hypotheses),
		EvidenceIDs:     evidenceIDs,
		Summary:         fmt.Sprintf("Imported %d observation(s), %d hypothesis(es) from %s", len(evidenceIDs), len(inv.Hypotheses), inv.ID),
	}
	run.DAP = importResult
	run.EvidenceIDs = evidenceIDs
	run.Summary = importResult.Summary
	if outcome != "" {
		run.Summary += "; outcome " + outcome
	}
	if symbolizedFrames > 0 {
		run.Summary += fmt.Sprintf("; %d live frame(s) symbolized natively", symbolizedFrames)
	}
	run.Signature = ""
	if inv.ProgramOutput != "" {
		parsed := ParseTrace(inv.ProgramOutput, run.Language, s.Root())
		if parsed.Matched {
			run.Signature = ComputeSignature(AnalysisResult{Language: parsed.Language, Exception: parsed.Exception, Message: parsed.Message, Frames: parsed.Frames})
		}
	}
	run.DurationMS = time.Since(started).Milliseconds()

	// Register the run on the case and persist it.
	updated, err := s.finalizeRun(&run, nil, nil, func(c *Case, _ []string) error {
		if c.Status == CaseOpen && len(evidenceIDs) > 0 {
			c.Status = CaseInvestigating
		}
		if c.Error == "" && run.Signature != "" {
			c.Signature = run.Signature
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

// finalizeRun adds evidence, appends artifacts/runs/timeline and applies the
// post mutation to the case before saving the run record.
var reHexAddressToken = regexp.MustCompile(`(?i)(?:[A-Za-z0-9_.\-]+\+)?0x[0-9a-f]+`)

func (s *Service) runSymbolize(req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	file := strings.TrimSpace(req.File)
	if file == "" {
		return RunOutcome{}, fmt.Errorf("symbolize requires file (workspace-relative binary path)")
	}
	abs, ok := resolveInsideRoot(s.Root(), file)
	if !ok {
		return RunOutcome{}, fmt.Errorf("file %q must be inside the workspace", req.File)
	}
	info, statErr := os.Stat(abs)
	if statErr != nil {
		return RunOutcome{}, fmt.Errorf("reading %s: %w", file, statErr)
	}
	if info.IsDir() {
		return RunOutcome{}, fmt.Errorf("symbolize file %q is a directory", file)
	}
	tokens := append([]string{}, req.Addresses...)
	for _, match := range reHexAddressToken.FindAllString(req.Text, -1) {
		tokens = append(tokens, match)
	}
	if len(tokens) == 0 {
		return RunOutcome{}, fmt.Errorf("symbolize requires addresses or text containing 0x addresses")
	}
	result, err := SymbolizeAddresses(abs, s.Root(), tokens, req.Base)
	if err != nil {
		return RunOutcome{}, err
	}
	rel, relErr := filepath.Rel(filepath.Clean(s.Root()), filepath.Clean(abs))
	if relErr != nil {
		rel = file
	}
	relSlash := filepath.ToSlash(rel)
	result.File = relSlash
	run.Target = "file:" + relSlash
	run.Symbols = &result
	run.Summary = result.Summary
	run.Language = ""
	if result.HasGoSymbols {
		run.Language = "go"
	}
	if len(result.Frames) > 0 && result.Frames[0].Func != "" {
		run.Signature = ComputeSignature(AnalysisResult{
			Language: run.Language,
			Message:  "symbolized frame " + result.Frames[0].Func,
		})
	}
	caseObj, _, err := s.ensureRunCase(run.CaseID, CaseInput{
		Title:    "Symbolized " + filepath.Base(relSlash),
		Summary:  result.Summary,
		Severity: SeverityInfo,
		Language: run.Language,
	})
	if err != nil {
		return RunOutcome{}, err
	}
	run.CaseID = caseObj.ID
	text := formatSymbolizationText(&result)
	excerpt := Excerpt(Redact(text), MaxEvidenceExcerpt)
	var artifacts []Artifact
	evidence := EvidenceInput{
		Kind:    EvidenceSymbol,
		Source:  "symbolize:" + relSlash,
		Summary: result.Summary,
		Excerpt: excerpt,
	}
	if len(Excerpt(text, MaxEvidenceExcerpt)) < len(strings.TrimSpace(Redact(text))) {
		if art, artErr := s.saveRunArtifact(caseObj.ID, run.ID, run.ID+"-symbolized.txt", []byte(Redact(text)), "text/plain"); artErr == nil && art.Path != "" {
			artifacts = append(artifacts, art)
			evidence.Artifact = art.Path
		}
	}
	run.Artifacts = artifacts
	run.DurationMS = time.Since(started).Milliseconds()
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, artifacts, func(c *Case, ids []string) error {
		if c.Language == "" && run.Language != "" {
			c.Language = run.Language
		}
		if c.Status == CaseOpen && len(ids) > 0 {
			c.Status = CaseInvestigating
			c.ClosedAt = ""
		}
		for _, f := range result.Frames {
			if f.Project && f.File != "" {
				c.Links.Files = appendUnique(c.Links.Files, filepath.ToSlash(f.File))
			}
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func (s *Service) runMinidump(req RunRequest, run Run, started time.Time) (RunOutcome, error) {
	file := strings.TrimSpace(req.File)
	if file == "" {
		return RunOutcome{}, fmt.Errorf("minidump requires file (workspace-relative .dmp path)")
	}
	abs, ok := resolveInsideRoot(s.Root(), file)
	if !ok {
		return RunOutcome{}, fmt.Errorf("file %q must be inside the workspace", req.File)
	}
	info, statErr := os.Stat(abs)
	if statErr != nil {
		return RunOutcome{}, fmt.Errorf("reading %s: %w", file, statErr)
	}
	if info.IsDir() {
		return RunOutcome{}, fmt.Errorf("minidump file %q is a directory", file)
	}
	if info.Size() > maxMinidumpBytes {
		return RunOutcome{}, fmt.Errorf("minidump is larger than %d MiB", maxMinidumpBytes>>20)
	}
	result, analysis, err := s.ParseMinidump(abs, req.Paths)
	if err != nil {
		return RunOutcome{}, err
	}
	rel, relErr := filepath.Rel(filepath.Clean(s.Root()), filepath.Clean(abs))
	if relErr != nil {
		rel = file
	}
	relSlash := filepath.ToSlash(rel)
	result.File = relSlash
	run.Target = "file:" + relSlash
	run.Language = analysis.Language
	run.Signature = analysis.Signature
	run.Analysis = analysis
	run.Minidump = result
	run.Summary = result.Summary
	component := ""
	if len(result.Modules) > 0 {
		component = filepath.Base(result.Modules[0].Name)
	}
	title := "Minidump crash: " + result.Arch
	if result.Exception != "" {
		title = "Minidump crash: " + result.Exception
		if result.Message != "" && result.Exception != "ACCESS_VIOLATION" {
			title += " - " + result.Message
		}
	}
	severity := SeverityHigh
	if result.Exception == "" {
		severity = SeverityMedium
	}
	caseObj, _, err := s.ensureRunCase(run.CaseID, CaseInput{
		Title:       truncateRunes(title, 200),
		Summary:     result.Summary,
		Severity:    severity,
		Language:    analysis.Language,
		Component:   component,
		Environment: strings.TrimSpace(result.Arch + " " + result.OS),
		Trigger:     "minidump",
		Error:       Excerpt(result.Trace, 8000),
		Actual:      firstAnalysisLine(*analysis),
	})
	if err != nil {
		return RunOutcome{}, err
	}
	run.CaseID = caseObj.ID
	text := formatMinidumpText(result)
	excerpt := Excerpt(Redact(text), MaxEvidenceExcerpt)
	var artifacts []Artifact
	evidence := EvidenceInput{
		Kind:    EvidenceMinidump,
		Source:  "minidump:" + relSlash,
		Summary: result.Summary,
		Excerpt: excerpt,
	}
	if art, artErr := s.saveRunArtifact(caseObj.ID, run.ID, run.ID+"-minidump.txt", []byte(Redact(text)), "text/plain"); artErr == nil && art.Path != "" {
		artifacts = append(artifacts, art)
		evidence.Artifact = art.Path
	}
	run.Artifacts = artifacts
	run.DurationMS = time.Since(started).Milliseconds()
	updated, err := s.finalizeRun(&run, []EvidenceInput{evidence}, artifacts, func(c *Case, ids []string) error {
		hadError := strings.TrimSpace(c.Error) != ""
		if c.Language == "" && analysis.Language != "" {
			c.Language = analysis.Language
		}
		if c.Component == "" && component != "" {
			c.Component = component
		}
		if c.Environment == "" {
			c.Environment = strings.TrimSpace(result.Arch + " " + result.OS)
		}
		if !hadError {
			c.Error = Excerpt(result.Trace, 4000)
			if run.Signature != "" && (c.Signature == "" || c.Signature == SignatureForCase(s.Root(), c.Language, "", c.Title, c.Component)) {
				c.Signature = run.Signature
			}
		}
		if c.Status == CaseOpen && len(ids) > 0 {
			c.Status = CaseInvestigating
			c.ClosedAt = ""
		}
		for _, f := range result.Frames {
			if f.Project && f.File != "" {
				c.Links.Files = appendUnique(c.Links.Files, filepath.ToSlash(f.File))
			}
		}
		return nil
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return RunOutcome{Run: run, Case: updated}, nil
}

func formatSymbolizationText(res *SymbolizationResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Binary: %s (%s/%s, image base %s)\n", res.File, res.Format, res.Arch, res.ImageBase)
	if res.HasDWARF {
		b.WriteString("Symbol source: DWARF\n")
	} else if res.HasGoSymbols {
		b.WriteString("Symbol source: Go pclntab\n")
	} else {
		b.WriteString("Symbol source: symbol table / unresolved\n")
	}
	b.WriteString("Frames:\n")
	for i, f := range res.Frames {
		line := fmt.Sprintf("#%d 0x%s %s", i, strings.TrimPrefix(f.Address, "0x"), f.Func)
		if f.File != "" {
			line += fmt.Sprintf(" at %s:%d", f.File, f.Line)
			if f.Column > 0 {
				line += fmt.Sprintf(":%d", f.Column)
			}
		}
		if f.Source != "" {
			line += " [" + f.Source + "]"
		}
		if f.Offset != "" {
			line += " offset=" + f.Offset
		}
		if f.Module != "" {
			line += " module=" + f.Module
		}
		if len(f.Inline) > 0 {
			line += " inline=" + strings.Join(f.Inline, " <- ")
		}
		b.WriteString(line + "\n")
	}
	for _, token := range res.Unresolved {
		fmt.Fprintf(&b, "unresolved: %s\n", token)
	}
	return b.String()
}

func formatMinidumpText(res *MinidumpResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Minidump: %s (%s %s)\n", res.File, res.Arch, res.OS)
	fmt.Fprintf(&b, "Summary: %s\n", res.Summary)
	if res.Exception != "" {
		fmt.Fprintf(&b, "Exception: %s (%s) - %s\n", res.Exception, res.ExceptionCode, res.Message)
	}
	if res.FaultAddress != "" {
		fmt.Fprintf(&b, "Fault address: %s\n", res.FaultAddress)
	}
	fmt.Fprintf(&b, "Crash thread: %d; unwind: %s\n", res.CrashThread, res.UnwindStrategy)
	if len(res.Modules) > 0 {
		b.WriteString("Modules:\n")
		for _, m := range res.Modules {
			line := fmt.Sprintf("  %s base=%s size=%d", m.Name, m.Base, m.Size)
			if m.SymbolFile != "" {
				line += fmt.Sprintf(" symbols=%s", m.SymbolFile)
			}
			if m.Symbolized > 0 {
				line += fmt.Sprintf(" resolved=%d", m.Symbolized)
			}
			b.WriteString(line + "\n")
		}
	}
	if len(res.Threads) > 0 {
		b.WriteString("Threads:\n")
		for _, t := range res.Threads {
			line := fmt.Sprintf("  %d frames=%d", t.ID, t.Frames)
			if t.Crashed {
				line += " (crashed)"
			}
			b.WriteString(line + "\n")
		}
	}
	b.WriteString("Stack:\n")
	b.WriteString(strings.TrimSpace(res.Trace))
	b.WriteByte('\n')
	if len(res.Frames) > 0 {
		b.WriteString("Symbolized frames:\n")
		for _, f := range res.Frames {
			line := fmt.Sprintf("  #%d %s %s", f.Index, f.Address, f.Func)
			if f.File != "" {
				line += fmt.Sprintf(" at %s:%d", f.File, f.Line)
			}
			if f.Module != "" {
				line += fmt.Sprintf(" module=%s offset=%s", f.Module, f.Offset)
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func (s *Service) finalizeRun(run *Run, evidence []EvidenceInput, artifacts []Artifact, post func(c *Case, evidenceIDs []string) error) (*Case, error) {
	ids := []string{}
	for _, input := range evidence {
		input.RunID = run.ID
		_, ev, err := s.AddEvidence(run.CaseID, input)
		if err != nil {
			return nil, err
		}
		if ev != nil && !containsString(ids, ev.ID) {
			ids = append(ids, ev.ID)
		}
	}
	if run.Artifacts == nil && len(artifacts) > 0 {
		run.Artifacts = artifacts
	}
	var updated *Case
	err := s.mutateCase(run.CaseID, func(c *Case, now string) error {
		for _, art := range artifacts {
			found := false
			for _, existing := range c.Artifacts {
				if existing.Path == art.Path {
					found = true
					break
				}
			}
			if !found && len(c.Artifacts) < MaxArtifactsPerCase {
				c.Artifacts = append(c.Artifacts, art)
			}
		}
		if !containsString(c.Runs, run.ID) {
			c.Runs = append(c.Runs, run.ID)
			if len(c.Runs) > MaxRunHistoryPerCase {
				c.Runs = c.Runs[len(c.Runs)-MaxRunHistoryPerCase:]
			}
		}
		if post != nil {
			if err := post(c, ids); err != nil {
				return err
			}
		}
		c.Timeline = append(c.Timeline, &TimelineEvent{
			Time: now, Kind: "run",
			Summary: fmt.Sprintf("Run %s (%s): %s", run.ID, run.Kind, oneLineErrorOr(run.Summary, run.Error)),
			RunID:   run.ID,
		})
		updated = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		run.EvidenceIDs = ids
	}
	if run.FinishedAt == "" || run.FinishedAt == run.StartedAt {
		run.FinishedAt = nowUTC()
	}
	if err := s.store.SaveRun(*run); err != nil {
		return nil, err
	}
	return updated, nil
}

func (s *Service) saveRunArtifact(caseID, runID, name string, data []byte, mediaType string) (Artifact, error) {
	if len(data) == 0 {
		return Artifact{}, nil
	}
	return s.store.SaveArtifact(caseID, name, data, mediaType)
}

func (s *Service) ensureRunCase(caseID string, create CaseInput) (*Case, bool, error) {
	caseID = strings.TrimSpace(caseID)
	if caseID != "" {
		c, err := s.Store().LoadCase(caseID)
		if err != nil {
			return nil, false, err
		}
		return c, false, nil
	}
	c, err := s.CreateCase(create)
	if err != nil {
		return nil, false, err
	}
	return c, true, nil
}

func (s *Service) readInputText(req RunRequest, limit int) (string, string, error) {
	text := req.Text
	file := strings.TrimSpace(req.File)
	if strings.TrimSpace(text) != "" && file != "" {
		return "", "", fmt.Errorf("provide either text or file, not both")
	}
	if strings.TrimSpace(text) != "" {
		if len(text) > limit {
			text = text[:limit]
		}
		return text, "inline", nil
	}
	if file == "" {
		return "", "", fmt.Errorf("provide text or file")
	}
	abs, ok := resolveInsideRoot(s.Root(), file)
	if !ok {
		return "", "", fmt.Errorf("file %q must be inside the workspace", req.File)
	}
	data, err := readBoundedFile(abs, limit)
	if err != nil {
		return "", "", fmt.Errorf("reading %s: %w", file, err)
	}
	rel, relErr := filepath.Rel(s.Root(), abs)
	if relErr != nil {
		rel = file
	}
	return string(data), "file:" + filepath.ToSlash(rel), nil
}

func analysisRunSummary(a *AnalysisResult) string {
	parts := []string{}
	if a.Language != "" {
		parts = append(parts, a.Language)
	}
	if a.Exception != "" && a.Message != "" {
		parts = append(parts, a.Exception+": "+a.Message)
	} else if a.Exception != "" {
		parts = append(parts, a.Exception)
	} else if a.Message != "" {
		parts = append(parts, a.Message)
	} else if a.Category != "" && a.Category != "unknown" {
		parts = append(parts, "category "+a.Category)
	} else {
		parts = append(parts, "no stack trace or known failure pattern detected")
	}
	summary := strings.Join(parts, " — ")
	if a.Category != "" && a.Category != "unknown" {
		summary += fmt.Sprintf("; category=%s", a.Category)
	}
	if len(a.Signals) > 0 {
		summary += fmt.Sprintf("; signals=%d", len(a.Signals))
	}
	if len(a.ProjectFrames) > 0 {
		summary += fmt.Sprintf("; project_frames=%d", len(a.ProjectFrames))
	}
	if a.Signature != "" {
		summary += "; signature=" + a.Signature
	}
	return truncateRunes(summary, 500)
}

func deriveAnalysisTitle(a AnalysisResult, label string) string {
	if a.Exception != "" && a.Message != "" {
		return truncateRunes(a.Exception+": "+a.Message, 160)
	}
	if a.Exception != "" {
		return truncateRunes(a.Exception, 160)
	}
	if a.Message != "" {
		return truncateRunes("Error: "+a.Message, 160)
	}
	if a.Category != "" && a.Category != "unknown" {
		return "Debug analysis: " + a.Category + " (" + label + ")"
	}
	return "Debug analysis: " + label
}

func analysisSeverity(a AnalysisResult) string {
	if a.Crash {
		return SeverityHigh
	}
	switch a.Category {
	case "concurrency", "deadlock", "bounds", "nil-deref", "database", "resource-leak", "memory":
		return SeverityHigh
	case "serialization", "network", "frontend", "build":
		return SeverityMedium
	default:
		return SeverityMedium
	}
}

func firstAnalysisLine(a AnalysisResult) string {
	if len(a.ErrorLines) > 0 {
		return a.ErrorLines[0]
	}
	if a.Exception != "" && a.Message != "" {
		return truncateRunes(a.Exception+": "+a.Message, 400)
	}
	if a.Message != "" {
		return truncateRunes(a.Message, 400)
	}
	return ""
}

func commandCaseTitle(kind, command string) string {
	prefix := "Command: "
	if kind == RunRepro {
		prefix = "Repro: "
	}
	return truncateRunes(prefix+command, 160)
}

func oneLineErrorOr(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return truncateRunes(redactOneLine(primary), 300)
	}
	if strings.TrimSpace(fallback) != "" {
		return truncateRunes(redactOneLine(fallback), 300)
	}
	return "(no summary)"
}

func excerptLogTop(a *LogAnalysis) string {
	var b strings.Builder
	for i, g := range a.Errors {
		if i >= 10 {
			break
		}
		fmt.Fprintf(&b, "%s x%d [%s]\n", g.Template, g.Count, g.Level)
	}
	if len(a.Signals) > 0 {
		b.WriteString("\nSignals:\n")
		for i, sig := range a.Signals {
			if i >= 8 {
				break
			}
			fmt.Fprintf(&b, "- %s: %s\n", sig.Title, sig.Advice)
		}
	}
	return strings.TrimSpace(b.String())
}

func formatGitEvidence(r *GitResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Repository: %s\n", fmtRepoState(r.Repo))
	if len(r.Files) > 0 {
		fmt.Fprintf(&b, "Files: %s\n", strings.Join(r.Files, ", "))
	}
	if len(r.Commits) > 0 {
		b.WriteString("\nSuspect commits (newest touch overlap first):\n")
		for i, c := range r.Commits {
			if i >= 12 {
				break
			}
			fmt.Fprintf(&b, "- %s %s %s — %s (%s)\n", c.ShortHash, c.Date, c.Author, c.Subject, c.Why)
			if len(c.Files) > 0 {
				fmt.Fprintf(&b, "  files: %s\n", strings.Join(c.Files, ", "))
			}
		}
	}
	if len(r.Blames) > 0 {
		b.WriteString("\nBlame on failing lines:\n")
		for _, bl := range r.Blames {
			fmt.Fprintf(&b, "- %s:%d %s %s %s — %s\n", bl.File, bl.Line, bl.Commit, bl.Date, bl.Author, bl.Summary)
		}
	}
	return Excerpt(b.String(), MaxEvidenceExcerpt)
}

func formatBisectEvidence(r *BisectResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Range: good=%s bad=%s\nCommand: %s\n", r.Good, r.Bad, redactOneLine(r.Command))
	if r.Culprit != "" {
		fmt.Fprintf(&b, "Culprit: %s %s\n", r.Culprit, r.CulpritSubject)
		if len(r.CulpritFiles) > 0 {
			fmt.Fprintf(&b, "Files: %s\n", strings.Join(r.CulpritFiles, ", "))
		}
	} else {
		b.WriteString("Culprit: not found within the step bound\n")
	}
	b.WriteString("\nSteps:\n")
	for i, s := range r.Steps {
		if i >= 25 {
			break
		}
		fmt.Fprintf(&b, "- %s exit=%d verdict=%s (%dms)\n", s.Revision, s.ExitCode, s.Verdict, s.DurationMS)
		if s.Output != "" {
			fmt.Fprintf(&b, "  %s\n", s.Output)
		}
	}
	fmt.Fprintf(&b, "Reset done: %v\n", r.ResetDone)
	return Excerpt(b.String(), MaxEvidenceExcerpt)
}

func formatScanEvidence(r *ScanResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nAdvisory leads only; confirm each by reproduction or trace analysis.\n", r.Summary)
	for i, f := range r.Findings {
		if i >= 40 {
			fmt.Fprintf(&b, "\n... %d more lead(s) omitted\n", len(r.Findings)-40)
			break
		}
		fmt.Fprintf(&b, "- %s:%d [%s] %s: %s\n", f.File, f.Line, f.Severity, f.Rule, f.Message)
		if f.Excerpt != "" {
			fmt.Fprintf(&b, "  %s\n", f.Excerpt)
		}
	}
	return Excerpt(b.String(), MaxEvidenceExcerpt)
}

func formatEnvEvidence(e *EnvResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "OS: %s/%s\nWorking dir: %s\n", e.OS, e.Arch, e.WorkingDir)
	if e.Repo.Available {
		fmt.Fprintf(&b, "Git: %s @ %s (%s)\n", e.Repo.Branch, e.Repo.Commit, e.Repo.Subject)
		if e.Repo.Dirty {
			b.WriteString("Git working tree: dirty\n")
		}
	} else {
		fmt.Fprintf(&b, "Git: unavailable (%s)\n", e.Repo.Error)
	}
	if len(e.Tools) > 0 {
		b.WriteString("\nToolchains:\n")
		for _, tv := range e.Tools {
			if tv.Error != "" && tv.Version == "" {
				fmt.Fprintf(&b, "- %s: %s (%s)\n", tv.Name, tv.Error, tv.Path)
			} else {
				fmt.Fprintf(&b, "- %s: %s\n", tv.Name, tv.Version)
			}
		}
	}
	if len(e.Manifests) > 0 {
		fmt.Fprintf(&b, "\nManifests: %s\n", strings.Join(e.Manifests, ", "))
	}
	if len(e.EnvNames) > 0 {
		fmt.Fprintf(&b, "\nRelevant environment variable names (values omitted): %s\n", strings.Join(e.EnvNames, ", "))
	}
	return Excerpt(b.String(), MaxEvidenceExcerpt)
}

func inferLanguageFromManifests(manifests []string) string {
	for _, m := range manifests {
		switch strings.ToLower(m) {
		case "go.mod", "go.work":
			return "go"
		case "tsconfig.json":
			return "typescript"
		case "package.json":
			return "javascript"
		case "pyproject.toml", "requirements.txt", "poetry.lock", "pipfile":
			return "python"
		case "cargo.toml", "cargo.lock":
			return "rust"
		case "pom.xml", "build.gradle", "build.gradle.kts":
			return "java"
		}
		if strings.HasSuffix(strings.ToLower(m), ".csproj") || strings.HasSuffix(strings.ToLower(m), ".sln") {
			return "dotnet"
		}
	}
	return ""
}

const debuggerOutcomeRootCause = "root_cause_found"
