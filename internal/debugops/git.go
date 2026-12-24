package debugops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func runGitOutput(ctx context.Context, root string, timeout time.Duration, args ...string) (string, int, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "git", args...)
	cmd.Dir = root
	buf := &limitedBuffer{limit: 2 << 20}
	cmd.Stdout = buf
	cmd.Stderr = buf
	cmd.WaitDelay = 3 * time.Second
	err := cmd.Run()
	exitCode := 0
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	} else if err != nil {
		exitCode = -1
	}
	if runCtx.Err() == context.DeadlineExceeded {
		return buf.String(), exitCode, fmt.Errorf("git %s timed out", strings.Join(args, " "))
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return buf.String(), exitCode, fmt.Errorf("git %s exited %d: %s", strings.Join(args, " "), exitCode, strings.TrimSpace(truncateRunes(buf.String(), 300)))
		}
		return buf.String(), exitCode, fmt.Errorf("running git: %w", err)
	}
	return buf.String(), exitCode, nil
}

// InspectRepo inspects the workspace git checkout. A non-repository returns
// Available=false with the git error rather than failing the caller.
func InspectRepo(ctx context.Context, root string) RepoState {
	state := RepoState{}
	if _, err := exec.LookPath("git"); err != nil {
		state.Error = "git executable not found on PATH"
		return state
	}
	branch, _, err := runGitOutput(ctx, root, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		state.Error = "not a git repository or git failed: " + oneLineError(err)
		return state
	}
	commit, _, err := runGitOutput(ctx, root, 10*time.Second, "rev-parse", "HEAD")
	if err != nil {
		state.Error = oneLineError(err)
		return state
	}
	subject, _, _ := runGitOutput(ctx, root, 10*time.Second, "log", "-1", "--format=%s")
	status, _, _ := runGitOutput(ctx, root, 15*time.Second, "status", "--porcelain")
	state.Available = true
	state.Branch = strings.TrimSpace(branch)
	state.Commit = strings.TrimSpace(commit)
	state.Subject = strings.TrimSpace(subject)
	state.Dirty = strings.TrimSpace(filterGitStatus(status)) != ""
	return state
}

// filterGitStatus removes Atlas's own state directory from porcelain output
// so the workspace's .atlas/debug records never make a checkout look dirty.
func filterGitStatus(status string) string {
	var kept []string
	for _, line := range strings.Split(status, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		pathPart := line
		if len(line) > 3 {
			pathPart = strings.TrimSpace(line[3:])
		}
		pathPart = strings.Trim(pathPart, `"`)
		pathPart = strings.ReplaceAll(pathPart, "\\", "/")
		if idx := strings.Index(pathPart, " -> "); idx >= 0 {
			pathPart = pathPart[idx+4:]
		}
		if pathPart == ".atlas" || strings.HasPrefix(pathPart, ".atlas/") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func oneLineError(err error) string {
	if err == nil {
		return ""
	}
	return redactOneLine(strings.ReplaceAll(err.Error(), "\n", " "))
}

// collectSuspectFiles gathers source paths from explicit request paths, the
// case's root cause, linked files and parsed stack evidence.
func collectSuspectFiles(root string, c *Case, explicit []string, parsedFrames []Frame) []string {
	var raw []string
	raw = append(raw, explicit...)
	if c != nil {
		if c.RootCause != nil && c.RootCause.File != "" {
			raw = append(raw, c.RootCause.File)
		}
		raw = append(raw, c.Links.Files...)
		for _, ev := range c.Evidence {
			if ev.Kind == EvidenceStack || ev.Kind == EvidenceLog || strings.Contains(ev.Excerpt, "at ") || strings.Contains(ev.Excerpt, "panic:") {
				trace := ParseTrace(ev.Excerpt, c.Language, root)
				for _, f := range trace.Frames {
					if f.Project && f.File != "" {
						raw = append(raw, f.File)
					}
				}
			}
		}
	}
	for _, f := range parsedFrames {
		if f.Project && f.File != "" {
			raw = append(raw, f.File)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, item := range raw {
		item = strings.TrimSpace(strings.ReplaceAll(item, "\\", "/"))
		if item == "" {
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(item))
		if filepath.IsAbs(clean) {
			rel, err := filepath.Rel(root, clean)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			clean = rel
		}
		rel := filepath.ToSlash(clean)
		if strings.HasPrefix(rel, "../") || rel == ".." || filepath.IsAbs(clean) {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, clean)); err != nil {
			continue
		}
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
			if len(out) >= 12 {
				break
			}
		}
	}
	return out
}

// GitSuspects ranks recent commits touching files from the case stack and
// blames the failing lines.
func GitSuspects(ctx context.Context, root string, c *Case, req RunRequest) (GitResult, error) {
	repo := InspectRepo(ctx, root)
	result := GitResult{Repo: repo}
	if !repo.Available {
		return result, fmt.Errorf("git analysis unavailable: %s", repo.Error)
	}
	var parsedFrames []Frame
	if c != nil && strings.TrimSpace(c.Error) != "" {
		parsed := ParseTrace(c.Error, c.Language, root)
		parsedFrames = parsed.Frames
	}
	files := collectSuspectFiles(root, c, req.Paths, parsedFrames)
	if len(req.Paths) > 0 && len(files) == 0 {
		return result, fmt.Errorf("none of the requested paths exist inside the workspace")
	}
	result.Files = files

	type commitInfo struct {
		commit GitCommit
		paths  map[string]bool
		order  int
	}
	commits := map[string]*commitInfo{}
	since := strings.TrimSpace(req.Since)
	order := 0
	if len(files) == 0 {
		args := []string{"log", "-n", "15", "--format=%H%x1f%an%x1f%ad%x1f%s", "--date=short"}
		if since != "" {
			args = append(args, "--since="+since)
		}
		out, _, err := runGitOutput(ctx, root, 20*time.Second, args...)
		if err != nil {
			return result, err
		}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			parts := strings.Split(line, "\x1f")
			if len(parts) < 4 {
				continue
			}
			order++
			hash := strings.TrimSpace(parts[0])
			if hash == "" {
				continue
			}
			commits[hash] = &commitInfo{commit: GitCommit{
				Hash: hash, ShortHash: shortCommit(hash), Author: strings.TrimSpace(parts[1]),
				Date: strings.TrimSpace(parts[2]), Subject: strings.TrimSpace(parts[3]),
				Why: "recent commit in the repository (no stack files were available)",
			}, paths: map[string]bool{}, order: order}
		}
	} else {
		for _, file := range files {
			args := []string{"log", "-n", "8", "--format=%H%x1f%an%x1f%ad%x1f%s", "--date=short"}
			if since != "" {
				args = append(args, "--since="+since)
			}
			args = append(args, "--", file)
			out, _, err := runGitOutput(ctx, root, 20*time.Second, args...)
			if err != nil {
				return result, err
			}
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				parts := strings.Split(line, "\x1f")
				if len(parts) < 4 {
					continue
				}
				hash := strings.TrimSpace(parts[0])
				if hash == "" {
					continue
				}
				info := commits[hash]
				if info == nil {
					order++
					info = &commitInfo{commit: GitCommit{
						Hash: hash, ShortHash: shortCommit(hash), Author: strings.TrimSpace(parts[1]),
						Date: strings.TrimSpace(parts[2]), Subject: strings.TrimSpace(parts[3]),
					}, paths: map[string]bool{}, order: order}
					commits[hash] = info
				}
				info.paths[file] = true
			}
		}
	}
	list := make([]*commitInfo, 0, len(commits))
	for _, info := range commits {
		info.commit.Files = sortedKeys(info.paths)
		if len(info.paths) > 0 {
			info.commit.Why = fmt.Sprintf("touches %d stack/case file(s)", len(info.paths))
		}
		list = append(list, info)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if len(list[i].paths) != len(list[j].paths) {
			return len(list[i].paths) > len(list[j].paths)
		}
		return list[i].order < list[j].order
	})
	for i, info := range list {
		if i >= 20 {
			break
		}
		result.Commits = append(result.Commits, info.commit)
	}

	// Blame the failing line of the top project frames.
	var blameTargets []Frame
	if len(parsedFrames) == 0 {
		for _, ev := range evidenceFrames(c, root) {
			parsedFrames = append(parsedFrames, ev)
		}
	}
	for _, f := range parsedFrames {
		if f.Project && f.File != "" && f.Line > 0 {
			blameTargets = append(blameTargets, f)
		}
	}
	if c != nil && c.RootCause != nil && c.RootCause.File != "" && c.RootCause.Line > 0 {
		blameTargets = append([]Frame{{File: c.RootCause.File, Line: c.RootCause.Line, Func: c.RootCause.Function}}, blameTargets...)
	}
	seenBlame := map[string]bool{}
	for _, target := range blameTargets {
		if len(result.Blames) >= 5 {
			break
		}
		key := fmt.Sprintf("%s:%d", target.File, target.Line)
		if seenBlame[key] {
			continue
		}
		seenBlame[key] = true
		rel := filepath.ToSlash(target.File)
		if filepath.IsAbs(filepath.FromSlash(target.File)) {
			if inside, ok := resolveInsideRoot(root, target.File); ok {
				if r, err := filepath.Rel(root, inside); err == nil {
					rel = filepath.ToSlash(r)
				}
			} else {
				continue
			}
		}
		if _, ok := resolveInsideRoot(root, rel); !ok {
			continue
		}
		out, _, err := runGitOutput(ctx, root, 15*time.Second, "blame", "--line-porcelain", "-L", fmt.Sprintf("%d,%d", target.Line, target.Line), "--", rel)
		if err != nil {
			continue
		}
		blame := parseBlamePorcelain(rel, target.Line, out)
		if blame.Commit != "" {
			result.Blames = append(result.Blames, blame)
		}
	}
	if len(result.Commits) == 0 && len(result.Blames) == 0 {
		result.Summary = "No commits or blame lines found for the case files."
	} else {
		result.Summary = fmt.Sprintf("%d suspect commit(s) across %d file(s); %d blamed line(s).", len(result.Commits), len(result.Files), len(result.Blames))
	}
	return result, nil
}

func evidenceFrames(c *Case, root string) []Frame {
	if c == nil {
		return nil
	}
	var out []Frame
	for _, ev := range c.Evidence {
		if ev.Kind != EvidenceStack && ev.Kind != EvidenceLog && ev.Kind != EvidenceCommand {
			continue
		}
		trace := ParseTrace(ev.Excerpt, c.Language, root)
		for _, f := range trace.Frames {
			if f.Project && f.File != "" {
				out = append(out, f)
			}
		}
	}
	return out
}

func parseBlamePorcelain(file string, line int, out string) GitBlameLine {
	blame := GitBlameLine{File: file, Line: line}
	lines := strings.Split(out, "\n")
	for i, raw := range lines {
		fields := strings.Fields(raw)
		if i == 0 && len(fields) > 0 && len(fields[0]) >= 7 {
			blame.Commit = fields[0]
			continue
		}
		switch {
		case strings.HasPrefix(raw, "author "):
			blame.Author = strings.TrimSpace(strings.TrimPrefix(raw, "author "))
		case strings.HasPrefix(raw, "author-time "):
			if ts := atoi64Safe(strings.TrimSpace(strings.TrimPrefix(raw, "author-time "))); ts > 0 {
				blame.Date = time.Unix(ts, 0).UTC().Format("2006-01-02")
			}
		case strings.HasPrefix(raw, "summary "):
			blame.Summary = strings.TrimSpace(strings.TrimPrefix(raw, "summary "))
		}
	}
	if blame.Commit != "" && len(blame.Commit) > 12 {
		blame.Commit = shortCommit(blame.Commit)
	}
	return blame
}

func atoi64Safe(s string) int64 {
	var n int64
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int64(r-'0')
		if n > 1<<50 {
			return 0
		}
	}
	return n
}

func shortCommit(hash string) string {
	if len(hash) > 10 {
		return hash[:10]
	}
	return hash
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var reFirstBadCommit = regexp.MustCompile(`(?i)([0-9a-f]{40}) is the first ['"]?bad['"]? commit`)

// GitBisect runs an automated, clean-tree-only git bisect using the case's
// failure predicate command and always resets the bisect state afterward.
func GitBisect(ctx context.Context, root string, req RunRequest) (result BisectResult, err error) {
	result = BisectResult{Good: strings.TrimSpace(req.Good), Bad: strings.TrimSpace(req.Bad)}
	if result.Good == "" || result.Bad == "" {
		return result, fmt.Errorf("bisect requires both good and bad revisions")
	}
	if len(req.Argv) == 0 && strings.TrimSpace(req.Shell) == "" {
		return result, fmt.Errorf("bisect requires a failing command (argv or shell)")
	}
	if len(req.Argv) > 0 {
		result.Command = formatCommand(req.Argv)
	} else {
		result.Command = strings.TrimSpace(req.Shell)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return result, fmt.Errorf("git executable not found on PATH")
	}
	repo := InspectRepo(ctx, root)
	if !repo.Available {
		return result, fmt.Errorf("bisect unavailable: %s", repo.Error)
	}
	if repo.Dirty {
		return result, fmt.Errorf("refusing to bisect: working tree has uncommitted changes; commit or stash them first")
	}
	if out, _, err := runGitOutput(ctx, root, 10*time.Second, "rev-parse", "--git-path", "BISECT_LOG"); err == nil {
		logPath := strings.TrimSpace(out)
		if !filepath.IsAbs(logPath) {
			logPath = filepath.Join(root, logPath)
		}
		if _, statErr := os.Stat(logPath); statErr == nil {
			return result, fmt.Errorf("a git bisect is already in progress; finish or reset it before running another")
		}
	}
	for _, rev := range []string{result.Good, result.Bad} {
		if strings.HasPrefix(rev, "-") {
			return result, fmt.Errorf("invalid revision %q", rev)
		}
		if _, _, err := runGitOutput(ctx, root, 10*time.Second, "rev-parse", "--verify", rev+"^{commit}"); err != nil {
			return result, fmt.Errorf("revision %q is not a valid commit: %s", rev, oneLineError(err))
		}
	}
	maxSteps := req.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 20
	}
	if maxSteps > 32 {
		maxSteps = 32
	}

	// Force a reset even when the loop fails or the context is canceled.
	defer func() {
		resetOut, _, err := runGitOutput(context.Background(), root, 20*time.Second, "bisect", "reset")
		result.ResetDone = err == nil
		if err != nil {
			result.Summary += " Warning: git bisect reset failed: " + oneLineError(err)
		}
		_ = resetOut
	}()

	if _, _, err := runGitOutput(ctx, root, 15*time.Second, "bisect", "start"); err != nil {
		return result, err
	}
	if out, _, err := runGitOutput(ctx, root, 15*time.Second, "bisect", "bad", result.Bad); err != nil {
		return result, fmt.Errorf("marking bad revision: %s", oneLineError(err))
	} else if culprit := parseFirstBad(out); culprit != "" {
		result.Culprit = culprit
	}
	if result.Culprit == "" {
		if out, _, err := runGitOutput(ctx, root, 15*time.Second, "bisect", "good", result.Good); err != nil {
			return result, fmt.Errorf("marking good revision: %s", oneLineError(err))
		} else if culprit := parseFirstBad(out); culprit != "" {
			result.Culprit = culprit
		}
	}
	for step := 0; result.Culprit == "" && step < maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		revOut, _, err := runGitOutput(ctx, root, 10*time.Second, "rev-parse", "HEAD")
		if err != nil {
			return result, err
		}
		rev := strings.TrimSpace(revOut)
		cmdRes, cmdErr := runCommand(ctx, root, req.Argv, req.Shell, req.Stdin, req.Env, req.TimeoutSeconds)
		if cmdErr != nil {
			return result, fmt.Errorf("bisect test command failed to run: %w", cmdErr)
		}
		verdict := "bad"
		switch {
		case cmdRes.TimedOut:
			verdict = "skip"
		case cmdRes.ExitCode == 0:
			verdict = "good"
		case cmdRes.ExitCode == 125:
			verdict = "skip"
		case cmdRes.ExitCode == 126 || cmdRes.ExitCode == 127:
			return result, fmt.Errorf("bisect test command exited %d (cannot execute); aborting", cmdRes.ExitCode)
		}
		result.Steps = append(result.Steps, BisectStep{
			Revision:   shortCommit(rev),
			ExitCode:   cmdRes.ExitCode,
			Verdict:    verdict,
			DurationMS: cmdRes.DurationMS,
			Output:     redactOneLine(truncateRunes(cmdRes.Output, 300)),
		})
		bisectOut, _, err := runGitOutput(ctx, root, 15*time.Second, "bisect", verdict)
		if err != nil {
			// git bisect returns an error when no more candidates remain;
			// inspect output for the culprit before giving up.
			if culprit := parseFirstBad(bisectOut); culprit != "" {
				result.Culprit = culprit
				break
			}
			if strings.Contains(strings.ToLower(bisectOut), "first bad commit") || strings.Contains(strings.ToLower(bisectOut), "only 'skip'ped") {
				break
			}
			return result, fmt.Errorf("git bisect %s failed: %s", verdict, oneLineError(err))
		}
		if culprit := parseFirstBad(bisectOut); culprit != "" {
			result.Culprit = culprit
		}
	}
	if result.Culprit != "" {
		result.CulpritSubject = gitCommitSubject(ctx, root, result.Culprit)
		result.CulpritFiles = gitCommitFiles(ctx, root, result.Culprit)
		result.Summary = fmt.Sprintf("First bad commit: %s %s (%d step(s))", shortCommit(result.Culprit), result.CulpritSubject, len(result.Steps))
	} else {
		result.Summary = fmt.Sprintf("No culprit found within %d step(s); inspect the step results and predicate command.", len(result.Steps))
	}
	return result, nil
}

func parseFirstBad(out string) string {
	if m := reFirstBadCommit.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

func gitCommitSubject(ctx context.Context, root, hash string) string {
	out, _, err := runGitOutput(ctx, root, 10*time.Second, "show", "-s", "--format=%s", hash)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func gitCommitFiles(ctx context.Context, root, hash string) []string {
	out, _, err := runGitOutput(ctx, root, 10*time.Second, "show", "--name-only", "--format=", hash)
	if err != nil {
		return nil
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
			if len(files) >= 20 {
				break
			}
		}
	}
	return files
}
