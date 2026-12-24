package model

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/appenv"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	agenttools "github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools/mcp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/app"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/clipboard"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/commands"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-editor"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	uv "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet/layout"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ultraviolet/screen"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/help"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/key"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/spinner"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/textarea"
	xstrings "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-xstrings"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/event"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/history"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/home"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lsp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/question"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secretprompt"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/shell"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/stringext"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/anim"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/attachments"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/chat"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/completions"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/dialog"
	fimage "github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/image"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/logo"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/notification"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/util"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workflows"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workspace"
)

// Compact mode breakpoints.
const (
	compactModeWidthBreakpoint  = 120
	compactModeHeightBreakpoint = 30
)

// If pasted text has more than 10 newlines, treat it as a file attachment.
const pasteLinesThreshold = 10

// If pasted text has more than 1000 columns, treat it as a file attachment.
const pasteColsThreshold = 1000

// Session details panel max height.
const sessionDetailsMaxHeight = 20

// TextareaMaxHeight is the maximum height of the prompt textarea.
const TextareaMaxHeight = 15

// editorHeightMargin is the vertical margin added to the textarea height to
// account for the attachments row (top), the composer frame's top and bottom
// edges, and the bottom margin.
const editorHeightMargin = 2 + composerBorderRows

// TextareaMinHeight is the minimum height of the prompt textarea.
const TextareaMinHeight = 3

// uiFocusState represents the current focus state of the UI.
type uiFocusState uint8

// Possible uiFocusState values.
const (
	uiFocusNone uiFocusState = iota
	uiFocusEditor
	uiFocusMain
	uiFocusSidebar
)

type uiState uint8

// Possible uiState values.
const (
	uiOnboarding uiState = iota
	uiInitialize
	uiLanding
	uiChat
)

type openEditorMsg struct {
	Text string
}

type handoffCompletedMsg struct {
	SessionID string
}

type shellResultMsg struct {
	PendingID string // ID of the pending ShellItem to update.
	Command   string
	Output    string
	ExitCode  int
}

// shellStreamMsg carries incremental output from a streaming shell command.
type shellStreamMsg struct {
	PendingID string
	Chunk     string
	streamCh  <-chan string // unexported; used to continue draining
}

type (
	// cancelTimerExpiredMsg is sent when the cancel timer expires.
	cancelTimerExpiredMsg struct{}
	// userCommandsLoadedMsg is sent when user commands are loaded.
	userCommandsLoadedMsg struct {
		Commands []commands.CustomCommand
		Err      error
	}
	// mcpPromptsLoadedMsg is sent when mcp prompts are loaded.
	mcpPromptsLoadedMsg struct {
		Prompts []commands.MCPPrompt
	}
	// mcpStateChangedMsg is sent when there is a change in MCP client states.
	mcpStateChangedMsg struct {
		states map[string]mcp.ClientInfo
	}
	// sendMessageMsg is sent to send a message.
	// currently only used for mcp prompts.
	sendMessageMsg struct {
		Content     string
		Attachments []message.Attachment
	}

	// closeDialogMsg is sent to close the current dialog.
	closeDialogMsg struct{}

	// hyperRefreshDoneMsg was removed along with the Hyper provider.

	// copyChatHighlightMsg is sent to copy the current chat highlight to clipboard.
	copyChatHighlightMsg struct{}

	// sessionFilesUpdatesMsg is sent when the files for this session have been updated
	sessionFilesUpdatesMsg struct {
		sessionID    string
		sessionFiles []SessionFile
	}
	// creditsUpdatedMsg was removed along with the Hyper provider.
)

// UI represents the main user interface model.
type UI struct {
	voice    voiceState
	devices  devicesState
	draftGen uint64
	// stashText parks composer text for Alt+S so a half-written prompt can
	// be restored after the composer is cleared (or a queued prompt is
	// taken back).
	stashText string
	// sideQuestion is the "/btw" question in flight; see btw.go.
	sideQuestion sideQuestionState
	workflow     workflowPanel
	com          *common.Common
	session      *session.Session
	sessionFiles []SessionFile

	// keeps track of read files while we don't have a session id
	sessionFileReads []string

	// initialSessionID is set when loading a specific session on startup.
	initialSessionID string
	// continueLastSession is set to continue the most recent session on startup.
	continueLastSession bool

	lastUserMessageTime int64

	// The width and height of the terminal in cells.
	width  int
	height int
	layout uiLayout

	isTransparent bool

	// themeKey identifies the currently applied theme so applyTheme can
	// skip the expensive style rebuild when switching to a provider that
	// resolves to the same theme.
	themeKey string

	focus uiFocusState
	state uiState

	keyMap KeyMap
	keyenh tea.KeyboardEnhancementsMsg

	dialog *dialog.Overlay
	status *Status

	// isCanceling tracks whether the user has pressed escape once to cancel.
	isCanceling bool

	// pendingUpdate, when non-nil, points at the most recent
	// app.UpdateAvailableMsg currently rendered in the status bar. While
	// set, the global keyboard handler intercepts "u" to launch the
	// self-update command without sending the keystroke to the chat
	// composer. Cleared when the banner expires.
	pendingUpdate *app.UpdateAvailableMsg

	// bangMode tracks whether the editor is in bang (!) shell mode.
	bangMode     bool
	bangWasEmpty bool // true when bang prompt became empty on last keystroke

	// pendingBangCommand holds a shell command that was issued before
	// the session finished loading. The loadSessionMsg handler creates
	// the pending UI item and starts execution once the chat list is
	// stable, eliminating races between session load and shell output.
	pendingBangCommand string

	// bangCancel cancels a running bang-mode shell command. Nil when no
	// bang command is in progress. Set by runShellCommand, cleared by
	// shellResultMsg. Checked by isAgentBusy and cancelAgent so that
	// Escape works for bang commands the same way it does for agent runs.
	bangCancel context.CancelFunc

	header *header

	// sendProgressBar instructs the TUI to send progress bar updates to the
	// terminal.
	sendProgressBar    bool
	progressBarEnabled bool

	// caps hold different terminal capabilities that we query for.
	caps common.Capabilities

	// Editor components
	textarea textarea.Model

	// textareaMouseSelecting tracks whether a mouse selection gesture is
	// currently in progress within the textarea (left button held after a
	// click inside the textarea region).
	textareaMouseSelecting bool

	// Active inline editor replaces the textarea when non-nil.
	activeInline dialog.InlineEditor
	// inlineCursor stores the cursor from the last inline editor
	// Draw call, used by the cursor positioning logic below.
	inlineCursor *tea.Cursor

	// Attachment list
	attachments *attachments.Attachments

	readyPlaceholder   string
	workingPlaceholder string

	// Completions state
	completions              *completions.Completions
	completionsOpen          bool
	completionsStartIndex    int
	completionsQuery         string
	completionsPositionStart image.Point // x,y where user typed '@'

	// Chat components
	chat        *Chat
	firstPrompt *firstPromptPreview

	// onboarding state
	onboarding struct {
		yesInitializeSelected bool
	}

	// lspStates / lspDiagnostics memoize the workspace LSP state and
	// per-server severity counts (each probe behind them is a synchronous
	// HTTP round-trip in client/server mode, and the sidebar, landing view,
	// and compact header render them every frame). LSP events refresh them
	// off-thread with a TTL backstop; see lsp.go.
	lspStates        map[string]workspace.LSPClientInfo
	lspDiagnostics   map[string]lsp.DiagnosticCounts
	lspFetchInFlight bool
	// lspRefreshQueued records that an LSP event arrived while a fetch was
	// already in flight; applyLSPStates re-dispatches so the freshest state
	// still lands.
	lspRefreshQueued bool
	lspCheckedAt     time.Time

	// jobStates / subAgentRuns memoize running background shell jobs and
	// in-flight sub-agent runs for the current session, shown in the
	// sidebar's "Jobs" section. shell.JobEvent (background shells) and
	// session-created events (sub-agent task sessions) refresh them
	// off-thread with a TTL backstop; see background_jobs.go.
	jobStates         []shell.BackgroundShellInfo
	subAgentRuns      []workspace.SubAgentRunInfo
	jobsFetchInFlight bool
	jobsRefreshQueued bool
	jobsCheckedAt     time.Time
	jobsHighlight     highlightTracker

	// gitStatus memoizes the sidebar's branch/ahead-behind/changed-file
	// readout; refreshed on file-save events with a TTL backstop. See
	// git_status.go.
	gitStatus        gitStatus
	swarmActive      bool
	swarmWorkers     int
	swarmPolling     bool
	gitFetchInFlight bool
	gitRefreshQueued bool
	gitCheckedAt     time.Time

	// sessionMessages mirrors the raw messages behind the current chat
	// list (kept in session order), used by chat search since MessageItem
	// doesn't expose plain text content for matching. See chat_search.go.
	sessionMessages   []message.Message
	chatSearchQuery   string
	chatSearchMatches []string
	chatSearchIdx     int

	// dialogWasOpen tracks the dialog stack's previous non-empty state so
	// Update can detect the empty-to-non-empty transition that starts the
	// backdrop dim-in animation exactly once per dialog opened.
	dialogWasOpen bool

	// focusMode hides the sidebar and gives the chat its full width when
	// the sidebar's own space isn't needed. See keys.go's FocusMode
	// binding.
	focusMode bool

	// previousSessionID holds the session the user was on before jumping
	// into another session's view (e.g. a running sub-agent, via the jobs
	// dialog). Ctrl+Shift+B jumps back to it and clears it; entering a new
	// "detour" session overwrites it rather than stacking, so back always
	// returns to the last place the user was deliberately reading.
	previousSessionID string

	// themeName is the manually selected theme ("atlas", "ember", ...), or
	// empty when the theme follows the provider. themeManual stops a later
	// provider change from overwriting the user's explicit choice.
	themeName   string
	themeManual bool

	// awayRecap holds a one-line summary captured when a turn finished while
	// the terminal was unfocused; FocusMsg shows it when the user returns.
	awayRecap string

	// mcp
	mcpStates map[string]mcp.ClientInfo

	// skills
	skillStates []*skills.SkillState

	// Banner animation state: bannerFrame is the 60fps animation clock.
	// The sidebar starfield uses it directly; the wordmark and rainbow
	// frames divide it back to their previous visual speed. bannerGen and
	// bannerTicking keep a single tick chain armed (see startBannerAnim).
	bannerFrame   int
	bannerGen     int64
	bannerTicking bool

	// Sidebar scroll state for virtual scrolling.
	sidebarOffset           int  // current scroll offset in lines
	sidebarScrollable       bool // true when sidebar content exceeds available height
	sidebarScrollbarVisible bool
	sidebarScrollbarSeq     int    // sequence number for auto-hide timer
	sidebarMaxOffsetVal     int    // max scroll offset, computed in updateSidebarScrollState
	sidebarContent          string // cached rendered sidebar content
	sidebarTotalLines       int    // total lines in sidebarContent
	sidebarContentHeight    int    // available height for sidebar content
	sidebarContentWidth     int    // available width for sidebar content

	// Sidebar scrollbar drag state. The hit geometry is recorded in absolute
	// screen coordinates by drawSidebar, since sidebar mouse events are not
	// translated the way the chat's are.
	sidebarScrollbarRect image.Rectangle
	sidebarScrollbarGeom common.ScrollbarGeometry
	sidebarScrollbarOK   bool
	sidebarScrollbarDrag bool
	sidebarScrollbarGrab int // row within the thumb where the drag started

	// Notification state
	notifyBackend       notification.Backend
	notifyWindowFocused bool
	// custom commands & mcp commands
	customCommands []commands.CustomCommand
	mcpPrompts     []commands.MCPPrompt

	// forceCompactMode tracks whether compact mode is forced by user toggle
	forceCompactMode bool

	// isCompact tracks whether we're currently in compact layout mode (either
	// by user toggle or auto-switch based on window size)
	isCompact bool

	// detailsOpen tracks whether the details panel is open (in compact mode)
	detailsOpen bool

	// pills state
	pillsExpanded      bool
	pillsAutoExpanded  bool
	focusedPillSection pillSection
	// promptQueue / promptQueueItems mirror the session's queued prompts.
	// They are event-driven with a TTL backstop, fetched off-thread by
	// dispatchPromptQueueRefresh (see workspace_cache.go); promptQueue is
	// always len(promptQueueItems).
	promptQueue          int
	promptQueueItems     []string
	promptQueueCheckedAt time.Time
	promptQueueInFlight  bool
	// promptQueueGen is bumped by every queue state transition; an
	// in-flight fetch captures it at dispatch and its result is discarded
	// if the generation has moved on (see workspace_cache.go).
	promptQueueGen uint64
	// agentBusyCache / modeCache memoize the workspace busy and permission
	// probes (synchronous HTTP round-trips in client/server mode). Reads
	// never probe; refreshes happen off-thread (see workspace_cache.go).
	agentBusyCache    ttlCache[bool]
	modeCache         ttlCache[permission.PermissionMode]
	busyFetchInFlight bool
	// agentReady / agentModel memoize the coordinator readiness and
	// selected model (AgentIsReady/AgentModel are synchronous HTTP GETs in
	// client/server mode, and modelInfo renders them every frame). Seeded
	// once at construction and refreshed by the same off-thread probe as
	// agentBusyCache.
	agentReady bool
	agentModel workspace.AgentModel
	// busyFetchGen is bumped by every busy/permission state transition;
	// like promptQueueGen it lets a stale in-flight probe result be
	// discarded and re-fetched instead of clobbering newer state.
	busyFetchGen uint64
	pillsView    string

	// Todo spinner
	todoSpinner    spinner.Model
	todoIsSpinning bool

	// mouse highlighting related state
	lastClickTime time.Time
	hoverX        int
	hoverY        int

	// hyperCredits was removed along with the Hyper provider.

	// Prompt history for up/down navigation through previous messages.
	promptHistory struct {
		messages []string
		index    int
		draft    string
	}
}

// New creates a new instance of the [UI] model.
func New(com *common.Common, initialSessionID string, continueLast bool) *UI {
	// The corner style for every framed surface is settled in
	// common.DefaultCommon, which has to do it before it builds the theme;
	// see styles.SetBoxCorners.

	// Editor components
	ta := textarea.New()
	ta.SetStyles(com.Styles.Editor.Textarea)
	ta.ShowLineNumbers = false
	ta.CharLimit = -1
	ta.SetVirtualCursor(false)
	ta.DynamicHeight = true
	ta.MinHeight = TextareaMinHeight
	ta.MaxHeight = TextareaMaxHeight
	// Keep "ctrl+a" for line-start (the textarea default); bind select-all
	// to "ctrl+shift+a" instead (line-start is also available via "home").
	ta.KeyMap.LineStart = key.NewBinding(
		key.WithKeys("home", "ctrl+a"),
		key.WithHelp("home", com.Text("line start")),
	)
	ta.KeyMap.SelectAll = key.NewBinding(
		key.WithKeys("ctrl+shift+a"),
		key.WithHelp("ctrl+shift+a", com.Text("select all")),
	)
	// Copying is handled by ATLAS-AGENT's keymap (Editor.CopySelection) so it can
	// use ATLAS-AGENT's clipboard backend and user feedback; disable the
	// textarea's built-in copy binding.
	ta.KeyMap.CopySelection = key.NewBinding()
	// Ctrl+K belongs to microphone dictation in the composer.
	ta.KeyMap.DeleteAfterCursor = key.NewBinding()
	ta.Focus()

	chat.SetReduceMotion(com.Config().Options.TUI.ReduceMotion != nil && *com.Config().Options.TUI.ReduceMotion)
	ch := NewChat(com, com.Config().Options.TUI.Scrollbar)

	keyMap := DefaultKeyMap()

	// Completions component
	comp := completions.New(
		com.Styles.Completions.Normal,
		com.Styles.Completions.Focused,
		com.Styles.Completions.Match,
	)
	comp.SetInfoStyle(com.Styles.Completions.Info)

	todoSpinner := spinner.New(
		spinner.WithSpinner(spinner.MiniDot),
		spinner.WithStyle(com.Styles.Pills.TodoSpinner),
	)

	// Attachments component
	attachments := attachments.New(
		attachments.NewRenderer(
			com.Styles.Attachments.Normal,
			com.Styles.Attachments.Deleting,
			com.Styles.Attachments.Image,
			com.Styles.Attachments.Text,
			com.Styles.Attachments.Skill,
			com.Styles.Attachments.Remove,
		),
		attachments.Keymap{
			DeleteMode: keyMap.Editor.AttachmentDeleteMode,
			DeleteAll:  keyMap.Editor.DeleteAllAttachments,
			Escape:     keyMap.Editor.Escape,
		},
	)

	header := newHeader(com)

	ui := &UI{
		com:                 com,
		dialog:              dialog.NewOverlay(),
		keyMap:              keyMap,
		textarea:            ta,
		chat:                ch,
		header:              header,
		completions:         comp,
		attachments:         attachments,
		todoSpinner:         todoSpinner,
		lspStates:           make(map[string]workspace.LSPClientInfo),
		mcpStates:           make(map[string]mcp.ClientInfo),
		notifyBackend:       notification.NoopBackend{},
		notifyWindowFocused: true,
		initialSessionID:    initialSessionID,
		continueLastSession: continueLast,
		skillStates:         skills.GetLatestStates(),
	}

	status := NewStatus(com, ui)

	// Seed the active theme key from the large model provider so the
	// first model selection can correctly skip a redundant theme swap.
	if cfg := com.Config(); cfg != nil {
		ui.themeKey = styles.ThemeKeyForProvider(cfg.Models[config.SelectedModelTypeLarge].Provider)
	}

	// Seed the mode cache once at construction; afterwards it is kept
	// fresh by write-through mode changes and off-thread refreshes so
	// Update and View never probe the workspace synchronously.
	mode := com.Workspace.PermissionMode()
	ui.modeCache.set(mode)

	// Seed the memoized agent ready/model state the same way so the first
	// frame renders the model info; the busy probe keeps it fresh
	// afterwards.
	if com.Workspace.AgentIsReady() {
		ui.agentReady = true
		ui.agentModel = com.Workspace.AgentModel()
	}
	ui.setEditorPrompt(mode)
	ui.randomizePlaceholders()
	ui.textarea.Placeholder = ui.readyPlaceholder
	ui.status = status
	ui.localizeKeys()

	// Initialize compact mode from config
	ui.forceCompactMode = com.Config().Options.TUI.CompactMode

	// set onboarding state defaults
	ui.onboarding.yesInitializeSelected = true

	desiredState := uiLanding
	desiredFocus := uiFocusEditor
	if !com.Config().IsConfigured() {
		desiredState = uiOnboarding
	} else if n, _ := com.Workspace.ProjectNeedsInitialization(); n {
		desiredState = uiInitialize
	}

	// set initial state
	ui.setState(desiredState, desiredFocus)

	opts := com.Config().Options

	// disable indeterminate progress bar
	ui.progressBarEnabled = opts.Progress == nil || *opts.Progress
	// enable transparent mode
	ui.isTransparent = opts.TUI.IsTransparent()

	return ui
}

// Init initializes the UI model.
func (m *UI) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.state == uiOnboarding {
		if cmd := m.openModelsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	// load the user commands async
	cmds = append(cmds, m.loadCustomCommands())
	// load prompt history async
	cmds = append(cmds, m.loadPromptHistory())
	// Prime the memoized LSP state off-thread.
	if cmd := m.requestLSPRefresh(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	// load initial session if specified
	if cmd := m.loadInitialSession(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	// Prime the memoized busy/permission state off-thread.
	if cmd := m.dispatchBusyRefresh(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	cmds = append(cmds, m.checkPendingMCPAuth())
	// Reconnect remote access that /rc turned on in an earlier run.
	if cmd := m.autoStartRemote(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.startBannerAnim(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// loadInitialSession loads the initial session if one was specified on startup.
func (m *UI) loadInitialSession() tea.Cmd {
	switch {
	case m.state != uiLanding:
		// Only load if we're in landing state (i.e., fully configured)
		return nil
	case m.initialSessionID != "":
		return m.loadSession(m.initialSessionID)
	case m.continueLastSession:
		return func() tea.Msg {
			sessions, err := m.com.Workspace.ListSessions(context.Background())
			if err != nil || len(sessions) == 0 {
				return nil
			}
			return m.loadSession(sessions[0].ID)()
		}
	default:
		return nil
	}
}

// sendNotification returns a command that sends a notification if allowed by policy.
func (m *UI) sendNotification(n notification.Notification) tea.Cmd {
	if m.notifyBackend == nil || !m.shouldSendNotification() {
		return nil
	}

	return m.notifyBackend.Send(n)
}

// selectNotificationBackend chooses the appropriate notification backend based
// on terminal capabilities, environment, and user configuration. This is a pure
// function that should be called once during initialization or when capabilities
// change.
func selectNotificationBackend(caps common.Capabilities, cfg *config.Config) notification.Backend {
	// Check for explicit user preference first.
	if cfg != nil && cfg.Options != nil && cfg.Options.Notifications != "" {
		switch cfg.Options.Notifications {
		case "native":
			if !notification.NativeSupported {
				slog.Debug("Native notifications unavailable on this platform; using OSC backend", "osc99_supported", caps.OSC99Notifications)
				return notification.NewOSCBackend(notification.Icon, caps.OSC99Notifications)
			}
			slog.Debug("Using native backend (user preference)")
			return notification.NewNativeBackend(notification.Icon)
		case "osc":
			slog.Debug("Using OSC backend (user preference)", "osc99_supported", caps.OSC99Notifications)
			return notification.NewOSCBackend(notification.Icon, caps.OSC99Notifications)
		case "bell":
			slog.Debug("Using bell backend (user preference)")
			return notification.NewBellBackend()
		case "sound":
			slog.Debug("Using sound backend (user preference)", "supported", notification.SoundSupported)
			return notification.NewSoundBackend(cfg.Options.NotificationSounds)
		case "disabled":
			slog.Debug("Notifications disabled (user preference)")
			return notification.NoopBackend{}
		case "auto":
			// Fall through to auto-detection below.
		default:
			slog.Warn("Unknown notification style, using auto", "style", cfg.Options.Notifications)
		}
	}

	// No focus reporting means we cannot tell whether the window is in the
	// background, so a full notification could pop while the user is reading.
	// A terminal bell is unobtrusive enough to fire unconditionally and is far
	// better than the previous total silence. An explicit user preference above
	// still wins.
	if !caps.ReportFocusEvents {
		slog.Debug("No focus events; using bell fallback")
		return notification.NewBellBackend()
	}

	// Auto-detect based on environment and capabilities.
	_, isSSH := caps.Env.LookupEnv("SSH_TTY")

	// SSH sessions use terminal-based notifications (OSC 99 or 777).
	if isSSH {
		slog.Debug("Selected OSCBackend for SSH session", "osc99_supported", caps.OSC99Notifications)
		return notification.NewOSCBackend(notification.Icon, caps.OSC99Notifications)
	}

	// Local sessions: prefer OSC on macOS because the native backend (beeep)
	// uses terminal-notifier or AppleScript, which is slow and doesn't display
	// icons properly. Also prefer OSC where native notifications are unavailable
	// (illumos/solaris). OSC 99 provides a polished experience with icon support.
	if runtime.GOOS == "darwin" || !notification.NativeSupported {
		slog.Debug("Selected OSCBackend for local session", "osc99_supported", caps.OSC99Notifications, "native_supported", notification.NativeSupported)
		return notification.NewOSCBackend(notification.Icon, caps.OSC99Notifications)
	}

	// Non-macOS local sessions use native OS notifications if focus events are supported.
	// Without focus events, we can't suppress notifications when focused, so
	// we disable them entirely to avoid spamming the user.
	if caps.ReportFocusEvents {
		slog.Debug("Selected NativeBackend for local session")
		return notification.NewNativeBackend(notification.Icon)
	}

	slog.Debug("Selected NoopBackend (focus events not supported)")
	return notification.NoopBackend{}
}

func (m *UI) updateNotificationBackend() {
	cfg := m.com.Config()
	m.notifyBackend = selectNotificationBackend(m.caps, cfg)
}

// shouldSendNotification returns true if notifications should be sent based on
// current state. Focus reporting must be supported, window must not be
// focused, and notifications must not be disabled in config.
func (m *UI) shouldSendNotification() bool {
	cfg := m.com.Config()
	if cfg != nil && cfg.Options != nil && cfg.Options.Notifications == "disabled" {
		return false
	}
	// Without focus reporting the backend is the bell (see
	// selectNotificationBackend), which is safe to fire regardless of focus.
	if !m.caps.ReportFocusEvents {
		return true
	}
	return !m.notifyWindowFocused
}

// setState changes the UI state and focus.
func (m *UI) setState(state uiState, focus uiFocusState) {
	if state == uiLanding {
		m.clearFirstPromptPreview()
		// Always turn off compact mode when going to landing
		m.isCompact = false
	}
	m.state = state
	m.focus = focus
	// Changing the state may change layout, so update it.
	m.updateLayoutAndSize()
}

// loadCustomCommands loads the custom commands asynchronously.
func (m *UI) loadCustomCommands() tea.Cmd {
	return func() tea.Msg {
		customCommands, err := commands.LoadCustomCommands(m.com.Config())
		if err != nil {
			slog.Error("Failed to load custom commands", "error", err)
		}
		// Append user-invocable skills as commands.
		skillEntries, err := m.com.Workspace.ListSkills(context.Background())
		if err != nil {
			slog.Error("Failed to load skill commands", "error", err)
		}
		customCommands = append(customCommands, commands.FromSkillCatalog(skillEntries)...)
		recipes, recipeErr := workflows.Load(context.Background(), workflows.Paths(m.com.Workspace.WorkingDir(), m.com.Config().Options.WorkflowPaths))
		if recipeErr == nil {
			combined, combineErr := commands.AppendRecipes(customCommands, recipes)
			if combineErr == nil {
				customCommands = combined
			}
			recipeErr = combineErr
		}
		return userCommandsLoadedMsg{Commands: customCommands, Err: recipeErr}
	}
}

// loadMCPrompts loads the MCP prompts asynchronously.
func (m *UI) loadMCPrompts() tea.Msg {
	prompts, err := m.com.Workspace.ListMCPPrompts(context.Background())
	if err != nil {
		slog.Error("Failed to load MCP prompts", "error", err)
	}
	if prompts == nil {
		// flag them as loaded even if there is none or an error
		prompts = []commands.MCPPrompt{}
	}
	return mcpPromptsLoadedMsg{Prompts: prompts}
}

// Update handles updates to the UI model.
func (m *UI) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	workflowHandled, workflowCmd := m.handleWorkflowPanel(msg)
	if workflowHandled {
		return m, workflowCmd
	}
	var cmds []tea.Cmd
	if workflowCmd != nil {
		cmds = append(cmds, workflowCmd)
	}
	// Update terminal capabilities
	m.caps.Update(msg)

	// Kick off the backdrop dim-in transition the moment a dialog first
	// appears (i.e. the dialog stack goes from empty to non-empty). The
	// tick loop stops itself once dialog.Overlay.OpenProgress reaches 1.
	if dialogOpen := m.dialog.HasDialogs(); dialogOpen && !m.dialogWasOpen {
		cmds = append(cmds, dialogFadeTickCmd())
		m.dialogWasOpen = dialogOpen
	} else {
		m.dialogWasOpen = dialogOpen
	}

	switch msg := msg.(type) {
	case voiceMsg:
		cmds = append(cmds, m.handleVoice(msg))
	case clipboardMsg:
		cmds = append(cmds, m.handleClipboard(msg))
	case screenMarkMsg:
		cmds = append(cmds, m.handleScreenMark(msg))
	case mobileReadyMsg:
		cmds = append(cmds, m.handleMobileReady(msg))
	case interactionResumedMsg:
		cmds = append(cmds, m.handleInteractionResumed(msg))
	case homeNetworkMsg:
		cmds = append(cmds, m.handleHomeNetwork(msg))
	case remoteSavedMsg, remoteConfigMsg, remoteGatewayMsg, remoteDisabledMsg, remoteDraftMsg, remoteRetryMsg:
		cmds = append(cmds, m.handleRemoteMsg(msg))
	case funnelStartedMsg, funnelCheckedMsg, funnelTaskMsg, funnelStoppedMsg:
		cmds = append(cmds, m.handleFunnelMsg(msg))
	case mobileStoppedMsg:
		if msg.generation == m.devices.remote.generation.Load() {
			m.setGateway(nil)
			cmds = append(cmds, util.ReportInfo(m.com.Text("Phone control stopped")))
		}
	case tea.EnvMsg:
		// Is this Windows Terminal?
		if !m.sendProgressBar {
			m.sendProgressBar = slices.Contains(msg, "WT_SESSION")
		}
		cmds = append(cmds, common.QueryCmd(uv.Environ(msg)))
	case tea.ModeReportMsg:
		m.updateNotificationBackend()
	case uv.UnknownOscEvent:
		m.updateNotificationBackend()
	case tea.FocusMsg:
		m.notifyWindowFocused = true
		if m.awayRecap != "" {
			recap := m.awayRecap
			m.awayRecap = ""
			cmds = append(cmds, util.ReportInfo(m.com.Text("While you were away: ")+recap))
		}
	case tea.BlurMsg:
		m.notifyWindowFocused = false
	case pubsub.Event[notify.Notification]:
		if cmd := m.handleAgentNotification(msg.Payload); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case busyStateMsg:
		cmds = append(cmds, m.applyBusyState(msg)...)
	case promptQueueMsg:
		cmds = append(cmds, m.applyPromptQueue(msg)...)
	case lspStatesMsg:
		if cmd := m.applyLSPStates(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case jobStatesMsg:
		if cmd := m.applyJobStates(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case highlightTickMsg:
		// Redraw so the sidebar's fade-in progresses, and keep ticking
		// while any tracked item is still mid-fade.
		m.updateSidebarScrollState()
		if m.jobsHighlight.sync(m.jobsHighlightKeys()) {
			cmds = append(cmds, highlightTickCmd())
		}
	case dialogFadeTickMsg:
		// Just triggers a redraw; Draw recomputes OpenProgress itself.
		if m.dialog.HasDialogs() && m.dialog.OpenProgress() < 1 {
			cmds = append(cmds, dialogFadeTickCmd())
		}
	case sideQuestionDoneMsg:
		if cmd := m.handleSideQuestionDone(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case goalSetMsg:
		switch {
		case msg.err != nil:
			cmds = append(cmds, util.ReportError(msg.err))
		case msg.prompt == "":
			cmds = append(cmds, util.ReportSuccess(m.com.Text("Goal cleared.")))
		default:
			// The goal is the prompt: typing "/goal <x>" means "work
			// towards x", the same way typing "<x>" and hitting enter
			// does, so it starts the same way -- sent immediately,
			// visible in the chat like any other message, rather than
			// being recorded silently and left for a second prompt to
			// actually kick off.
			cmds = append(cmds, util.ReportSuccess(m.com.Text("Goal set.")), m.sendMessage(msg.prompt))
		}
	case swarmSetMsg:
		if cmd := m.handleSwarmSet(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
		// A manual /swarm start arms the background poll loop; stop clears
		// polling in handleSwarmSet. This stays in Update so handleSwarmSet
		// itself returns a single info command.
		if msg.err == nil && !msg.stopping && m.swarmActive {
			if poll := m.ensureSwarmPollCmd(); poll != nil {
				cmds = append(cmds, poll)
			}
		}
	case swarmStatusMsg:
		if cmd := m.handleSwarmStatus(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
		// A completed background poll frees the single loop slot; re-arm
		// while active, otherwise make sure polling is fully stopped.
		if msg.silent {
			m.swarmPolling = false
		}
		if m.swarmActive {
			if poll := m.ensureSwarmPollCmd(); poll != nil {
				cmds = append(cmds, poll)
			}
		} else {
			m.swarmPolling = false
		}
	case agentModelChangedMsg:
		// The coordinator model changed (selection, thinking, reasoning):
		// re-fetch the memoized ready/model state off-thread.
		m.invalidateBusyCaches()
		if cmd := m.dispatchBusyRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case agentRunSubmittedMsg:
		if msg.err != nil && msg.sessionID == m.currentSessionID() {
			if p := m.firstPrompt; p != nil && p.user.ID == msg.previewID {
				m.clearFirstPromptPreview()
			}
			if !errors.Is(msg.err, context.Canceled) {
				cmds = append(cmds, util.ReportError(msg.err))
			}
		}
		// A prompt was just accepted (run started or enqueued): fetch the
		// authoritative busy/queue state to confirm the optimistic values
		// sendMessage wrote.
		m.invalidateBusyCaches()
		m.invalidatePromptQueue()
		if cmd := m.dispatchBusyRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.dispatchPromptQueueRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case specLoadedMsg:
		if msg.err != nil {
			cmds = append(cmds, util.ReportError(msg.err))
		} else {
			m.dialog.OpenDialog(dialog.NewSpec(m.com, msg.snapshot))
		}
	case specChangedMsg:
		if msg.err != nil {
			cmds = append(cmds, util.ReportError(msg.err))
		} else {
			m.dialog.CloseDialog(dialog.SpecID)
			cmds = append(cmds, m.loadSpec())
		}
	case handoffCompletedMsg:
		m.previousSessionID = m.currentSessionID()
		cmds = append(cmds, m.loadSession(msg.SessionID))
		cmds = append(cmds, util.ReportInfo(m.com.Text("Handoff ready. Continuing in a linked fresh session.")))
	case loadSessionMsg:
		if m.firstPrompt != nil && m.firstPrompt.user.SessionID != msg.session.ID {
			m.clearFirstPromptPreview()
		}
		m.cancelVoice()
		m.draftGen++
		if m.workflow.open && (m.session == nil || m.session.ID != msg.session.ID) {
			m.workflow = workflowPanel{epoch: m.workflow.epoch + 1}
		}
		if m.forceCompactMode {
			m.isCompact = true
		}
		m.setState(uiChat, m.focus)
		m.session = msg.session
		m.sidebarOffset = 0
		m.sessionFiles = msg.files
		// Session switch: the memoized busy state and queued prompts
		// belong to the previous session. Drop them and re-fetch
		// off-thread so the queue pill and esc behavior track the new
		// session instead of a stale one.
		m.invalidateBusyCaches()
		m.invalidatePromptQueue()
		m.promptQueue = 0
		m.promptQueueItems = nil
		m.promptQueueCheckedAt = time.Time{}
		if cmd := m.dispatchBusyRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.dispatchPromptQueueRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		cmds = append(cmds, m.startLSPs(msg.lspFilePaths()))
		// Sub-agent runs are session-scoped; re-fetch for the newly loaded
		// session instead of showing the previous session's runs.
		if cmd := m.requestJobsRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if m.gitStatus == (gitStatus{}) {
			// Only probe once per process lifetime here; file-save events
			// and the TTL backstop keep it fresh afterward.
			if cmd := m.requestGitStatusRefresh(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		msgs, err := m.com.Workspace.ListMessages(context.Background(), m.session.ID)
		if err != nil {
			cmds = append(cmds, util.ReportError(err))
			break
		}
		if cmd := m.setSessionMessages(msgs); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.restoreModelFromSession(msgs); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.autoExpandPillsIfReasonable(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		// If a bang command was issued before the session finished
		// loading, start it now that the chat list is stable.
		if m.pendingBangCommand != "" {
			cmds = append(cmds, m.runShellCommandInternal(m.pendingBangCommand, true))
			m.pendingBangCommand = ""
		}
		if hasInProgressTodo(m.session.Todos) {
			// only start spinner if there is an in-progress todo
			if m.isAgentBusy() {
				m.todoIsSpinning = true
				cmds = append(cmds, m.todoSpinner.Tick)
			}
			m.updateLayoutAndSize()
		}
		// Reload prompt history for the new session.
		m.historyReset()
		cmds = append(cmds, m.loadPromptHistory())
		m.updateLayoutAndSize()

	case sessionFilesUpdatesMsg:
		if msg.sessionID != "" && (m.session == nil || msg.sessionID != m.session.ID) {
			break
		}
		m.sessionFiles = msg.sessionFiles
		m.refreshWorkflowDiff()
		var paths []string
		for _, f := range msg.sessionFiles {
			paths = append(paths, f.LatestVersion.Path)
		}
		cmds = append(cmds, m.startLSPs(paths))

	case sendMessageMsg:
		cmds = append(cmds, m.sendMessage(msg.Content, msg.Attachments...))

	case userCommandsLoadedMsg:
		if msg.Err != nil {
			cmds = append(cmds, util.ReportError(fmt.Errorf("loading workflow commands: %w", msg.Err)))
		}
		m.customCommands = msg.Commands
		dia := m.dialog.Dialog(dialog.CommandsID)
		if dia == nil {
			break
		}

		commands, ok := dia.(*dialog.Commands)
		if ok {
			commands.SetCustomCommands(m.customCommands)
		}

	case mcpStateChangedMsg:
		m.mcpStates = msg.states
		// Auto-open the MCP auth dialog if any servers need authentication.
		if cmd := m.openMCPAuthDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case mcpPromptsLoadedMsg:
		m.mcpPrompts = msg.Prompts
		dia := m.dialog.Dialog(dialog.CommandsID)
		if dia == nil {
			break
		}

		commands, ok := dia.(*dialog.Commands)
		if ok {
			commands.SetMCPPrompts(m.mcpPrompts)
		}

	case promptHistoryLoadedMsg:
		m.promptHistory.messages = msg.messages
	case languageSavedMsg:
		if cmd := m.handleLanguageSaved(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
		m.promptHistory.index = -1
		m.promptHistory.draft = ""

	case closeDialogMsg:
		m.dialog.CloseFrontDialog()

	case pubsub.Event[session.Session]:
		if msg.Type == pubsub.CreatedEvent && m.session != nil && msg.Payload.ParentSessionID == m.session.ID {
			// A child session (sub-agent task session) started under the
			// current session: refresh the jobs sidebar. Completion isn't
			// its own event; the TTL backstop in requestJobsRefresh's
			// dispatch picks that up within a few seconds.
			if cmd := m.requestJobsRefresh(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if msg.Type == pubsub.DeletedEvent {
			if m.session != nil && m.session.ID == msg.Payload.ID {
				if cmd := m.newSession(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			break
		}
		if m.session != nil && msg.Payload.ID == m.session.ID {
			prevHasInProgress := hasInProgressTodo(m.session.Todos)
			prevPillsHeight := m.pillsAreaHeight()
			m.session = &msg.Payload
			if !prevHasInProgress && hasInProgressTodo(m.session.Todos) {
				m.todoIsSpinning = true
				cmds = append(cmds, m.todoSpinner.Tick)
			}
			// The pills panel reserves vertical space that the chat area
			// must yield. Recompute the layout whenever that footprint
			// changes (todos appearing, the list growing, etc.) so the
			// box renders on first paint rather than waiting for a toggle.
			// When the footprint is unchanged we still re-render the pill
			// content so status changes (e.g. the in-progress spinner)
			// show up.
			if m.pillsAreaHeight() != prevPillsHeight {
				m.updateLayoutAndSize()
			} else {
				m.renderPills()
			}
			m.autoExpandPillsIfReasonable()
		}
	case pubsub.Event[message.Message]:
		// Check if this is a child session message for an agent tool.
		if m.session == nil {
			break
		}
		if msg.Payload.SessionID != m.session.ID {
			// This might be a child session message from an agent tool.
			if cmd := m.handleChildSessionMessage(msg); cmd != nil {
				cmds = append(cmds, cmd)
			}
			break
		}
		switch msg.Type {
		case pubsub.CreatedEvent:
			cmds = append(cmds, m.appendSessionMessage(msg.Payload))
			switch swarmControlStartStop(msg.Payload) {
			case "start":
				m.swarmActive = true
				m.swarmWorkers = 0
				if poll := m.ensureSwarmPollCmd(); poll != nil {
					cmds = append(cmds, poll)
				}
			case "stop_swarm":
				m.swarmActive = false
				m.swarmWorkers = 0
				m.swarmPolling = false
			}
			// A new message is a run boundary — a user prompt starting
			// a turn or the agent replying/dequeueing. Drop the
			// memoized busy state and re-fetch it and the queue
			// off-thread. Per-chunk UpdatedEvents deliberately do NOT
			// trigger this: during streaming that would put workspace
			// probes on every token.
			m.invalidateBusyCaches()
			m.invalidatePromptQueue()
			if cmd := m.dispatchBusyRefresh(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := m.dispatchPromptQueueRefresh(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		case pubsub.UpdatedEvent:
			cmds = append(cmds, m.updateSessionMessage(msg.Payload))
		case pubsub.DeletedEvent:
			m.chat.RemoveMessage(msg.Payload.ID)
		}
		// start the spinner if there is a new message, or while a swarm is
		// active so its status badge has a live pulse even without todos.
		if (hasInProgressTodo(m.session.Todos) && m.isAgentBusy() || m.swarmActive) && !m.todoIsSpinning {
			m.todoIsSpinning = true
			cmds = append(cmds, m.todoSpinner.Tick)
		}
		// stop the spinner if the agent is not busy and no swarm is running.
		if m.todoIsSpinning && !m.isAgentBusy() && !m.swarmActive {
			m.todoIsSpinning = false
		}
		// there is a number of things that could change the pills here so we want to re-render
		m.renderPills()
	case pubsub.Event[history.File]:
		cmds = append(cmds, m.handleFileEvent(msg.Payload))
		if cmd := m.requestGitStatusRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case gitStatusMsg:
		if cmd := m.applyGitStatus(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case openUsageDialogMsg:
		m.dialog.OpenDialog(dialog.NewUsage(m.com, msg.stats))
	case sessionSearchResultsMsg:
		m.dialog.OpenDialog(dialog.NewSessionSearchResults(m.com, msg.query, msg.sessions))
	case pubsub.Event[app.LSPEvent]:
		// Refresh the memoized LSP state off-thread: LSPGetStates is a
		// synchronous HTTP round-trip in client/server mode and diagnostics
		// events can arrive per edited file.
		if cmd := m.requestLSPRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case pubsub.Event[shell.JobEvent]:
		// Local path: shell.JobEvent is bridged directly onto app.events
		// (no app-level wrapper type needed, unlike LSP, since the
		// background shell manager is already a clean global broker).
		if cmd := m.requestJobsRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case pubsub.Event[workspace.JobsEvent]:
		// Remote path: the server forwards shell.JobEvent as
		// workspace.JobsEvent over SSE.
		if cmd := m.requestJobsRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case pubsub.Event[workspace.LSPEvent]:
		if cmd := m.requestLSPRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case pubsub.Event[skills.Event]:
		m.skillStates = msg.Payload.States
	case pubsub.Event[mcp.Event]:
		switch msg.Payload.Type {
		case mcp.EventStateChanged:
			return m, tea.Batch(
				m.handleStateChanged(),
				m.loadMCPrompts,
			)
		case mcp.EventPromptsListChanged:
			return m, handleMCPPromptsEvent(m.com.Workspace, msg.Payload.Name)
		case mcp.EventToolsListChanged:
			return m, handleMCPToolsEvent(m.com.Workspace, msg.Payload.Name)
		case mcp.EventResourcesListChanged:
			return m, handleMCPResourcesEvent(m.com.Workspace, msg.Payload.Name)
		}
	case pubsub.Event[permission.PermissionRequest]:
		if cmd := m.openPermissionsDialog(msg.Payload); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.sendNotification(notification.Notification{
			Title:   m.com.Text("ATLAS-AGENT is waiting..."),
			Message: fmt.Sprintf(m.com.Text("Permission required to execute \"%s\""), msg.Payload.ToolName),
			Kind:    notification.KindPermission,
		}); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case pubsub.Event[permission.PermissionNotification]:
		m.handlePermissionNotification(msg.Payload)
	case pubsub.Event[question.Request]:
		m.openBatchFormDialog(msg.Payload)
		if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.sendNotification(notification.Notification{
			Title:   m.com.Text("ATLAS-AGENT is waiting..."),
			Message: fmt.Sprintf(m.com.Text("%d questions need your input"), len(msg.Payload.Questions)),
			Kind:    notification.KindQuestion,
		}); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case pubsub.Event[question.Notification]:
		m.handleQuestionNotification(msg.Payload)
	case pubsub.Event[secretprompt.Request]:
		m.openSecretPrompt(msg.Payload)
	case pubsub.Event[secretprompt.Notification]:
		// The request was resolved elsewhere or its caller gave up.
		if sp, ok := m.dialog.Dialog(dialog.SecretPromptID).(*dialog.SecretPrompt); ok && sp.RequestID() == msg.Payload.ID {
			m.dialog.CloseDialog(dialog.SecretPromptID)
		}
	case cancelTimerExpiredMsg:
		m.isCanceling = false
	case tea.TerminalVersionMsg:
		termVersion := strings.ToLower(msg.Name)
		// Only enable progress bar for the following terminals.
		if !m.sendProgressBar {
			m.sendProgressBar = xstrings.ContainsAnyOf(termVersion, "ghostty", "iterm2", "rio")
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

		// Suppress the chat's full-height scan during the resize so a drag
		// only reflows visible items; it settles (and recomputes) shortly
		// after the last resize event.
		if m.state == uiChat {
			cmds = append(cmds, m.chat.BeginResize())
		}
		m.updateLayoutAndSize()
		if m.state == uiChat && m.chat.Follow() {
			if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case tea.KeyboardEnhancementsMsg:
		m.keyenh = msg
		if msg.SupportsKeyDisambiguation() {
			m.keyMap.Models.SetHelp("ctrl+m", m.com.Text("models"))
			m.keyMap.Editor.Newline.SetHelp("shift+enter", "newline")
		}
	case copyChatHighlightMsg:
		cmds = append(cmds, m.copyChatHighlight())
	case interruptedContentMsg:
		if msg.text != "" {
			m.textarea.SetValue(fmt.Sprintf("[Interrupted mid-response]\n> %s\n\nCorrection: ", truncateInterruptedContent(msg.text)))
			m.textarea.CursorEnd()
		}
	case modelRoleSavedMsg:
		if msg.err != nil {
			cmds = append(cmds, util.ReportError(fmt.Errorf(m.com.Text("saving model role: %w"), msg.err)))
		} else {
			cmds = append(cmds, util.ReportInfo(m.com.Text("Model role saved.")))
			if cmd := m.openModelRolesDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case fallbackEntrySavedMsg:
		if msg.err != nil {
			cmds = append(cmds, util.ReportError(fmt.Errorf(m.com.Text("saving fallback: %w"), msg.err)))
		} else {
			cmds = append(cmds, util.ReportInfo(m.com.Text("Fallback saved.")))
			if cmd := m.openFallbacksDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case subagentSavedMsg:
		if msg.err != nil {
			cmds = append(cmds, util.ReportError(fmt.Errorf(m.com.Text("saving subagent: %w"), msg.err)))
		} else {
			cmds = append(cmds, util.ReportInfo(m.com.Text("Subagent saved. Press enter on it to edit its instructions.")))
			if cmd := m.openSubagentsDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case subagentFileEditedMsg:
		m.refreshSubagentsDialogIfOpen()
	case DelayedClickMsg:
		// Handle delayed single-click action (e.g., expansion).
		m.chat.HandleDelayedClick(msg)
	case tea.MouseClickMsg:
		// Pass mouse events to dialogs first if any are open.
		if m.dialog.HasDialogs() {
			if cmd := m.handleDialogMsg(msg); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return m, tea.Batch(cmds...)
		}

		// Route clicks to inline editors that support mouse interaction.
		if m.activeInline != nil {
			if clickable, ok := m.activeInline.(dialog.MouseClickableEditor); ok {
				if done, handled := clickable.HandleMouseClick(msg.X, msg.Y); handled {
					if done {
						m.activeInline = nil
						m.textarea.Focus()
						m.updateLayoutAndSize()
					}
					return m, tea.Batch(cmds...)
				}
			}
		}

		if cmd := m.handleClickFocus(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}

		// Check if the click landed on an attachment's remove button.
		// The attachment chips are rendered on the first row of the
		// editor layout area, above the textarea.
		if m.activeInline == nil && msg.Button == uv.MouseLeft && len(m.attachments.List()) > 0 && msg.Y == m.layout.editor.Min.Y {
			relX := msg.X - m.layout.editor.Min.X
			if m.attachments.HandleClick(relX) {
				return m, tea.Batch(cmds...)
			}
		}

		// Forward clicks within the textarea region to the textarea so it
		// can position the cursor and start a selection.
		if m.activeInline == nil {
			if handled, cmd := m.forwardMouseToTextarea(msg); handled {
				cmds = append(cmds, cmd)
				return m, tea.Batch(cmds...)
			}
		}

		switch m.state {
		case uiChat:
			x, y := msg.X, msg.Y
			// Adjust for chat area position
			x -= m.layout.main.Min.X
			y -= m.layout.main.Min.Y
			if image.Pt(msg.X, msg.Y).In(m.layout.sidebar) {
				if cmd := m.sidebarScrollbarDown(msg.X, msg.Y); cmd != nil {
					cmds = append(cmds, cmd)
				}
			} else {
				// The scrollbar column comes first: it overlaps the chat
				// area, and a press there is a scroll gesture, not the
				// start of a text selection.
				if handled, cmd := m.chat.HandleScrollbarDown(x, y); handled {
					if cmd != nil {
						cmds = append(cmds, cmd)
					}
					return m, tea.Batch(cmds...)
				}
				if handled, cmd := m.chat.HandleMouseDown(x, y); handled {
					m.lastClickTime = time.Now()
					if cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			}
		}

	case tea.MouseMotionMsg:
		// Pass mouse events to dialogs first if any are open.
		if m.dialog.HasDialogs() {
			m.dialog.Update(msg)
			return m, tea.Batch(cmds...)
		}

		// Track hover position for inline editors.
		if m.activeInline != nil {
			if m.hoverX != msg.X || m.hoverY != msg.Y {
				m.hoverX = msg.X
				m.hoverY = msg.Y
				if clickable, ok := m.activeInline.(dialog.MouseClickableEditor); ok {
					clickable.SetHover(msg.X, msg.Y)
				}
			}
		}

		// While a mouse selection is in progress in the textarea, forward
		// motion events to it and skip chat drag handling.
		if m.activeInline == nil && m.textareaMouseSelecting {
			if handled, cmd := m.forwardMouseToTextarea(msg); handled {
				cmds = append(cmds, cmd)
			}
			return m, tea.Batch(cmds...)
		}

		switch m.state {
		case uiChat:
			// A scrollbar drag owns the pointer until the button comes
			// back up: no edge scrolling, no text selection, and the
			// cursor is free to wander outside the track.
			if m.chat.ScrollbarDragging() {
				if _, cmd := m.chat.HandleScrollbarDrag(msg.Y - m.layout.main.Min.Y); cmd != nil {
					cmds = append(cmds, cmd)
				}
				return m, tea.Batch(cmds...)
			}
			if m.sidebarScrollbarDrag {
				if cmd := m.sidebarScrollbarMove(msg.Y); cmd != nil {
					cmds = append(cmds, cmd)
				}
				return m, tea.Batch(cmds...)
			}

			// Skip chat edge-scrolling when an inline editor is
			// active to prevent accidental scrolling while hovering
			// over question forms or other inline components.
			if m.activeInline != nil && m.focus == uiFocusEditor {
				break
			}
			if msg.Y <= 0 {
				if cmd := m.chat.ScrollByAndAnimate(-1); cmd != nil {
					cmds = append(cmds, cmd)
				}
				if !m.chat.SelectedItemInView() {
					m.chat.SelectPrev()
					if cmd := m.chat.ScrollToSelectedAndAnimate(); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			} else if msg.Y >= m.chat.Height()-1 {
				if cmd := m.chat.ScrollByAndAnimate(1); cmd != nil {
					cmds = append(cmds, cmd)
				}
				if !m.chat.SelectedItemInView() {
					m.chat.SelectNext()
					if cmd := m.chat.ScrollToSelectedAndAnimate(); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			}

			x, y := msg.X, msg.Y
			// Adjust for chat area position
			x -= m.layout.main.Min.X
			y -= m.layout.main.Min.Y
			m.chat.HandleMouseDrag(x, y)
		}

	case tea.MouseReleaseMsg:
		// Pass mouse events to dialogs first if any are open.
		if m.dialog.HasDialogs() {
			m.dialog.Update(msg)
			return m, tea.Batch(cmds...)
		}

		// End any in-progress textarea mouse selection.
		if m.textareaMouseSelecting {
			m.textareaMouseSelecting = false
			if handled, cmd := m.forwardMouseToTextarea(msg); handled {
				cmds = append(cmds, cmd)
			}
			return m, tea.Batch(cmds...)
		}

		switch m.state {
		case uiChat:
			m.sidebarScrollbarDrag = false
			if m.chat.EndScrollbarDrag() {
				return m, tea.Batch(cmds...)
			}

			x, y := msg.X, msg.Y
			// Adjust for chat area position
			x -= m.layout.main.Min.X
			y -= m.layout.main.Min.Y
			if m.chat.HandleMouseUp(x, y) && m.chat.HasHighlight() {
				cmds = append(cmds, tea.Tick(doubleClickThreshold, func(t time.Time) tea.Msg {
					if time.Since(m.lastClickTime) >= doubleClickThreshold {
						return copyChatHighlightMsg{}
					}
					return nil
				}))
			}
		}
	case common.CoalescedWheelMsg:
		// Route wheel events to active inline editor only when the
		// mouse is over the editor area, so scrolling over the chat
		// still scrolls the chat.
		if m.activeInline != nil && image.Pt(msg.Mouse.X, msg.Mouse.Y).In(m.layout.editor) {
			if we, ok := m.activeInline.(common.WheelScrollable); ok {
				we.HandleWheel(msg.DeltaX, msg.DeltaY)
				return m, tea.Batch(cmds...)
			}
		}

		// Pass mouse events to dialogs first if any are open.
		if m.dialog.HasDialogs() {
			m.dialog.Update(msg)
			return m, tea.Batch(cmds...)
		}

		// Otherwise handle mouse wheel for chat. Use the coalesced delta
		// directly as the line count. Terminals like Ghostty send DeltaY=3
		// per physical wheel tick (matching their native scrollback), while
		// others send DeltaY=1.
		switch m.state {
		case uiChat:
			// When sidebar is focused, route wheel events to sidebar scrolling.
			if m.focus == uiFocusSidebar {
				lines := int(msg.DeltaY)
				if lines != 0 {
					m.sidebarOffset = max(0, min(m.sidebarOffset+lines, m.sidebarMaxOffsetVal))
					m.sidebarScrollbarSeq++
					m.sidebarScrollbarVisible = true
					cmds = append(cmds, sidebarScrollbarHideCmd(m.sidebarScrollbarSeq))
				}
				break
			}
			if msg.DeltaX != 0 {
				m.chat.ScrollSelectedShellHorizontal(int(msg.DeltaX))
			}
			lines := int(msg.DeltaY)
			if lines == 0 {
				break
			}
			if cmd := m.chat.ScrollByAndAnimate(lines); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if !m.chat.SelectedItemInView() {
				if lines < 0 {
					m.chat.SelectPrev()
				} else if m.chat.AtBottom() {
					m.chat.SelectLast()
				} else {
					m.chat.SelectNext()
				}
				if cmd := m.chat.ScrollToSelectedAndAnimate(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
	case bannerFrameMsg:
		// Drop ticks from a superseded chain.
		if msg.gen == m.bannerGen {
			delay := bannerIdleDelay
			if m.bannerAnimating() {
				m.bannerFrame++
				delay = time.Second / bannerFPS
			}
			cmds = append(cmds, bannerTick(m.bannerGen, delay))
		}
	case anim.StepMsg:
		if m.state == uiChat {
			if cmd := m.chat.Animate(msg); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if m.chat.Follow() {
				if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
	case scrollbarHideMsg:
		if m.state == uiChat {
			m.chat.HideScrollbar(msg.seq)
		}
	case chatWarmMsg:
		// A resize has settled; warm the message cache one batch at a time
		// so the scrollbar recompute never blocks the UI thread.
		if m.state == uiChat {
			cmd, done := m.chat.WarmStep(msg.seq)
			if cmd != nil {
				cmds = append(cmds, cmd)
			} else if done {
				// Heights are cached now, so the final layout pass (scrollbar
				// reservation) is cheap.
				m.updateLayoutAndSize()
			}
		}
	case sidebarScrollbarHideMsg:
		// Never pull the bar out from under a drag that is holding it.
		if msg.seq == m.sidebarScrollbarSeq && m.focus != uiFocusSidebar && !m.sidebarScrollbarDrag {
			m.sidebarScrollbarVisible = false
		}
	case spinner.TickMsg:
		if m.dialog.HasDialogs() {
			// route to dialog
			if cmd := m.handleDialogMsg(msg); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if m.state == uiChat && m.hasSession() && m.todoIsSpinning && (hasInProgressTodo(m.session.Todos) || m.swarmActive) {
			var cmd tea.Cmd
			m.todoSpinner, cmd = m.todoSpinner.Update(msg)
			if cmd != nil {
				m.renderPills()
				cmds = append(cmds, cmd)
			}
		}

	case tea.KeyPressMsg:
		if cmd := m.handleKeyPressMsg(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case tea.PasteMsg:
		if m.activeInline != nil && m.focus == uiFocusEditor {
			if p, ok := m.activeInline.(dialog.PasteableEditor); ok {
				if cmd := p.HandlePaste(msg); cmd != nil {
					cmds = append(cmds, cmd)
				}
				return m, tea.Batch(cmds...)
			}
		}
		if cmd := m.handlePasteMsg(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case openEditorMsg:
		prevHeight := m.textarea.Height()
		m.textarea.SetValue(msg.Text)
		m.textarea.MoveToEnd()
		m.syncBangModeFromTextarea()
		cmds = append(cmds, m.updateTextareaWithPrevHeight(msg, prevHeight))
	case shellStreamMsg:
		if item := m.chat.MessageItem(msg.PendingID); item != nil {
			if shellItem, ok := item.(*chat.ShellItem); ok {
				shellItem.AppendOutput(msg.Chunk)
				if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
		// Continue draining the stream channel.
		if msg.streamCh != nil {
			ch := msg.streamCh
			pid := msg.PendingID
			cmds = append(cmds, func() tea.Msg {
				chunk, ok := <-ch
				if !ok {
					return nil
				}
				return shellStreamMsg{PendingID: pid, Chunk: chunk, streamCh: ch}
			})
		}
	case shellResultMsg:
		// Clear the bang cancel func — command is done.
		if m.bangCancel != nil {
			m.bangCancel()
			m.bangCancel = nil
		}
		// Complete the pending shell item if it exists, otherwise create a new one.
		completed := false
		if msg.PendingID != "" {
			if item := m.chat.MessageItem(msg.PendingID); item != nil {
				if shellItem, ok := item.(*chat.ShellItem); ok {
					shellItem.Complete(msg.Output, msg.ExitCode)
					if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
						cmds = append(cmds, cmd)
					}
					completed = true
				}
			}
		}
		if !completed {
			item := chat.NewShellItem(m.com.Styles, msg.Command, msg.Output, msg.ExitCode)
			m.chat.AppendMessages(item)
			if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		cmds = append(cmds, m.loadPromptHistory())
	case util.InfoMsg:
		if msg.Type == util.InfoTypeError {
			slog.Error(m.com.Text("Error reported"), "error", msg.Msg)
		}
		m.status.SetInfoMsg(msg)
		ttl := msg.TTL
		if ttl <= 0 {
			ttl = DefaultStatusTTL
		}
		cmds = append(cmds, clearInfoMsgCmd(ttl))
	case app.UpdateAvailableMsg:
		text := fmt.Sprintf(m.com.Text("ATLAS-AGENT update available: v%s → v%s. Press U to update or run 'atlas-agent update'."), msg.CurrentVersion, msg.LatestVersion)
		if msg.IsDevelopment {
			text = fmt.Sprintf(m.com.Text("This is a development version of ATLAS-AGENT. The latest version is v%s. Run 'atlas-agent update' to upgrade."), msg.LatestVersion)
		}
		ttl := 30 * time.Second
		m.status.SetInfoMsg(util.InfoMsg{
			Type: util.InfoTypeUpdate,
			Msg:  text,
			TTL:  ttl,
		})
		// Track the banner so the keyboard handler can intercept the
		// "u" keypress while it is on screen.
		m.pendingUpdate = &msg
		cmds = append(cmds, clearInfoMsgCmd(ttl))
	case workspace.ConnectionEvent:
		cmds = append(cmds, m.handleConnectionEvent(msg)...)
	case util.ClearStatusMsg:
		m.status.ClearInfoMsg()
		m.pendingUpdate = nil
		m.refreshVoiceStatus()
	case completions.CompletionItemsLoadedMsg:
		if m.completionsOpen {
			m.completions.SetItems(msg.Files, msg.Resources)
		}
	case uv.KittyGraphicsEvent:
		if !bytes.HasPrefix(msg.Payload, []byte("OK")) {
			slog.Warn("Unexpected Kitty graphics response",
				"response", string(msg.Payload),
				"options", msg.Options)
		}
	case dialog.RemoteTick:
		if d := m.remoteDialog(); d != nil {
			if cmd := m.dispatchDialogAction(d.HandleMsg(msg)); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case supportChangedMsg:
		cmds = append(cmds, m.handleSupportChanged())
	case dialog.SupportTick, dialog.SupportDone:
		if d := m.supportDialog(); d != nil {
			if cmd := m.dispatchDialogAction(d.HandleMsg(msg)); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case dialog.IntegrationsTick, dialog.IntegrationsLoaded, dialog.IntegrationsDone:
		if d := m.integrationsDialog(); d != nil {
			if cmd := m.dispatchDialogAction(d.HandleMsg(msg)); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case dialog.AppsTick, dialog.AppsLoaded, dialog.AppsDone:
		if d := m.appsDialog(); d != nil {
			if cmd := m.dispatchDialogAction(d.HandleMsg(msg)); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	case dialog.ActionMCPAuthStarted:
		cmds = append(cmds, m.authenticateMCP(msg.Ctx, msg.Name))
	case dialog.ActionMCPAuthComplete, dialog.ActionMCPAuthErrored:
		if m.dialog.HasDialogs() {
			if cmd := m.handleDialogMsg(msg); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	default:
		if m.dialog.HasDialogs() {
			if cmd := m.handleDialogMsg(msg); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	}

	// This logic gets triggered on any message type, but should it?
	switch m.focus {
	case uiFocusMain:
	case uiFocusEditor:
		// Textarea placeholder logic
		if m.bangMode {
			m.textarea.Placeholder = m.com.Text("Run a shell command")
		} else if m.isAgentBusy() {
			m.textarea.Placeholder = m.workingPlaceholder
		} else {
			m.textarea.Placeholder = m.readyPlaceholder
		}
		if !m.bangMode {
			switch m.permissionModeCached() {
			case permission.ModeBypass:
				m.textarea.Placeholder = m.com.Text("Yolo mode!")
			case permission.ModePlan:
				m.textarea.Placeholder = m.com.Text("Plan mode (read-only)")
			case permission.ModeAutoAcceptEdits:
				m.textarea.Placeholder = m.com.Text("Auto-accept edits")
			}
			// While the agent is working, tell the user how their typing
			// will be delivered — this is the only place the distinction
			// between steer and queue is advertised.
			if m.isAgentBusy() {
				m.textarea.Placeholder += m.com.Text("  ·  enter steers · alt+enter queues")
			}
		}
	}

	// TTL backstop: schedule an off-thread re-probe for any memoized
	// workspace state that has gone stale. Never does IO on this
	// goroutine.
	cmds = append(cmds, m.staleWorkspaceRefreshCmds()...)

	// at this point this can only handle [message.Attachment] message, and we
	// should return all cmds anyway.
	_ = m.attachments.Update(msg)
	return m, tea.Batch(cmds...)
}

// setSessionMessages sets the messages for the current session in the chat
func (m *UI) setSessionMessages(msgs []message.Message) tea.Cmd {
	for _, msg := range msgs {
		m.reconcileFirstPrompt(msg)
	}
	m.sessionMessages = msgs
	m.resetChatSearch()
	var cmds []tea.Cmd
	// Build tool result map to link tool calls with their results
	msgPtrs := make([]*message.Message, len(msgs))
	for i := range msgs {
		msgPtrs[i] = &msgs[i]
	}
	toolResultMap := chat.BuildToolResultMap(msgPtrs)
	if len(msgPtrs) > 0 {
		m.lastUserMessageTime = msgPtrs[0].CreatedAt
	}

	// Add messages to chat with linked tool results
	items := make([]chat.MessageItem, 0, len(msgs)*2)
	for _, msg := range msgPtrs {
		switch msg.Role {
		case message.User:
			m.lastUserMessageTime = msg.CreatedAt
			items = append(items, chat.ExtractMessageItems(m.com.Styles, msg, toolResultMap, m.com.Workspace.WorkingDir(), m.caps)...)
		case message.Assistant:
			items = append(items, chat.ExtractMessageItems(m.com.Styles, msg, toolResultMap, m.com.Workspace.WorkingDir(), m.caps)...)
			if msg.FinishPart() != nil && msg.FinishPart().Reason == message.FinishReasonEndTurn {
				infoItem := chat.NewAssistantInfoItem(m.com.Styles, msg, m.com.Config(), time.Unix(m.lastUserMessageTime, 0))
				items = append(items, infoItem)
			}
		default:
			items = append(items, chat.ExtractMessageItems(m.com.Styles, msg, toolResultMap, m.com.Workspace.WorkingDir(), m.caps)...)
		}
	}

	// Load nested tool calls for agent/agentic_fetch tools.
	m.loadNestedToolCalls(items)

	// If the user switches between sessions while the agent is working we
	// want to make sure the animations are shown. Gate on the agent actually
	// being busy: a session that was killed mid-generation can persist an
	// assistant message with no Finish part, which still reports isSpinning()
	// even though nothing is running. Starting animations for it here would
	// leave a ghost "working" spinner (and a second one alongside any tool
	// spinner) after the session is reloaded.
	if m.isAgentBusy() {
		for _, item := range items {
			if animatable, ok := item.(chat.Animatable); ok {
				if cmd := animatable.StartAnimation(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
	}

	if cmd := m.chat.SetMessages(items...); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.chat.RestartPausedVisibleAnimations(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.chat.SelectLast()
	if cmd := m.restoreFirstPromptPreview(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Sequence(cmds...)
}

// handleConnectionEvent reports the health of the client-server link and,
// once it recovers, reloads the open session. A reload is always needed
// after a degraded episode: events published while the stream was down are
// gone, and if the workspace itself was re-created any run died with it.
func (m *UI) handleConnectionEvent(msg workspace.ConnectionEvent) []tea.Cmd {
	info := util.InfoMsg{
		Type: util.InfoTypeWarn,
		Msg:  m.com.Text("Lost connection to the ATLAS-AGENT server — reconnecting…"),
		TTL:  30 * time.Second,
	}
	switch msg.State {
	case workspace.ConnectionDegraded:
		slog.Warn(m.com.Text("Server connection degraded"), "error", msg.Err, "stuck", msg.Stuck)
		if msg.Stuck {
			info.Type = util.InfoTypeError
			info.Msg = m.com.Text("Can't restore the connection to the ATLAS-AGENT server. Restart ATLAS-AGENT to recover.")
			info.TTL = time.Minute
		}
	case workspace.ConnectionRecovered:
		info = util.InfoMsg{
			Type: util.InfoTypeSuccess,
			Msg:  m.com.Text("Reconnected to the ATLAS-AGENT server."),
			TTL:  DefaultStatusTTL,
		}
	}
	m.status.SetInfoMsg(info)
	cmds := []tea.Cmd{clearInfoMsgCmd(info.TTL)}
	if msg.State == workspace.ConnectionRecovered && m.session != nil {
		cmds = append(cmds, m.loadSession(m.session.ID))
	}
	return cmds
}

// loadNestedToolCalls recursively loads nested tool calls for agent/agentic_fetch tools.
func (m *UI) loadNestedToolCalls(items []chat.MessageItem) {
	for _, item := range items {
		nestedContainer, ok := item.(chat.NestedToolContainer)
		if !ok {
			continue
		}
		toolItem, ok := item.(chat.ToolMessageItem)
		if !ok {
			continue
		}

		tc := toolItem.ToolCall()
		messageID := toolItem.MessageID()

		// Get the agent tool session ID.
		agentSessionID := m.com.Workspace.CreateAgentToolSessionID(messageID, tc.ID)

		// Fetch nested messages.
		nestedMsgs, err := m.com.Workspace.ListMessages(context.Background(), agentSessionID)
		if err != nil || len(nestedMsgs) == 0 {
			continue
		}

		// Build tool result map for nested messages.
		nestedMsgPtrs := make([]*message.Message, len(nestedMsgs))
		for i := range nestedMsgs {
			nestedMsgPtrs[i] = &nestedMsgs[i]
		}
		nestedToolResultMap := chat.BuildToolResultMap(nestedMsgPtrs)

		// Extract nested tool items.
		var nestedTools []chat.ToolMessageItem
		for _, nestedMsg := range nestedMsgPtrs {
			nestedItems := chat.ExtractMessageItems(m.com.Styles, nestedMsg, nestedToolResultMap, m.com.Workspace.WorkingDir(), m.caps)
			for _, nestedItem := range nestedItems {
				if nestedToolItem, ok := nestedItem.(chat.ToolMessageItem); ok {
					// Mark nested tools as simple (compact) rendering.
					if simplifiable, ok := nestedToolItem.(chat.Compactable); ok {
						simplifiable.SetCompact(true)
					}
					nestedTools = append(nestedTools, nestedToolItem)
				}
			}
		}

		// Recursively load nested tool calls for any agent tools within.
		nestedMessageItems := make([]chat.MessageItem, len(nestedTools))
		for i, nt := range nestedTools {
			nestedMessageItems[i] = nt
		}
		m.loadNestedToolCalls(nestedMessageItems)

		// Set nested tools on the parent.
		nestedContainer.SetNestedTools(nestedTools)
	}
}

// appendSessionMessage appends a new message to the current session in the chat
// if the message is a tool result it will update the corresponding tool call message
func (m *UI) appendSessionMessage(msg message.Message) tea.Cmd {
	var cmds []tea.Cmd

	existing := m.chat.MessageItem(msg.ID)
	if existing != nil {
		// message already exists, skip
		return nil
	}
	// A message loaded with the session can arrive again as a late
	// created event, as the copies a rewind makes do. One with only tool
	// calls has no item of its own, so check the loaded messages too, or
	// its tools would be appended to the end of the chat a second time.
	if slices.ContainsFunc(m.sessionMessages, func(loaded message.Message) bool { return loaded.ID == msg.ID }) {
		return nil
	}
	m.reconcileFirstPrompt(msg)
	m.sessionMessages = append(m.sessionMessages, msg)

	switch msg.Role {
	case message.User:
		// Shell commands are rendered live via shellResultMsg; skip
		// the persisted duplicate.
		hasShellCmd := false
		for _, part := range msg.Parts {
			if _, ok := part.(message.ShellCommand); ok {
				hasShellCmd = true
				break
			}
		}
		if hasShellCmd {
			return nil
		}
		m.lastUserMessageTime = msg.CreatedAt
		items := chat.ExtractMessageItems(m.com.Styles, &msg, nil, m.com.Workspace.WorkingDir(), m.caps)
		for _, item := range items {
			if animatable, ok := item.(chat.Animatable); ok {
				if cmd := animatable.StartAnimation(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
		m.chat.AppendMessages(items...)
		if cmd := m.restoreFirstPromptPreview(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case message.Assistant:
		items := chat.ExtractMessageItems(m.com.Styles, &msg, nil, m.com.Workspace.WorkingDir(), m.caps)
		for _, item := range items {
			// This message just arrived live (as opposed to being
			// replayed from history on session load) — start its
			// entrance pulse before StartAnimation so the pulse tick
			// chain kicks off immediately.
			if fresh, ok := item.(chat.Freshenable); ok {
				fresh.MarkJustArrived()
			}
			if animatable, ok := item.(chat.Animatable); ok {
				if cmd := animatable.StartAnimation(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
		m.chat.AppendMessages(items...)
		if m.chat.Follow() {
			if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if msg.FinishPart() != nil && msg.FinishPart().Reason == message.FinishReasonEndTurn {
			infoItem := chat.NewAssistantInfoItem(m.com.Styles, &msg, m.com.Config(), time.Unix(m.lastUserMessageTime, 0))
			m.chat.AppendMessages(infoItem)
			if m.chat.Follow() {
				if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
		}
	case message.Tool:
		for _, tr := range msg.ToolResults() {
			toolItem := m.chat.MessageItem(tr.ToolCallID)
			if toolItem == nil {
				// we should have an item!
				continue
			}
			if toolMsgItem, ok := toolItem.(chat.ToolMessageItem); ok {
				toolMsgItem.SetResult(&tr)
				if m.chat.Follow() {
					if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			}
		}
	}
	return tea.Sequence(cmds...)
}

func (m *UI) handleClickFocus(msg tea.MouseClickMsg) (cmd tea.Cmd) {
	switch {
	case m.state != uiChat:
		return nil
	case m.focus != uiFocusSidebar && image.Pt(msg.X, msg.Y).In(m.layout.sidebar) && m.sidebarScrollable:
		m.focus = uiFocusSidebar
		m.textarea.Blur()
		m.chat.Blur()
		return nil
	case m.focus != uiFocusEditor && image.Pt(msg.X, msg.Y).In(m.layout.editor):
		m.focus = uiFocusEditor
		if m.activeInline != nil {
			m.activeInline.SetFocused(true)
		} else {
			cmd = m.textarea.Focus()
		}
		m.sidebarScrollbarVisible = false
		m.chat.Blur()
	case m.focus != uiFocusMain && image.Pt(msg.X, msg.Y).In(m.layout.main):
		m.focus = uiFocusMain
		m.sidebarScrollbarVisible = false
		m.textarea.Blur()
		m.chat.Focus()
	}
	return cmd
}

// updateSessionMessage updates an existing message in the current session in
// the chat when an assistant message is updated it may include updated tool
// calls as well that is why we need to handle creating/updating each tool call
// message too.
func (m *UI) updateSessionMessage(msg message.Message) tea.Cmd {
	for i := range m.sessionMessages {
		if m.sessionMessages[i].ID == msg.ID {
			m.sessionMessages[i] = msg
			break
		}
	}

	var cmds []tea.Cmd
	existingItem := m.chat.MessageItem(msg.ID)

	if existingItem != nil {
		if assistantItem, ok := existingItem.(*chat.AssistantMessageItem); ok {
			// SetMessage returns a StartAnimation Cmd when the message
			// transitions back to spinning (e.g. its streamed content was
			// reset for a retry). Propagate it so the spinner re-arms
			// instead of freezing.
			if cmd := assistantItem.SetMessage(&msg); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	}

	shouldRenderAssistant := chat.ShouldRenderAssistantMessage(&msg)
	isEndTurn := msg.FinishPart() != nil && msg.FinishPart().Reason == message.FinishReasonEndTurn
	// If the message of the assistant does not have any response just tool
	// calls we need to remove it, but keep the info item for end-of-turn
	// renders so the footer (model/provider/duration) remains visible when,
	// for example, a hook halts the turn.
	if !shouldRenderAssistant && len(msg.ToolCalls()) > 0 && existingItem != nil {
		m.chat.RemoveMessage(msg.ID)
		if !isEndTurn {
			if infoItem := m.chat.MessageItem(chat.AssistantInfoID(msg.ID)); infoItem != nil {
				m.chat.RemoveMessage(chat.AssistantInfoID(msg.ID))
			}
		}
	}

	if isEndTurn {
		if infoItem := m.chat.MessageItem(chat.AssistantInfoID(msg.ID)); infoItem == nil {
			newInfoItem := chat.NewAssistantInfoItem(m.com.Styles, &msg, m.com.Config(), time.Unix(m.lastUserMessageTime, 0))
			m.chat.AppendMessages(newInfoItem)
		}
	}

	var items []chat.MessageItem
	for _, tc := range msg.ToolCalls() {
		existingToolItem := m.chat.MessageItem(tc.ID)
		if toolItem, ok := existingToolItem.(chat.ToolMessageItem); ok {
			existingToolCall := toolItem.ToolCall()
			// only update if finished state changed or input changed
			// to avoid clearing the cache
			if (tc.Finished && !existingToolCall.Finished) || tc.Input != existingToolCall.Input {
				toolItem.SetToolCall(tc)
			}
		}
		if existingToolItem == nil {
			items = append(items, chat.NewToolMessageItem(m.com.Styles, msg.ID, tc, nil, false, m.com.Workspace.WorkingDir()))
		}
	}

	for _, item := range items {
		if animatable, ok := item.(chat.Animatable); ok {
			if cmd := animatable.StartAnimation(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	}

	m.chat.AppendMessages(items...)
	if m.chat.Follow() {
		if cmd := m.chat.ScrollToBottomAndSelectLast(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return tea.Sequence(cmds...)
}

// handleChildSessionMessage handles messages from child sessions (agent tools).
func (m *UI) handleChildSessionMessage(event pubsub.Event[message.Message]) tea.Cmd {
	var cmds []tea.Cmd

	// Only process messages with tool calls or results.
	if len(event.Payload.ToolCalls()) == 0 && len(event.Payload.ToolResults()) == 0 {
		return nil
	}

	// Check if this is an agent tool session and parse it.
	childSessionID := event.Payload.SessionID
	_, toolCallID, ok := m.com.Workspace.ParseAgentToolSessionID(childSessionID)
	if !ok {
		return nil
	}

	// Find the parent agent tool item.
	var agentItem chat.NestedToolContainer
	for i := 0; i < m.chat.Len(); i++ {
		item := m.chat.MessageItem(toolCallID)
		if item == nil {
			continue
		}
		if agent, ok := item.(chat.NestedToolContainer); ok {
			if toolMessageItem, ok := item.(chat.ToolMessageItem); ok {
				if toolMessageItem.ToolCall().ID == toolCallID {
					// Verify this agent belongs to the correct parent message.
					// We can't directly check parentMessageID on the item, so we trust the session parsing.
					agentItem = agent
					break
				}
			}
		}
	}

	if agentItem == nil {
		return nil
	}

	// Get existing nested tools.
	nestedTools := agentItem.NestedTools()

	// Update or create nested tool calls.
	for _, tc := range event.Payload.ToolCalls() {
		found := false
		for _, existingTool := range nestedTools {
			if existingTool.ToolCall().ID == tc.ID {
				existingTool.SetToolCall(tc)
				found = true
				break
			}
		}
		if !found {
			// Create a new nested tool item.
			nestedItem := chat.NewToolMessageItem(m.com.Styles, event.Payload.ID, tc, nil, false, m.com.Workspace.WorkingDir())
			if simplifiable, ok := nestedItem.(chat.Compactable); ok {
				simplifiable.SetCompact(true)
			}
			if animatable, ok := nestedItem.(chat.Animatable); ok {
				if cmd := animatable.StartAnimation(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			nestedTools = append(nestedTools, nestedItem)
		}
	}

	// Update nested tool results.
	for _, tr := range event.Payload.ToolResults() {
		for _, nestedTool := range nestedTools {
			if nestedTool.ToolCall().ID == tr.ToolCallID {
				nestedTool.SetResult(&tr)
				break
			}
		}
	}

	// Update the agent item with the new nested tools.
	agentItem.SetNestedTools(nestedTools)

	// Update the chat so it updates the index map for animations to work as expected
	m.chat.UpdateNestedToolIDs(toolCallID)

	if m.chat.Follow() {
		if cmd := m.chat.ScrollToBottomAndSelectLast(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return tea.Sequence(cmds...)
}

func (m *UI) handleDialogMsg(msg tea.Msg) tea.Cmd {
	action := m.dialog.Update(msg)
	if action == nil {
		return nil
	}
	return m.dispatchDialogAction(action)
}

// dispatchDialogAction processes an [dialog.Action] regardless of where
// it came from: a dialog's own HandleMsg (via handleDialogMsg above), or
// a source with no open Dialog on the overlay stack at all -- the "/"
// inline completion popup runs a selected command's action straight
// through here, the same action a click in the full palette would have
// produced.
func (m *UI) dispatchDialogAction(action dialog.Action) tea.Cmd {
	var cmds []tea.Cmd
	isOnboarding := m.state == uiOnboarding

	switch msg := action.(type) {
	// Generic dialog messages
	case dialog.ActionClose:
		if isOnboarding && m.dialog.ContainsDialog(dialog.ModelsID) {
			break
		}

		if m.dialog.ContainsDialog(dialog.FilePickerID) {
			defer fimage.ResetCache()
		}

		m.dialog.CloseFrontDialog()

		if isOnboarding {
			if cmd := m.openModelsDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}

		if m.focus == uiFocusEditor {
			cmds = append(cmds, m.textarea.Focus())
		}
	case dialog.ActionCmd:
		if msg.Cmd != nil {
			cmds = append(cmds, msg.Cmd)
		}

	// Session dialog messages.
	case dialog.ActionSelectSession:
		m.dialog.CloseDialog(dialog.SessionsID)
		m.previousSessionID = ""
		cmds = append(cmds, m.loadSession(msg.Session.ID))

	// Session search dialog: run the content search off-thread, then open
	// the results dialog.
	case dialog.ActionSearchSessions:
		m.dialog.CloseDialog(dialog.SessionSearchID)
		ws := m.com.Workspace
		query := msg.Query
		cmds = append(cmds, func() tea.Msg {
			sessions, err := ws.SearchSessions(context.Background(), query)
			if err != nil {
				return util.ReportError(err)()
			}
			return sessionSearchResultsMsg{query: query, sessions: sessions}
		})

	// Prompt history dialog.
	case dialog.ActionSelectPromptHistory:
		m.dialog.CloseDialog(dialog.PromptHistoryID)
		m.textarea.SetValue(msg.Text)
		if m.focus != uiFocusEditor {
			m.focus = uiFocusEditor
			cmds = append(cmds, m.textarea.Focus())
		}

	// Snippets dialog.
	case dialog.ActionInsertSnippet:
		m.dialog.CloseDialog(dialog.SnippetsID)
		m.textarea.SetValue(msg.Text)
		if m.focus != uiFocusEditor {
			m.focus = uiFocusEditor
			cmds = append(cmds, m.textarea.Focus())
		}
	case dialog.ActionSaveSnippet:
		snippets, err := loadSnippets()
		if err != nil {
			cmds = append(cmds, util.ReportError(err))
			break
		}
		snippets = append(snippets, dialog.Snippet(msg))
		if err := saveSnippetsFile(snippets); err != nil {
			cmds = append(cmds, util.ReportError(err))
			break
		}
		m.dialog.CloseDialog(dialog.SnippetsID)
		cmds = append(cmds, util.ReportInfo(m.com.Text("Snippet saved: ")+msg.Name))
	case dialog.ActionDeleteSnippet:
		snippets, err := loadSnippets()
		if err != nil {
			cmds = append(cmds, util.ReportError(err))
			break
		}
		if msg.Index < 0 || msg.Index >= len(snippets) {
			break
		}
		removed := snippets[msg.Index].Name
		snippets = append(snippets[:msg.Index], snippets[msg.Index+1:]...)
		if err := saveSnippetsFile(snippets); err != nil {
			cmds = append(cmds, util.ReportError(err))
			break
		}
		m.dialog.CloseDialog(dialog.SnippetsID)
		m.dialog.OpenDialog(dialog.NewSnippets(m.com, snippets, m.textarea.Value()))
		cmds = append(cmds, util.ReportInfo(m.com.Text("Snippet deleted: ")+removed))

	// Files dialog: open the picked file's cumulative session diff.
	case dialog.ActionOpenFileDiff:
		m.dialog.CloseDialog(dialog.FilesID)
		m.dialog.OpenDialog(dialog.NewFileDiff(m.com, msg.Entry.Path, msg.Entry.Before, msg.Entry.After, msg.Entry.Additions, msg.Entry.Deletions))
	case dialog.ActionReviewLine:
		m.dialog.CloseDialog(dialog.FileDiffID)
		if cmd := m.beginWorkflowFeedback(msg.Path, msg.Line); cmd != nil {
			cmds = append(cmds, cmd)
		}

	// Chat search dialog: run the query and jump to a match.
	case dialog.ActionChatSearch:
		m.dialog.CloseDialog(dialog.ChatSearchID)
		if cmd := m.runChatSearch(msg.Query); cmd != nil {
			cmds = append(cmds, cmd)
		}

	// Jobs/Agent Hub dialogs: jump into a sub-agent's session to watch or
	// review it.
	case dialog.ActionViewSession:
		m.dialog.CloseDialog(dialog.JobsID)
		m.dialog.CloseDialog(dialog.AgentHubID)
		if m.hasSession() && m.session.ID != msg.SessionID {
			m.previousSessionID = m.session.ID
		}
		cmds = append(cmds, m.loadSession(msg.SessionID))

	// Rewind dialog messages.
	case dialog.ActionRewindApplied:
		m.dialog.CloseDialog(dialog.RewindID)
		cmds = append(cmds, m.loadSession(msg.Result.Session.ID))
		cmds = append(cmds, util.ReportInfo(fmt.Sprintf(
			m.com.Text("Rewound: %d file(s) restored, %d deleted"),
			msg.Result.FilesWritten, msg.Result.FilesDeleted,
		)))

	// Open dialog message.
	case dialog.ActionOpenDialog:
		m.dialog.CloseDialog(dialog.CommandsID)
		if cmd := m.openDialog(msg.DialogID); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case dialog.ActionOpenModelsPicker:
		m.dialog.CloseDialog(dialog.CommandsID)
		if cmd := m.openModelsDialog(msg.ModelType); cmd != nil {
			cmds = append(cmds, cmd)
		}

	// Command dialog messages.
	case dialog.ActionSpecApprove:
		cmds = append(cmds, m.approveSpec(msg.Stage, msg.Digest))
	case dialog.ActionSpecEdit:
		cmds = append(cmds, m.editSpec(msg.Stage))
	case dialog.ActionSpecReject:
		m.dialog.CloseDialog(dialog.SpecID)
		cmds = append(cmds, util.ReportInfo(m.com.Text("Specification stage rejected; revise it before implementation.")))
	case dialog.ActionCycleTheme:
		cmds = append(cmds, m.cycleTheme())
	case dialog.ActionToggleYoloMode:
		m.toggleYoloMode()
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionToggleComputerUse:
		m.dialog.CloseDialog(dialog.CommandsID)
		cmds = append(cmds, m.toggleComputerUse)
	case dialog.ActionScreenMark:
		m.dialog.CloseDialog(dialog.CommandsID)
		cmds = append(cmds, m.screenMarkCmd())
	case dialog.ActionOpenMobile:
		m.dialog.CloseDialog(dialog.CommandsID)
		cmds = append(cmds, m.openMobile())
	case dialog.ActionStopMobile:
		m.dialog.CloseDialog(dialog.MobileID)
		cmds = append(cmds, m.stopMobile())
	case dialog.ActionOpenRemote:
		cmds = append(cmds, m.openRemote())
	case dialog.ActionOpenIntegrations:
		cmds = append(cmds, m.openIntegrations())
	case dialog.ActionOpenSupport:
		cmds = append(cmds, m.openSupport())
	case dialog.ActionIntegrationsMCPLogin:
		cmds = append(cmds, m.integrationsMCPLogin(msg.Name))
	case dialog.ActionOpenApps:
		cmds = append(cmds, m.openApps(msg.AppID))
	case dialog.ActionAppsCreate:
		cmds = append(cmds, m.createApp(msg.Request))
	case dialog.ActionAppsUpdate:
		cmds = append(cmds, m.updateApp(msg.ID, msg.Request))
	case dialog.ActionAppsOpenURL:
		cmds = append(cmds, m.openAppURL(msg.URL))
	case dialog.ActionResumeInteraction:
		m.dialog.CloseDialog(dialog.CommandsID)
		cmds = append(cmds, m.resumeInteraction())
	case dialog.ActionRemoteSaveProfile:
		cmds = append(cmds, m.saveRemoteProfile(msg.Draft))
	case dialog.ActionRemoteSetActive:
		cmds = append(cmds, m.setRemoteActive(msg.ID))
	case dialog.ActionRemoteDeleteProfile:
		cmds = append(cmds, m.deleteRemoteProfile(msg.ID))
	case dialog.ActionRemoteEnable:
		cmds = append(cmds, m.enableRemote(msg.ID))
	case dialog.ActionRemoteDisable:
		cmds = append(cmds, m.disableRemote())
	case dialog.ActionRemotePair:
		cmds = append(cmds, m.pairRemote())
	case dialog.ActionRemoteLAN:
		if msg.Address == "" {
			cmds = append(cmds, m.discoverHomeNetwork())
		} else {
			cmds = append(cmds, m.startHomeNetwork(msg.Address))
		}
	case dialog.ActionRemoteFunnel:
		cmds = append(cmds, m.startFunnel(false))
	case dialog.ActionRemoteFunnelStop:
		cmds = append(cmds, m.stopFunnel())
	case dialog.ActionRemoteFunnelCheck:
		cmds = append(cmds, m.checkFunnel())
	case dialog.ActionRemoteFunnelTask:
		cmds = append(cmds, m.runFunnelTask(msg.Task))
	case dialog.ActionRemoteFunnelOpen:
		cmds = append(cmds, m.openFunnelPage(msg.URL))
	case dialog.ActionRemoteBrowserHelp:
		cmds = append(cmds, m.remoteBrowserHelp())
	case dialog.ActionRemoteImportDraft:
		cmds = append(cmds, m.importRemoteDraft())
	case dialog.ActionCyclePermissionMode:
		mode := m.cyclePermissionMode()
		cmds = append(cmds, util.ReportInfo(m.com.Text("Permission mode: ")+permissionModeLabel(mode)))
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionSelectNotificationStyle:
		cfg := m.com.Config()
		if cfg != nil && cfg.Options != nil {
			cfg.Options.Notifications = msg.Style
			if err := m.com.Workspace.SetConfigField(config.ScopeGlobal, "options.notifications", msg.Style); err != nil {
				cmds = append(cmds, util.ReportError(err))
			} else {
				cmds = append(cmds, util.CmdHandler(util.NewInfoMsg(m.com.Text("Notifications set to: ")+msg.Style)))
			}
			// Reinitialize notification backend with new style.
			m.notifyBackend = selectNotificationBackend(m.caps, cfg)
		}
		m.dialog.CloseDialog(dialog.NotificationsID)
	case dialog.ActionSelectLanguage:
		cmds = append(cmds, m.saveLanguage(msg.Code))
	case dialog.ActionNewSession:
		if m.isAgentBusy() {
			cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait before starting a new session...")))
			break
		}
		if cmd := m.newSession(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionSummarize:
		if m.isAgentBusy() {
			cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait before summarizing session...")))
			break
		}
		cmds = append(cmds, func() tea.Msg {
			err := m.com.Workspace.AgentSummarize(context.Background(), msg.SessionID)
			if err != nil {
				return util.ReportError(err)()
			}
			return nil
		})
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionHandoff:
		if m.isAgentBusy() {
			cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait before handing off the session...")))
			break
		}
		cmds = append(cmds, m.createSessionHandoff(msg.SessionID))
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionFreshSession:
		// Unlike ActionSummarize, this deliberately does not wait for an
		// idle agent -- a stuck or stale session is exactly the case
		// this exists to recover from. Cancel whatever is running (a
		// no-op if nothing is), then reload the session's messages from
		// the backend so the chat view resyncs with the source of
		// truth, the same reload a session switch already does.
		m.com.Workspace.AgentCancel(msg.SessionID)
		cmds = append(cmds, m.loadSession(msg.SessionID))
		cmds = append(cmds, util.ReportInfo(m.com.Text("Session refreshed.")))
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionInterruptWithCorrection:
		if cmd := m.interruptWithCorrection(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		m.dialog.CloseDialog(dialog.CommandsID)

	// Model roles, model fallbacks, and subagent management dialogs:
	// list -> Arguments form -> save/delete, and (subagents only) ->
	// $EDITOR for the instructions body. See model_management.go.
	case dialog.ActionOpenModelRoleForm:
		if cmd := m.handleOpenModelRoleForm(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSaveModelRole:
		if cmd := m.handleSaveModelRole(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionOpenFallbackEntryForm:
		if cmd := m.handleOpenFallbackEntryForm(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSaveFallbackEntry:
		if cmd := m.handleSaveFallbackEntry(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionOpenFallbackCooldownForm:
		if cmd := m.handleOpenFallbackCooldownForm(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSaveFallbackCooldown:
		if cmd := m.handleSaveFallbackCooldown(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionBackToPreviousSession:
		m.dialog.CloseDialog(dialog.CommandsID)
		if cmd := m.backToPreviousSession(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSaveUsageProfile:
		if cmd := m.handleSaveUsageProfile(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionShowSideQuestionHelp:
		if cmd := m.handleShowSideQuestionHelp(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionDismissSideQuestion:
		m.dismissSideQuestion()
	case dialog.ActionCopySideQuestion:
		clipboard.WriteText(msg.Text)
		cmds = append(cmds, util.ReportInfo(m.com.Text("Copied the answer.")))
	case dialog.ActionForkSideQuestion:
		if cmd := m.forkSideQuestion(msg.Question); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionShowGoal:
		if cmd := m.handleShowGoal(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionShowSwarm:
		if cmd := m.handleShowSwarm(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionToggleSage:
		cfg := m.com.Config()
		enabled := cfg != nil && cfg.Sage.Enabled
		cmds = append(cmds, m.setSageEnabled(!enabled))
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionReview:
		cmds = append(cmds, m.handleReviewAction(msg))
	case dialog.ActionOpenAutoCompactThresholdForm:
		if cmd := m.handleOpenAutoCompactThresholdForm(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSaveAutoCompactThreshold:
		if cmd := m.handleSaveAutoCompactThreshold(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionOpenSubagentForm:
		if cmd := m.handleOpenSubagentForm(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSaveSubagentMeta:
		if cmd := m.handleSaveSubagentMeta(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionEditSubagentFile:
		if cmd := m.handleEditSubagentFile(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSetMode:
		if cmd := m.handleSetMode(msg.Mode); cmd != nil {
			cmds = append(cmds, cmd)
		}
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionToggleHelp:
		m.status.ToggleHelp()
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionExternalEditor:
		if m.isAgentBusy() {
			cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is working, please wait...")))
			break
		}
		editorValue := m.textarea.Value()
		if m.bangMode {
			editorValue = "!" + editorValue
		}
		cmds = append(cmds, m.openEditor(editorValue))
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionToggleCompactMode:
		cmds = append(cmds, m.toggleCompactMode())
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionTogglePills:
		if cmd := m.togglePillsExpanded(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionToggleThinking:
		cmds = append(cmds, m.updateAgentModelCmd(func() tea.Msg {
			cfg := m.com.Config()
			if cfg == nil {
				return util.ReportError(errors.New(m.com.Text("configuration not found")))()
			}

			agentCfg, ok := cfg.Agents[config.AgentCoder]
			if !ok {
				return util.ReportError(errors.New(m.com.Text("agent configuration not found")))()
			}

			currentModel := cfg.Models[agentCfg.Model]
			currentModel.Think = !currentModel.Think
			if err := m.com.Workspace.UpdatePreferredModel(config.ScopeGlobal, agentCfg.Model, currentModel); err != nil {
				return util.ReportError(err)()
			}
			m.com.Workspace.UpdateAgentModel(context.TODO())
			status := "disabled"
			if currentModel.Think {
				status = "enabled"
			}
			return util.NewInfoMsg(m.com.Text("Thinking mode ") + status)
		}))
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionToggleTransparentBackground:
		cmds = append(cmds, func() tea.Msg {
			cfg := m.com.Config()
			if cfg == nil {
				return util.ReportError(errors.New(m.com.Text("configuration not found")))()
			}

			isTransparent := cfg.Options != nil && cfg.Options.TUI.IsTransparent()
			newValue := !isTransparent
			if err := m.com.Workspace.SetConfigField(config.ScopeGlobal, "options.tui.transparent", newValue); err != nil {
				return util.ReportError(err)()
			}
			m.isTransparent = newValue

			status := "disabled"
			if newValue {
				status = "enabled"
			}
			return util.NewInfoMsg(m.com.Text("Transparent background ") + status)
		})
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionToggleAutoCompact:
		cmds = append(cmds, func() tea.Msg {
			cfg := m.com.Config()
			if cfg == nil {
				return util.ReportError(errors.New(m.com.Text("configuration not found")))()
			}

			isDisabled := cfg.Options != nil && cfg.Options.DisableAutoSummarize
			newValue := !isDisabled
			if err := m.com.Workspace.SetConfigField(config.ScopeGlobal, "options.disable_auto_summarize", newValue); err != nil {
				return util.ReportError(err)()
			}

			status := m.com.Text("Auto-compact enabled")
			if newValue {
				status = "Auto-compact disabled -- summarize manually with /summarize"
			}
			return util.NewInfoMsg(status)
		})
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionCycleOutputStyle:
		cmds = append(cmds, func() tea.Msg {
			cfg := m.com.Config()
			if cfg == nil || cfg.Options == nil {
				return util.ReportError(errors.New(m.com.Text("configuration not found")))()
			}
			styles := []string{"default", "concise", "explanatory", "learning"}
			next := styles[0]
			for i, style := range styles {
				if cfg.Options.OutputStyle == style {
					next = styles[(i+1)%len(styles)]
					break
				}
			}
			if err := m.com.Workspace.SetConfigField(config.ScopeGlobal, "options.output_style", next); err != nil {
				return util.ReportError(err)()
			}
			return util.NewInfoMsg(fmt.Sprintf(m.com.Text("Output style: %s"), next))
		})
		m.dialog.CloseDialog(dialog.CommandsID)
	case dialog.ActionQuit:
		m.cancelVoice()
		cmds = append(cmds, tea.Quit)
	case dialog.ActionEnableDockerMCP:
		m.dialog.CloseDialog(dialog.CommandsID)
		cmds = append(cmds, m.enableDockerMCP)
	case dialog.ActionDisableDockerMCP:
		m.dialog.CloseDialog(dialog.CommandsID)
		cmds = append(cmds, m.disableDockerMCP)
	case dialog.ActionInitializeProject:
		if m.isAgentBusy() {
			cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait before summarizing session...")))
			break
		}
		cmds = append(cmds, m.initializeProject())
		m.dialog.CloseDialog(dialog.CommandsID)

	case dialog.ActionSelectModel:
		if cmd := m.handleSelectModel(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ActionSelectReasoningEffort:
		if m.isAgentBusy() {
			cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait...")))
			break
		}

		cfg := m.com.Config()
		if cfg == nil {
			cmds = append(cmds, util.ReportError(errors.New(m.com.Text("configuration not found"))))
			break
		}

		agentCfg, ok := cfg.Agents[config.AgentCoder]
		if !ok {
			cmds = append(cmds, util.ReportError(errors.New(m.com.Text("agent configuration not found"))))
			break
		}

		currentModel := cfg.Models[agentCfg.Model]
		currentModel.ReasoningEffort = msg.Effort
		if err := m.com.Workspace.UpdatePreferredModel(config.ScopeGlobal, agentCfg.Model, currentModel); err != nil {
			cmds = append(cmds, util.ReportError(err))
			break
		}

		cmds = append(cmds, m.updateAgentModelCmd(func() tea.Msg {
			m.com.Workspace.UpdateAgentModel(context.TODO())
			return util.NewInfoMsg(m.com.Text("Reasoning effort set to ") + common.FormatReasoningEffort(msg.Effort))
		}))
		m.dialog.CloseDialog(dialog.ReasoningID)
	case dialog.ActionPermissionResponse:
		m.dialog.CloseDialog(dialog.PermissionsID)
		switch msg.Action {
		case dialog.PermissionAllow:
			m.com.Workspace.PermissionGrant(msg.Permission)
		case dialog.PermissionAllowForSession:
			m.com.Workspace.PermissionGrantPersistent(msg.Permission)
		case dialog.PermissionDeny:
			m.denyPermission(msg.Permission, msg.Feedback)
		}

	case dialog.ActionFilePickerSelected:
		m.dialog.CloseDialog(dialog.FilePickerID)
		gen, path := m.draftGen, msg.Path
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return prepareFiles(ctx, gen, []string{path})
		})

	case dialog.ActionRunCustomCommand:
		if len(msg.Arguments) > 0 && msg.Args == nil {
			m.dialog.CloseFrontDialog()
			argsDialog := dialog.NewArguments(
				m.com,
				m.com.Text("Custom Command Arguments"),
				"",
				msg.Arguments,
				msg, // Pass the action as the result
			)
			m.dialog.OpenDialog(argsDialog)
			break
		}
		content := msg.Content
		if msg.Recipe != nil {
			invocation, err := commands.RecipeInvocation(*msg.Recipe, msg.Args)
			if err != nil {
				cmds = append(cmds, util.ReportError(err))
				break
			}
			cmds = append(cmds, m.sendMessage(invocation))
			m.dialog.CloseFrontDialog()
			break
		}
		if msg.Args != nil {
			content = substituteArgs(content, msg.Args)
		}
		// If this is a skill command, format it using the skill's FormatInvocation method
		if msg.Skill != nil {
			content = msg.Skill.FormatInvocation()
		}
		cmds = append(cmds, m.sendMessage(content))
		m.dialog.CloseFrontDialog()
	case dialog.ActionAttachSkill:
		m.dialog.CloseFrontDialog()
		cmds = append(cmds, m.attachSkill(msg.ID, msg.Name))
	case dialog.ActionRunMCPPrompt:
		if len(msg.Arguments) > 0 && msg.Args == nil {
			m.dialog.CloseFrontDialog()
			title := cmp.Or(msg.Title, m.com.Text("MCP Prompt Arguments"))
			argsDialog := dialog.NewArguments(
				m.com,
				title,
				msg.Description,
				msg.Arguments,
				msg, // Pass the action as the result
			)
			m.dialog.OpenDialog(argsDialog)
			break
		}
		cmds = append(cmds, m.runMCPPrompt(msg.ClientID, msg.PromptID, msg.Args))
	default:
		cmds = append(cmds, util.CmdHandler(msg))
	}

	return tea.Batch(cmds...)
}

// substituteArgs replaces $ARG_NAME placeholders in content with actual values.
func substituteArgs(content string, args map[string]string) string {
	for name, value := range args {
		placeholder := "$" + name
		content = strings.ReplaceAll(content, placeholder, value)
	}
	return content
}

// refreshHyperAndRetrySelect and fetchHyperCredits were removed along
// with the Hyper provider.

// restoreModelFromSession checks the last assistant message in the
// loaded session and, if it used a different provider/model than the
// current config, restores that model/provider provided it is still
// available. Returns a tea.Cmd that rebuilds the agent models if a
// switch was made, or nil if no switch was needed.
func (m *UI) restoreModelFromSession(msgs []message.Message) tea.Cmd {
	var lastAssistant *message.Message
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == message.Assistant && !msgs[i].IsSummaryMessage {
			lastAssistant = &msgs[i]
			break
		}
	}
	if lastAssistant == nil || lastAssistant.Provider == "" || lastAssistant.Model == "" {
		return nil
	}

	cfg := m.com.Config()
	if cfg == nil {
		return nil
	}

	currentLarge := cfg.Models[config.SelectedModelTypeLarge]
	if currentLarge.Provider == lastAssistant.Provider && currentLarge.Model == lastAssistant.Model {
		return nil
	}

	if !cfg.IsModelAvailable(lastAssistant.Provider, lastAssistant.Model) {
		slog.Debug("Skipping model restoration: provider/model not available",
			"provider", lastAssistant.Provider,
			"model", lastAssistant.Model)
		return nil
	}

	selectedModel := config.SelectedModel{
		Provider: lastAssistant.Provider,
		Model:    lastAssistant.Model,
	}
	if err := m.com.Workspace.UpdatePreferredModel(config.ScopeGlobal, config.SelectedModelTypeLarge, selectedModel); err != nil {
		slog.Error("Failed to restore model from session", "error", err)
		return nil
	}

	m.applyThemeForProvider(lastAssistant.Provider)

	if _, ok := cfg.Models[config.SelectedModelTypeSmall]; !ok {
		smallModel := m.com.Workspace.GetDefaultSmallModel(lastAssistant.Provider)
		if err := m.com.Workspace.UpdatePreferredModel(config.ScopeGlobal, config.SelectedModelTypeSmall, smallModel); err != nil {
			slog.Error("Failed to set small model during session restore", "error", err)
		}
	}

	return m.updateAgentModelCmd(func() tea.Msg {
		if err := m.com.Workspace.UpdateAgentModel(context.TODO()); err != nil {
			return util.ReportError(err)
		}
		slog.Info("Restored model from session",
			"provider", lastAssistant.Provider,
			"model", lastAssistant.Model)
		return nil
	})
}

// handleSelectModel performs the model selection after any provider
// pre-checks (such as a silent Hyper OAuth refresh) have completed.
func (m *UI) handleSelectModel(msg dialog.ActionSelectModel) tea.Cmd {
	var cmds []tea.Cmd

	// we ignore dialogs with the oauth id as they need to be able to be dismissed
	if m.isAgentBusy() && !m.dialog.ContainsDialog(dialog.OAuthID) {
		return util.ReportWarn(m.com.Text("Agent is busy, please wait..."))
	}

	cfg := m.com.Config()
	if cfg == nil {
		return util.ReportError(errors.New(m.com.Text("configuration not found")))
	}

	var (
		providerID   = msg.Model.Provider
		isCopilot    = providerID == string(catwalk.InferenceProviderCopilot)
		isConfigured = func() bool { _, ok := cfg.Providers.Get(providerID); return ok }
		isOnboarding = m.state == uiOnboarding
	)

	// Hyper OAuth silent-refresh path was removed with the Hyper provider.

	// Attempt to import GitHub Copilot tokens from VSCode if available.
	if isCopilot && !isConfigured() && !msg.ReAuthenticate {
		m.com.Workspace.ImportCopilot()
	}

	if !isConfigured() || msg.ReAuthenticate {
		m.dialog.CloseDialog(dialog.ModelsID)
		if cmd := m.openAuthenticationDialog(msg.Provider, msg.Model, msg.ModelType); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return tea.Batch(cmds...)
	}

	// A model picked before sign-in may be outside the account's plan.
	if replacement, ok := accountModelReplacement(m.com.Config(), msg); ok {
		cmds = append(cmds, util.ReportWarn(fmt.Sprintf(m.com.Text("%s is not available on this account, using %s"), msg.Model.Model, replacement.Model)))
		msg.Model = replacement
	}

	if prev, ok := cfg.Models[msg.ModelType]; ok && prev.ReasoningEffort == config.ReasoningEffortAuto {
		if target := cfg.GetModel(msg.Model.Provider, msg.Model.Model); target != nil && target.CanReason && len(target.ReasoningLevels) > 0 {
			msg.Model.ReasoningEffort = config.ReasoningEffortAuto
		}
	}

	if err := m.com.Workspace.UpdatePreferredModel(config.ScopeGlobal, msg.ModelType, msg.Model); err != nil {
		cmds = append(cmds, util.ReportError(err))
	} else {
		if msg.ModelType == config.SelectedModelTypeLarge {
			// Swap the theme live based on the newly selected large
			// model's provider. Skipped when the provider resolves to
			// the already-active theme, which avoids a full markdown
			// re-render of the transcript on every selection.
			m.applyThemeForProvider(providerID)
		}
		if _, ok := cfg.Models[config.SelectedModelTypeSmall]; !ok {
			// Ensure small model is set is unset.
			smallModel := m.com.Workspace.GetDefaultSmallModel(providerID)
			if err := m.com.Workspace.UpdatePreferredModel(config.ScopeGlobal, config.SelectedModelTypeSmall, smallModel); err != nil {
				cmds = append(cmds, util.ReportError(err))
			}
		}
	}

	cmds = append(cmds, m.updateAgentModelCmd(func() tea.Msg {
		if err := m.com.Workspace.UpdateAgentModel(context.TODO()); err != nil {
			return util.ReportError(err)
		}

		var (
			modelType = stringext.Capitalize(string(msg.ModelType))
			modelName = msg.Model.Model
		)
		if catwalkModel := cfg.GetModel(msg.Model.Provider, msg.Model.Model); catwalkModel != nil && catwalkModel.Name != "" {
			modelName = catwalkModel.Name
		}
		modelMsg := fmt.Sprintf(m.com.Text("%s model changed to %s"), modelType, modelName)

		return util.NewInfoMsg(modelMsg)
	}))

	m.dialog.CloseDialog(dialog.APIKeyInputID)
	m.dialog.CloseDialog(dialog.OAuthID)
	m.dialog.CloseDialog(dialog.ModelsID)

	if isOnboarding {
		m.setState(uiLanding, uiFocusEditor)
		m.com.Config().SetupAgents()
		if err := m.com.Workspace.InitCoderAgent(context.TODO()); err != nil {
			cmds = append(cmds, util.ReportError(err))
		}
		// The agent just came up: re-fetch the memoized ready/model state
		// so the landing view shows the selected model without waiting for
		// the TTL backstop.
		m.invalidateBusyCaches()
		if cmd := m.dispatchBusyRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return tea.Batch(cmds...)
}

// accountModelReplacement returns the selection to use instead of one the
// signed-in account cannot call.
func accountModelReplacement(cfg *config.Config, msg dialog.ActionSelectModel) (config.SelectedModel, bool) {
	if cfg == nil || cfg.Providers == nil {
		return config.SelectedModel{}, false
	}
	provider, ok := cfg.Providers.Get(msg.Model.Provider)
	if !ok || !provider.AccountModels || len(provider.Models) == 0 ||
		cfg.GetModel(msg.Model.Provider, msg.Model.Model) != nil {
		return config.SelectedModel{}, false
	}
	model := provider.Models[0]
	if preferred := cfg.GetModel(msg.Model.Provider, msg.Provider.DefaultLargeModelID); preferred != nil {
		model = *preferred
	}
	return config.SelectedModel{
		Provider:        msg.Model.Provider,
		Model:           model.ID,
		MaxTokens:       model.DefaultMaxTokens,
		ReasoningEffort: model.DefaultReasoningEffort,
	}, true
}

func (m *UI) openAuthenticationDialog(provider catwalk.Provider, model config.SelectedModel, modelType config.SelectedModelType) tea.Cmd {
	var (
		dlg dialog.Dialog
		cmd tea.Cmd

		isOnboarding = m.state == uiOnboarding
	)

	switch provider.ID {
	case catwalk.InferenceProviderCopilot:
		dlg, cmd = dialog.NewOAuthCopilot(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderChatGPT:
		dlg, cmd = dialog.NewOAuthChatGPT(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderAntigravity:
		dlg, cmd = dialog.NewOAuthAntigravity(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderClaude:
		dlg, cmd = dialog.NewOAuthClaude(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderMuse:
		dlg, cmd = dialog.NewOAuthMuse(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderKimiCode:
		dlg, cmd = dialog.NewOAuthKimi(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderGrokWeb:
		dlg, cmd = dialog.NewOAuthGrok(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderMiniMaxPlan, catwalk.InferenceProviderMiniMaxPlanCN:
		dlg, cmd = dialog.NewOAuthMiniMax(m.com, isOnboarding, provider, model, modelType)
	case catwalk.InferenceProviderCommandCode:
		dlg, cmd = dialog.NewOAuthCommandCode(m.com, isOnboarding, provider, model, modelType)
	default:
		dlg, cmd = dialog.NewAPIKeyInput(m.com, isOnboarding, provider, model, modelType)
	}

	if m.dialog.ContainsDialog(dlg.ID()) {
		m.dialog.BringToFront(dlg.ID())
		return nil
	}

	m.dialog.OpenDialogWithGrace(dlg)
	return cmd
}

func (m *UI) handleKeyPressMsg(msg tea.KeyPressMsg) tea.Cmd {
	var cmds []tea.Cmd
	if m.voice.phase != voiceIdle && (key.Matches(msg, m.keyMap.Chat.Cancel) || key.Matches(msg, m.keyMap.Quit)) {
		m.cancelVoice()
		return util.ReportInfo(m.com.Text("Microphone dictation canceled."))
	}
	if m.voice.phase != voiceIdle && key.Matches(msg, m.keyMap.Editor.Dictate) {
		return m.toggleVoice()
	}

	handleGlobalKeys := func(msg tea.KeyPressMsg) bool {
		switch {
		case key.Matches(msg, m.keyMap.Workflow) && m.hasSession():
			cmds = append(cmds, m.openWorkflowPanel())
			return true
		case key.Matches(msg, m.keyMap.Help):
			m.status.ToggleHelp()
			m.updateLayoutAndSize()
			return true
		case key.Matches(msg, m.keyMap.Commands):
			if cmd := m.openCommandsDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.Models):
			if cmd := m.openModelsDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.Sessions):
			if cmd := m.openSessionsDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.Chat.Details) && m.isCompact:
			m.detailsOpen = !m.detailsOpen
			m.updateLayoutAndSize()
			return true
		case key.Matches(msg, m.keyMap.Chat.EndFollow):
			if m.state == uiChat && m.hasSession() {
				if cmd := m.chat.ScrollToBottomAndSelectLast(); cmd != nil {
					cmds = append(cmds, cmd)
				}
				return true
			}
		case key.Matches(msg, m.keyMap.Chat.TogglePills):
			if m.state == uiChat && m.hasSession() {
				if cmd := m.togglePillsExpanded(); cmd != nil {
					cmds = append(cmds, cmd)
				}
				return true
			}
		case key.Matches(msg, m.keyMap.Chat.PillLeft):
			if m.state == uiChat && m.hasSession() && m.pillsExpanded && m.focus != uiFocusEditor {
				if cmd := m.switchPillSection(-1); cmd != nil {
					cmds = append(cmds, cmd)
				}
				return true
			}
		case key.Matches(msg, m.keyMap.Chat.PillRight):
			if m.state == uiChat && m.hasSession() && m.pillsExpanded && m.focus != uiFocusEditor {
				if cmd := m.switchPillSection(1); cmd != nil {
					cmds = append(cmds, cmd)
				}
				return true
			}
		case key.Matches(msg, m.keyMap.Suspend):
			if m.isAgentBusy() {
				cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait...")))
				return true
			}
			cmds = append(cmds, tea.Suspend)
			return true
		case m.pendingUpdate != nil && (m.focus != uiFocusEditor || m.textarea.Value() == "") && key.Matches(msg, key.NewBinding(key.WithKeys("u", "U"))):
			// "U" while the update banner is on screen launches the
			// self-update subcommand in a foreground subprocess so the
			// user can watch npm download the new binary. After the
			// child exits, we clear the banner and surface a status
			// line — but we deliberately keep the same UpdateAvailableMsg
			// pointer so a follow-up restart (or a failed update) can
			// be re-attempted by pressing "U" again.
			pending := m.pendingUpdate
			latest := pending.LatestVersion
			exe, err := os.Executable()
			if err != nil {
				cmds = append(cmds, util.ReportError(err))
				return true
			}
			// Hide the banner for the duration of the upgrade; otherwise
			// the TUI keeps re-painting it over the npm output.
			m.status.ClearInfoMsg()
			cmd := exec.CommandContext(context.Background(), exe, "update")
			cmds = append(cmds, tea.ExecProcess(cmd, func(runErr error) tea.Msg {
				if runErr != nil {
					return util.NewErrorMsg(fmt.Errorf(m.com.Text("update failed: %w"), runErr))
				}
				return util.NewInfoMsg(fmt.Sprintf(m.com.Text("Updated to v%s — restart Atlas Agent to use it."), latest))
			}))
			return true
		case key.Matches(msg, m.keyMap.ToggleYolo):
			mode := m.toggleYoloMode()
			status := "disabled"
			if mode == permission.ModeBypass {
				status = "enabled"
			}
			cmds = append(cmds, util.ReportInfo(m.com.Text("Yolo mode ")+status))
			return true
		case key.Matches(msg, m.keyMap.CyclePermissionMode):
			mode := m.cyclePermissionMode()
			cmds = append(cmds, util.ReportInfo(m.com.Text("Permission mode: ")+permissionModeLabel(mode)))
			return true
		case key.Matches(msg, m.keyMap.Rewind):
			if cmd := m.openRewindDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.BackToSession):
			if cmd := m.backToPreviousSession(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.FocusMode):
			if m.state != uiChat || m.isCompact {
				return true
			}
			m.focusMode = !m.focusMode
			m.updateLayoutAndSize()
			status := m.com.Text("off")
			if m.focusMode {
				status = m.com.Text("on")
			}
			cmds = append(cmds, util.ReportInfo(m.com.Text("Focus mode ")+status))
			return true
		case key.Matches(msg, m.keyMap.ChatSearch):
			if cmd := m.openChatSearchDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.Usage):
			if cmd := m.openUsageDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.Snippets):
			if cmd := m.openSnippetsDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.PromptHistorySearch):
			if cmd := m.openPromptHistoryDialog(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return true
		case key.Matches(msg, m.keyMap.SessionSearch):
			m.dialog.OpenDialog(dialog.NewSessionSearch(m.com))
			return true
		}
		return false
	}

	if key.Matches(msg, m.keyMap.Quit) && !m.dialog.ContainsDialog(dialog.QuitID) {
		// ctrl+c is the universal "stop" gesture. While a turn is running,
		// honor that meaning directly -- interrupt the turn -- instead of
		// asking whether to quit the whole app over it. A user who wants
		// out entirely still gets there: the turn stops, the agent goes
		// idle, and the next ctrl+c opens the quit dialog as usual.
		if m.isAgentBusy() {
			if cmd := m.interruptAgent(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return tea.Batch(cmds...)
		}

		// Always handle quit keys first
		if cmd := m.openQuitDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}

		return tea.Batch(cmds...)
	}

	// Route all messages to dialog if one is open.
	if m.dialog.HasDialogs() {
		return m.handleDialogMsg(msg)
	}

	// Tab always toggles focus between editor and chat, even when
	// an inline editor is active. This lets users collapse the
	// question form to view chat.
	if m.activeInline != nil && key.Matches(msg, m.keyMap.Tab) {
		if m.focus == uiFocusEditor {
			m.focus = uiFocusMain
			m.activeInline.SetFocused(false)
			m.chat.Focus()
			m.chat.SetSelected(m.chat.Len() - 1)
		} else {
			m.focus = uiFocusEditor
			m.activeInline.SetFocused(true)
			m.chat.Blur()
		}
		m.updateLayoutAndSize()
		return tea.Batch(cmds...)
	}

	// Route keys to active inline editor if one is showing.
	if m.activeInline != nil && m.focus == uiFocusEditor {
		if done, cmd := m.activeInline.HandleKey(msg); done {
			m.activeInline = nil
			m.textarea.Focus()
			m.updateLayoutAndSize()
		} else {
			if cmd != nil {
				cmds = append(cmds, cmd)
			}
			if m.activeInline.HeightChanged() {
				m.updateLayoutAndSize()
			}
		}
		return tea.Batch(cmds...)
	}

	// Handle cancel key when agent is busy.
	if key.Matches(msg, m.keyMap.Chat.Cancel) {
		if m.isAgentBusy() {
			if cmd := m.cancelAgent(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			return tea.Batch(cmds...)
		}
	}

	switch m.state {
	case uiOnboarding:
		return tea.Batch(cmds...)
	case uiInitialize:
		cmds = append(cmds, m.updateInitializeView(msg)...)
		return tea.Batch(cmds...)
	case uiChat, uiLanding:
		switch m.focus {
		case uiFocusEditor:
			if key.Matches(msg, m.keyMap.Editor.Dictate) {
				return m.toggleVoice()
			}
			if m.voice.phase != voiceIdle && key.Matches(msg, m.keyMap.Editor.SendMessage) {
				return util.ReportInfo(m.com.Text("Finish or cancel microphone dictation before sending."))
			}
			// Handle completions if open.
			if m.completionsOpen {
				if msg, ok := m.completions.Update(msg); ok {
					switch msg := msg.(type) {
					case completions.SelectionMsg[completions.FileCompletionValue]:
						cmds = append(cmds, m.insertFileCompletion(msg.Value.Path))
						if !msg.KeepOpen {
							m.closeCompletions()
						}
					case completions.SelectionMsg[completions.ResourceCompletionValue]:
						cmds = append(cmds, m.insertMCPResourceCompletion(msg.Value))
						if !msg.KeepOpen {
							m.closeCompletions()
						}
					case completions.SelectionMsg[completions.CommandCompletionValue]:
						if !msg.KeepOpen {
							m.closeCompletions()
						}
						if cmd := m.clearSlashQuery(); cmd != nil {
							cmds = append(cmds, cmd)
						}
						cmds = append(cmds, m.dispatchDialogAction(msg.Value.Action))
					case completions.ClosedMsg:
						m.completionsOpen = false
					}
					return tea.Batch(cmds...)
				}
			}

			if ok := m.attachments.Update(msg); ok {
				return tea.Batch(cmds...)
			}

			switch {
			case key.Matches(msg, m.keyMap.Editor.AddImage):
				if cmd := m.openFilesDialog(); cmd != nil {
					cmds = append(cmds, cmd)
				}

			case key.Matches(msg, m.keyMap.Editor.PasteImage):
				cmds = append(cmds, m.pasteClipboard())
			case key.Matches(msg, m.keyMap.Editor.PasteText):
				cmds = append(cmds, m.pasteTextFromClipboard)

			case key.Matches(msg, m.keyMap.Editor.SendNow):
				// Ctrl+Enter: interrupt the running turn and deliver this
				// message at once.
				return m.submitComposer(true, false)
			case key.Matches(msg, m.keyMap.Editor.QueueMessage):
				// Alt+Enter: queue this as its own follow-up turn rather
				// than folding it into the running one.
				return m.submitComposer(false, true)
			case key.Matches(msg, m.keyMap.Editor.Stash):
				return m.toggleStash()
			case key.Matches(msg, m.keyMap.Editor.TakeBackQueued):
				return m.takeBackQueued()
			case key.Matches(msg, m.keyMap.Editor.SendMessage):
				// Enter: send, or steer the running turn when busy.
				return m.submitComposer(false, false)
			case key.Matches(msg, m.keyMap.Chat.NewSession):
				if !m.hasSession() {
					break
				}
				if m.isAgentBusy() {
					cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait before starting a new session...")))
					break
				}
				if cmd := m.newSession(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Tab):
				if m.state != uiLanding {
					m.setState(m.state, uiFocusMain)
					m.textarea.Blur()
					m.chat.Focus()
					m.chat.SetSelected(m.chat.Len() - 1)
				}
			case key.Matches(msg, m.keyMap.Editor.OpenEditor):
				if m.isAgentBusy() {
					cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is working, please wait...")))
					break
				}
				editorValue := m.textarea.Value()
				if m.bangMode {
					editorValue = "!" + editorValue
				}
				cmds = append(cmds, m.openEditor(editorValue))
			case key.Matches(msg, m.keyMap.Editor.Newline):
				prevHeight := m.textarea.Height()
				m.textarea.InsertRune('\n')
				m.closeCompletions()
				cmds = append(cmds, m.updateTextareaWithPrevHeight(msg, prevHeight))
			case key.Matches(msg, m.keyMap.Editor.CopySelection):
				if m.textarea.HasSelection() {
					cmds = append(cmds, common.CopyToClipboardWithCallback(
						m.textarea.SelectedText(),
						m.com.Text("Selection copied to clipboard"),
						nil,
					))
					m.textarea.ClearSelection()
				}
			case key.Matches(msg, m.keyMap.Editor.CutSelection):
				if m.textarea.HasSelection() {
					cmds = append(cmds, common.CopyToClipboardWithCallback(
						m.textarea.SelectedText(),
						m.com.Text("Selection cut to clipboard"),
						nil,
					))
					m.textarea.DeleteSelection()
				}
			case key.Matches(msg, m.keyMap.Editor.HistoryPrev):
				cmd := m.handleHistoryUp(msg)
				if cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Editor.HistoryNext):
				cmd := m.handleHistoryDown(msg)
				if cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Editor.Escape):
				cmd := m.handleHistoryEscape(msg)
				if cmd != nil {
					cmds = append(cmds, cmd)
				}
			default:
				if handleGlobalKeys(msg) {
					// Handle global keys first before passing to textarea.
					break
				}

				// Bang mode: backspace on already-empty prompt exits.
				if m.bangMode && m.bangWasEmpty && msg.Code == tea.KeyBackspace {
					m.bangMode = false
					m.bangWasEmpty = false
					m.setEditorPrompt(m.permissionModeCached())
					break
				}

				// Check for @ trigger before passing to textarea.
				curValue := m.textarea.Value()
				curIdx := len(curValue)

				// Trigger completions on @.
				if msg.String() == "@" && !m.completionsOpen {
					// Only show if beginning of prompt or after whitespace.
					if curIdx == 0 || (curIdx > 0 && isWhitespace(curValue[curIdx-1])) {
						m.completionsOpen = true
						m.completionsQuery = ""
						m.completionsStartIndex = curIdx
						m.completionsPositionStart = m.completionsPosition()
						depth, limit := m.com.Config().Options.TUI.Completions.Limits()
						cmds = append(cmds, m.completions.Open(depth, limit))
					}
				}

				// Trigger the slash-command popup, but only as the very
				// first character of an empty message. Unlike @ mentions,
				// a slash command only makes sense there; restricting it
				// this tightly (rather than also after whitespace, like
				// @) keeps "/" free to type literally everywhere else --
				// a path pasted mid-message, for instance.
				if msg.String() == "/" && !m.completionsOpen && curIdx == 0 {
					m.completionsOpen = true
					m.completionsQuery = ""
					m.completionsStartIndex = curIdx
					m.completionsPositionStart = m.completionsPosition()
					m.completions.SetCommandItems(m.slashCommandItems())
				}

				// remove the details if they are open when user starts typing
				if m.detailsOpen {
					m.detailsOpen = false
					m.updateLayoutAndSize()
				}

				prevHeight := m.textarea.Height()
				cmds = append(cmds, m.updateTextareaWithPrevHeight(msg, prevHeight))

				// Bang mode: enter when "!" is typed at the start of the
				// prompt, optionally preceded by whitespace (either on an
				// empty/whitespace-only prompt or prepended to existing text).
				// Exit on backspace clearing the last character.
				newVal := m.textarea.Value()
				trimmedNew := strings.TrimLeftFunc(newVal, unicode.IsSpace)
				trimmedCur := strings.TrimLeftFunc(curValue, unicode.IsSpace)
				if !m.bangMode && strings.HasPrefix(trimmedNew, "!") && !strings.HasPrefix(trimmedCur, "!") {
					m.bangMode = true
					m.bangWasEmpty = len(strings.TrimSpace(curValue)) == 0
					// Strip leading whitespace and the "!" from the textarea
					// while preserving the cursor position relative to the
					// command text.
					col := m.textarea.Column()
					line := m.textarea.Line()
					stripped := trimmedNew[1:]
					m.textarea.SetValue(stripped)
					m.textarea.SetCursorColumn(max(0, col-(len(newVal)-len(stripped))))
					_ = line // cursor line doesn't change; prefix removed
					m.setEditorPrompt(m.permissionModeCached())
				} else if m.bangMode && newVal == "" && curValue != "" {
					// Just cleared last character; mark empty, stay in bang mode.
					m.bangWasEmpty = true
				} else if m.bangMode && newVal != "" {
					m.bangWasEmpty = false
				}

				// Any text modification becomes the current draft.
				m.updateHistoryDraft(curValue)

				// After updating textarea, check if we need to filter completions.
				// Skip filtering on the initial @ or / keystroke: @'s
				// items are still loading async at that point, and /'s
				// were just set to the full, unfiltered list.
				if m.completionsOpen && msg.String() != "@" && msg.String() != "/" {
					newValue := m.textarea.Value()
					newIdx := len(newValue)

					// Close completions if cursor moved before start.
					if newIdx <= m.completionsStartIndex {
						m.closeCompletions()
					} else if msg.String() == "space" {
						// Close on space.
						m.closeCompletions()
					} else {
						// Extract current word and filter.
						word := m.textareaWord()
						switch {
						case strings.HasPrefix(word, "@"):
							m.completionsQuery = word[1:]
							m.completions.Filter(m.completionsQuery)
						case strings.HasPrefix(word, "/"):
							m.completionsQuery = word[1:]
							m.completions.Filter(m.completionsQuery)
						case m.completionsOpen:
							m.closeCompletions()
						}
					}
				}
			}
		case uiFocusMain:
			switch {
			case key.Matches(msg, m.keyMap.Tab):
				m.focus = uiFocusEditor
				m.sidebarScrollbarVisible = false
				cmds = append(cmds, m.textarea.Focus())
				m.chat.Blur()
			case key.Matches(msg, m.keyMap.Chat.FocusSidebar):
				if m.state == uiChat && !m.isCompact && m.hasSession() && m.sidebarScrollable {
					m.focus = uiFocusSidebar
					m.chat.Blur()
				}
			case key.Matches(msg, m.keyMap.Chat.NewSession):
				if !m.hasSession() {
					break
				}
				if m.isAgentBusy() {
					cmds = append(cmds, util.ReportWarn(m.com.Text("Agent is busy, please wait before starting a new session...")))
					break
				}
				m.focus = uiFocusEditor
				if cmd := m.newSession(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Chat.Expand):
				m.chat.ToggleExpandedSelectedItem()
			case key.Matches(msg, m.keyMap.Chat.ExpandAll):
				m.chat.ToggleExpandAll()
			case key.Matches(msg, m.keyMap.Chat.Up):
				if cmd := m.chat.ScrollByAndAnimate(-1); cmd != nil {
					cmds = append(cmds, cmd)
				}
				if !m.chat.SelectedItemInView() {
					m.chat.SelectPrev()
					if cmd := m.chat.ScrollToSelectedAndAnimate(); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			case key.Matches(msg, m.keyMap.Chat.Down):
				if cmd := m.chat.ScrollByAndAnimate(1); cmd != nil {
					cmds = append(cmds, cmd)
				}
				if !m.chat.SelectedItemInView() {
					m.chat.SelectNext()
					if cmd := m.chat.ScrollToSelectedAndAnimate(); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			case key.Matches(msg, m.keyMap.Chat.UpOneItem):
				m.chat.SelectPrev()
				if cmd := m.chat.ScrollToSelectedAndAnimate(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Chat.DownOneItem):
				m.chat.SelectNext()
				if cmd := m.chat.ScrollToSelectedAndAnimate(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Chat.HalfPageUp):
				if cmd := m.chat.ScrollByAndAnimate(-m.chat.Height() / 2); cmd != nil {
					cmds = append(cmds, cmd)
				}
				m.chat.SelectFirstInView()
			case key.Matches(msg, m.keyMap.Chat.HalfPageDown):
				if cmd := m.chat.ScrollByAndAnimate(m.chat.Height() / 2); cmd != nil {
					cmds = append(cmds, cmd)
				}
				m.chat.SelectLastInView()
			case key.Matches(msg, m.keyMap.Chat.PageUp):
				if cmd := m.chat.ScrollByAndAnimate(-m.chat.Height()); cmd != nil {
					cmds = append(cmds, cmd)
				}
				m.chat.SelectFirstInView()
			case key.Matches(msg, m.keyMap.Chat.PageDown):
				if cmd := m.chat.ScrollByAndAnimate(m.chat.Height()); cmd != nil {
					cmds = append(cmds, cmd)
				}
				m.chat.SelectLastInView()
			case key.Matches(msg, m.keyMap.Chat.Home):
				if cmd := m.chat.ScrollToTopAndAnimate(); cmd != nil {
					cmds = append(cmds, cmd)
				}
				m.chat.SelectFirst()
			case key.Matches(msg, m.keyMap.Chat.End):
				if cmd := m.chat.ScrollToBottomAndSelectLast(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			default:
				if ok, cmd := m.chat.HandleKeyMsg(msg); ok {
					cmds = append(cmds, cmd)
				} else {
					handleGlobalKeys(msg)
				}
			}
		case uiFocusSidebar:
			if m.state != uiChat || m.isCompact || !m.hasSession() {
				break
			}
			switch {
			case key.Matches(msg, m.keyMap.Chat.Up):
				m.sidebarOffset = max(0, m.sidebarOffset-4)
				m.sidebarScrollbarSeq++
			case key.Matches(msg, m.keyMap.Chat.Down):
				maxOffset := m.sidebarMaxOffsetVal
				if m.sidebarOffset < maxOffset {
					m.sidebarOffset = min(m.sidebarOffset+4, maxOffset)
					m.sidebarScrollbarSeq++
				}
			case key.Matches(msg, m.keyMap.Chat.Home):
				m.sidebarOffset = 0
				m.sidebarScrollbarSeq++
			case key.Matches(msg, m.keyMap.Chat.End):
				m.sidebarOffset = m.sidebarMaxOffsetVal
				m.sidebarScrollbarSeq++
			case key.Matches(msg, m.keyMap.Chat.FocusChat):
				m.focus = uiFocusMain
				m.sidebarScrollbarVisible = false
				m.chat.Focus()
			case key.Matches(msg, m.keyMap.Tab):
				m.focus = uiFocusEditor
				m.sidebarScrollbarVisible = false
				cmds = append(cmds, m.textarea.Focus())
				m.chat.Blur()
			case key.Matches(msg, m.keyMap.Jobs):
				if cmd := m.openJobsDialog(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.AgentHub):
				if cmd := m.openAgentHubDialog(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Workflow):
				if cmd := m.openWorkflowPanel(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.InterruptWithCorrection):
				if cmd := m.interruptWithCorrection(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case key.Matches(msg, m.keyMap.Files):
				if cmd := m.openModifiedFilesDialog(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			default:
				handleGlobalKeys(msg)
			}
		default:
			handleGlobalKeys(msg)
		}
	default:
		handleGlobalKeys(msg)
	}

	return tea.Sequence(cmds...)
}

// drawHeader draws the header section of the UI.
func (m *UI) drawHeader(scr uv.Screen, area uv.Rectangle) {
	m.header.drawHeader(
		scr,
		area,
		m.session,
		m.isCompact,
		m.detailsOpen,
		area.Dx(),
		m.lspErrorCount(),
		nil, /* hyperCredits removed */
		m.bannerFrame,
	)
}

// Draw implements [uv.Drawable] and draws the UI model.
func (m *UI) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	if m.workflow.open {
		m.drawWorkflowPanel(scr, area)
		if m.dialog != nil && m.dialog.HasDialogs() {
			dimScreen(scr, dialogDimTarget*m.dialog.OpenProgress())
			return m.dialog.Draw(scr, scr.Bounds())
		}
		return nil
	}
	layout := m.generateLayout(area.Dx(), area.Dy())

	if m.layout != layout {
		m.layout = layout
		m.updateSize()
	} else if m.state == uiChat && m.hasSession() {
		// Re-render pills on every draw so the box appears even when
		// the layout footprint hasn't changed (e.g. todos arrived
		// while the panel was collapsed). updateSize already calls
		// renderPills, but only when the layout actually differs;
		// this catches the steady-state case.
		m.renderPills()
	}

	if m.state == uiChat && m.hasSession() && !m.isCompact {
		m.updateSidebarScrollState()
	}

	// Clear the screen first
	screen.Clear(scr)

	switch m.state {
	case uiOnboarding:
		m.drawHeader(scr, layout.header)

		// NOTE: Onboarding flow will be rendered as dialogs below, but
		// positioned at the bottom left of the screen.

	case uiInitialize:
		m.drawHeader(scr, layout.header)

		main := uv.NewStyledString(m.initializeView())
		main.Draw(scr, layout.main)

	case uiLanding:
		m.drawHeader(scr, layout.header)
		main := uv.NewStyledString(m.landingView())
		main.Draw(scr, layout.main)

		if m.activeInline != nil {
			m.activeInline.SetFocused(m.focus == uiFocusEditor)
			if m.focus == uiFocusEditor {
				m.inlineCursor = m.activeInline.Draw(scr, layout.editor)
			} else if qf, ok := m.activeInline.(*dialog.QuestionForm); ok && m.shouldCollapseQuestion(qf) {
				qf.DrawCollapsed(scr, layout.editor)
				m.inlineCursor = nil
			} else {
				m.inlineCursor = m.activeInline.Draw(scr, layout.editor)
			}
		} else {
			editor := uv.NewStyledString(m.renderEditorView(scr.Bounds().Dx()))
			editor.Draw(scr, layout.editor)
			m.inlineCursor = nil
		}

	case uiChat:
		if m.isCompact {
			m.drawHeader(scr, layout.header)
		} else if !m.focusMode {
			m.drawSidebar(scr, layout.sidebar)
		}

		m.chat.Draw(scr, layout.main)
		if layout.pills.Dy() > 0 && m.pillsView != "" {
			uv.NewStyledString(m.pillsView).Draw(scr, layout.pills)
		}

		if m.activeInline != nil {
			m.activeInline.SetFocused(m.focus == uiFocusEditor)
			if m.focus == uiFocusEditor {
				m.inlineCursor = m.activeInline.Draw(scr, layout.editor)
			} else if qf, ok := m.activeInline.(*dialog.QuestionForm); ok && m.shouldCollapseQuestion(qf) {
				qf.DrawCollapsed(scr, layout.editor)
				m.inlineCursor = nil
			} else {
				m.inlineCursor = m.activeInline.Draw(scr, layout.editor)
			}
		} else {
			editorWidth := scr.Bounds().Dx()
			if !m.isCompact {
				editorWidth -= layout.sidebar.Dx()
			}
			editor := uv.NewStyledString(m.renderEditorView(editorWidth))
			editor.Draw(scr, layout.editor)
			m.inlineCursor = nil
		}

		// Draw details overlay in compact mode when open
		if m.isCompact && m.detailsOpen {
			m.drawSessionDetails(scr, layout.sessionDetails)
		}
	}

	isOnboarding := m.state == uiOnboarding

	// Add status and help layer
	m.status.SetHideHelp(isOnboarding)
	m.status.SetRight(m.statusRightContent())
	m.status.Draw(scr, layout.status)

	// Draw completions popup if open
	if !isOnboarding && m.completionsOpen && m.completions.HasItems() {
		w, h := m.completions.Size()
		x := m.completionsPositionStart.X
		y := m.completionsPositionStart.Y - h

		// A file popup hangs off the "@" the reader typed, because it
		// completes a word in place. The command popup does not: it is
		// a menu of everything available, so it sits square over the
		// editor it belongs to, the way the composer's own frame does.
		if m.completions.SpansWidth() {
			x = layout.editor.Min.X
			w = min(w, layout.editor.Dx())
		}

		screenW := area.Dx()
		if x+w > screenW {
			x = screenW - w
		}
		x = max(0, x)
		y = max(0, y+1) // Offset for attachments row

		completionsView := uv.NewStyledString(m.completions.Render())
		completionsView.Draw(scr, image.Rectangle{
			Min: image.Pt(x, y),
			Max: image.Pt(x+w, y+h),
		})
	}

	// Debugging rendering (visually see when the tui rerenders)
	if appenv.Get("UI_DEBUG") == "true" {
		debugView := lipgloss.NewStyle().Background(lipgloss.ANSIColor(rand.Intn(256))).Width(4).Height(2)
		debug := uv.NewStyledString(debugView.String())
		debug.Draw(scr, image.Rectangle{
			Min: image.Pt(4, 1),
			Max: image.Pt(8, 3),
		})
	}

	// This needs to come last to overlay on top of everything. We always pass
	// the full screen bounds because the dialogs will position themselves
	// accordingly.
	if m.dialog.HasDialogs() {
		dimScreen(scr, dialogDimTarget*m.dialog.OpenProgress())
		return m.dialog.Draw(scr, scr.Bounds())
	}

	switch m.focus {
	case uiFocusEditor:
		if m.layout.editor.Dy() <= 0 {
			// Don't show cursor if editor is not visible
			return nil
		}
		if m.detailsOpen && m.isCompact {
			// Don't show cursor if details overlay is open
			return nil
		}

		if m.activeInline != nil {
			if cur := m.inlineCursor; cur != nil {
				cur.X++                        // Adjust for app margins
				cur.Y += m.layout.editor.Min.Y // Inline editor draws from area top
				return cur
			}
			return nil
		}

		if m.textarea.Focused() {
			cur := m.textarea.Cursor()
			// App margin, plus the composer frame's left border and padding.
			cur.X += 1 + composerPadX
			// Attachments row, plus the frame's top edge.
			cur.Y += m.layout.editor.Min.Y + 1 + composerPadY
			return cur
		}
	}
	return nil
}

// View renders the UI model's view.
func (m *UI) View() tea.View {
	var v tea.View
	v.AltScreen = true
	if !m.isTransparent {
		v.BackgroundColor = m.com.Styles.Background
	}
	if m.activeInline != nil {
		v.MouseMode = tea.MouseModeAllMotion
	} else {
		v.MouseMode = tea.MouseModeCellMotion
	}
	v.ReportFocus = m.caps.ReportFocusEvents
	v.WindowTitle = "ATLAS-AGENT " + home.Short(m.com.Workspace.WorkingDir())

	canvas := uv.NewScreenBuffer(m.width, m.height)
	v.Cursor = m.Draw(canvas, canvas.Bounds())

	content := strings.ReplaceAll(canvas.Render(), "\r\n", "\n") // normalize newlines
	contentLines := strings.Split(content, "\n")
	for i, line := range contentLines {
		// Trim trailing spaces for concise rendering
		contentLines[i] = strings.TrimRight(line, " ")
	}

	content = strings.Join(contentLines, "\n")

	v.Content = content
	if m.progressBarEnabled && m.sendProgressBar && m.isAgentBusy() {
		// HACK: use a random percentage to prevent ghostty from hiding it
		// after a timeout.
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarIndeterminate, rand.Intn(100))
	}

	return v
}

// ShortHelp implements [help.KeyMap].
func (m *UI) ShortHelp() []key.Binding {
	var binds []key.Binding
	k := &m.keyMap

	// When an inline editor is active, show its help.
	if m.activeInline != nil {
		return m.activeInline.ShortHelp()
	}

	tab := k.Tab
	commands := k.Commands

	switch m.state {
	case uiInitialize:
		binds = append(binds, k.Quit)
	case uiChat:
		// Show cancel binding if agent is busy.
		if m.isAgentBusy() {
			cancelBinding := k.Chat.Cancel
			switch {
			case m.isCanceling:
				cancelBinding.SetHelp("esc", m.com.Text("press again to cancel"))
			case m.promptQueue > 0:
				cancelBinding.SetHelp("esc", m.com.Text("clear queue"))
			default:
				cancelBinding.SetHelp("esc esc/ctrl+c", "stop")
			}
			binds = append(binds, cancelBinding)
		}

		switch m.focus {
		case uiFocusEditor:
			tab.SetHelp("tab", m.com.Text("focus chat"))
		default:
			tab.SetHelp("tab", m.com.Text("focus editor"))
		}

		binds = append(
			binds,
			tab,
			commands,
			k.Models,
		)

		switch m.focus {
		case uiFocusEditor:
			binds = append(
				binds,
				k.Editor.Newline,
			)
		case uiFocusSidebar:
			binds = append(
				binds,
				k.Chat.UpDown,
				k.Chat.FocusChat,
			)
		case uiFocusMain:
			binds = append(
				binds,
				k.Chat.UpDown,
				k.Chat.UpDownOneItem,
				k.Chat.PageUp,
				k.Chat.PageDown,
				k.Chat.Copy,
			)
			if m.pillsExpanded && hasIncompleteTodos(m.session.Todos) && m.promptQueue > 0 {
				binds = append(binds, k.Chat.PillLeft)
			}
		}
	default:
		// TODO: other states
		// if m.session == nil {
		// no session selected
		binds = append(
			binds,
			commands,
			k.Models,
			k.Editor.Newline,
		)
	}

	binds = append(
		binds,
		k.Quit,
		k.Help,
	)

	return binds
}

// FullHelp implements [help.KeyMap].
func (m *UI) FullHelp() [][]key.Binding {
	// When an inline editor is active, show its help.
	if m.activeInline != nil {
		return [][]key.Binding{m.activeInline.ShortHelp()}
	}

	var binds [][]key.Binding
	k := &m.keyMap
	help := k.Help
	help.SetHelp("ctrl+g", "less")
	hasAttachments := len(m.attachments.List()) > 0
	hasSession := m.hasSession()
	commands := k.Commands

	switch m.state {
	case uiInitialize:
		binds = append(binds,
			[]key.Binding{
				k.Quit,
			})
	case uiChat:
		// Show cancel binding if agent is busy.
		if m.isAgentBusy() {
			cancelBinding := k.Chat.Cancel
			switch {
			case m.isCanceling:
				cancelBinding.SetHelp("esc", m.com.Text("press again to cancel"))
			case m.promptQueue > 0:
				cancelBinding.SetHelp("esc", m.com.Text("clear queue"))
			default:
				cancelBinding.SetHelp("esc esc/ctrl+c", "stop")
			}
			binds = append(binds, []key.Binding{cancelBinding})
		}

		mainBinds := []key.Binding{}
		tab := k.Tab
		switch m.focus {
		case uiFocusEditor:
			tab.SetHelp("tab", m.com.Text("focus chat"))
		default:
			tab.SetHelp("tab", m.com.Text("focus editor"))
		}

		mainBinds = append(
			mainBinds,
			tab,
			commands,
			k.Models,
			k.Sessions,
			k.ToggleYolo,
			k.CyclePermissionMode,
			k.Rewind,
			k.FocusMode,
		)
		if hasSession {
			mainBinds = append(mainBinds, k.Chat.NewSession, k.Chat.EndFollow, k.ChatSearch)
		}
		if m.previousSessionID != "" {
			mainBinds = append(mainBinds, k.BackToSession)
		}

		binds = append(binds, mainBinds)

		switch m.focus {
		case uiFocusEditor:
			editorBinds := []key.Binding{
				k.Editor.Dictate,
				k.Editor.PasteImage,
				k.Editor.AddImage,
				k.Editor.Newline,
				k.Editor.MentionFile,
				k.Editor.OpenEditor,
				k.Editor.PasteText,
				k.Editor.SelectAll,
				k.Editor.CopySelection,
				k.Editor.CutSelection,
			}
			binds = append(binds, editorBinds)
			if hasAttachments {
				binds = append(
					binds,
					[]key.Binding{
						k.Editor.AttachmentDeleteMode,
						k.Editor.DeleteAllAttachments,
						k.Editor.Escape,
					},
				)
			}
		case uiFocusSidebar:
			binds = append(
				binds,
				[]key.Binding{
					k.Chat.UpDown,
				},
				[]key.Binding{
					k.Chat.FocusChat,
				},
				[]key.Binding{
					k.Chat.Home,
					k.Chat.End,
				},
			)
		case uiFocusMain:
			binds = append(
				binds,
				[]key.Binding{
					k.Chat.UpDown,
					k.Chat.UpDownOneItem,
					k.Chat.PageUp,
					k.Chat.PageDown,
				},
				[]key.Binding{
					k.Chat.HalfPageUp,
					k.Chat.HalfPageDown,
					k.Chat.Home,
					k.Chat.End,
					k.Chat.EndFollow,
					k.Chat.FocusSidebar,
				},
				[]key.Binding{
					k.Chat.Copy,
					k.Chat.ClearHighlight,
				},
			)
			if m.pillsExpanded && hasIncompleteTodos(m.session.Todos) && m.promptQueue > 0 {
				binds = append(binds, []key.Binding{k.Chat.PillLeft})
			}
		}
	default:
		if m.session == nil {
			// no session selected
			binds = append(
				binds,
				[]key.Binding{
					commands,
					k.Models,
					k.Sessions,
					k.ToggleYolo,
				},
			)
			editorBinds := []key.Binding{
				k.Editor.Dictate,
				k.Editor.PasteImage,
				k.Editor.AddImage,
				k.Editor.Newline,
				k.Editor.MentionFile,
				k.Editor.OpenEditor,
				k.Editor.PasteText,
				k.Editor.SelectAll,
				k.Editor.CopySelection,
				k.Editor.CutSelection,
			}
			binds = append(binds, editorBinds)
			if hasAttachments {
				binds = append(
					binds,
					[]key.Binding{
						k.Editor.AttachmentDeleteMode,
						k.Editor.DeleteAllAttachments,
						k.Editor.Escape,
					},
				)
			}
		}
	}

	binds = append(
		binds,
		[]key.Binding{
			help,
			k.Quit,
		},
	)

	return binds
}

func (m *UI) currentModelSupportsImages() bool {
	return m.imageSupportRefusal() == ""
}

// imageSupportRefusal explains why image attachments are refused, or returns
// the empty string when they are allowed.
//
// The check is three lookups deep — the coder agent, the model it selects,
// and that model's catalog entry — and any of them can be the one that fails.
// A flat "model doesn't support images" names the wrong culprit for two of the
// three, so it says which lookup actually refused: that is the difference
// between editing the right line of the config and guessing.
func (m *UI) imageSupportRefusal() string {
	cfg := m.com.Config()
	if cfg == nil {
		return m.com.Text("No configuration loaded, so images can't be attached")
	}
	agentCfg, ok := cfg.Agents[config.AgentCoder]
	if !ok {
		return m.com.Text("No coder agent is configured, so images can't be attached")
	}
	model := cfg.GetModelByType(agentCfg.Model)
	if model == nil {
		sel := cfg.Models[agentCfg.Model]
		return fmt.Sprintf(m.com.Text("Model %q isn't in provider %q's catalog"), sel.Model, sel.Provider)
	}
	if !model.SupportsImages {
		return fmt.Sprintf("%s doesn't support images (set supports_attachments on it to override)", model.Name)
	}
	return ""
}

// toggleCompactMode toggles compact mode between uiChat and uiChatCompact states.
func (m *UI) toggleCompactMode() tea.Cmd {
	m.forceCompactMode = !m.forceCompactMode

	err := m.com.Workspace.SetCompactMode(config.ScopeGlobal, m.forceCompactMode)
	if err != nil {
		return util.ReportError(err)
	}

	m.updateLayoutAndSize()

	return nil
}

// updateLayoutAndSize updates the layout and sizes of UI components.
func (m *UI) updateLayoutAndSize() {
	// Determine if we should be in compact mode
	if m.state == uiChat {
		if m.forceCompactMode {
			m.isCompact = true
		} else if m.width < compactModeWidthBreakpoint || m.height < compactModeHeightBreakpoint {
			m.isCompact = true
		} else {
			m.isCompact = false
		}
	}

	// First pass sizes components from the current textarea height.
	m.layout = m.generateLayout(m.width, m.height)
	prevHeight := m.textarea.Height()
	m.updateSize()

	// The command popup spans the editor rather than its own contents,
	// so it needs the editor's width, not the window's.
	if m.completions != nil {
		m.completions.SetAvailableWidth(m.layout.editor.Dx())
	}

	// SetWidth can change textarea height due to soft-wrap recalculation.
	// If that happens, run one reconciliation pass with the new height.
	if m.textarea.Height() != prevHeight {
		m.layout = m.generateLayout(m.width, m.height)
		m.updateSize()
	}
}

// handleTextareaHeightChange checks whether the textarea height changed and,
// if so, recalculates the layout. When the chat is in follow mode it keeps
// the view scrolled to the bottom. The returned command, if non-nil, must be
// batched by the caller.
func (m *UI) handleTextareaHeightChange(prevHeight int) tea.Cmd {
	if m.textarea.Height() == prevHeight {
		return nil
	}
	m.updateLayoutAndSize()
	if m.state == uiChat && m.chat.Follow() {
		return m.chat.ScrollToBottomAndAnimate()
	}
	return nil
}

// updateTextarea updates the textarea for msg and then reconciles layout if
// the textarea height changed as a result.
func (m *UI) updateTextarea(msg tea.Msg) tea.Cmd {
	return m.updateTextareaWithPrevHeight(msg, m.textarea.Height())
}

// forwardMouseToTextarea forwards a mouse event to the textarea with
// coordinates translated into the textarea's local space. It reports whether
// the event landed within the textarea's rendered region and was forwarded.
func (m *UI) forwardMouseToTextarea(msg tea.MouseMsg) (bool, tea.Cmd) {
	mouse := msg.Mouse()

	// The textarea is rendered inside layout.editor below the attachments
	// row. renderEditorView always reserves the first row for attachments
	// (an empty line when there are none), so the textarea always starts
	// one row below the editor top, then one more for the composer frame's
	// top edge and composerPadX columns in for its left border and padding.
	const attachmentsRow = 1
	origin := image.Pt(
		m.layout.editor.Min.X+composerPadX,
		m.layout.editor.Min.Y+attachmentsRow+composerPadY,
	)

	// The textarea occupies its own height starting at the origin.
	area := image.Rectangle{Min: origin, Max: origin.Add(image.Pt(m.layout.editor.Dx()-composerChrome, m.textarea.Height()))}
	if !image.Pt(mouse.X, mouse.Y).In(area) {
		return false, nil
	}

	rel := tea.Mouse{
		X:      mouse.X - origin.X,
		Y:      mouse.Y - origin.Y,
		Button: mouse.Button,
		Mod:    mouse.Mod,
	}

	switch msg.(type) {
	case tea.MouseClickMsg:
		if rel.Button != uv.MouseLeft {
			return false, nil
		}
		m.textareaMouseSelecting = true
		m.textarea.BeginSelection(rel.X, rel.Y)
		return true, nil
	case tea.MouseMotionMsg:
		if !m.textareaMouseSelecting {
			return true, nil
		}
		m.textarea.ExtendSelection(rel.X, rel.Y)
		return true, nil
	case tea.MouseReleaseMsg:
		m.textarea.EndSelection()
		m.textareaMouseSelecting = false
		return true, nil
	default:
		return false, nil
	}
}

// updateTextareaWithPrevHeight is for cases when the height of the layout may
// have changed.
//
// Particularly, it's for cases where the textarea changes before
// textarea.Update is called (for example, SetValue, Reset, and InsertRune). We
// pass the height from before those changes took place so we can compare
// "before" vs "after" sizing and recalculate the layout if the textarea grew
// or shrank.
func (m *UI) updateTextareaWithPrevHeight(msg tea.Msg, prevHeight int) tea.Cmd {
	ta, cmd := m.textarea.Update(msg)
	m.textarea = ta
	return tea.Batch(cmd, m.handleTextareaHeightChange(prevHeight))
}

// updateSize updates the sizes of UI components based on the current layout.
func (m *UI) updateSize() {
	// Set status width
	m.status.SetWidth(m.layout.status.Dx())

	m.chat.SetSize(m.layout.main.Dx(), m.layout.main.Dy())
	m.textarea.MaxHeight = TextareaMaxHeight
	m.textarea.SetWidth(m.layout.editor.Dx() - composerChrome)
	m.renderPills()
}

// generateLayout calculates the layout rectangles for all UI components based
// on the current UI state and terminal dimensions.
func (m *UI) generateLayout(w, h int) uiLayout {
	// The screen area we're working with
	area := image.Rect(0, 0, w, h)

	// The help height
	helpHeight := 1
	// The editor height: textarea height + margin for attachments and bottom spacing.
	// When an inline editor is active, use its height instead.
	editorHeight := m.textarea.Height() + editorHeightMargin
	if m.activeInline != nil {
		// The editor content width depends only on terminal width
		// and layout (not on editor height), so passing the current
		// frame's width to Height() keeps layout in sync with the
		// width Draw will use, preventing flicker during fast resize.
		editorWidth := m.editorContentWidth()
		if m.focus == uiFocusEditor {
			editorHeight = m.activeInline.Height(editorWidth)
		} else if qf, ok := m.activeInline.(*dialog.QuestionForm); ok && m.shouldCollapseQuestion(qf) {
			editorHeight = qf.CollapsedHeight() + 1
		} else {
			editorHeight = m.activeInline.Height(editorWidth)
		}
	}
	// The sidebar width
	sidebarWidth := 32
	// The header height: enough for the compact lettering by default, grown
	// to fit the pixel-art wordmark when it fits without starving the main
	// content area.
	landingHeaderHeight := 4
	if _, bannerRows, ok := logo.BannerSize(w - 4); ok {
		const mainAreaReserve = 14
		if h-bannerRows >= mainAreaReserve {
			landingHeaderHeight = bannerRows + 1
		}
	}

	var helpKeyMap help.KeyMap = m
	if m.status != nil && m.status.ShowingAll() {
		for _, row := range helpKeyMap.FullHelp() {
			helpHeight = max(helpHeight, len(row))
		}
	}

	// Add app margins
	var appRect, helpRect image.Rectangle
	layout.Vertical(
		layout.Len(area.Dy()-helpHeight),
		layout.Fill(1),
	).Split(area).Assign(&appRect, &helpRect)
	appRect.Min.Y += 1
	appRect.Max.Y -= 1
	helpRect.Min.Y -= 1
	appRect.Min.X += 1
	appRect.Max.X -= 1

	if slices.Contains([]uiState{uiOnboarding, uiInitialize, uiLanding}, m.state) {
		// extra padding on left and right for these states
		appRect.Min.X += 1
		appRect.Max.X -= 1
	}

	uiLayout := uiLayout{
		area:   area,
		status: helpRect,
	}

	// Handle different app states
	switch m.state {
	case uiOnboarding, uiInitialize:
		// Layout
		//
		// header
		// ------
		// main
		// ------
		// help

		var headerRect, mainRect image.Rectangle
		layout.Vertical(
			layout.Len(landingHeaderHeight),
			layout.Fill(1),
		).Split(appRect).Assign(&headerRect, &mainRect)
		uiLayout.header = headerRect
		uiLayout.main = mainRect

	case uiLanding:
		// Layout
		//
		// header
		// ------
		// main
		// ------
		// editor
		// ------
		// help
		var headerRect, mainRect image.Rectangle
		layout.Vertical(
			layout.Len(landingHeaderHeight),
			layout.Fill(1),
		).Split(appRect).Assign(&headerRect, &mainRect)
		var editorRect image.Rectangle
		layout.Vertical(
			layout.Len(mainRect.Dy()-editorHeight),
			layout.Fill(1),
		).Split(mainRect).Assign(&mainRect, &editorRect)
		// Remove extra padding from editor (but keep it for header and main)
		editorRect.Min.X -= 1
		editorRect.Max.X += 1
		uiLayout.header = headerRect
		uiLayout.main = mainRect
		uiLayout.editor = editorRect

	case uiChat:
		if m.isCompact {
			// Layout
			//
			// compact-header
			// ------
			// main
			// ------
			// editor
			// ------
			// help
			const compactHeaderHeight = 1
			var headerRect, mainRect image.Rectangle
			layout.Vertical(
				layout.Len(compactHeaderHeight),
				layout.Fill(1),
			).Split(appRect).Assign(&headerRect, &mainRect)
			detailsHeight := min(sessionDetailsMaxHeight, area.Dy()-1) // One row for the header
			var sessionDetailsArea image.Rectangle
			layout.Vertical(
				layout.Len(detailsHeight),
				layout.Fill(1),
			).Split(appRect).Assign(&sessionDetailsArea, new(image.Rectangle))
			uiLayout.sessionDetails = sessionDetailsArea
			uiLayout.sessionDetails.Min.Y += compactHeaderHeight // adjust for header
			// Add one line gap between header and main content
			mainRect.Min.Y += 1
			var editorRect image.Rectangle
			layout.Vertical(
				layout.Len(mainRect.Dy()-editorHeight),
				layout.Fill(1),
			).Split(mainRect).Assign(&mainRect, &editorRect)
			mainRect.Max.X -= 1 // Add padding right
			uiLayout.header = headerRect
			pillsHeight := m.pillsAreaHeight()
			if pillsHeight > 0 {
				pillsHeight = min(pillsHeight, mainRect.Dy())
				var chatRect, pillsRect image.Rectangle
				layout.Vertical(
					layout.Len(mainRect.Dy()-pillsHeight),
					layout.Fill(1),
				).Split(mainRect).Assign(&chatRect, &pillsRect)
				uiLayout.main = chatRect
				uiLayout.pills = pillsRect
			} else {
				uiLayout.main = mainRect
			}
			// Add bottom margin to main
			uiLayout.main.Max.Y -= 1
			uiLayout.editor = editorRect
		} else {
			// Layout
			//
			// ------|---
			// main  |
			// ------| side
			// editor|
			// ----------
			// help

			effectiveSidebarWidth := sidebarWidth
			if m.focusMode {
				// Focus mode: give the chat the sidebar's width back
				// instead of drawing it.
				effectiveSidebarWidth = 0
			}
			var mainRect, sideRect image.Rectangle
			layout.Horizontal(
				layout.Len(appRect.Dx()-effectiveSidebarWidth),
				layout.Fill(1),
			).Split(appRect).Assign(&mainRect, &sideRect)
			// Add padding left
			sideRect.Min.X += 1
			var editorRect image.Rectangle
			layout.Vertical(
				layout.Len(mainRect.Dy()-editorHeight),
				layout.Fill(1),
			).Split(mainRect).Assign(&mainRect, &editorRect)
			mainRect.Max.X -= 1 // Add padding right
			uiLayout.sidebar = sideRect
			pillsHeight := m.pillsAreaHeight()
			if pillsHeight > 0 {
				pillsHeight = min(pillsHeight, mainRect.Dy())
				var chatRect, pillsRect image.Rectangle
				layout.Vertical(
					layout.Len(mainRect.Dy()-pillsHeight),
					layout.Fill(1),
				).Split(mainRect).Assign(&chatRect, &pillsRect)
				uiLayout.main = chatRect
				uiLayout.pills = pillsRect
			} else {
				uiLayout.main = mainRect
			}
			// Add bottom margin to main
			uiLayout.main.Max.Y -= 1
			uiLayout.editor = editorRect
		}
	}

	return uiLayout
}

// uiLayout defines the positioning of UI elements.
type uiLayout struct {
	// area is the overall available area.
	area uv.Rectangle

	// header is the header shown in special cases
	// e.x when the sidebar is collapsed
	// or when in the landing page
	// or in init/config
	header uv.Rectangle

	// main is the area for the main pane. (e.x chat, configure, landing)
	main uv.Rectangle

	// pills is the area for the pills panel.
	pills uv.Rectangle

	// editor is the area for the editor pane.
	editor uv.Rectangle

	// sidebar is the area for the sidebar.
	sidebar uv.Rectangle

	// status is the area for the status view.
	status uv.Rectangle

	// session details is the area for the session details overlay in compact mode.
	sessionDetails uv.Rectangle
}

func (m *UI) openEditor(value string) tea.Cmd {
	tmpfile, err := os.CreateTemp("", "msg_*.md")
	if err != nil {
		return util.ReportError(err)
	}
	tmpPath := tmpfile.Name()
	defer tmpfile.Close() //nolint:errcheck
	if _, err := tmpfile.WriteString(value); err != nil {
		return util.ReportError(err)
	}
	cmd, err := editor.Command(
		"atlas",
		tmpPath,
		editor.AtPosition(
			m.textarea.Line()+1,
			m.textarea.Column()+1,
		),
	)
	if err != nil {
		return util.ReportError(err)
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		defer func() {
			_ = os.Remove(tmpPath)
		}()

		if err != nil {
			return util.ReportError(err)
		}
		content, err := os.ReadFile(tmpPath)
		if err != nil {
			return util.ReportError(err)
		}
		if len(content) == 0 {
			return util.ReportWarn(m.com.Text("Message is empty"))
		}
		return openEditorMsg{
			Text: strings.TrimSpace(string(content)),
		}
	})
}

// permissionModeLabel returns the human-readable label for a permission
// mode, used in status messages after a toggle or cycle.
func permissionModeLabel(mode permission.PermissionMode) string {
	switch mode {
	case permission.ModeBypass:
		return "bypass (yolo)"
	case permission.ModePlan:
		return "plan (read-only)"
	case permission.ModeAutoAcceptEdits:
		return "auto-accept edits"
	case permission.ModeAutoApprove:
		return "auto-approve safe operations"
	default:
		return "manual"
	}
}

// setEditorPrompt configures the textarea prompt function based on bang
// mode or the current permission mode.
func (m *UI) setEditorPrompt(mode permission.PermissionMode) {
	if m.bangMode {
		m.textarea.SetPromptFunc(4, m.bangPromptFunc)
		return
	}
	switch mode {
	case permission.ModeBypass:
		m.textarea.SetPromptFunc(4, m.yoloPromptFunc)
	case permission.ModePlan:
		m.textarea.SetPromptFunc(4, m.planPromptFunc)
	case permission.ModeAutoAcceptEdits:
		m.textarea.SetPromptFunc(4, m.autoAcceptPromptFunc)
	default:
		m.textarea.SetPromptFunc(4, m.normalPromptFunc)
	}
}

// normalPromptFunc returns the normal editor prompt style ("  > " on first
// line, "::: " on subsequent lines).
func (m *UI) normalPromptFunc(info textarea.PromptInfo) string {
	t := m.com.Styles
	if info.LineNumber == 0 {
		if info.Focused {
			return "  > "
		}
		return "::: "
	}
	if info.Focused {
		return t.Editor.PromptNormalFocused.Render()
	}
	return t.Editor.PromptNormalBlurred.Render()
}

// yoloPromptFunc returns the yolo mode editor prompt style with warning icon
// and colored dots.
func (m *UI) yoloPromptFunc(info textarea.PromptInfo) string {
	t := m.com.Styles
	if info.LineNumber == 0 {
		if info.Focused {
			return t.Editor.PromptYoloIconFocused.Render()
		} else {
			return t.Editor.PromptYoloIconBlurred.Render()
		}
	}
	if info.Focused {
		return t.Editor.PromptYoloDotsFocused.Render()
	}
	return t.Editor.PromptYoloDotsBlurred.Render()
}

// planPromptFunc returns the plan mode editor prompt style (read-only).
func (m *UI) planPromptFunc(info textarea.PromptInfo) string {
	t := m.com.Styles
	if info.LineNumber == 0 {
		if info.Focused {
			return t.Editor.PromptPlanIconFocused.Render()
		}
		return t.Editor.PromptPlanIconBlurred.Render()
	}
	if info.Focused {
		return t.Editor.PromptPlanDotsFocused.Render()
	}
	return t.Editor.PromptPlanDotsBlurred.Render()
}

// autoAcceptPromptFunc returns the auto-accept-edits mode editor prompt
// style.
func (m *UI) autoAcceptPromptFunc(info textarea.PromptInfo) string {
	t := m.com.Styles
	if info.LineNumber == 0 {
		if info.Focused {
			return t.Editor.PromptAutoAcceptIconFocused.Render()
		}
		return t.Editor.PromptAutoAcceptIconBlurred.Render()
	}
	if info.Focused {
		return t.Editor.PromptAutoAcceptDotsFocused.Render()
	}
	return t.Editor.PromptAutoAcceptDotsBlurred.Render()
}

// bangPromptFunc returns the bang mode editor prompt style with Turtle-colored
// icon and dots.
func (m *UI) bangPromptFunc(info textarea.PromptInfo) string {
	t := m.com.Styles
	if info.LineNumber == 0 {
		if info.Focused {
			return t.Editor.PromptBangIconFocused.Render()
		}
		return t.Editor.PromptBangIconBlurred.Render()
	}
	if info.Focused {
		return t.Editor.PromptBangDotsFocused.Render()
	}
	return t.Editor.PromptBangDotsBlurred.Render()
}

// closeCompletions closes the completions popup and resets state.
func (m *UI) closeCompletions() {
	m.completionsOpen = false
	m.completionsQuery = ""
	m.completionsStartIndex = 0
	m.completions.Close()
}

// insertCompletionText replaces the @query in the textarea with the given text.
// Returns false if the replacement cannot be performed.
func (m *UI) insertCompletionText(text string) bool {
	value := m.textarea.Value()
	if m.completionsStartIndex > len(value) {
		return false
	}

	word := m.textareaWord()
	endIdx := min(m.completionsStartIndex+len(word), len(value))
	newValue := value[:m.completionsStartIndex] + text + value[endIdx:]
	m.textarea.SetValue(newValue)
	m.textarea.MoveToEnd()
	m.textarea.InsertRune(' ')
	return true
}

// clearSlashQuery removes the typed "/query" text from the textarea.
// Unlike a file or resource completion, selecting a command runs it
// directly rather than inserting anything in its place, so there is no
// insertCompletionText-style replacement text here -- just the removal.
func (m *UI) clearSlashQuery() tea.Cmd {
	value := m.textarea.Value()
	if m.completionsStartIndex > len(value) {
		return nil
	}

	prevHeight := m.textarea.Height()
	word := m.textareaWord()
	endIdx := min(m.completionsStartIndex+len(word), len(value))
	m.textarea.SetValue(value[:m.completionsStartIndex] + value[endIdx:])
	m.textarea.SetCursorColumn(m.completionsStartIndex)
	return m.handleTextareaHeightChange(prevHeight)
}

// insertFileCompletion inserts the selected file path into the textarea,
// replacing the @query, and adds the file as an attachment.
func (m *UI) insertFileCompletion(path string) tea.Cmd {
	prevHeight := m.textarea.Height()
	if !m.insertCompletionText(path) {
		return nil
	}
	heightCmd := m.handleTextareaHeightChange(prevHeight)

	fileCmd := func() tea.Msg {
		absPath, _ := filepath.Abs(path)

		if m.hasSession() {
			// Skip attachment if file was already read and hasn't been modified.
			lastRead := m.com.Workspace.FileTrackerLastReadTime(context.Background(), m.session.ID, absPath)
			if !lastRead.IsZero() {
				if info, err := os.Stat(path); err == nil && !info.ModTime().After(lastRead) {
					return nil
				}
			}
		} else if slices.Contains(m.sessionFileReads, absPath) {
			return nil
		}

		m.sessionFileReads = append(m.sessionFileReads, absPath)

		// Add file as attachment.
		content, err := os.ReadFile(path)
		if err != nil {
			// If it fails, let the LLM handle it later.
			return nil
		}

		return message.Attachment{
			FilePath: path,
			FileName: filepath.Base(path),
			MimeType: mimeOf(content),
			Content:  content,
		}
	}
	return tea.Batch(heightCmd, fileCmd)
}

// insertMCPResourceCompletion inserts the selected resource into the textarea,
// replacing the @query, and adds the resource as an attachment.
func (m *UI) insertMCPResourceCompletion(item completions.ResourceCompletionValue) tea.Cmd {
	displayText := cmp.Or(item.Title, item.URI)

	prevHeight := m.textarea.Height()
	if !m.insertCompletionText(displayText) {
		return nil
	}
	heightCmd := m.handleTextareaHeightChange(prevHeight)

	resourceCmd := func() tea.Msg {
		contents, err := m.com.Workspace.ReadMCPResource(
			context.Background(),
			item.MCPName,
			item.URI,
		)
		if err != nil {
			slog.Warn("Failed to read MCP resource", "uri", item.URI, "error", err)
			return nil
		}
		if len(contents) == 0 {
			return nil
		}

		content := contents[0]
		var data []byte
		if content.Text != "" {
			data = []byte(content.Text)
		} else if len(content.Blob) > 0 {
			data = content.Blob
		}
		if len(data) == 0 {
			return nil
		}

		mimeType := item.MIMEType
		if mimeType == "" && content.MIMEType != "" {
			mimeType = content.MIMEType
		}
		if mimeType == "" {
			mimeType = "text/plain"
		}

		return message.Attachment{
			FilePath: item.URI,
			FileName: displayText,
			MimeType: mimeType,
			Content:  data,
		}
	}
	return tea.Batch(heightCmd, resourceCmd)
}

// completionsPosition returns the X and Y position for the completions popup.
func (m *UI) completionsPosition() image.Point {
	cur := m.textarea.Cursor()
	if cur == nil {
		return image.Point{
			X: m.layout.editor.Min.X,
			Y: m.layout.editor.Min.Y,
		}
	}
	return image.Point{
		X: cur.X + m.layout.editor.Min.X,
		Y: m.layout.editor.Min.Y + cur.Y,
	}
}

// textareaWord returns the current word at the cursor position.
func (m *UI) textareaWord() string {
	return m.textarea.Word()
}

// isWhitespace returns true if the byte is a whitespace character.
func isWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// isAgentBusy returns true if the agent coordinator exists and is currently
// busy processing a request. It only reads the memoized state (it runs in
// per-message paths like the textarea placeholder, where a workspace probe
// would be an HTTP round-trip per keystroke in client/server mode); the
// value is refreshed off-thread, see workspace_cache.go.
func (m *UI) isAgentBusy() bool {
	if m.bangCancel != nil {
		return true
	}
	return m.agentBusyCache.val
}

// hasSession returns true if there is an active session with a valid ID.
func (m *UI) hasSession() bool {
	return m.session != nil && m.session.ID != ""
}

// CurrentSession returns the active session, or nil when there is none.
// It is safe to call after the TUI has exited.
func (m *UI) CurrentSession() *session.Session {
	return m.session
}

// mimeOf detects the MIME type of the given content.
func mimeOf(content []byte) string {
	mimeBufferSize := min(512, len(content))
	return http.DetectContentType(content[:mimeBufferSize])
}

var readyPlaceholders = [...]string{
	"Ready!",
	"Ready...",
	"Ready?",
	"Ready for instructions",
}

var workingPlaceholders = [...]string{
	"Working!",
	"Working...",
	"Brrrrr...",
	"Prrrrrrrr...",
	"Processing...",
	"Thinking...",
}

// randomizePlaceholders selects random placeholder text for the textarea's
// ready and working states.
func (m *UI) randomizePlaceholders() {
	m.workingPlaceholder = m.com.Text(workingPlaceholders[rand.Intn(len(workingPlaceholders))])
	m.readyPlaceholder = m.com.Text(readyPlaceholders[rand.Intn(len(readyPlaceholders))])
}

// renderEditorView renders the editor view with attachments if any.
func (m *UI) renderEditorView(width int) string {
	var attachmentsView string
	if len(m.attachments.List()) > 0 {
		attachmentsView = m.attachments.Render(width)
	}
	return strings.Join([]string{
		attachmentsView,
		// Framed at the editor rect's width, which is also what the
		// textarea was sized from (minus the frame's chrome), so the
		// border always lines up with the text inside it.
		m.composerFrame(m.textarea.View(), m.layout.editor.Dx()),
		"", // margin at bottom of editor
	}, "\n")
}

// applyThemeForProvider swaps the active theme to the one associated with
// the given provider, but only when that theme differs from the one
// already applied. Most providers share a single theme, so re-selecting a
// model from the same theme family would otherwise pay the full cost of
// invalidating the markdown renderer cache and re-rendering the entire
// transcript for no visible change.
func (m *UI) applyThemeForProvider(providerID string) {
	// A theme the user picked with /theme wins over the provider default.
	if m.themeManual {
		return
	}
	key := styles.ThemeKeyForProvider(providerID)
	if key == m.themeKey {
		return
	}
	m.themeKey = key
	m.applyTheme(styles.ThemeForProvider(providerID))
}

// applyTheme replaces the active styles with the given theme, drops the
// shared markdown renderer cache, and refreshes every component that
// caches style data.
func (m *UI) applyTheme(s styles.Styles) {
	s.Locale = m.com.Styles.Locale
	*m.com.Styles = s
	common.InvalidateMarkdownRendererCache()
	m.refreshStyles()
}

// refreshStyles pushes the current *m.com.Styles into every subcomponent
// that copies or pre-renders style-dependent values at construction time.
func (m *UI) refreshStyles() {
	t := m.com.Styles
	m.header.refresh()
	m.textarea.SetStyles(t.Editor.Textarea)
	m.completions.SetStyles(t.Completions.Normal, t.Completions.Focused, t.Completions.Match)
	m.completions.SetInfoStyle(t.Completions.Info)
	m.attachments.Renderer().SetStyles(
		t.Attachments.Normal,
		t.Attachments.Deleting,
		t.Attachments.Image,
		t.Attachments.Text,
		t.Attachments.Skill,
		t.Attachments.Remove,
	)
	m.todoSpinner.Style = t.Pills.TodoSpinner
	m.status.help.Styles = t.Help
	m.chat.InvalidateRenderCaches()
}

// attachSkill reads a skill's content by ID and returns it as a markdown
// attachment to be added to the attachment toolbar. The user can then
// compose a message and send it with the skill attached.
// The name parameter is used as a fallback when the server does not
// return one.
func (m *UI) attachSkill(skillID, name string) tea.Cmd {
	return func() tea.Msg {
		content, result, err := m.com.Workspace.ReadSkill(context.Background(), skillID)
		if err != nil {
			return util.NewErrorMsg(err)
		}
		fileName := result.Name
		if fileName == "" {
			fileName = name
		}
		return message.Attachment{
			FilePath: fileName,
			FileName: fileName,
			MimeType: "text/markdown",
			Content:  content,
		}
	}
}

// sendMessage sends a message with the given content and attachments.

// ensureSession makes sure there is a session to attach work to,
// creating one and switching to the chat view if there is not. It
// returns the command that loads a newly created session, or nil when
// one already existed.
//
// Sending a prompt is not the only thing that needs a session -- setting
// a goal does too, and refusing that on the welcome screen made the same
// command work in one place and not the other for no reason the user
// could see.
func (m *UI) ensureSession() (tea.Cmd, error) {
	if m.hasSession() {
		return nil, nil
	}
	newSession, err := m.com.Workspace.CreateSession(context.Background(), m.com.Text("New Session"))
	if err != nil {
		return nil, err
	}
	if m.forceCompactMode {
		m.isCompact = true
	}
	var cmd tea.Cmd
	if newSession.ID != "" {
		m.session = &newSession
		cmd = m.loadSession(newSession.ID)
	}
	m.setState(uiChat, m.focus)
	return cmd, nil
}

// toggleStash parks the composer text in a single slot, or restores it when
// the composer is already empty. Stashing a non-empty draft never destroys
// the previous stash silently — it replaces it, matching Claude's single-slot
// behaviour.
func (m *UI) toggleStash() tea.Cmd {
	prevHeight := m.textarea.Height()
	if strings.TrimSpace(m.textarea.Value()) != "" {
		m.stashText = m.textarea.Value()
		m.textarea.Reset()
		m.historyReset()
		return m.handleTextareaHeightChange(prevHeight)
	}
	if m.stashText == "" {
		return nil
	}
	m.textarea.SetValue(m.stashText)
	m.stashText = ""
	return m.handleTextareaHeightChange(prevHeight)
}

// submitComposer reads the composer and sends it. sendNow interrupts the
// running turn before sending; queue marks the prompt as its own follow-up
// turn instead of folding it into the active one. The plain Enter path
// (both false) is a steer while the agent is busy.
func (m *UI) submitComposer(sendNow, queue bool) tea.Cmd {
	prevHeight := m.textarea.Height()
	value := m.textarea.Value()
	if before, ok := strings.CutSuffix(value, "\\"); ok {
		// A trailing backslash means the user wants a newline, not a send.
		m.textarea.SetValue(before)
		return m.handleTextareaHeightChange(prevHeight)
	}

	m.draftGen++
	m.textarea.Reset()
	var cmds []tea.Cmd
	if cmd := m.handleTextareaHeightChange(prevHeight); cmd != nil {
		cmds = append(cmds, cmd)
	}

	value = strings.TrimSpace(value)
	if value == "exit" || value == "quit" {
		return m.openQuitDialog()
	}

	if m.bangMode && value != "" {
		m.bangMode = false
		m.setEditorPrompt(m.permissionModeCached())
		m.randomizePlaceholders()
		m.historyReset()
		cmds = append(cmds, m.runShellCommand(value))
		return tea.Batch(cmds...)
	}

	attachments := m.attachments.List()
	m.attachments.Reset()
	if len(value) == 0 && !message.ContainsTextAttachment(attachments) {
		return tea.Batch(cmds...)
	}

	m.randomizePlaceholders()
	m.historyReset()

	if sendNow {
		if cmd := m.doCancelAgent("send-now"); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if m.isAgentBusy() {
		// A muted transcript row marks that this prompt did not start a new
		// turn: it either steers the running one or waits behind it. The row
		// is UI-only; the real user message still arrives from the server.
		display := value
		var label string
		if queue {
			label = m.com.Text("Queued for the next turn.")
			// The new-turn marker makes the server mint a fresh RunID, so
			// the prompt runs as an independent turn once the current one
			// ends instead of folding into it.
			value = newTurnMarker + value
		} else if !sendNow {
			label = m.com.Text("Steering the running turn.")
		}
		if label != "" {
			notice := chat.NewNoticeItem(
				m.com.Styles,
				fmt.Sprintf("notice-%d", time.Now().UnixNano()),
				label,
				display,
			)
			m.chat.AppendMessages(notice)
			cmds = append(cmds, m.chat.ScrollToBottomAndAnimate())
		}
	}

	cmds = append(cmds, m.sendMessage(value, attachments...), m.loadPromptHistory())
	return tea.Batch(cmds...)
}

func (m *UI) sendMessage(content string, attachments ...message.Attachment) tea.Cmd {
	if err := m.com.Workspace.AgentReadyErr(); err != nil {
		return util.ReportError(err)
	}

	// "/btw <question>" is answered on the side and is never sent to the
	// agent, so it works while the agent is busy.
	if cmd, handled := m.interceptSideQuestionCommand(content); handled {
		return cmd
	}

	// "/goal <what to reach>" sets the goal instead of being sent as a
	// prompt. Handled here rather than in the completions popup because
	// the popup filters on one word: by the time a goal has a space in
	// it, the popup is no longer the thing receiving the keystrokes.
	if cmd, handled := m.interceptGoalCommand(content); handled {
		return cmd
	}
	if cmd, handled := m.interceptSwarmCommand(content); handled {
		return cmd
	}
	if cmd, handled := m.interceptSageCommand(content); handled {
		return cmd
	}
	if cmd, handled := m.interceptReviewCommand(content); handled {
		return cmd
	}
	// /queue take|clear|remove|move|list edit the queue instead of queueing
	// another prompt.
	if cmd, handled := m.interceptQueueEditCommand(content); handled {
		return cmd
	}
	if cmd, handled := m.interceptThemeCommand(content); handled {
		return cmd
	}
	if routed, handled := explicitTurnCommand(content); handled {
		if routed == "" {
			return util.ReportWarn(m.com.Text("Provide a message after /steer or /queue."))
		}
		content = routed
	}

	// Start the turn timer.
	common.StartTurn()

	var cmds []tea.Cmd
	loadCmd, err := m.ensureSession()
	if err != nil {
		return util.ReportError(err)
	}
	if loadCmd != nil {
		cmds = append(cmds, loadCmd)
	}

	ctx := context.Background()
	cmds = append(cmds, func() tea.Msg {
		for _, path := range m.sessionFileReads {
			m.com.Workspace.FileTrackerRecordRead(ctx, m.session.ID, path)
			m.com.Workspace.LSPStart(ctx, path)
		}
		return nil
	})

	// Capture session ID to avoid race with main goroutine updating m.session.
	sessionID := m.session.ID
	var previewID string
	if cmd := m.previewFirstPrompt(content, attachments); cmd != nil {
		cmds = append(cmds, cmd)
		previewID = m.firstPrompt.user.ID
	}
	// Optimistically mark the agent busy: the prompt we are about to submit
	// either starts a run or is enqueued behind one. This keeps esc pressed
	// right after enter routing to cancelAgent instead of reading a stale
	// idle value; the authoritative state arrives via agentRunSubmittedMsg.
	// Bump the busy/queue generations so any probe started before this
	// optimistic write is discarded rather than reverting us to idle.
	m.agentBusyCache.set(true)
	m.busyFetchGen++
	m.invalidatePromptQueue()
	cmds = append(cmds, func() tea.Msg {
		// AgentRun is fire-and-forget: it returns once the prompt has
		// been accepted (HTTP 202) or synchronously with a validation
		// or transport error. Run failures and cancellation surface
		// through SSE-derived events, not this return value.
		err := m.com.Workspace.AgentRun(context.Background(), sessionID, content, attachments...)
		return agentRunSubmittedMsg{sessionID: sessionID, previewID: previewID, err: err}
	})
	return tea.Batch(cmds...)
}

// runShellCommand executes a shell command server-side without triggering
// the LLM. The result is displayed as a tool-style item in the chat.
func (m *UI) runShellCommand(command string) tea.Cmd {
	return m.runShellCommandInternal(command, false)
}

// runShellCommandInternal is the shared implementation for bang-mode shell
// execution. isFirstMessage indicates the command is the first user message
// in a newly created session, which triggers title generation.
func (m *UI) runShellCommandInternal(command string, isFirstMessage bool) tea.Cmd {
	var cmds []tea.Cmd
	if !m.hasSession() {
		newSession, err := m.com.Workspace.CreateSession(context.Background(), m.com.Text("New Session"))
		if err != nil {
			return util.ReportError(err)
		}
		if m.forceCompactMode {
			m.isCompact = true
		}
		if newSession.ID != "" {
			m.session = &newSession
			cmds = append(cmds, m.loadSession(newSession.ID))
		}
		m.setState(uiChat, m.focus)
		// Defer shell execution until loadSessionMsg fires so the chat
		// list is stable before we add items or start streaming.
		m.pendingBangCommand = command
		return tea.Batch(cmds...)
	}

	sessionID := m.session.ID
	contentWidth := min(m.layout.main.Dx()-2, 120)

	// Append a pending shell item immediately so the user sees feedback.
	pendingItem := chat.NewPendingShellItem(m.com.Styles, command)
	m.chat.AppendMessages(pendingItem)
	if cmd := m.chat.ScrollToBottomAndAnimate(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := pendingItem.StartAnimation(); cmd != nil {
		cmds = append(cmds, cmd)
	}

	// Stream output via channel. The progress callback writes chunks
	// to streamCh; a reader cmd converts them to shellStreamMsg values.
	streamCh := make(chan string, 64)
	pendingID := pendingItem.ID()

	onProgress := func(chunk string) {
		select {
		case streamCh <- chunk:
		default:
			// Drop if UI can't keep up.
		}
	}

	// Reader cmd: drains streamCh into shellStreamMsg until closed.
	cmds = append(cmds, func() tea.Msg {
		chunk, ok := <-streamCh
		if !ok {
			return nil
		}
		return shellStreamMsg{PendingID: pendingID, Chunk: chunk, streamCh: streamCh}
	})

	ctx, cancel := context.WithCancel(context.Background())
	m.bangCancel = cancel

	cmds = append(cmds, func() tea.Msg {
		resp, err := m.com.Workspace.AgentRunShellCommand(ctx, sessionID, command, contentWidth, onProgress, isFirstMessage)
		close(streamCh)
		if err != nil && !errors.Is(err, context.Canceled) {
			return util.InfoMsg{
				Type: util.InfoTypeError,
				Msg:  fmt.Sprintf("shell: %v", err),
			}
		}
		exitCode := resp.ExitCode
		if errors.Is(err, context.Canceled) {
			exitCode = 130 // conventional SIGINT exit code
		}
		return shellResultMsg{
			PendingID: pendingID,
			Command:   command,
			Output:    resp.Output,
			ExitCode:  exitCode,
		}
	})
	return tea.Batch(cmds...)
}

const cancelTimerDuration = 2 * time.Second

// cancelTimerCmd creates a command that expires the cancel timer.
func cancelTimerCmd() tea.Cmd {
	return tea.Tick(cancelTimerDuration, func(time.Time) tea.Msg {
		return cancelTimerExpiredMsg{}
	})
}

// cancelAgent handles the cancel key press. The first press sets isCanceling to true
// and starts a timer. The second press (before the timer expires) actually
// cancels the agent.
func (m *UI) cancelAgent() tea.Cmd {
	if !m.hasSession() {
		return nil
	}

	// Gate on the memoized ready state: esc is a hot key and AgentIsReady
	// is a synchronous HTTP round-trip in client/server mode.
	if !m.agentReady {
		return nil
	}

	if m.isCanceling {
		// Second escape press — actually cancel.
		m.isCanceling = false
		return m.doCancelAgent("esc")
	}

	// When the queue pill is expanded and focused, esc acts on it — it
	// clears the queue instead of touching the running turn. Everywhere
	// else esc arms the interrupt, so an accidental press no longer
	// destroys queued prompts; a second press cancels the turn.
	if m.pillsExpanded && m.promptQueue > 0 && m.effectiveFocusedSection() == pillSectionQueue {
		m.com.Workspace.AgentClearQueue(m.session.ID)
		m.promptQueue = 0
		m.promptQueueItems = nil
		m.promptQueueCheckedAt = time.Now()
		// Bump the queue generation so a fetch started before this clear
		// cannot land and repopulate the pill we just emptied.
		m.invalidatePromptQueue()
		m.updateLayoutAndSize()
		return nil
	}

	// First escape press - set canceling state and start timer.
	m.isCanceling = true
	return cancelTimerCmd()
}

// interruptAgent stops a running turn on a single key press, no confirmation
// step. It exists for ctrl+c: unlike esc (also bound to closing dialogs,
// clearing selections, and other low-stakes UI dismissals, so it needs the
// press-twice guard against an accidental cancel), ctrl+c has one universal
// meaning to a terminal user -- stop what's running right now -- and making
// it ask "are you sure?" the one time it matters most just teaches people to
// stop trusting it.
func (m *UI) interruptAgent() tea.Cmd {
	if !m.hasSession() || !m.agentReady {
		return nil
	}
	m.isCanceling = false
	return m.doCancelAgent("ctrl+c")
}

// doCancelAgent performs the actual cancellation shared by cancelAgent's
// second escape press and interruptAgent's single ctrl+c press. via names
// the gesture, for the log.
func (m *UI) doCancelAgent(via string) tea.Cmd {
	slog.Info("Turn canceled from the UI", "session_id", m.session.ID, "via", via)
	m.clearFirstPromptPreview()
	// Cancel a running bang command if one is in progress.
	if m.bangCancel != nil {
		m.bangCancel()
		m.bangCancel = nil
	}

	m.com.Workspace.AgentCancel(m.session.ID)
	// Stop the spinning todo indicator and drop the memoized busy
	// state the cancel just changed; the pill re-renders now from
	// last-known state and again when the off-thread refresh (and
	// the agent's own events) land.
	m.todoIsSpinning = false
	m.invalidateBusyCaches()
	m.renderPills()
	return m.dispatchBusyRefresh()
}

// interruptedContentMsg carries the partial assistant response text
// found after interruptWithCorrection cancels a turn, so the composer
// can be pre-filled with it. An empty Text means nothing worth carrying
// forward was found (no session, no messages yet, or the last message
// was not from the assistant), in which case the composer is left
// alone.
type interruptedContentMsg struct {
	text string
}

// maxInterruptedContentChars caps how much of the interrupted response
// gets quoted back into the composer -- enough to remind the user (and
// the model, once this is sent) what was being said, not a full replay.
const maxInterruptedContentChars = 500

// truncateInterruptedContent trims trailing whitespace (a cut-off
// stream often ends mid-word or mid-line) and caps length by rune
// count, not byte count, so multi-byte text is never split mid-rune.
func truncateInterruptedContent(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxInterruptedContentChars {
		return s
	}
	return string(r[:maxInterruptedContentChars]) + "…"
}

// interruptWithCorrection is "time travel": instead of waiting out a
// response already headed somewhere wrong, or cancelling and losing the
// thread entirely, it cancels the current turn (the same cancellation
// interruptAgent performs) and carries the partial response forward
// into the composer as a quote, with room to type a correction. Sending
// that is an entirely ordinary prompt afterward -- this adds no new
// streaming, dispatch, or resume mechanism of its own, just automates
// what a user could already do by hand: stop, read what was cut off,
// and reply to it.
func (m *UI) interruptWithCorrection() tea.Cmd {
	if !m.hasSession() || !m.agentReady || !m.isAgentBusy() {
		return nil
	}

	sessionID := m.session.ID
	cmds := []tea.Cmd{m.doCancelAgent("interrupt with correction")}
	cmds = append(cmds, func() tea.Msg {
		msgs, err := m.com.Workspace.ListMessages(context.Background(), sessionID)
		if err != nil || len(msgs) == 0 {
			return interruptedContentMsg{}
		}
		last := msgs[len(msgs)-1]
		if last.Role != message.Assistant {
			return interruptedContentMsg{}
		}
		return interruptedContentMsg{text: last.Content().Text}
	})
	return tea.Batch(cmds...)
}

// openDialog opens a dialog by its ID.
func (m *UI) openDialog(id string) tea.Cmd {
	var cmds []tea.Cmd
	switch id {
	case dialog.SessionsID:
		if cmd := m.openSessionsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ModelsID:
		if cmd := m.openModelsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.CommandsID:
		if cmd := m.openCommandsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ReasoningID:
		if cmd := m.openReasoningDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.NotificationsID:
		if cmd := m.openNotificationsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.LanguagesID:
		m.dialog.OpenDialog(dialog.NewLanguages(m.com))
	case dialog.SpecID:
		cmds = append(cmds, m.loadSpec())
	case dialog.FilePickerID:
		if cmd := m.openFilesDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.QuitID:
		if cmd := m.openQuitDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.RewindID:
		if cmd := m.openRewindDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.JobsID:
		if cmd := m.openJobsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case "workflow-controls":
		if cmd := m.openWorkflowPanel(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case "context-inspector", "agent-batches", "interactions", "agent-automation", "durable-board", "source-memory", "agent-work":
		m.workflow.tab = workflowContext
		if id == "agent-batches" {
			m.workflow.tab = workflowBatches
		}
		if id == "interactions" {
			m.workflow.tab = workflowInteractions
		}
		if id == "agent-automation" {
			m.workflow.tab = workflowAutomation
		}
		if id == "durable-board" {
			m.workflow.tab = workflowDurableBoard
		}
		if id == "source-memory" {
			m.workflow.tab = workflowSourceMemory
		}
		if id == "agent-work" {
			m.workflow.tab = workflowWork
		}
		m.workflow.selected = 0
		if cmd := m.openWorkflowPanel(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case "usage-profiles":
		if cmd := m.openUsageProfiles(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.AgentHubID:
		if cmd := m.openAgentHubDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ModelRolesID:
		if cmd := m.openModelRolesDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.FallbacksID:
		if cmd := m.openFallbacksDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.SubagentsID:
		if cmd := m.openSubagentsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ToolSettingsID:
		if cmd := m.openToolSettingsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.ChatSearchID:
		if cmd := m.openChatSearchDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.FilesID:
		if cmd := m.openModifiedFilesDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.UsageID:
		if cmd := m.openUsageDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.SnippetsID:
		if cmd := m.openSnippetsDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.PromptHistoryID:
		if cmd := m.openPromptHistoryDialog(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	case dialog.SessionSearchID:
		m.dialog.OpenDialog(dialog.NewSessionSearch(m.com))
	default:
		// Unknown dialog
		break
	}
	return tea.Batch(cmds...)
}

// openQuitDialog opens the quit confirmation dialog.
func (m *UI) openQuitDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.QuitID) {
		// Bring to front
		m.dialog.BringToFront(dialog.QuitID)
		return nil
	}

	quitDialog := dialog.NewQuit(m.com)
	m.dialog.OpenDialog(quitDialog)
	return nil
}

// openModelsDialog opens the models dialog.
func (m *UI) openModelsDialog(initialType ...string) tea.Cmd {
	if m.dialog.ContainsDialog(dialog.ModelsID) {
		// Bring to front
		m.dialog.BringToFront(dialog.ModelsID)
		return nil
	}

	isOnboarding := m.state == uiOnboarding
	modelsDialog, err := dialog.NewModels(m.com, isOnboarding)
	if err != nil {
		return util.ReportError(err)
	}

	if len(initialType) > 0 && initialType[0] != "" {
		if err := modelsDialog.SetInitialType(config.SelectedModelType(initialType[0])); err != nil {
			slog.Debug("Could not preselect model type", "type", initialType[0], "error", err)
		}
	}

	m.dialog.OpenDialog(modelsDialog)

	return nil
}

// openCommandsDialog opens the commands dialog.
// newCommandsDialog builds a Commands dialog from the session's current
// state. Shared by openCommandsDialog, which shows it, and the "/"
// inline completion trigger, which only wants its item list -- built
// fresh each time rather than cached, since which commands apply (a
// session existing, a queue, incomplete todos) can change turn to turn.
func (m *UI) newCommandsDialog() (*dialog.Commands, error) {
	var sessionID string
	hasSession := m.session != nil
	if hasSession {
		sessionID = m.session.ID
	}
	hasTodos := hasSession && hasIncompleteTodos(m.session.Todos)
	hasQueue := m.promptQueue > 0

	return dialog.NewCommands(m.com, sessionID, hasSession, m.previousSessionID != "", hasTodos, hasQueue, m.customCommands, m.mcpPrompts)
}

func (m *UI) openCommandsDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.CommandsID) {
		// Bring to front
		m.dialog.BringToFront(dialog.CommandsID)
		return nil
	}

	commands, err := m.newCommandsDialog()
	if err != nil {
		return util.ReportError(err)
	}

	m.dialog.OpenDialog(commands)

	return commands.InitialCmd()
}

// slashCommandItems builds the item list the "/" inline completion
// popup searches: every command the full palette offers, across all
// three of its tabs, converted to the shape the completions popup
// understands. Returns nil (rather than erroring into the editor) if
// the dialog can't be built -- the popup just won't open that keystroke.
func (m *UI) slashCommandItems() []completions.CommandCompletionValue {
	commandsDialog, err := m.newCommandsDialog()
	if err != nil {
		return nil
	}

	all := commandsDialog.AllItems()
	items := make([]completions.CommandCompletionValue, 0, len(all))
	for _, cmd := range all {
		for _, name := range append([]string{cmp.Or(cmd.SlashName(), slashName(cmd.ID()))}, cmd.SlashAliases()...) {
			items = append(items, completions.CommandCompletionValue{
				Name:    name,
				Detail:  cmp.Or(cmd.Summary(), cmd.Title()),
				Hint:    cmd.Shortcut(),
				Aliases: append([]string{cmd.Title()}, cmd.Aliases()...),
				Action:  cmd.Action(),
			})
		}
	}
	return items
}

// slashName turns a command's id into the name the "/" popup lists it
// under -- the thing the reader would actually type. Ids are already
// stable, unique and lowercase; they only need their word separator
// swapped and the namespace prefixes the palette adds to custom and MCP
// commands taken back off, since "/custom_review" is not what anyone
// types.
func slashName(id string) string {
	for _, prefix := range []string{"custom_", "mcp_"} {
		id = strings.TrimPrefix(id, prefix)
	}
	return "/" + strings.ReplaceAll(id, "_", "-")
}

// openReasoningDialog opens the reasoning effort dialog.
func (m *UI) openReasoningDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.ReasoningID) {
		m.dialog.BringToFront(dialog.ReasoningID)
		return nil
	}

	reasoningDialog, err := dialog.NewReasoning(m.com)
	if err != nil {
		return util.ReportError(err)
	}

	m.dialog.OpenDialog(reasoningDialog)
	return nil
}

// openNotificationsDialog opens the notification style picker dialog.
func (m *UI) openNotificationsDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.NotificationsID) {
		m.dialog.BringToFront(dialog.NotificationsID)
		return nil
	}

	notificationsDialog := dialog.NewNotifications(m.com)
	m.dialog.OpenDialog(notificationsDialog)
	return nil
}

// openSessionsDialog opens the sessions dialog. If the dialog is already open,
// it brings it to the front. Otherwise, it will list all the sessions and open
// the dialog.
func (m *UI) openSessionsDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.SessionsID) {
		// Bring to front
		m.dialog.BringToFront(dialog.SessionsID)
		return nil
	}

	selectedSessionID := ""
	if m.session != nil {
		selectedSessionID = m.session.ID
	}

	dialog, err := dialog.NewSessions(m.com, selectedSessionID)
	if err != nil {
		return util.ReportError(err)
	}

	m.dialog.OpenDialog(dialog)
	return nil
}

// openRewindDialog opens the rewind checkpoint dialog for the current
// session.
func (m *UI) openRewindDialog() tea.Cmd {
	if !m.hasSession() {
		return util.ReportWarn(m.com.Text("No active session to rewind"))
	}
	if m.dialog.ContainsDialog(dialog.RewindID) {
		m.dialog.BringToFront(dialog.RewindID)
		return nil
	}

	dlg, err := dialog.NewRewind(m.com, m.session.ID, m.session.Title)
	if err != nil {
		return util.ReportError(err)
	}

	m.dialog.OpenDialog(dlg)
	return nil
}

// openJobsDialog opens the background jobs/sub-agent runs dialog, built
// from the already-memoized state (see background_jobs.go) rather than
// probing the workspace synchronously.
func (m *UI) openJobsDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.JobsID) {
		m.dialog.BringToFront(dialog.JobsID)
		return nil
	}
	m.dialog.OpenDialog(dialog.NewJobs(m.com, m.jobStates, m.subAgentRuns))
	return nil
}

// openAgentHubDialog opens the agent hub dialog: every sub-agent session
// spawned under the current session, finished or still running. Unlike
// openJobsDialog it fetches fresh from the workspace on open rather than
// reading pre-memoized state, since Agent Hub is opened deliberately to
// inspect history rather than kept live for a sidebar count.
func (m *UI) openAgentHubDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.AgentHubID) {
		m.dialog.BringToFront(dialog.AgentHubID)
		return nil
	}
	if !m.hasSession() {
		return util.ReportWarn(m.com.Text("No active session"))
	}
	m.dialog.OpenDialog(dialog.NewAgentHub(m.com, m.session.ID))
	return nil
}

// openModifiedFilesDialog opens the sidebar's "Modified Files" list as a
// dialog; picking a file opens its cumulative session diff.
func (m *UI) openModifiedFilesDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.FilesID) {
		m.dialog.BringToFront(dialog.FilesID)
		return nil
	}
	entries := make([]dialog.FileDiffEntry, 0, len(m.sessionFiles))
	for _, f := range m.sessionFiles {
		if f.Additions == 0 && f.Deletions == 0 {
			continue
		}
		entries = append(entries, dialog.FileDiffEntry{
			Path:      f.LatestVersion.Path,
			Before:    f.FirstVersion.Content,
			After:     f.LatestVersion.Content,
			Additions: f.Additions,
			Deletions: f.Deletions,
		})
	}
	m.dialog.OpenDialog(dialog.NewFiles(m.com, entries))
	return nil
}

// sessionSearchResultsMsg delivers a content search's results, fetched
// off-thread.
type sessionSearchResultsMsg struct {
	query    string
	sessions []session.Session
}

// openUsageDialogMsg delivers the workspace-wide totals fetched off-thread
// for the Usage dialog.
type openUsageDialogMsg struct {
	stats dialog.UsageStats
}

// openUsageDialog opens the usage/cost dialog for the current session,
// alongside a workspace-wide total across every session.
func (m *UI) openUsageDialog() tea.Cmd {
	if !m.hasSession() {
		return nil
	}
	if m.dialog.ContainsDialog(dialog.UsageID) {
		m.dialog.BringToFront(dialog.UsageID)
		return nil
	}
	stats := dialog.UsageStats{
		SessionTitle:     m.session.Title,
		MessageCount:     m.session.MessageCount,
		PromptTokens:     m.session.PromptTokens,
		CompletionTokens: m.session.CompletionTokens,
		Cost:             m.session.Cost,
		EstimatedUsage:   m.session.EstimatedUsage,
	}
	if model := m.selectedLargeModel(); model != nil {
		stats.ContextWindow = model.CatwalkCfg.ContextWindow
	}
	ws := m.com.Workspace
	dataDir := ""
	if opts := m.com.Config().Options; opts != nil {
		dataDir = opts.DataDirectory
	}
	sessionID := m.session.ID
	return func() tea.Msg {
		// The router's savings come from the harness event log; a missing
		// log just means there is nothing to show.
		if dataDir != "" {
			if events, err := harnessmetrics.Load(dataDir, time.Time{}); err == nil {
				stats.RouterSaving = harnessmetrics.FormatRouterSavings(harnessmetrics.RouterSavings(events, sessionID))
			}
		}
		// Totals are a nice-to-have; on error just show the per-session
		// stats already in hand instead of failing the whole dialog.
		if sessions, err := ws.ListSessions(context.Background()); err == nil {
			for _, s := range sessions {
				stats.TotalSessions++
				stats.TotalCost += s.Cost
				stats.TotalPromptTokens += s.PromptTokens
				stats.TotalCompletionTokens += s.CompletionTokens
			}
		}
		return openUsageDialogMsg{stats: stats}
	}
}

// openSnippetsDialog opens the saved-snippets dialog, offering the editor's
// current draft (if any) as something to save.
func (m *UI) openSnippetsDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.SnippetsID) {
		m.dialog.BringToFront(dialog.SnippetsID)
		return nil
	}
	snippets, err := loadSnippets()
	if err != nil {
		return util.ReportError(err)
	}
	m.dialog.OpenDialog(dialog.NewSnippets(m.com, snippets, m.textarea.Value()))
	return nil
}

// openPromptHistoryDialog opens the fuzzy-searchable prompt-history dialog
// (shell Ctrl+R style).
func (m *UI) openPromptHistoryDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.PromptHistoryID) {
		m.dialog.BringToFront(dialog.PromptHistoryID)
		return nil
	}
	m.dialog.OpenDialog(dialog.NewPromptHistory(m.com, m.promptHistory.messages))
	return nil
}

// openFilesDialog opens the file picker dialog.
func (m *UI) openFilesDialog() tea.Cmd {
	if m.dialog.ContainsDialog(dialog.FilePickerID) {
		// Bring to front
		m.dialog.BringToFront(dialog.FilePickerID)
		return nil
	}

	filePicker, cmd := dialog.NewFilePicker(m.com)
	filePicker.SetImageCapabilities(&m.caps)
	m.dialog.OpenDialog(filePicker)
	event.FilePickerOpened()

	return cmd
}

// openPermissionsDialog opens the permissions dialog for a permission request.
func (m *UI) openPermissionsDialog(perm permission.PermissionRequest) tea.Cmd {
	// Close any existing permissions dialog first.
	m.dialog.CloseDialog(dialog.PermissionsID)

	// Get diff mode from config.
	var opts []dialog.PermissionsOption
	if diffMode := m.com.Config().Options.TUI.DiffMode; diffMode != "" {
		opts = append(opts, dialog.WithDiffMode(diffMode == "split"))
	}

	permDialog := dialog.NewPermissions(m.com, perm, opts...)
	m.dialog.OpenDialogWithGrace(permDialog)
	return nil
}

// openBatchFormDialog activates a tabbed multi-question form in
// the editor area. Single questions render without tabs or confirm.
func (m *UI) openBatchFormDialog(batch question.Request) {
	// Close any existing question form first to prevent stacking.
	if qf, ok := m.activeInline.(*dialog.QuestionForm); ok && qf != nil {
		m.activeInline = nil
	}

	form := dialog.NewQuestionForm(m.com.Styles, batch)
	form.OnAnswer = func(responses []question.Answer) {
		m.com.Workspace.QuestionAnswer(responses)
	}
	form.OnCancel = func() {
		m.com.Workspace.QuestionCancel()
	}
	m.activeInline = form
	m.textarea.Blur()
	m.focus = uiFocusEditor
	m.activeInline.SetFocused(true)
	m.updateLayoutAndSize()
}

// handleQuestionNotification dismisses the open question form when
// any client, including the desktop control island, resolved its batch.
// Requests queue, so a notification for another batch leaves the form.
func (m *UI) handleQuestionNotification(n question.Notification) {
	if qf, ok := m.activeInline.(*dialog.QuestionForm); ok && (n.BatchID == "" || qf.BatchID == n.BatchID) {
		m.activeInline = nil
		m.textarea.Focus()
		m.updateLayoutAndSize()
	}
}

// editorContentWidth returns the content width available to the
// editor area for the current state. It depends only on terminal
// width and layout (not on editor height), so it can be computed
// before the editor's height is known. This is the single source
// of truth for the inline editor width used by both layout sizing
// and Height() queries.
func (m *UI) editorContentWidth() int {
	width := m.width - 2 // appRect horizontal margins
	if m.state == uiChat && !m.isCompact {
		width -= 30 // sidebar column
	}
	return width
}

// shouldCollapseQuestion reports whether a question form should render
// in its collapsed one-line view. This is true only when the form is
// unfocused and would consume more than half the terminal height.
func (m *UI) shouldCollapseQuestion(qf *dialog.QuestionForm) bool {
	return m.focus != uiFocusEditor && m.height > 0 && qf.Height(m.editorContentWidth()) > m.height*2/5
}

// handlePermissionNotification updates tool items when permission state changes.
func (m *UI) handlePermissionNotification(notification permission.PermissionNotification) {
	if toolItem := m.chat.MessageItem(notification.ToolCallID); toolItem != nil {
		if permItem, ok := toolItem.(chat.ToolMessageItem); ok {
			if notification.Granted {
				permItem.SetStatus(chat.ToolStatusRunning)
			} else {
				permItem.SetStatus(chat.ToolStatusAwaitingPermission)
			}
		}
	}

	// If this notification reflects a final resolution (granted or denied),
	// dismiss any open permissions dialog whose tool call ID matches. This
	// covers the case where another client resolved the request remotely.
	if !notification.Granted && !notification.Denied {
		return
	}
	if d := m.dialog.Dialog(dialog.PermissionsID); d != nil {
		if perm, ok := d.(*dialog.Permissions); ok && perm.ToolCallID() == notification.ToolCallID {
			m.dialog.CloseDialog(dialog.PermissionsID)
		}
	}
}

// handleAgentNotification translates domain agent events into desktop
// notifications using the UI notification backend.
func (m *UI) handleAgentNotification(n notify.Notification) tea.Cmd {
	var cmds []tea.Cmd
	switch n.Type {
	case notify.TypeAgentFinished:
		if n.SessionID == m.currentSessionID() {
			m.clearFirstPromptPreview()
		}
		common.StopTurn()
		if n.SessionID == m.currentSessionID() && m.caps.ReportFocusEvents && !m.notifyWindowFocused {
			m.awayRecap = m.lastAssistantSnippet()
		}
		cmds = append(cmds, m.sendNotification(notification.Notification{
			Title:   m.com.Text("ATLAS-AGENT is waiting..."),
			Message: fmt.Sprintf(m.com.Text("Agent's turn completed in \"%s\""), n.SessionTitle),
			Kind:    notification.KindFinished,
		}))
	case notify.TypeAgentError:
		if n.SessionID == m.currentSessionID() {
			m.clearFirstPromptPreview()
		}
		// A failed turn used to be silent externally. Notify like a finished
		// turn so a user who looked away knows the run ended, and include the
		// first line of the error so they know why without switching back.
		detail := strings.TrimSpace(n.Message)
		if r := []rune(detail); len(r) > 140 {
			detail = string(r[:140]) + "…"
		}
		message := fmt.Sprintf(m.com.Text("Agent's turn failed in \"%s\""), n.SessionTitle)
		if detail != "" {
			message += " — " + detail
		}
		cmds = append(cmds, m.sendNotification(notification.Notification{
			Title:   m.com.Text("ATLAS-AGENT error"),
			Message: message,
			Kind:    notification.KindGeneric,
		}))
		// Terminal edge like TypeAgentFinished; fall through to the
		// busy/queue refresh below.
	case notify.TypeReAuthenticate:
		return m.handleReAuthenticate(n.ProviderID)
	case notify.TypeAWSSSOAuth:
		return m.handleAWSSSOAuth(n.AWSSOCommand, n.AWSSOURL)
	case notify.TypeAWSSSOAuthResult:
		return m.handleAWSSSOAuthResult(n.Message)
	case notify.TypeCapabilityNotice:
		return util.ReportWarn(n.Message)
	default:
		return nil
	}
	// TypeAgentFinished / TypeAgentError are the busy→idle edge: the agent
	// clears its active request before publishing precisely so observers
	// can re-probe. Drop the memoized busy state and re-fetch it and the
	// prompt queue off-thread.
	m.invalidateBusyCaches()
	m.invalidatePromptQueue()
	if cmd := m.dispatchBusyRefresh(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.dispatchPromptQueueRefresh(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

func (m *UI) handleReAuthenticate(providerID string) tea.Cmd {
	cfg := m.com.Config()
	if cfg == nil {
		return nil
	}
	providerCfg, ok := cfg.Providers.Get(providerID)
	if !ok {
		return nil
	}
	agentCfg, ok := cfg.Agents[config.AgentCoder]
	if !ok {
		return nil
	}
	return m.openAuthenticationDialog(providerCfg.ToProvider(), cfg.Models[agentCfg.Model], agentCfg.Model)
}

// handleAWSSSOAuth opens the AWS SSO progress dialog (or updates the SSO URL
// on an already-open one). The refresh command runs in the coordinator; this
// dialog is a display surface driven by agent notifications.
func (m *UI) handleAWSSSOAuth(command, url string) tea.Cmd {
	// Update the URL on an already-open dialog.
	if existing := m.dialog.Dialog(dialog.AWSSSOID); existing != nil {
		if awsDlg, ok := existing.(*dialog.AWSSSO); ok && url != "" {
			awsDlg.SetURL(url)
		}
		m.dialog.BringToFront(dialog.AWSSSOID)
		return nil
	}
	if command == "" {
		return nil
	}
	dlg, cmd := dialog.NewAWSSSO(m.com, command)
	if url != "" {
		dlg.SetURL(url)
	}
	m.dialog.OpenDialogWithGrace(dlg)
	return cmd
}

// handleAWSSSOAuthResult finishes the AWS SSO dialog once the refresh command
// exits: it closes on success or shows the error so the user can dismiss it.
func (m *UI) handleAWSSSOAuthResult(errMsg string) tea.Cmd {
	existing := m.dialog.Dialog(dialog.AWSSSOID)
	if existing == nil {
		return nil
	}
	awsDlg, ok := existing.(*dialog.AWSSSO)
	if !ok {
		return nil
	}
	if errMsg == "" {
		// Success: the turn retries transparently, so no need to linger.
		m.dialog.CloseDialog(dialog.AWSSSOID)
		return nil
	}
	awsDlg.Finish(errMsg)
	return nil
}

// newSession clears the current session state and prepares for a new session.
// The actual session creation happens when the user sends their first message.
// Returns a command to reload prompt history.
func (m *UI) newSession() tea.Cmd {
	m.cancelVoice()
	m.draftGen++
	if !m.hasSession() {
		return nil
	}

	m.session = nil
	m.sidebarOffset = 0
	m.sessionFiles = nil
	m.sessionFileReads = nil
	m.setState(uiLanding, uiFocusEditor)
	m.textarea.Focus()
	m.chat.Blur()
	m.chat.ClearMessages()
	m.sessionMessages = nil
	m.pillsExpanded = false
	m.pillsAutoExpanded = false
	m.promptQueue = 0
	m.promptQueueItems = nil
	m.promptQueueCheckedAt = time.Now()
	m.invalidateBusyCaches()
	m.invalidatePromptQueue()
	m.pillsView = ""
	m.historyReset()
	agenttools.ResetCache()
	return tea.Batch(
		func() tea.Msg {
			m.com.Workspace.LSPStopAll(context.Background())
			return nil
		},
		m.loadPromptHistory(),
		m.reportCurrentSession(""),
	)
}

// checkBangModeAfterPaste engages bang mode when pasted text starts with
// optional whitespace followed by "!". It strips the prefix and adjusts
// the cursor, mirroring the keypress bang-mode entry logic.
func (m *UI) checkBangModeAfterPaste() {
	if m.bangMode {
		return
	}
	val := m.textarea.Value()
	trimmed := strings.TrimLeftFunc(val, unicode.IsSpace)
	if !strings.HasPrefix(trimmed, "!") {
		return
	}
	m.bangMode = true
	m.bangWasEmpty = true
	stripped := trimmed[1:]
	m.textarea.SetValue(stripped)
	col := m.textarea.Column()
	m.textarea.SetCursorColumn(max(0, col-(len(val)-len(stripped))))
	m.setEditorPrompt(m.permissionModeCached())
}

// handlePasteMsg handles bracketed paste without doing clipboard or file IO in Update.
func (m *UI) handlePasteMsg(msg tea.PasteMsg) tea.Cmd {
	if m.dialog.HasDialogs() {
		return m.handleDialogMsg(msg)
	}
	if m.focus != uiFocusEditor {
		return nil
	}
	if msg.Content == "" {
		return m.pasteClipboard()
	}
	gen, text := m.draftGen, msg.Content
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return preparePaste(ctx, gen, text)
	}
}

func hasPasteExceededThreshold(msg tea.PasteMsg) bool {
	var (
		lineCount = 0
		colCount  = 0
	)
	for line := range strings.SplitSeq(msg.Content, "\n") {
		lineCount++
		colCount = max(colCount, len(line))

		if lineCount > pasteLinesThreshold || colCount > pasteColsThreshold {
			return true
		}
	}
	return false
}

// pasteTextFromClipboard reads text from the system clipboard and returns a
// tea.PasteMsg so it flows through the same paste logic as bracketed paste.
func (m *UI) pasteTextFromClipboard() tea.Msg {
	textData, err := clipboard.Read(clipboard.FormatText)
	if err != nil || len(textData) == 0 {
		return util.InfoMsg{
			Type: util.InfoTypeError,
			Msg:  m.com.Text("Clipboard is empty or does not contain text"),
		}
	}
	return tea.PasteMsg{Content: string(textData)}
}

// drawSessionDetails draws the session details in compact mode.
func (m *UI) drawSessionDetails(scr uv.Screen, area uv.Rectangle) {
	if m.session == nil {
		return
	}

	s := m.com.Styles

	width := area.Dx() - s.CompactDetails.View.GetHorizontalFrameSize()
	height := area.Dy() - s.CompactDetails.View.GetVerticalFrameSize()

	title := s.CompactDetails.Title.Width(width).MaxHeight(2).Render(m.session.Title)
	blocks := []string{
		title,
		"",
		m.modelInfo(width),
		"",
	}

	detailsHeader := lipgloss.JoinVertical(
		lipgloss.Left,
		blocks...,
	)

	version := s.CompactDetails.Version.Width(width).AlignHorizontal(lipgloss.Right).Render(version.Version)

	remainingHeight := height - lipgloss.Height(detailsHeader) - lipgloss.Height(version)

	const maxSectionWidth = 50
	sectionWidth := max(1, min(maxSectionWidth, width/5-2)) // account for spacing between sections
	maxItemsPerSection := remainingHeight - 3               // Account for section title and spacing

	lspSection := m.lspInfo(sectionWidth, maxItemsPerSection, false)
	mcpSection := m.mcpInfo(sectionWidth, maxItemsPerSection, false)
	skillsSection := m.skillsInfo(sectionWidth, maxItemsPerSection, false)
	filesSection := m.filesInfo(m.com.Workspace.WorkingDir(), sectionWidth, maxItemsPerSection, false)
	jobsSection := m.jobsInfo(sectionWidth, maxItemsPerSection, false)
	sections := lipgloss.JoinHorizontal(lipgloss.Top, filesSection, " ", jobsSection, " ", lspSection, " ", mcpSection, " ", skillsSection)
	uv.NewStyledString(
		s.CompactDetails.View.
			Width(area.Dx()).
			Render(
				lipgloss.JoinVertical(
					lipgloss.Left,
					detailsHeader,
					sections,
					version,
				),
			),
	).Draw(scr, area)
}

func (m *UI) runMCPPrompt(clientID, promptID string, arguments map[string]string) tea.Cmd {
	load := func() tea.Msg {
		prompt, err := m.com.Workspace.GetMCPPrompt(clientID, promptID, arguments)
		if err != nil {
			// TODO: make this better
			return util.ReportError(err)()
		}

		if prompt == "" {
			return nil
		}
		return sendMessageMsg{
			Content: prompt,
		}
	}

	var cmds []tea.Cmd
	if cmd := m.dialog.StartLoading(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	cmds = append(cmds, load, func() tea.Msg {
		return closeDialogMsg{}
	})

	return tea.Sequence(cmds...)
}

func (m *UI) handleStateChanged() tea.Cmd {
	return m.updateAgentModelCmd(func() tea.Msg {
		m.com.Workspace.UpdateAgentModel(context.Background())
		return mcpStateChangedMsg{
			states: m.com.Workspace.MCPGetStates(),
		}
	})
}

func handleMCPPromptsEvent(ws workspace.Workspace, name string) tea.Cmd {
	return func() tea.Msg {
		ws.MCPRefreshPrompts(context.Background(), name)
		return nil
	}
}

func handleMCPToolsEvent(ws workspace.Workspace, name string) tea.Cmd {
	return func() tea.Msg {
		ws.RefreshMCPTools(context.Background(), name)
		return nil
	}
}

func handleMCPResourcesEvent(ws workspace.Workspace, name string) tea.Cmd {
	return func() tea.Msg {
		ws.MCPRefreshResources(context.Background(), name)
		return nil
	}
}

func (m *UI) copyChatHighlight() tea.Cmd {
	text := m.chat.HighlightContent()
	return common.CopyToClipboardWithCallback(
		text,
		m.com.Text("Selected text copied to clipboard"),
		func() tea.Msg {
			m.chat.ClearMouse()
			return nil
		},
	)
}

func (m *UI) enableDockerMCP() tea.Msg {
	ctx := context.Background()
	if err := m.com.Workspace.EnableDockerMCP(ctx); err != nil {
		return util.ReportError(err)()
	}

	return util.NewInfoMsg(m.com.Text("Docker MCP enabled and started successfully"))
}

func (m *UI) disableDockerMCP() tea.Msg {
	if err := m.com.Workspace.DisableDockerMCP(); err != nil {
		return util.ReportError(err)()
	}

	return util.NewInfoMsg(m.com.Text("Docker MCP disabled successfully"))
}

// toggleComputerUse flips the computer-use master switch and reports
// the new state. Enabling registers the computer tool on the next run
// (the agent can then see and drive the screen without per-action
// approval); disabling stops new actions immediately because the tool
// re-checks the live flag on every call.
func (m *UI) toggleComputerUse() tea.Msg {
	cfg := m.com.Config()
	if cfg == nil {
		return util.ReportError(errors.New(m.com.Text("configuration not found")))()
	}

	enabled := !cfg.Tools.Computer.IsEnabled()
	if err := m.com.Workspace.SetComputerUse(enabled); err != nil {
		return util.ReportError(err)()
	}

	if enabled {
		return util.NewInfoMsg(m.com.Text("Computer-use enabled: the agent can now see and control the screen"))
	}
	return util.NewInfoMsg(m.com.Text("Computer-use disabled"))
}

// renderLogo renders the ATLAS-AGENT logo with the given styles and dimensions.
func renderLogo(t *styles.Styles, compact, _ /*hyper*/ bool, width, frame int) string {
	return logo.Render(t.Logo.GradCanvas, version.Version, compact, logo.Opts{
		TitleColorA:  t.Logo.TitleColorA,
		TitleColorB:  t.Logo.TitleColorB,
		AtlasColor:   t.Logo.AtlasColor,
		VersionColor: t.Logo.VersionColor,
		Width:        width,
		Frame:        frame,
	})
}

// Banner animation. The wide wordmark runs a rainbow sweep; the tick chain
// stays armed at a slow heartbeat while the banner is hidden so it picks the
// animation back up on its own when a banner-bearing state returns, without
// having to hook every state transition.
const (
	bannerFPS       = 60
	bannerIdleDelay = 250 * time.Millisecond
)

// bannerFrameMsg advances the banner's rainbow sweep. Gen identifies the
// tick chain that produced it so a superseded chain can't drive the
// animation at double speed.
type bannerFrameMsg struct{ gen int64 }

func bannerTick(gen int64, d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg {
		return bannerFrameMsg{gen: gen}
	})
}

// bannerAnimating reports whether anything driven by the banner tick is on
// screen: the wordmark itself, or the landing cards, whose borders ride the
// same frame counter at half rate.
func (m *UI) bannerAnimating() bool {
	// Yolo mode's composer border rides the same tick chain, and the
	// composer is drawn in every state, so it keeps the chain running even
	// where there is no wordmark.
	if m.composerRainbow() {
		return true
	}
	switch m.state {
	case uiLanding, uiOnboarding:
		// The wordmark and the landing cards sweep in every permission
		// mode, not only yolo.
		return true
	case uiChat:
		// The sidebar masthead and model card border ride the same counter.
		// They are on screen only outside compact and focus mode.
		return m.session != nil && !m.isCompact && !m.focusMode
	default:
		return false
	}
}

// startBannerAnim arms the banner tick chain if it isn't already running.
func (m *UI) startBannerAnim() tea.Cmd {
	if m.bannerTicking {
		return nil
	}
	m.bannerGen++
	m.bannerTicking = true
	return bannerTick(m.bannerGen, bannerIdleDelay)
}

// openSecretPrompt shows the masked key prompt. The typed value goes to the
// workspace directly and is never turned into a message.
func (m *UI) openSecretPrompt(req secretprompt.Request) {
	if m.dialog.ContainsDialog(dialog.SecretPromptID) {
		// One prompt at a time; the waiting caller is told it was declined.
		m.com.Workspace.SecretPromptCancel(req.ID)
		return
	}
	d := dialog.NewSecretPrompt(m.com, req)
	d.OnSubmit = func(id, secret string) { m.com.Workspace.SecretPromptSubmit(id, secret) }
	d.OnCancel = func(id string) { m.com.Workspace.SecretPromptCancel(id) }
	m.dialog.OpenDialogWithGrace(d)
}
