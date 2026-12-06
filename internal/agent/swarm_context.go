package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
)

const (
	swarmContextOpenTag   = "<swarm_context>"
	swarmContextCloseTag  = "</swarm_context>"
	swarmBoardRulesLine   = "Board rules: post results not status; @name only for who acts next; cite #seq; post your final result with team_send to @lead."
	maxSwarmPinnedBytes   = 6000
	maxSwarmOverviewBytes = 2500
	maxSwarmTaskBytes     = 500
	maxSwarmContextBytes  = 9 * 1024
	maxSwarmReadmeLines   = 40
	maxOverviewCacheSize  = 256
)

var swarmPinnedTags = []string{
	"[spec]",
	"[interface]",
	"[decision]",
	"[rule]",
	"[plan]",
}

var swarmOverviewSkipNames = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"tmp":          true,
}

var swarmContextFileNames = []string{
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
}

type swarmOverviewCacheEntry struct {
	run        *swarmRun
	task       string
	startedAt  int64
	workingDir string
	overview   string
}

var (
	swarmOverviewCacheMu sync.Mutex
	swarmOverviewCache   = make(map[string]swarmOverviewCacheEntry)
)

// applySwarmContextPack prepends the shared swarm context to a worker's prompt.
func (c *coordinator) applySwarmContextPack(ctx context.Context, sessionID string, params *AgentParams) {
	if c == nil || params == nil || sessionID == "" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(params.Mode), "batch") {
		return
	}
	if strings.Contains(params.Prompt, swarmContextOpenTag) {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	run, ok := c.resumeSwarmRun(ctx, sessionID)
	if !ok {
		return
	}
	task, startedAt, stopped := run.snapshot()
	task = strings.TrimSpace(task)
	if stopped || task == "" {
		return
	}

	taskLine := "Swarm task: " + truncateUTF8(task, maxSwarmTaskBytes)

	var sections []string
	sections = append(sections, taskLine)

	if pinnedSection := c.swarmPinnedPostsSection(sessionID); pinnedSection != "" {
		sections = append(sections, pinnedSection)
	}

	if overview := c.swarmProjectOverview(sessionID, run, task, startedAt.UnixNano()); overview != "" {
		sections = append(sections, "Project overview:\n"+overview)
	}

	sections = append(sections, swarmBoardRulesLine)

	body := strings.Join(sections, "\n")
	maxBodyBytes := maxSwarmContextBytes - len(swarmContextOpenTag) - len(swarmContextCloseTag) - 2
	if len(body) > maxBodyBytes {
		body = truncateUTF8(body, maxBodyBytes)
	}

	var b strings.Builder
	b.Grow(len(swarmContextOpenTag) + len(body) + len(swarmContextCloseTag) + len(params.Prompt) + 32)
	b.WriteString(swarmContextOpenTag)
	b.WriteByte('\n')
	b.WriteString(body)
	b.WriteByte('\n')
	b.WriteString(swarmContextCloseTag)
	b.WriteString("\n\n<brief>\n")
	b.WriteString(params.Prompt)
	b.WriteString("\n</brief>")

	params.Prompt = b.String()
}

// workerBrief returns a worker prompt without the shared swarm context, so
// listings label a worker by its own assignment.
func workerBrief(prompt string) string {
	if !strings.HasPrefix(prompt, swarmContextOpenTag) {
		return prompt
	}
	_, brief, ok := strings.Cut(prompt, swarmBriefOpen)
	if !ok {
		return prompt
	}
	return strings.TrimSuffix(brief, swarmBriefClose)
}

const (
	// swarmBriefOpen and swarmBriefClose wrap a worker's own brief after the
	// shared context block.
	swarmBriefOpen  = "\n\n<brief>\n"
	swarmBriefClose = "\n</brief>"
)

type pinnedBoardEntry struct {
	seq  int
	line string
}

// swarmPinnedPostsSection formats pinned board posts (addressed to @all or
// starting with a pinned tag) in ascending Seq order, capped at
// maxSwarmPinnedBytes.
func (c *coordinator) swarmPinnedPostsSection(sessionID string) string {
	if c == nil || c.teams == nil {
		return ""
	}
	teamID := c.teams.TeamFor(sessionID)
	board := c.teams.Snapshot(teamID)
	if len(board.Messages) == 0 {
		return ""
	}

	msgs := make([]teams.Message, len(board.Messages))
	copy(msgs, board.Messages)
	slices.SortFunc(msgs, func(a, b teams.Message) int {
		return a.Seq - b.Seq
	})

	var entries []pinnedBoardEntry
	for _, msg := range msgs {
		if !isPinnedSwarmMessage(msg) {
			continue
		}
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			continue
		}
		sender := strings.TrimSpace(msg.Name)
		if sender == "" {
			sender = strings.TrimSpace(msg.From)
		}
		if sender == "" {
			sender = "unknown"
		}
		entries = append(entries, pinnedBoardEntry{
			seq:  msg.Seq,
			line: fmt.Sprintf("#%d %s: %s", msg.Seq, sender, text),
		})
	}
	if len(entries) == 0 {
		return ""
	}

	const header = "Shared spec and decisions (from the team board; cite by #seq):\n"
	budget := maxSwarmPinnedBytes - len(header)
	if budget <= 0 {
		return ""
	}

	// Fast path: everything fits.
	totalLen := 0
	for i, e := range entries {
		if i > 0 {
			totalLen++
		}
		totalLen += len(e.line)
	}
	if totalLen <= budget {
		var b strings.Builder
		b.Grow(len(header) + totalLen)
		b.WriteString(header)
		for i, e := range entries {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(e.line)
		}
		return b.String()
	}

	// Over budget: keep the newest entries that fit alongside the summary of
	// older pinned post sequence numbers.
	var keptRev []string
	keptBytes := 0
	olderCount := 0
	for i := len(entries) - 1; i >= 0; i-- {
		olderLine := ""
		if i > 0 {
			olderLine = formatOlderPinnedLine(entries[:i])
		}
		addBytes := len(entries[i].line)
		if len(keptRev) > 0 {
			addBytes++
		}
		overhead := 0
		if olderLine != "" {
			overhead = len(olderLine) + 1
		}
		if keptBytes+addBytes+overhead <= budget {
			keptRev = append(keptRev, entries[i].line)
			keptBytes += addBytes
			continue
		}
		if len(keptRev) == 0 {
			avail := budget - overhead
			if avail > 0 {
				keptRev = append(keptRev, truncateUTF8(entries[i].line, avail))
			}
			olderCount = i
			break
		}
		olderCount = i + 1
		break
	}

	slices.Reverse(keptRev)

	var b strings.Builder
	b.WriteString(header)
	if olderCount > 0 {
		b.WriteString(formatOlderPinnedLine(entries[:olderCount]))
		if len(keptRev) > 0 {
			b.WriteByte('\n')
		}
	}
	for i, line := range keptRev {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return b.String()
}

func isPinnedSwarmMessage(msg teams.Message) bool {
	if slices.Contains(msg.To, "all") {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(msg.Text))
	for _, tag := range swarmPinnedTags {
		if strings.HasPrefix(lower, tag) {
			return true
		}
	}
	return false
}

func formatOlderPinnedLine(older []pinnedBoardEntry) string {
	if len(older) == 0 {
		return ""
	}
	refs := make([]string, len(older))
	for i, e := range older {
		refs[i] = fmt.Sprintf("#%d", e.seq)
	}
	return fmt.Sprintf("Older pinned posts: %s (read them with team_read)", strings.Join(refs, ", "))
}

// swarmProjectOverview returns the cached project overview for a swarm run,
// computing it once per swarm and invalidating when the swarm run, task,
// start time, or working directory changes.
func (c *coordinator) swarmProjectOverview(sessionID string, run *swarmRun, task string, startedAt int64) string {
	if c == nil || c.cfg == nil {
		return ""
	}
	workingDir := strings.TrimSpace(c.cfg.WorkingDir())
	if workingDir == "" {
		return ""
	}

	swarmOverviewCacheMu.Lock()
	if entry, ok := swarmOverviewCache[sessionID]; ok &&
		entry.run == run &&
		entry.task == task &&
		entry.startedAt == startedAt &&
		entry.workingDir == workingDir {
		swarmOverviewCacheMu.Unlock()
		return entry.overview
	}
	swarmOverviewCacheMu.Unlock()

	overview := buildSwarmProjectOverview(workingDir)

	swarmOverviewCacheMu.Lock()
	if len(swarmOverviewCache) >= maxOverviewCacheSize {
		clear(swarmOverviewCache)
	}
	swarmOverviewCache[sessionID] = swarmOverviewCacheEntry{
		run:        run,
		task:       task,
		startedAt:  startedAt,
		workingDir: workingDir,
		overview:   overview,
	}
	swarmOverviewCacheMu.Unlock()

	return overview
}

// buildSwarmProjectOverview builds a deterministic, compact summary of
// workingDir (top-level entries, context files, and README excerpt) capped at
// maxSwarmOverviewBytes.
func buildSwarmProjectOverview(workingDir string) string {
	if workingDir == "" {
		return ""
	}
	entries, err := os.ReadDir(workingDir)
	if err != nil {
		return ""
	}

	var dirs []string
	var files []string
	presentFiles := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		presentFiles[name] = true
		if swarmOverviewSkipNames[name] {
			continue
		}
		if entry.IsDir() {
			if strings.HasPrefix(name, ".") {
				continue
			}
			dirs = append(dirs, name+"/")
			continue
		}
		files = append(files, name)
	}

	slices.Sort(dirs)
	slices.Sort(files)

	var parts []string
	topLevel := make([]string, 0, len(dirs)+len(files))
	topLevel = append(topLevel, dirs...)
	topLevel = append(topLevel, files...)
	if len(topLevel) > 0 {
		parts = append(parts, "Top-level: "+strings.Join(topLevel, ", "))
	}

	var contextFiles []string
	for _, name := range swarmContextFileNames {
		if presentFiles[name] {
			contextFiles = append(contextFiles, name)
		}
	}
	if len(contextFiles) > 0 {
		parts = append(parts, "Context files: "+strings.Join(contextFiles, ", "))
	}

	if presentFiles["README.md"] {
		if excerpt := readReadmeExcerpt(filepath.Join(workingDir, "README.md"), maxSwarmReadmeLines); excerpt != "" {
			parts = append(parts, "README.md:\n"+excerpt)
		}
	}

	if len(parts) == 0 {
		return ""
	}
	return truncateUTF8(strings.Join(parts, "\n"), maxSwarmOverviewBytes)
}

func readReadmeExcerpt(path string, maxLines int) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return ""
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	const ellipsis = "..."
	if maxBytes <= len(ellipsis) {
		return ellipsis[:maxBytes]
	}
	cut := maxBytes - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " \t\n\r") + ellipsis
}
