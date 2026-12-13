package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent"
	mcptools "github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools/mcp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/app"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/commands"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/history"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lsp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/question"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session/rewind"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/shell"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
)

// AppWorkspace implements the Workspace interface by delegating
// directly to an in-process [app.App] instance. This is the default
// mode when the client/server architecture is not enabled.
type AppWorkspace struct {
	app   *app.App
	store *config.ConfigStore
}

// NewAppWorkspace creates a new AppWorkspace wrapping the given app
// and config store.
func NewAppWorkspace(a *app.App, store *config.ConfigStore) *AppWorkspace {
	return &AppWorkspace{
		app:   a,
		store: store,
	}
}

// -- Sessions --

func (w *AppWorkspace) CreateSession(ctx context.Context, title string) (session.Session, error) {
	return w.app.Sessions.Create(ctx, title)
}

func (w *AppWorkspace) GetSession(ctx context.Context, sessionID string) (session.Session, error) {
	return w.app.Sessions.Get(ctx, sessionID)
}

// ListSessions lists the chats of the project. Side chats belong to the
// desktop app's side panel and are left out.
func (w *AppWorkspace) ListSessions(ctx context.Context) ([]session.Session, error) {
	all, err := w.app.Sessions.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]session.Session, 0, len(all))
	for _, s := range all {
		if !session.IsSideChat(s) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (w *AppWorkspace) SearchSessions(ctx context.Context, query string) ([]session.Session, error) {
	ids, err := w.app.Messages.SearchSessionIDs(ctx, query)
	if err != nil {
		return nil, err
	}
	return sessionsForIDs(ctx, ids, w.app.Sessions.Get), nil
}

// sessionsForIDs loads the sessions a search matched, in order. A session may
// have been deleted after its message matched; it is skipped rather than
// failing the whole search. Side chats belong to the desktop app's side panel
// and are left out, as ListSessions leaves them out.
func sessionsForIDs(ctx context.Context, ids []string, get func(context.Context, string) (session.Session, error)) []session.Session {
	sessions := make([]session.Session, 0, len(ids))
	for _, id := range ids {
		s, err := get(ctx, id)
		if err != nil || session.IsSideChat(s) {
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions
}

func (w *AppWorkspace) SaveSession(ctx context.Context, sess session.Session) (session.Session, error) {
	return w.app.Sessions.Save(ctx, sess)
}

func (w *AppWorkspace) DeleteSession(ctx context.Context, sessionID string) error {
	return w.app.Sessions.Delete(ctx, sessionID)
}

func (w *AppWorkspace) RewindPreview(ctx context.Context, sourceSessionID, upToMessageID string) (int, int, error) {
	svc := rewind.NewService(w.app.Sessions, w.app.Messages, w.app.History)
	return svc.Preview(ctx, sourceSessionID, upToMessageID)
}

func (w *AppWorkspace) RewindTo(ctx context.Context, sourceSessionID, upToMessageID string) (rewind.Result, error) {
	svc := rewind.NewService(w.app.Sessions, w.app.Messages, w.app.History)
	return svc.ForkAt(ctx, sourceSessionID, upToMessageID)
}

func (w *AppWorkspace) CreateAgentToolSessionID(messageID, toolCallID string) string {
	return w.app.Sessions.CreateAgentToolSessionID(messageID, toolCallID)
}

func (w *AppWorkspace) ParseAgentToolSessionID(sessionID string) (string, string, bool) {
	return w.app.Sessions.ParseAgentToolSessionID(sessionID)
}

// SetCurrentSession reports the active session to herdr so the pane
// can persist a resumable reference. Multi-client presence tracking
// is irrelevant in single-client local mode, but herdr still needs
// to know which session is live to support agent resume.
func (w *AppWorkspace) SetCurrentSession(ctx context.Context, sessionID string) error {
	w.app.ReportCurrentSession(sessionID)
	return nil
}

// -- Messages --

func (w *AppWorkspace) ListMessages(ctx context.Context, sessionID string) ([]message.Message, error) {
	// Drain any debounced updates so the caller observes the latest
	// in-memory state. message.Service buffers streaming deltas and a
	// cold List would otherwise miss them at session-switch time.
	if err := w.app.Messages.FlushAll(ctx); err != nil {
		return nil, err
	}
	return w.app.Messages.List(ctx, sessionID)
}

func (w *AppWorkspace) ListUserMessages(ctx context.Context, sessionID string) ([]message.Message, error) {
	return w.app.Messages.ListUserMessages(ctx, sessionID)
}

func (w *AppWorkspace) ListAllUserMessages(ctx context.Context) ([]message.Message, error) {
	return w.app.Messages.ListAllUserMessages(ctx)
}

// -- Agent --

func (w *AppWorkspace) AgentRun(ctx context.Context, sessionID, prompt string, attachments ...message.Attachment) error {
	if w.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	_, err := w.app.AgentCoordinator.Run(ctx, sessionID, prompt, attachments...)
	return err
}

func (w *AppWorkspace) AgentRunShellCommand(ctx context.Context, sessionID, command string, termWidth int, onProgress func(string), isFirstMessage bool) (proto.ShellCommandResponse, error) {
	var persist shell.PersistFunc
	if sessionID != "" {
		persist = func(cmd, output string, exitCode int) error {
			return shell.PersistOutput(ctx, w.app.Messages, sessionID, cmd, output, exitCode)
		}
	}

	opts := shell.RunOptions{
		Command:   command,
		Cwd:       w.store.WorkingDir(),
		TermWidth: termWidth,
	}

	var result shell.CaptureResult
	var err error

	if onProgress != nil {
		result, err = shell.RunAndCaptureStream(ctx, opts, onProgress)
	} else {
		result, err = shell.RunAndPersist(ctx, opts, persist)
	}

	if err != nil && onProgress == nil {
		return proto.ShellCommandResponse{}, err
	}

	// Persist if we used the streaming path (persist wasn't called by RunAndPersist).
	if onProgress != nil && persist != nil {
		if persistErr := persist(command, result.Output, result.ExitCode); persistErr != nil {
			slog.Error("Failed to persist shell command output", "error", persistErr, "command", command)
		}
	}

	// Generate a title from the shell command if it was the first message.
	if isFirstMessage && w.app.AgentCoordinator != nil {
		titleCtx := context.WithoutCancel(ctx)
		w.app.AgentCoordinator.GenerateTitle(titleCtx, sessionID, "$ "+command)
	}

	return proto.ShellCommandResponse{
		Output:   result.Output,
		ExitCode: result.ExitCode,
	}, nil
}

func (w *AppWorkspace) AgentCancel(sessionID string) {
	if w.app.AgentCoordinator != nil {
		w.app.AgentCoordinator.Cancel(sessionID)
	}
}

func (w *AppWorkspace) AgentIsBusy() bool {
	if w.app.AgentCoordinator == nil {
		return false
	}
	return w.app.AgentCoordinator.IsBusy()
}

func (w *AppWorkspace) AgentIsSessionBusy(sessionID string) bool {
	if w.app.AgentCoordinator == nil {
		return false
	}
	return w.app.AgentCoordinator.IsSessionBusy(sessionID)
}

func (w *AppWorkspace) AgentModel() AgentModel {
	if w.app.AgentCoordinator == nil {
		return AgentModel{}
	}
	m := w.app.AgentCoordinator.Model()
	return AgentModel{
		CatwalkCfg: m.CatwalkCfg,
		ModelCfg:   m.ModelCfg,
	}
}

func (w *AppWorkspace) AgentIsReady() bool {
	return w.app.AgentCoordinator != nil
}

func (w *AppWorkspace) AgentReadyErr() error {
	if w.app.AgentCoordinator == nil {
		return ErrAgentNotInitialized
	}
	return nil
}

func (w *AppWorkspace) AgentQueuedPrompts(sessionID string) int {
	if w.app.AgentCoordinator == nil {
		return 0
	}
	return w.app.AgentCoordinator.QueuedPrompts(sessionID)
}

func (w *AppWorkspace) AgentQueuedPromptsList(sessionID string) []string {
	if w.app.AgentCoordinator == nil {
		return nil
	}
	return w.app.AgentCoordinator.QueuedPromptsList(sessionID)
}

func (w *AppWorkspace) AgentClearQueue(sessionID string) {
	if w.app.AgentCoordinator != nil {
		w.app.AgentCoordinator.ClearQueue(sessionID)
	}
}

func (w *AppWorkspace) AgentDequeueLast(sessionID string) (string, bool) {
	if w.app.AgentCoordinator == nil {
		return "", false
	}
	return w.app.AgentCoordinator.DequeueLast(sessionID)
}

func (w *AppWorkspace) AgentRemoveQueued(sessionID string, index int) bool {
	if w.app.AgentCoordinator == nil {
		return false
	}
	return w.app.AgentCoordinator.RemoveQueued(sessionID, index)
}

func (w *AppWorkspace) AgentReorderQueue(sessionID string, from, to int) bool {
	if w.app.AgentCoordinator == nil {
		return false
	}
	return w.app.AgentCoordinator.ReorderQueue(sessionID, from, to)
}

func (w *AppWorkspace) AgentSetGoal(ctx context.Context, sessionID, goal string) error {
	if w.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	if goal == "" {
		return w.app.AgentCoordinator.ClearGoal(ctx, sessionID)
	}
	return w.app.AgentCoordinator.StartGoal(ctx, sessionID, goal)
}

func (w *AppWorkspace) AgentActiveSwarms(_ context.Context) ([]proto.ActiveSwarm, error) {
	if w.app.AgentCoordinator == nil {
		return []proto.ActiveSwarm{}, nil
	}
	ctrl, ok := w.app.AgentCoordinator.(agent.SwarmController)
	if !ok {
		return []proto.ActiveSwarm{}, nil
	}
	return ctrl.ActiveSwarms(), nil
}

func (w *AppWorkspace) AgentSwarm(_ context.Context, sessionID string) (proto.SwarmStatus, error) {
	if w.app.AgentCoordinator == nil {
		return proto.EmptySwarmStatus(), nil
	}
	return w.app.AgentCoordinator.SwarmStatus(sessionID), nil
}

func (w *AppWorkspace) ActiveMode(sessionID string) string {
	if w.app.AgentCoordinator == nil {
		return ""
	}
	return w.app.AgentCoordinator.ActiveMode(sessionID)
}

func (w *AppWorkspace) AgentSetSwarm(ctx context.Context, sessionID, task string) error {
	if w.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	if strings.TrimSpace(task) == "" {
		return w.app.AgentCoordinator.StopSwarm(ctx, sessionID)
	}
	return w.app.AgentCoordinator.StartSwarm(ctx, sessionID, task)
}

func (w *AppWorkspace) AgentStopSwarmWorker(ctx context.Context, sessionID, workerID string) error {
	if w.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	ctrl, ok := w.app.AgentCoordinator.(agent.SwarmController)
	if !ok {
		return errors.New("agent coordinator does not support per-worker swarm control")
	}
	return ctrl.StopSwarmWorker(ctx, sessionID, workerID)
}

func (w *AppWorkspace) AgentSendSwarmMessage(ctx context.Context, sessionID, text string) error {
	if w.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	ctrl, ok := w.app.AgentCoordinator.(agent.SwarmController)
	if !ok {
		return errors.New("agent coordinator does not support swarm messaging")
	}
	return ctrl.SendSwarmMessage(ctx, sessionID, text)
}

func (w *AppWorkspace) AgentAskSideQuestion(ctx context.Context, sessionID, question string) (string, string, error) {
	if w.app.AgentCoordinator == nil {
		return "", "", errors.New("agent coordinator not initialized")
	}
	answer, err := w.app.AgentCoordinator.AskSideQuestion(ctx, sessionID, question)
	if err != nil {
		return "", "", err
	}
	return answer.Text, answer.Model, nil
}

func (w *AppWorkspace) AgentHandoff(ctx context.Context, sessionID string) (session.Session, error) {
	if w.app.AgentCoordinator == nil {
		return session.Session{}, errors.New("agent coordinator not initialized")
	}
	coordinator, ok := w.app.AgentCoordinator.(interface {
		Handoff(context.Context, string) (session.Session, error)
	})
	if !ok {
		return session.Session{}, errors.New("session handoff is not supported by this coordinator")
	}
	return coordinator.Handoff(ctx, sessionID)
}

func (w *AppWorkspace) AgentSummarize(ctx context.Context, sessionID string) error {
	if w.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	return w.app.AgentCoordinator.Summarize(ctx, sessionID)
}

func (w *AppWorkspace) UpdateAgentModel(ctx context.Context) error {
	return w.app.UpdateAgentModel(ctx)
}

func (w *AppWorkspace) InitCoderAgent(ctx context.Context) error {
	return w.app.InitCoderAgent(ctx)
}

func (w *AppWorkspace) InitCoderAgentNonInteractive(ctx context.Context) error {
	return w.app.InitCoderAgentNonInteractive(ctx)
}

func (w *AppWorkspace) GetDefaultSmallModel(providerID string) config.SelectedModel {
	return w.app.GetDefaultSmallModel(providerID)
}

// -- Permissions --

func (w *AppWorkspace) PermissionGrant(perm permission.PermissionRequest) bool {
	return w.app.Permissions.Grant(perm)
}

func (w *AppWorkspace) PermissionGrantPersistent(perm permission.PermissionRequest) bool {
	return w.app.Permissions.GrantPersistent(perm)
}

func (w *AppWorkspace) PermissionDeny(perm permission.PermissionRequest) bool {
	return w.app.Permissions.Deny(perm)
}

// PermissionDenyWithFeedback denies a request and records the user's comment
// so the denied tool returns it to the model.
func (w *AppWorkspace) PermissionDenyWithFeedback(perm permission.PermissionRequest, feedback string) bool {
	permission.SetDenyFeedback(perm.ToolCallID, feedback)
	return w.app.Permissions.Deny(perm)
}

func (w *AppWorkspace) PermissionSkipRequests() bool {
	return w.app.Permissions.SkipRequests()
}

func (w *AppWorkspace) PermissionSetSkipRequests(skip bool) {
	w.app.Permissions.SetSkipRequests(skip)
}

func (w *AppWorkspace) PermissionMode() permission.PermissionMode {
	return w.app.Permissions.Mode()
}

func (w *AppWorkspace) PermissionSetMode(mode permission.PermissionMode) {
	w.app.Permissions.SetMode(mode)
}

// SetComputerUse persists the computer-use master switch to the global
// config (tools.computer.enabled) and reloads in-memory state, so the
// next run registers or drops the tool accordingly. Calls already
// running keep going; the tool itself re-checks the live flag on every
// call, so flipping the switch off stops new actions immediately.
func (w *AppWorkspace) SetComputerUse(enabled bool) error {
	if err := w.store.SetConfigField(config.ScopeGlobal, "tools.computer.enabled", enabled); err != nil {
		return fmt.Errorf("failed to save computer-use setting: %w", err)
	}
	return nil
}

// -- Questions --

func (w *AppWorkspace) QuestionAnswer(responses []question.Answer) bool {
	return w.app.Questions.Answer(responses)
}

func (w *AppWorkspace) QuestionCancel() bool {
	return w.app.Questions.Cancel()
}

// -- FileTracker --

func (w *AppWorkspace) FileTrackerRecordRead(ctx context.Context, sessionID, path string) {
	w.app.FileTracker.RecordRead(ctx, sessionID, path)
}

func (w *AppWorkspace) FileTrackerLastReadTime(ctx context.Context, sessionID, path string) time.Time {
	return w.app.FileTracker.LastReadTime(ctx, sessionID, path)
}

func (w *AppWorkspace) FileTrackerListReadFiles(ctx context.Context, sessionID string) ([]string, error) {
	return w.app.FileTracker.ListReadFiles(ctx, sessionID)
}

// -- History --

func (w *AppWorkspace) ListSessionHistory(ctx context.Context, sessionID string) ([]history.File, error) {
	return w.app.History.ListBySession(ctx, sessionID)
}

// -- LSP --

func (w *AppWorkspace) LSPStart(ctx context.Context, path string) {
	w.app.LSPManager.Start(ctx, path)
}

func (w *AppWorkspace) LSPStopAll(ctx context.Context) {
	w.app.LSPManager.StopAll(ctx)
}

func (w *AppWorkspace) BackgroundJobsList() []shell.BackgroundShellInfo {
	return shell.GetBackgroundShellManager().ListInfo()
}

func (w *AppWorkspace) BackgroundJobKill(id string) error {
	return shell.GetBackgroundShellManager().Kill(id)
}

func (w *AppWorkspace) BackgroundJobOutput(ctx context.Context, id string) (shell.BackgroundOutput, error) {
	if err := ctx.Err(); err != nil {
		return shell.BackgroundOutput{}, err
	}
	return shell.GetBackgroundShellManager().OutputForRoot(w.store.WorkingDir(), id)
}

func (w *AppWorkspace) SubAgentRunsList(ctx context.Context, sessionID string) []SubAgentRunInfo {
	children, err := w.app.Sessions.ListByParent(ctx, sessionID)
	if err != nil {
		slog.Error("Failed to list child sessions for sub-agent runs", "error", err)
		return nil
	}

	var runs []SubAgentRunInfo
	for _, child := range children {
		if !w.app.Sessions.IsAgentToolSession(child.ID) {
			continue
		}
		if !w.AgentIsSessionBusy(child.ID) {
			continue
		}
		runs = append(runs, SubAgentRunInfo{
			SessionID: child.ID,
			Title:     child.Title,
			StartedAt: time.UnixMilli(child.CreatedAt),
		})
	}
	return runs
}

func (w *AppWorkspace) AgentHubEntries(ctx context.Context, sessionID string) []AgentHubEntry {
	children, err := w.app.Sessions.ListByParent(ctx, sessionID)
	if err != nil {
		slog.Error("Failed to list child sessions for agent hub", "error", err)
		return nil
	}

	var entries []AgentHubEntry
	for _, child := range children {
		if !w.app.Sessions.IsAgentToolSession(child.ID) {
			continue
		}
		entries = append(entries, AgentHubEntry{
			SessionID:    child.ID,
			Title:        child.Title,
			StartedAt:    time.UnixMilli(child.CreatedAt),
			Cost:         child.Cost,
			MessageCount: child.MessageCount,
			Busy:         w.AgentIsSessionBusy(child.ID),
		})
	}
	return entries
}

// subagentsPaths returns the configured subagent search directories, or
// nil if none are configured yet.
func (w *AppWorkspace) subagentsPaths() []string {
	opts := w.Config().Options
	if opts == nil {
		return nil
	}
	return opts.SubagentsPaths
}

func (w *AppWorkspace) ListSubagents(context.Context) ([]subagents.Subagent, error) {
	discovered := subagents.Discover(w.subagentsPaths())
	out := make([]subagents.Subagent, len(discovered))
	for i, s := range discovered {
		out[i] = *s
	}
	return out, nil
}

func (w *AppWorkspace) SaveSubagent(_ context.Context, sub subagents.Subagent, userScope bool) (string, error) {
	return subagents.SaveNamed(w.subagentsPaths(), w.WorkingDir(), sub, userScope)
}

func (w *AppWorkspace) DeleteSubagent(_ context.Context, name string) error {
	return subagents.DeleteNamed(w.subagentsPaths(), name)
}

func (w *AppWorkspace) LSPGetStates() map[string]LSPClientInfo {
	states := app.GetLSPStates()
	result := make(map[string]LSPClientInfo, len(states))
	for k, v := range states {
		result[k] = LSPClientInfo{
			Name:            v.Name,
			State:           v.State,
			Error:           v.Error,
			DiagnosticCount: v.DiagnosticCount,
			ConnectedAt:     v.ConnectedAt,
		}
	}
	return result
}

func (w *AppWorkspace) LSPGetDiagnosticCounts(name string) lsp.DiagnosticCounts {
	state, ok := app.GetLSPState(name)
	if !ok || state.Client == nil {
		return lsp.DiagnosticCounts{}
	}
	return state.Client.GetDiagnosticCounts()
}

// -- Config (read-only) --

func (w *AppWorkspace) Config() *config.Config {
	return w.store.Config()
}

func (w *AppWorkspace) WorkingDir() string {
	return w.store.WorkingDir()
}

func (w *AppWorkspace) Resolver() config.VariableResolver {
	return w.store.Resolver()
}

// -- Config mutations --

func (w *AppWorkspace) UpdatePreferredModel(scope config.Scope, modelType config.SelectedModelType, model config.SelectedModel) error {
	return w.store.UpdatePreferredModel(scope, modelType, model)
}

func (w *AppWorkspace) SetCompactMode(scope config.Scope, enabled bool) error {
	return w.store.SetCompactMode(scope, enabled)
}

func (w *AppWorkspace) SetProviderAPIKey(scope config.Scope, providerID string, apiKey any) error {
	if err := w.store.SetProviderAPIKey(scope, providerID, apiKey); err != nil {
		return err
	}
	w.store.SignalAuthComplete(providerID)
	return nil
}

func (w *AppWorkspace) SetConfigField(scope config.Scope, key string, value any) error {
	return w.store.SetConfigField(scope, key, value)
}

func (w *AppWorkspace) RemoveConfigField(scope config.Scope, key string) error {
	return w.store.RemoveConfigField(scope, key)
}

func (w *AppWorkspace) ImportCopilot() (*oauth.Token, bool) {
	return w.store.ImportCopilot()
}

func (w *AppWorkspace) RefreshOAuthToken(ctx context.Context, scope config.Scope, providerID string) error {
	return w.store.RefreshOAuthToken(ctx, scope, providerID)
}

// -- Project lifecycle --

func (w *AppWorkspace) ProjectNeedsInitialization() (bool, error) {
	return config.ProjectNeedsInitialization(w.store)
}

func (w *AppWorkspace) MarkProjectInitialized() error {
	return config.MarkProjectInitialized(w.store)
}

func (w *AppWorkspace) InitializePrompt() (string, error) {
	return agent.InitializePrompt(w.store)
}

func (w *AppWorkspace) ListSkills(_ context.Context) ([]skills.CatalogEntry, error) {
	mgr := w.app.Skills
	return skills.Catalog(mgr.ActiveSkills(), mgr.ResolvedPaths(), mgr.WorkingDir()), nil
}

func (w *AppWorkspace) ReadSkill(_ context.Context, skillID string) ([]byte, skills.SkillReadResult, error) {
	mgr := w.app.Skills
	return skills.ReadContent(mgr.ActiveSkills(), mgr.ResolvedPaths(), mgr.WorkingDir(), skillID)
}

// -- MCP operations --

func (w *AppWorkspace) MCPGetStates() map[string]mcptools.ClientInfo {
	return mcptools.GetStates()
}

func (w *AppWorkspace) MCPRefreshPrompts(ctx context.Context, name string) {
	mcptools.RefreshPrompts(ctx, name)
}

func (w *AppWorkspace) MCPRefreshResources(ctx context.Context, name string) {
	mcptools.RefreshResources(ctx, name)
}

func (w *AppWorkspace) RefreshMCPTools(ctx context.Context, name string) {
	mcptools.RefreshTools(ctx, w.store, name)
}

func (w *AppWorkspace) ReadMCPResource(ctx context.Context, name, uri string) ([]MCPResourceContents, error) {
	contents, err := mcptools.ReadResource(ctx, w.store, name, uri)
	if err != nil {
		return nil, err
	}
	result := make([]MCPResourceContents, len(contents))
	for i, c := range contents {
		result[i] = MCPResourceContents{
			URI:      c.URI,
			MIMEType: c.MIMEType,
			Text:     c.Text,
			Blob:     c.Blob,
		}
	}
	return result, nil
}

func (w *AppWorkspace) ListMCPPrompts(context.Context) ([]commands.MCPPrompt, error) {
	return commands.LoadMCPPrompts()
}

func (w *AppWorkspace) GetMCPPrompt(clientID, promptID string, args map[string]string) (string, error) {
	return commands.GetMCPPrompt(w.store, clientID, promptID, args)
}

func (w *AppWorkspace) EnableDockerMCP(ctx context.Context) error {
	mcpConfig, err := w.store.PrepareDockerMCPConfig()
	if err != nil {
		return err
	}

	if err := mcptools.InitializeSingle(ctx, config.DockerMCPName, w.store); err != nil {
		disableErr := mcptools.DisableSingle(w.store, config.DockerMCPName)
		w.store.RemoveDockerMCPInMemory()
		return fmt.Errorf("failed to start docker MCP: %w", errors.Join(err, disableErr))
	}

	if err := w.store.PersistDockerMCPConfig(mcpConfig); err != nil {
		disableErr := mcptools.DisableSingle(w.store, config.DockerMCPName)
		w.store.RemoveDockerMCPInMemory()
		return fmt.Errorf("docker MCP started but failed to persist configuration: %w", errors.Join(err, disableErr))
	}

	return nil
}

func (w *AppWorkspace) DisableDockerMCP() error {
	if err := mcptools.DisableSingle(w.store, config.DockerMCPName); err != nil {
		return fmt.Errorf("failed to disable docker MCP: %w", err)
	}
	return w.store.DisableDockerMCP()
}

func (w *AppWorkspace) MCPAuthenticate(ctx context.Context, name string) error {
	return mcptools.AuthenticateMCP(ctx, w.store, name)
}

func (w *AppWorkspace) MCPPendingAuth() []mcptools.PendingAuthServer {
	return mcptools.PendingAuthMCPs(w.store)
}

func (w *AppWorkspace) MCPAuthURL(name string) string {
	return mcptools.MCPAuthURL(name)
}

// -- Lifecycle --

func (w *AppWorkspace) Subscribe(program *tea.Program) {
	w.app.Subscribe(program)
}

func (w *AppWorkspace) Shutdown() {
	w.app.Shutdown()
}

// App returns the underlying app.App instance.
func (w *AppWorkspace) App() *app.App {
	return w.app
}

// Store returns the underlying config store.
func (w *AppWorkspace) Store() *config.ConfigStore {
	return w.store
}

// Compile-time check that AppWorkspace implements Workspace.
var _ Workspace = (*AppWorkspace)(nil)

// -- Secret prompts --

func (w *AppWorkspace) SecretPromptSubmit(id, secret string) bool {
	return w.app.Secrets.Submit(id, secret)
}

func (w *AppWorkspace) SecretPromptCancel(id string) bool {
	return w.app.Secrets.Cancel(id)
}
