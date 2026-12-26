package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/backend"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/localserver"
	_ "github.com/Omerfaruk-aydn/Atlas-Agent/internal/swagger"
	httpswagger "github.com/swaggo/http-swagger/v2"
)

// ErrServerClosed is returned when the server is closed.
var ErrServerClosed = http.ErrServerClosed

// ParseHostURL parses a host URL into a [url.URL].
func ParseHostURL(host string) (*url.URL, error) {
	return localserver.ParseHostURL(host)
}

// DefaultHost returns the default server host.
//
// On Windows the address is a named pipe under \\.\pipe\. On Unix
// platforms the socket lives in the per-user runtime directory
// ($XDG_RUNTIME_DIR or os.TempDir) and is named Atlas-Agent-<uid>.sock,
// falling back to /tmp if the path exceeds the Unix socket path limit.
func DefaultHost() string {
	return localserver.DefaultHost()
}

// Server represents a Atlas-Agent server bound to a specific address.
type Server struct {
	// Addr can be a TCP address, a Unix socket path, or a Windows named pipe.
	Addr    string
	network string

	h  *http.Server
	ln net.Listener

	backend         *backend.Backend
	logger          *slog.Logger
	tokenConfigured bool
	remote          *remoteHub
}

// SetLogger sets the logger for the server.
func (s *Server) SetLogger(logger *slog.Logger) {
	s.logger = logger
}

// Backend returns the server's backend. Intended for integration tests
// that drive lifecycle transitions (detach, grace tuning) against a live
// HTTP surface.
func (s *Server) Backend() *backend.Backend {
	return s.backend
}

// DefaultServer returns a new [Server] with the default address.
func DefaultServer(cfg *config.ConfigStore) *Server {
	hostURL, err := ParseHostURL(DefaultHost())
	if err != nil {
		panic("invalid default host")
	}
	return NewServer(cfg, hostURL.Scheme, hostURL.Host)
}

// NewServer creates a new [Server] with the given network and address.
func NewServer(cfg *config.ConfigStore, network, address string) *Server {
	s := new(Server)
	s.Addr = address
	s.network = network

	// The backend is created with a shutdown callback that triggers
	// a graceful server shutdown (e.g. when the last workspace is
	// removed).
	s.backend = backend.New(context.Background(), cfg, func() {
		go func() {
			slog.Info("Shutting down server...")
			if err := s.Shutdown(context.Background()); err != nil {
				slog.Error("Failed to shutdown server", "error", err)
			}
		}()
	})
	s.installHandler()
	if network == "tcp" {
		s.h.Addr = address
	}
	return s
}

// installHandler builds the protocol/router around s.backend and
// assigns the resulting http.Server to s.h. Extracted from
// [NewServer] so test harnesses can wire a Server around a
// pre-constructed backend.
func (s *Server) installHandler() {
	token := os.Getenv("ATLAS_SERVER_TOKEN")
	s.tokenConfigured = token != ""
	var p http.Protocols
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	c := &controllerV1{backend: s.backend, server: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", c.handleGetHealth)
	mux.HandleFunc("GET /v1/version", c.handleGetVersion)
	mux.HandleFunc("GET /v1/config", c.handleGetConfig)
	mux.HandleFunc("POST /v1/control", c.handlePostControl)
	mux.HandleFunc("DELETE /v1/clients/{client_id}", c.handleDeleteClient)
	mux.HandleFunc("GET /v1/workspaces", c.handleGetWorkspaces)
	mux.HandleFunc("POST /v1/workspaces", c.handlePostWorkspaces)
	mux.HandleFunc("DELETE /v1/workspaces/{id}", c.handleDeleteWorkspaces)
	mux.HandleFunc("POST /v1/workspaces/{id}/current-session", c.handlePostWorkspaceCurrentSession)
	mux.HandleFunc("GET /v1/workspaces/{id}", c.handleGetWorkspace)
	mux.HandleFunc("GET /v1/workspaces/{id}/config", c.handleGetWorkspaceConfig)
	mux.HandleFunc("GET /v1/workspaces/{id}/specs", c.handleGetWorkspaceSpecs)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs", c.handlePostWorkspaceSpec)
	mux.HandleFunc("GET /v1/workspaces/{id}/specs/{sid}", c.handleGetWorkspaceSpec)
	mux.HandleFunc("PUT /v1/workspaces/{id}/specs/{sid}", c.handlePutWorkspaceSpec)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs/{sid}/review", c.handlePostWorkspaceSpecReview)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs/{sid}/approve", c.handlePostWorkspaceSpecApprove)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs/{sid}/implement", c.handlePostWorkspaceSpecImplement)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs/{sid}/verify", c.handlePostWorkspaceSpecVerify)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs/{sid}/revise", c.handlePostWorkspaceSpecRevise)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs/{sid}/supersede", c.handlePostWorkspaceSpecSupersede)
	mux.HandleFunc("POST /v1/workspaces/{id}/specs/{sid}/deprecate", c.handlePostWorkspaceSpecDeprecate)
	mux.HandleFunc("GET /v1/workspaces/{id}/specs/{sid}/drift", c.handleGetWorkspaceSpecDrift)
	mux.HandleFunc("GET /v1/workspaces/{id}/specs/{sid}/trace", c.handleGetWorkspaceSpecTrace)
	mux.HandleFunc("GET /v1/workspaces/{id}/specs/{sid}/history", c.handleGetWorkspaceSpecHistory)
	mux.HandleFunc("GET /v1/workspaces/{id}/specs/{sid}/seed-plan", c.handleGetWorkspaceSpecSeedPlan)
	mux.HandleFunc("GET /v1/workspaces/{id}/computer-use", c.handleGetWorkspaceComputerUse)
	mux.HandleFunc("POST /v1/workspaces/{id}/computer-use", c.handlePostWorkspaceComputerUse)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/computer-use", c.handleDeleteWorkspaceComputerUse)
	mux.HandleFunc("GET /v1/workspaces/{id}/events", c.handleGetWorkspaceEvents)
	mux.HandleFunc("GET /v1/workspaces/{id}/providers", c.handleGetWorkspaceProviders)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions", c.handleGetWorkspaceSessions)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/search", c.handleGetWorkspaceSessionsSearch)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions", c.handlePostWorkspaceSessions)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/desktop-plan", c.handlePostWorkspaceDesktopPlan)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}", c.handleGetWorkspaceSession)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/workflow", c.handleGetWorkflow)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/workflow", c.handlePostWorkflow)
	mux.HandleFunc("GET /v1/workspaces/{id}/security", c.handleGetSecurityOverview)
	mux.HandleFunc("PUT /v1/workspaces/{id}/security/scope", c.handlePutSecurityScope)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/run", c.handlePostSecurityRun)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/runs/{rid}", c.handleGetSecurityRun)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/runs/{rid}/cancel", c.handleCancelSecurityRun)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/runs/{rid}/report", c.handleGetSecurityReport)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/diff", c.handleGetSecurityDiff)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/graph", c.handleGetSecurityGraph)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/coverage", c.handleGetSecurityCoverage)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/templates", c.handleGetSecurityTemplates)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/plans", c.handleListSecurityPlans)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/plans", c.handlePostSecurityPlan)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/plans/{pid}", c.handleGetSecurityPlan)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/plans/{pid}/run", c.handlePostSecurityPlanRun)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/plans/{pid}/cancel", c.handleCancelSecurityPlan)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/integrations", c.handleGetSecurityIntegrations)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/notifications", c.handleUpsertSecurityNotification)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/security/notifications/{nid}", c.handleDeleteSecurityNotification)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/notifications/{nid}/enable", c.handleToggleSecurityNotification(true))
	mux.HandleFunc("POST /v1/workspaces/{id}/security/notifications/{nid}/disable", c.handleToggleSecurityNotification(false))
	mux.HandleFunc("POST /v1/workspaces/{id}/security/notifications/{nid}/test", c.handleTestSecurityNotification)
	mux.HandleFunc("PUT /v1/workspaces/{id}/security/oob", c.handlePutSecurityOOB)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/reference", c.handleGetSecurityReference)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/reference/{topic}", c.handleGetSecurityReferenceTopic)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/program", c.handleGetSecurityProgram)
	mux.HandleFunc("PUT /v1/workspaces/{id}/security/program", c.handlePutSecurityProgram)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/program/sync", c.handlePostSecurityProgramSync)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/runs/{rid}/findings", c.handleGetSecurityRunFindings)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/triage", c.handleGetSecurityTriage)
	mux.HandleFunc("PUT /v1/workspaces/{id}/security/triage/{key}", c.handlePutSecurityTriage)
	mux.HandleFunc("PUT /v1/workspaces/{id}/security/runs/{rid}/findings/{fid}/triage", c.handlePutSecurityFindingTriage)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/runs/{rid}/findings/{fid}/validate", c.handlePostSecurityValidateFinding)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/runs/{rid}/retest", c.handlePostSecurityRetest)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/scripts", c.handleGetSecurityScripts)
	mux.HandleFunc("PUT /v1/workspaces/{id}/security/scripts/{name}", c.handlePutSecurityScript)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/security/scripts/{name}", c.handleDeleteSecurityScript)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/traffic", c.handleGetSecurityTraffic)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/traffic/{tid}", c.handleGetSecurityTrafficLog)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/security/traffic/{tid}", c.handleDeleteSecurityTrafficLog)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/playbooks", c.handleGetSecurityPlaybooks)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/playbooks/select", c.handlePostSecurityPlaybookSelect)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/playbooks/feedback", c.handlePostSecurityPlaybookFeedback)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/playbooks/save", c.handlePostSecurityPlaybookSave)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/playbooks/evolve", c.handleGetSecurityPlaybooksEvolve)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/playbooks/benchmark", c.handleGetSecurityPlaybookBenchmark)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/playbooks/candidates", c.handleGetSecurityPlaybookCandidates)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/playbooks/candidates/{cid}/promote", c.handlePostSecurityPlaybookCandidatePromote)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/playbooks/candidates/{cid}/reject", c.handlePostSecurityPlaybookCandidateReject)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/playbooks/{pid}/rollback", c.handlePostSecurityPlaybookRollback)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/opplan", c.handleGetSecurityOpplan)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/opplan/build", c.handlePostSecurityOpplanBuild)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/opplan/refresh", c.handlePostSecurityOpplanRefresh)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/opplan/update", c.handlePostSecurityOpplanUpdate)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/chains", c.handleGetSecurityChains)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/audit", c.handleGetSecurityAudit)
	mux.HandleFunc("GET /v1/workspaces/{id}/security/kill-switch", c.handleGetSecurityKillSwitch)
	mux.HandleFunc("POST /v1/workspaces/{id}/security/kill-switch", c.handlePostSecurityKillSwitch)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug", c.handleGetDebugOverview)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/cases", c.handleGetDebugCases)
	mux.HandleFunc("POST /v1/workspaces/{id}/debug/cases", c.handlePostDebugCase)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/cases/{cid}", c.handleGetDebugCase)
	mux.HandleFunc("PUT /v1/workspaces/{id}/debug/cases/{cid}", c.handlePutDebugCase)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/debug/cases/{cid}", c.handleDeleteDebugCase)
	mux.HandleFunc("POST /v1/workspaces/{id}/debug/cases/{cid}/notes", c.handlePostDebugNote)
	mux.HandleFunc("POST /v1/workspaces/{id}/debug/cases/{cid}/evidence", c.handlePostDebugEvidence)
	mux.HandleFunc("POST /v1/workspaces/{id}/debug/cases/{cid}/hypotheses", c.handlePostDebugHypothesis)
	mux.HandleFunc("PUT /v1/workspaces/{id}/debug/cases/{cid}/hypotheses/{hid}", c.handlePutDebugHypothesis)
	mux.HandleFunc("PUT /v1/workspaces/{id}/debug/cases/{cid}/root-cause", c.handlePutDebugRootCause)
	mux.HandleFunc("PUT /v1/workspaces/{id}/debug/cases/{cid}/fix", c.handlePutDebugFix)
	mux.HandleFunc("POST /v1/workspaces/{id}/debug/cases/{cid}/runs", c.handlePostDebugRun)
	mux.HandleFunc("POST /v1/workspaces/{id}/debug/runs", c.handlePostDebugRun)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/cases/{cid}/report", c.handleGetDebugReport)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/cases/{cid}/similar", c.handleGetDebugSimilar)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/runs", c.handleGetDebugRuns)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/runs/{rid}", c.handleGetDebugRun)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/reference", c.handleGetDebugReference)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/reference/{topic}", c.handleGetDebugReferenceTopic)
	mux.HandleFunc("GET /v1/workspaces/{id}/debug/dap", c.handleGetDebugDAP)
	mux.HandleFunc("PUT /v1/workspaces/{id}/sessions/{sid}", c.handlePutWorkspaceSession)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/title", c.handlePostWorkspaceSessionTitle)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/sessions/{sid}", c.handleDeleteWorkspaceSession)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/rewind/preview", c.handlePostWorkspaceSessionRewindPreview)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/rewind/before", c.handlePostWorkspaceSessionRewindBefore)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/rewind", c.handlePostWorkspaceSessionRewind)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/branch", c.handlePostWorkspaceSessionBranch)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/history", c.handleGetWorkspaceSessionHistory)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/messages", c.handleGetWorkspaceSessionMessages)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/context", c.handleGetWorkspaceSessionContext)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/messages/user", c.handleGetWorkspaceSessionUserMessages)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/subagents", c.handleGetWorkspaceSessionSubAgents)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/agenthub", c.handleGetWorkspaceSessionAgentHub)
	mux.HandleFunc("GET /v1/workspaces/{id}/agents", c.handleGetWorkspaceSubagents)
	mux.HandleFunc("POST /v1/workspaces/{id}/agents", c.handlePostWorkspaceSubagent)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/agents/{name}", c.handleDeleteWorkspaceSubagent)
	mux.HandleFunc("GET /v1/workspaces/{id}/sage", c.handleGetWorkspaceSage)
	mux.HandleFunc("POST /v1/workspaces/{id}/sage/personas", c.handlePostWorkspaceSagePersona)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/sage/personas/{name}", c.handleDeleteWorkspaceSagePersona)
	mux.HandleFunc("GET /v1/workspaces/{id}/jobs", c.handleGetWorkspaceJobs)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/jobs/{jid}", c.handleDeleteWorkspaceJob)
	mux.HandleFunc("GET /v1/workspaces/{id}/jobs/{jid}/output", c.handleGetJobOutput)
	mux.HandleFunc("GET /v1/workspaces/{id}/messages/user", c.handleGetWorkspaceAllUserMessages)
	mux.HandleFunc("GET /v1/workspaces/{id}/sessions/{sid}/filetracker/files", c.handleGetWorkspaceSessionFileTrackerFiles)
	mux.HandleFunc("POST /v1/workspaces/{id}/filetracker/read", c.handlePostWorkspaceFileTrackerRead)
	mux.HandleFunc("GET /v1/workspaces/{id}/filetracker/lastread", c.handleGetWorkspaceFileTrackerLastRead)
	mux.HandleFunc("GET /v1/workspaces/{id}/lsps", c.handleGetWorkspaceLSPs)
	mux.HandleFunc("GET /v1/workspaces/{id}/lsps/{lsp}/diagnostics", c.handleGetWorkspaceLSPDiagnostics)
	mux.HandleFunc("POST /v1/workspaces/{id}/lsps/start", c.handlePostWorkspaceLSPStart)
	mux.HandleFunc("POST /v1/workspaces/{id}/lsps/stop", c.handlePostWorkspaceLSPStopAll)
	mux.HandleFunc("GET /v1/workspaces/{id}/permissions/skip", c.handleGetWorkspacePermissionsSkip)
	mux.HandleFunc("POST /v1/workspaces/{id}/permissions/skip", c.handlePostWorkspacePermissionsSkip)
	mux.HandleFunc("POST /v1/workspaces/{id}/permissions/grant", c.handlePostWorkspacePermissionsGrant)
	mux.HandleFunc("GET /v1/workspaces/{id}/permissions/pending", c.handleGetWorkspacePermissionsPending)
	mux.HandleFunc("GET /v1/workspaces/{id}/permissions/mode", c.handleGetWorkspacePermissionsMode)
	mux.HandleFunc("GET /v1/workspaces/{id}/mcp/app", c.handleGetWorkspaceMCPApp)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/app/call", c.handlePostWorkspaceMCPAppCall)
	mux.HandleFunc("POST /v1/workspaces/{id}/permissions/mode", c.handlePostWorkspacePermissionsMode)
	mux.HandleFunc("GET /v1/workspaces/{id}/questions/pending", c.handleGetWorkspaceQuestionsPending)
	mux.HandleFunc("GET /v1/workspaces/{id}/files", c.handleGetWorkspaceFiles)
	mux.HandleFunc("GET /v1/workspaces/{id}/files/content", c.handleGetWorkspaceFileContent)
	mux.HandleFunc("POST /v1/workspaces/{id}/questions/answer", c.handlePostWorkspaceQuestionsAnswer)
	mux.HandleFunc("POST /v1/workspaces/{id}/questions/cancel", c.handlePostWorkspaceQuestionsCancel)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent", c.handleGetWorkspaceAgent)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent", c.handlePostWorkspaceAgent)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/init", c.handlePostWorkspaceAgentInit)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/update", c.handlePostWorkspaceAgentUpdate)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent/sessions/{sid}", c.handleGetWorkspaceAgentSession)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/cancel", c.handlePostWorkspaceAgentSessionCancel)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent/sessions/{sid}/prompts/queued", c.handleGetWorkspaceAgentSessionPromptQueued)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent/sessions/{sid}/prompts/list", c.handleGetWorkspaceAgentSessionPromptList)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/prompts/clear", c.handlePostWorkspaceAgentSessionPromptClear)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/prompts/edit", c.handlePostWorkspaceAgentSessionPromptEdit)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/summarize", c.handlePostWorkspaceAgentSessionSummarize)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent/sessions/{sid}/goal", c.handleGetWorkspaceAgentSessionGoal)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/goal", c.handlePostWorkspaceAgentSessionGoal)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent/swarms", c.handleGetWorkspaceAgentSwarms)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent/sessions/{sid}/swarm", c.handleGetWorkspaceAgentSessionSwarm)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/swarm", c.handlePostWorkspaceAgentSessionSwarm)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/agent/sessions/{sid}/swarm/workers/{wid}", c.handleDeleteWorkspaceAgentSessionSwarmWorker)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/swarm/messages", c.handlePostWorkspaceAgentSessionSwarmMessage)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/btw", c.handlePostWorkspaceAgentSessionBtw)
	mux.HandleFunc("POST /v1/workspaces/{id}/sessions/{sid}/reviews", c.handlePostWorkspaceSessionReview)
	mux.HandleFunc("GET /v1/workspaces/{id}/reviews/{rid}", c.handleGetWorkspaceReview)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/reviews/{rid}", c.handleDeleteWorkspaceReview)
	mux.HandleFunc("POST /v1/workspaces/{id}/agent/sessions/{sid}/shell", c.handlePostWorkspaceAgentSessionShell)
	mux.HandleFunc("GET /v1/workspaces/{id}/agent/default-small-model", c.handleGetWorkspaceAgentDefaultSmallModel)
	mux.HandleFunc("GET /v1/workspaces/{id}/connections", c.handleGetWorkspaceConnections)
	mux.HandleFunc("POST /v1/workspaces/{id}/connections/{connection}", c.handlePostWorkspaceConnection)
	mux.HandleFunc("POST /v1/workspaces/{id}/connections/{connection}/test", c.handlePostWorkspaceConnectionTest)
	mux.HandleFunc("POST /v1/workspaces/{id}/connections/{connection}/oauth", c.handlePostWorkspaceConnectionOAuth)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/set", c.handlePostWorkspaceConfigSet)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/remove", c.handlePostWorkspaceConfigRemove)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/model", c.handlePostWorkspaceConfigModel)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/compact", c.handlePostWorkspaceConfigCompact)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/provider-key", c.handlePostWorkspaceConfigProviderKey)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/provider-account", c.handlePostWorkspaceConfigProviderAccount)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/import-copilot", c.handlePostWorkspaceConfigImportCopilot)
	mux.HandleFunc("POST /v1/workspaces/{id}/config/refresh-oauth", c.handlePostWorkspaceConfigRefreshOAuth)
	mux.HandleFunc("GET /v1/workspaces/{id}/project/needs-init", c.handleGetWorkspaceProjectNeedsInit)
	mux.HandleFunc("POST /v1/workspaces/{id}/project/init", c.handlePostWorkspaceProjectInit)
	mux.HandleFunc("GET /v1/workspaces/{id}/project/init-prompt", c.handleGetWorkspaceProjectInitPrompt)
	mux.HandleFunc("GET /v1/workspaces/{id}/skills", c.handleGetWorkspaceSkills)
	mux.HandleFunc("POST /v1/workspaces/{id}/skills/read", c.handlePostWorkspaceSkillRead)
	mux.HandleFunc("GET /v1/workspaces/{id}/import/sources", c.handleGetWorkspaceImportSources)
	mux.HandleFunc("GET /v1/workspaces/{id}/import/conversations", c.handleGetWorkspaceImportConversations)
	mux.HandleFunc("POST /v1/workspaces/{id}/import", c.handlePostWorkspaceImport)
	mux.HandleFunc("POST /v1/workspaces/{id}/import/upload", c.handlePostWorkspaceImportUpload)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/refresh-tools", c.handlePostWorkspaceMCPRefreshTools)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/read-resource", c.handlePostWorkspaceMCPReadResource)
	mux.HandleFunc("GET /v1/workspaces/{id}/mcp/prompts", c.handleGetWorkspaceMCPPrompts)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/get-prompt", c.handlePostWorkspaceMCPGetPrompt)
	mux.HandleFunc("GET /v1/workspaces/{id}/mcp/states", c.handleGetWorkspaceMCPStates)
	mux.HandleFunc("GET /v1/workspaces/{id}/mcp/pending-auth", c.handleGetWorkspaceMCPPendingAuth)
	mux.HandleFunc("GET /v1/workspaces/{id}/mcp/auth-url", c.handleGetWorkspaceMCPAuthURL)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/auth", c.handlePostWorkspaceMCPAuth)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/refresh-prompts", c.handlePostWorkspaceMCPRefreshPrompts)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/refresh-resources", c.handlePostWorkspaceMCPRefreshResources)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/docker/enable", c.handlePostWorkspaceMCPEnableDocker)
	mux.HandleFunc("POST /v1/workspaces/{id}/mcp/docker/disable", c.handlePostWorkspaceMCPDisableDocker)
	mux.HandleFunc("GET /v1/workspaces/{id}/remote", c.handleGetWorkspaceRemote)
	mux.HandleFunc("POST /v1/workspaces/{id}/remote/start", c.handlePostWorkspaceRemoteStart)
	mux.HandleFunc("POST /v1/workspaces/{id}/remote/stop", c.handlePostWorkspaceRemoteStop)
	mux.HandleFunc("POST /v1/workspaces/{id}/remote/pair", c.handlePostWorkspaceRemotePair)
	mux.HandleFunc("POST /v1/workspaces/{id}/remote/pending/{pid}", c.handlePostWorkspaceRemotePending)
	mux.HandleFunc("POST /v1/workspaces/{id}/remote/devices/{did}/previews", c.handlePostWorkspaceRemoteDevicePreviews)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/remote/devices/{did}", c.handleDeleteWorkspaceRemoteDevice)
	mux.HandleFunc("DELETE /v1/workspaces/{id}/remote/devices", c.handleDeleteWorkspaceRemoteDevices)
	mux.Handle("/v1/docs/", httpswagger.WrapHandler)
	s.h = &http.Server{
		Protocols: &p,
		Handler:   s.recoverHandler(s.loggingHandler(tokenAuth(mux, token))),
	}
}

// Handler returns the server's HTTP handler. Exposed so test harnesses
// can wrap it in an httptest.Server without going through the
// production listener setup.
func (s *Server) Handler() http.Handler {
	return s.h.Handler
}

// Serve accepts incoming connections on the listener.
func (s *Server) Serve(ln net.Listener) error {
	if strings.HasPrefix(ln.Addr().Network(), "tcp") && !s.tokenConfigured {
		token, err := listenerToken(ln.Addr().Network(), ln.Addr().String())
		if err != nil {
			_ = ln.Close()
			return fmt.Errorf("create local TCP server credential: %w", err)
		}
		if token == "" {
			_ = ln.Close()
			return fmt.Errorf("remote TCP server requires ATLAS_SERVER_TOKEN")
		}
		s.h.Handler = tokenAuth(s.h.Handler, token)
		s.tokenConfigured = true
	}
	return s.h.Serve(ln)
}

// ListenAndServe starts the server and begins accepting connections.
func (s *Server) ListenAndServe() error {
	if s.ln != nil {
		return fmt.Errorf("server already started")
	}
	ln, removedStale, err := listen(s.network, s.Addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", s.Addr, err)
	}
	if removedStale && s.logger != nil {
		s.logger.Warn("Removed stale socket before binding", "address", s.Addr)
	}
	return s.Serve(ln)
}

func (s *Server) closeListener() {
	if s.ln != nil {
		s.ln.Close()
		s.ln = nil
	}
}

// Close force closes all listeners and connections.
func (s *Server) Close() error {
	defer func() {
		s.remote.closeAll()
		s.closeListener()
	}()
	return s.h.Close()
}

// Shutdown gracefully shuts down the server without interrupting active
// connections.
func (s *Server) Shutdown(ctx context.Context) error {
	defer func() {
		s.remote.closeAll()
		s.closeListener()
	}()
	return s.h.Shutdown(ctx)
}

func (s *Server) logDebug(r *http.Request, msg string, args ...any) {
	if s.logger != nil {
		s.logger.With(
			slog.String("method", r.Method),
			slog.String("url", r.URL.String()),
			slog.String("remote_addr", r.RemoteAddr),
		).Debug(msg, args...)
	}
}

func (s *Server) logError(r *http.Request, msg string, args ...any) {
	if s.logger != nil {
		s.logger.With(
			slog.String("method", r.Method),
			slog.String("url", r.URL.String()),
			slog.String("remote_addr", r.RemoteAddr),
		).Error(msg, args...)
	}
}
