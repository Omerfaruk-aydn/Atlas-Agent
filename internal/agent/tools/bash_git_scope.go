package tools

import (
	"regexp"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// The git section of the bash description holds the commit and pull request
// procedure: about 1.4 KB sent with every request, and needed only in sessions
// that commit, push or open a pull request. gitlessBash advertises bash
// without it while no request in the session has been about git. The rule
// that the model commits only when asked stays in every form.
//
// The choice is made per session and never taken back, so the description is
// the same on every step and the cached prefix holds: a session switches to
// the full form at most once, on the first request that mentions git.

const (
	bashGitOpen  = "<git>"
	bashGitClose = "</git>"
)

// bashGitRule replaces the git section while it is left out.
const bashGitRule = "<git>\nCommit, push or open a pull request only when the user asks. The commit and pull request procedure is added to this description once a request is about them.\n</git>"

// gitRequest matches a request about version control: git and GitHub, commit,
// push, pull request (PR), merge, rebase, branch, tag, stash or amend, in any
// inflection ("pushla", "commits"). A false match only keeps the full
// description, as before.
var gitRequest = regexp.MustCompile(`(?i)\bgit\b|github|\bgh\b|commit|\bpush|pull[ -]?request|\bprs?\b|\bmerge|\brebase|\bbranch|\bcherry[ -]?pick|\bstash|\bamend|\btag\b`)

// MentionsGit reports whether text is a request about version control.
func MentionsGit(text string) bool {
	return gitRequest.MatchString(text)
}

type gitlessBash struct {
	fantasy.AgentTool
}

func (b gitlessBash) Info() fantasy.ToolInfo {
	info := b.AgentTool.Info()
	info.Description = withoutGitSection(info.Description)
	return info
}

func withoutGitSection(description string) string {
	start := strings.Index(description, bashGitOpen)
	end := strings.Index(description, bashGitClose)
	if start < 0 || end < start {
		return description
	}
	return description[:start] + bashGitRule + description[end+len(bashGitClose):]
}

// ScopeBashForGit returns the palette with bash advertised without its git
// procedure unless git is true. A bash listed short has no description to
// cut.
func ScopeBashForGit(palette []fantasy.AgentTool, git bool) []fantasy.AgentTool {
	if git {
		return palette
	}
	for i, tool := range palette {
		if tool.Info().Name != BashToolName {
			continue
		}
		switch tool.(type) {
		case shortSchemaTool, gitlessBash:
			return palette
		}
		out := make([]fantasy.AgentTool, len(palette))
		copy(out, palette)
		out[i] = gitlessBash{AgentTool: tool}
		return out
	}
	return palette
}
