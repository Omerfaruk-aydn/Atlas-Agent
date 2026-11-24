package agent

import "github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"

// gitSession reports whether the session has made a request about git, and
// records it when prompt is one. Once true it stays true for the session, so
// bash keeps one description per session after its first git request and the
// cached prefix changes at most once. See tools.ScopeBashForGit.
func (a *sessionAgent) gitSession(sessionID, prompt string) bool {
	if _, ok := a.gitSessions.Load(sessionID); ok {
		return true
	}
	if !tools.MentionsGit(prompt) {
		return false
	}
	a.gitSessions.Store(sessionID, true)
	return true
}
