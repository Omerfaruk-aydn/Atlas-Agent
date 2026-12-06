package agent

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
)

//go:embed templates/desktop_protocol.md
var desktopProtocol string

//go:embed templates/tool_routing.md
var toolRoutingProtocol string

//go:embed templates/browser_protocol.md
var browserProtocol string

//go:embed templates/routing_pipeline.md
var pipelineRouting string

//go:embed templates/routing_workflow.md
var workflowRouting string

//go:embed templates/routing_design.md
var designRouting string

// routingSection is a part of the routing guidance that is only about some
// tools. It joins the routing block when one of them is advertised with its
// full schema, and otherwise comes with the tool's instructions from
// tool_search, like the browser protocol: a session that never loads the
// tool does not carry its method in every request.
type routingSection struct {
	tools []string
	text  string
}

var routingSections = []routingSection{
	{tools: []string{tools.ToolPipelineName}, text: pipelineRouting},
	{tools: []string{"workflow"}, text: workflowRouting},
	{tools: []string{"design_system", "design_search", "ui_verify"}, text: designRouting},
}

// routingGuidance is the routing block for the advertised tools.
func routingGuidance(advertised []string) string {
	text := toolRoutingProtocol
	for _, section := range routingSections {
		if slices.ContainsFunc(section.tools, func(name string) bool { return slices.Contains(advertised, name) }) {
			text += "\n" + section.text
		}
	}
	return text
}

// desktopProtocolTools are the tools whose use the desktop protocol governs.
// The pipeline alone (browser work) runs no desktop recipe without the
// computer tool, so it does not bring the desktop procedures.
var desktopProtocolTools = []string{"computer"}

// maxIndexedNamesPerCategory keeps the capability index short even with
// large MCP servers; the rest stay reachable through tool_search.
const maxIndexedNamesPerCategory = 24

// toolDeferral is one turn's view of deferred tool schemas. A nil value
// means every authorized schema is sent on every step.
type toolDeferral struct {
	sessionID string
	pinned    []string
	// stateBound names the pins that the session's own state requires (open
	// todos, a goal, pending operations). They are never retired.
	stateBound []string
	load       func(context.Context, []string) error
	forget     func(context.Context, []string) error

	// since is the step count at which each advertised tool was last loaded,
	// so a tool brought back mid-turn gets its full idle allowance again.
	since map[string]int

	mu       sync.Mutex
	attempts map[string]int

	// stable keeps the advertised tool list fixed between refresh points;
	// full names the tools advertised with full schemas since the last one.
	// See stableTools.
	stable    bool
	full      []string
	order     []string
	refreshed bool
}

// idleRetireSteps is how many steps in a row a loaded tool may go unused
// before its schema leaves the request for the rest of the turn. The schema
// comes back through tool_search or by calling the tool, which is refused
// once and then loads it for the next step.
const idleRetireSteps = 20

func (a *sessionAgent) deferToolSchemas() bool {
	return a.engineering != nil && a.taskContextConfig != nil && a.taskContextConfig.Config().Options.DeferToolSchemasEnabled()
}

// beginToolDeferral prepares deferral for one turn: it ages old discoveries,
// preloads tools the request explicitly names and pins tools the session
// state already depends on. stateWork reports pending operations; pinWork
// reports work beyond a direct answer, which pins the workflow tool but
// does not oblige the session to keep it loaded. Failures to age or preload
// are logged and do not block the turn; tool_search remains available
// either way.
func (a *sessionAgent) beginToolDeferral(ctx context.Context, call SessionAgentCall, current session.Session, palette []fantasy.AgentTool, stateWork, pinWork bool) *toolDeferral {
	if !a.deferToolSchemas() || !tools.DeferralActive(a.engineering, call.SessionID, palette) {
		return nil
	}
	d := &toolDeferral{
		sessionID: call.SessionID,
		stable:    a.harnessOptions().StableToolArrayEnabled(),
		attempts:  map[string]int{},
		since:     map[string]int{},
		load: func(ctx context.Context, names []string) error {
			return tools.DiscoverTools(ctx, a.engineering, call.SessionID, names)
		},
		forget: func(ctx context.Context, names []string) error {
			return tools.ForgetDiscoveredTools(ctx, a.engineering, call.SessionID, names)
		},
	}
	if err := tools.BeginToolDiscoveryTurn(ctx, a.engineering, call.SessionID); err != nil {
		slog.Warn("Failed to age tool discoveries", "error", err)
	}
	if intent := tools.IntentTools(call.Prompt); len(intent) > 0 {
		if err := d.load(ctx, paletteSubset(palette, intent)); err != nil {
			slog.Warn("Failed to preload requested tools", "error", err)
		}
	}
	if len(current.Todos) > 0 {
		d.pinned = append(d.pinned, "todos")
		d.stateBound = append(d.stateBound, "todos")
	}
	if strings.TrimSpace(current.Goal) != "" {
		d.pinned = append(d.pinned, "goal")
		d.stateBound = append(d.stateBound, "goal")
	}
	if a.isSwarmSession(call.SessionID) {
		swarmTools := []string{tools.TeamSendToolName, tools.TeamReadToolName, AgentToolName, AgentResultToolName, "todos"}
		d.pinned = append(d.pinned, swarmTools...)
		d.stateBound = append(d.stateBound, swarmTools...)
	}
	if stateWork {
		d.pinned = append(d.pinned, "workflow")
		d.stateBound = append(d.stateBound, "workflow")
	} else if pinWork && !d.stable {
		// A stable list names workflow in every request, and a call with
		// the right arguments runs without discovery. Its schema is the
		// largest of all tools, about 6K tokens, and was called once in
		// 80 to 147 steps of the measured turns, so it is read on demand
		// with tool_search rather than sent with every step.
		d.pinned = append(d.pinned, "workflow")
	}
	if a.workingDir != "" && workTier(ctx, a.engineering, engineering.GetScope(ctx, call.SessionID).SessionID) != engineering.TierDirect {
		// Work on code beyond a direct answer starts by finding its way
		// around the project, so the map is at hand without a search.
		d.pinned = append(d.pinned, tools.CodeMapToolName)
	}
	if a.sessionUsesBlender(ctx, call.SessionID) {
		// Modelling under a Blender guide goes through the live session;
		// its schema is in every request rather than found by search.
		d.pinned = append(d.pinned, tools.BlenderToolName, tools.Verify3DToolName)
	} else if a.sessionUses3D(ctx, call.SessionID) {
		// A 3D build outside Blender still needs the verifier at hand.
		d.pinned = append(d.pinned, tools.Verify3DToolName)
	}
	return d
}

func paletteSubset(palette []fantasy.AgentTool, names []string) []string {
	var out []string
	for _, tool := range palette {
		if slices.Contains(names, tool.Info().Name) {
			out = append(out, tool.Info().Name)
		}
	}
	return out
}

// capabilityIndex lists authorized tools whose schemas are loaded on demand.
// It names every non-core tool, loaded or not, so it stays identical across
// the steps of a turn and does not disturb prompt caching.
func (d *toolDeferral) capabilityIndex(palette []fantasy.AgentTool) string {
	if d == nil {
		return ""
	}
	groups := map[string][]string{}
	hints := map[string]string{}
	for _, tool := range palette {
		info := tool.Info()
		name := info.Name
		if slices.Contains(tools.CoreToolNames, name) || slices.Contains(d.pinned, name) {
			continue
		}
		category := tools.ToolCategory(name)
		groups[category] = append(groups[category], name)
		hints[name] = tools.ToolHint(name, info.Description)
	}
	if len(groups) == 0 {
		return ""
	}
	categories := make([]string, 0, len(groups))
	for category := range groups {
		categories = append(categories, category)
	}
	slices.Sort(categories)
	var b strings.Builder
	if d.stable {
		b.WriteString("\n\n<deferred_tools>\nEvery tool below is enabled and callable now, but listed with a short schema: a one-line description and the names of required arguments, without their types or instructions. Read a tool's full arguments with tool_search before its first call. Reach for one whenever it fits the work better than a shell command. By category:\n")
	} else {
		b.WriteString("\n\n<deferred_tools>\nThe tools above the conversation start with core schemas only. These further tools are enabled for this session; their schemas load on demand. Each name is followed by when it helps; reach for one whenever it fits the work better than a shell command:\n")
	}
	for _, category := range categories {
		names := groups[category]
		slices.Sort(names)
		shown := names[:min(len(names), maxIndexedNamesPerCategory)]
		entries := make([]string, 0, len(shown))
		for _, name := range shown {
			entry := name
			if hint := hints[name]; hint != "" && !d.stable {
				// A stable list carries each hint as the tool's own
				// description; see tools.ShortSchemaTool.
				entry += " (" + hint + ")"
			}
			entries = append(entries, entry)
		}
		separator := "; "
		if d.stable {
			separator = ", "
		}
		fmt.Fprintf(&b, "- %s: %s", category, strings.Join(entries, separator))
		if hidden := len(names) - len(shown); hidden > 0 {
			fmt.Fprintf(&b, " (+%d more, use tool_search)", hidden)
		}
		b.WriteString("\n")
	}
	if d.stable {
		b.WriteString(`Before the first call of one, read its full instructions with tool_search and exact names ({"names":["browser"]}), or find tools with a short capability query ({"query":"browser screenshot"}). Load several related tools in one call when a task needs them. Loading runs nothing and grants no permission: approvals, hooks and workspace limits still apply. Never guess the arguments of a tool whose instructions you have not read.` + "\n</deferred_tools>")
		return b.String()
	}
	b.WriteString(`To use one, first call tool_search with exact names ({"names":["browser"]}) or a short capability query ({"query":"browser screenshot"}); its full schema is callable from your next step. Load several related tools in one call when a task needs them. Loading runs nothing and grants no permission: approvals, hooks and workspace limits still apply. Never guess the arguments of a tool whose schema you have not seen.` + "\n</deferred_tools>")
	return b.String()
}

// stepTools splits the live palette for one step. The advertised tools carry
// full schemas; every other authorized tool is represented by an
// unadvertised stub so a call made without its schema loads it instead of
// running. active lists the advertised names.
func (d *toolDeferral) stepTools(ctx context.Context, a *sessionAgent, palette []fantasy.AgentTool) (advertised, stubs []fantasy.AgentTool, err error) {
	if d == nil {
		return palette, nil, nil
	}
	if a.engineering != nil && !a.isSubAgent {
		st, readErr := a.engineering.Read(ctx, engineering.GetScope(ctx, d.sessionID).SessionID)
		if readErr != nil {
			return nil, nil, readErr
		}
		if names := workCapabilityNames(st, tools.ScopeToolsForDesktop(ctx, palette)); len(names) > 0 {
			if err := d.load(ctx, names); err != nil {
				return nil, nil, err
			}
		}
	}
	loaded, deferred, err := tools.SplitDeferredPalette(ctx, a.engineering, d.sessionID, palette, d.pinned)
	if err != nil {
		return nil, nil, err
	}
	for _, tool := range deferred {
		stubs = append(stubs, tools.NewDeferredToolStub(tool.Info().Name, d.loadAfterUnloadedCall))
	}
	return loaded, stubs, nil
}

// stableTools returns the step's tool list while it is kept stable: every
// authorized tool in palette order, those chosen at the last refresh point
// with their full schemas and the rest with a short one (see
// tools.ShortSchemaTool). full names the tools with full schemas. A tool
// loaded after the refresh point is described by tool_search's reply
// instead.
//
// The list leads every request, so changing it rewrites the whole cached
// prefix: tools, system prompt and every condensed record. It is therefore
// chosen again only when that prefix is cold anyway: at the first request of
// the session, or when the last one is older than hold, the lifetime of the
// prefix's cache. Measured Haiku Lighthouse sessions rebuilt it at the start
// of each turn and at each condensation, and every rebuild wrote 57K to
// 106K tokens again at the one-hour price; a tool loaded since costs one
// tool_search instead.
//
// The list keeps its order too. The live palette is rebuilt whenever MCP
// tools change, and its order is not guaranteed between rebuilds, so the
// list follows the order chosen at the refresh point. A tool that joins the
// palette after it is not added to the list, which would rewrite the prefix
// as well: late holds it, executable but not advertised, and tool_search
// returns its instructions like those of any other unlisted tool. A tool
// that leaves the palette leaves the list, since it can no longer run.
func (d *toolDeferral) stableTools(ctx context.Context, a *sessionAgent, palette []fantasy.AgentTool, hold time.Duration) (advertised, late []fantasy.AgentTool, full []string, err error) {
	if !d.refreshed {
		if held, ok := a.heldToolList(d.sessionID, hold); ok {
			d.full, d.order = held.full, held.order
		} else {
			loaded, _, err := d.stepTools(ctx, a, palette)
			if err != nil {
				return nil, nil, nil, err
			}
			d.full, d.order = paletteNames(loaded), paletteNames(palette)
		}
		d.refreshed = true
	}
	a.stableToolLists.Store(d.sessionID, heldToolList{
		full:    d.full,
		order:   d.order,
		at:      time.Now(),
		modeRev: a.currentModeRevision(d.sessionID),
	})
	live := make(map[string]fantasy.AgentTool, len(palette))
	for _, tool := range palette {
		live[tool.Info().Name] = tool
	}
	advertised = make([]fantasy.AgentTool, 0, len(palette))
	for _, name := range d.order {
		tool, ok := live[name]
		if !ok {
			continue
		}
		delete(live, name)
		if slices.Contains(d.full, name) {
			advertised = append(advertised, tool)
		} else {
			advertised = append(advertised, tools.ShortSchemaTool(tool))
		}
	}
	for _, tool := range palette {
		if _, ok := live[tool.Info().Name]; ok {
			late = append(late, tool)
		}
	}
	return advertised, late, d.full, nil
}

// heldToolList is a session's last stable tool list: the tools it named in
// order, those of them with full schemas, when it was sent, and the session's
// mode revision when it was captured.
type heldToolList struct {
	full    []string
	order   []string
	at      time.Time
	modeRev uint64
}

// heldToolList returns the session's last stable tool list while its cache
// is still warm and the session's active mode has not changed.
func (a *sessionAgent) heldToolList(sessionID string, hold time.Duration) (heldToolList, bool) {
	value, ok := a.stableToolLists.Load(sessionID)
	if !ok {
		return heldToolList{}, false
	}
	held := value.(heldToolList)
	if time.Since(held.at) >= hold {
		return heldToolList{}, false
	}
	if held.modeRev != a.currentModeRevision(sessionID) {
		return heldToolList{}, false
	}
	return held, true
}

// toolProtocol returns the procedure that governs a tool, for tool_search to
// return with the tool's instructions while the tool list is stable.
func toolProtocol(name string) string {
	switch {
	case name == "browser":
		return browserProtocol
	case slices.Contains(desktopProtocolTools, name):
		return desktopProtocol
	}
	for _, section := range routingSections {
		if slices.Contains(section.tools, name) {
			return section.text
		}
	}
	return ""
}

// loadAfterUnloadedCall loads a tool the model called without its schema.
// It allows one such recovery per tool per turn, so a model that keeps
// calling the same unavailable tool gets a final refusal instead of a loop.
func (d *toolDeferral) loadAfterUnloadedCall(ctx context.Context, name string) (bool, error) {
	d.mu.Lock()
	d.attempts[name]++
	first := d.attempts[name] == 1
	d.mu.Unlock()
	if !first {
		return false, nil
	}
	return true, d.load(ctx, []string{name})
}

// retireIdle takes schemas out of the request for tools that were advertised
// and then unused for idleRetireSteps steps of this turn. The schema stays
// out until the tool is discovered again, so the request body changes once
// per retirement rather than on every step. Core tools, state-bound pins,
// tool_search and the companion of a tool still advertised are never
// retired: a companion exists to serve its primary, not to be called itself.
func (d *toolDeferral) retireIdle(ctx context.Context, steps []fantasy.StepResult, advertised []fantasy.AgentTool) {
	if d == nil || len(steps) == 0 {
		return
	}
	names := paletteNames(advertised)
	protected := map[string]bool{tools.ToolSearchToolName: true}
	for _, name := range names {
		if slices.Contains(tools.CoreToolNames, name) || slices.Contains(d.stateBound, name) {
			protected[name] = true
		}
		for _, companion := range tools.CompanionsOf(name) {
			protected[companion] = true
		}
	}
	lastCalled := map[string]int{}
	for i, step := range steps {
		for _, call := range step.Content.ToolCalls() {
			lastCalled[call.ToolName] = i + 1
		}
	}
	var retire []string
	for _, name := range names {
		if protected[name] {
			continue
		}
		if _, seen := d.since[name]; !seen {
			d.since[name] = len(steps)
		}
		idleSince := max(lastCalled[name], d.since[name])
		if len(steps)-idleSince >= idleRetireSteps {
			retire = append(retire, name)
		}
	}
	if len(retire) == 0 {
		return
	}
	if err := d.forget(ctx, retire); err != nil {
		slog.Warn("Failed to retire idle tool schemas", "error", err)
		return
	}
	d.pinned = slices.DeleteFunc(d.pinned, func(name string) bool { return slices.Contains(retire, name) })
	d.mu.Lock()
	for _, name := range retire {
		// A retired tool recovers its own refusal once more if it is needed
		// later in the turn.
		delete(d.attempts, name)
		delete(d.since, name)
	}
	d.mu.Unlock()
	slog.Debug("Retired idle tool schemas", "tools", retire)
}

// touchUsed keeps tools the model actually called from ageing out.
func (d *toolDeferral) touchUsed(ctx context.Context, steps []fantasy.StepResult, advertised []fantasy.AgentTool) {
	if d == nil || len(steps) == 0 {
		return
	}
	var used []string
	for _, call := range steps[len(steps)-1].Content.ToolCalls() {
		if !slices.Contains(used, call.ToolName) && slices.ContainsFunc(advertised, func(t fantasy.AgentTool) bool { return t.Info().Name == call.ToolName }) {
			used = append(used, call.ToolName)
		}
	}
	if len(used) > 0 {
		if err := d.load(ctx, used); err != nil {
			slog.Warn("Failed to refresh used tool discoveries", "error", err)
		}
	}
}

func paletteNames(ts []fantasy.AgentTool) []string {
	names := make([]string, 0, len(ts))
	for _, tool := range ts {
		names = append(names, tool.Info().Name)
	}
	return names
}

// withToolProtocols attaches procedures that belong to specific tools right
// after the leading system messages, only while those tools are advertised.
// With deferral disabled the tools are always advertised, which preserves
// the previous always-on guidance.
func withToolProtocols(messages []fantasy.Message, advertised []string) []fantasy.Message {
	if len(advertised) == 0 {
		return messages
	}
	at := 0
	for at < len(messages) && messages[at].Role == fantasy.MessageRoleSystem {
		at++
	}
	guidance := "<tool_protocol name=\"routing\">\n" + routingGuidance(advertised) + "</tool_protocol>"
	if slices.Contains(advertised, "browser") {
		guidance += "\n<tool_protocol name=\"browser\">\n" + browserProtocol + "</tool_protocol>"
	}
	if slices.ContainsFunc(desktopProtocolTools, func(name string) bool { return slices.Contains(advertised, name) }) {
		guidance += "\n<tool_protocol name=\"desktop\">\n" + desktopProtocol + "</tool_protocol>"
	}
	seen := map[string]bool{}
	for _, name := range advertised {
		category := tools.ToolCategory(name)
		if seen[category] {
			continue
		}
		seen[category] = true
		if rule := taskCategoryGuidance[category]; rule != "" {
			guidance += "\n" + rule
		}
	}
	return slices.Insert(slices.Clone(messages), at, fantasy.NewSystemMessage(guidance))
}

// withCapabilityIndex adds the deferred-tool index as a system message after
// the leading system messages. It is constant within a turn, so placing it
// before the cache breakpoints lets the provider reuse it between steps.
func withCapabilityIndex(messages []fantasy.Message, index string) []fantasy.Message {
	if index == "" {
		return messages
	}
	at := 0
	for at < len(messages) && messages[at].Role == fantasy.MessageRoleSystem {
		at++
	}
	return slices.Insert(slices.Clone(messages), at, fantasy.NewSystemMessage(index))
}

var taskCategoryGuidance = map[string]string{
	"git":      "Git: inspect scoped status/diff and preserve unrelated edits; never infer commit, push or merge success without evidence.",
	"testing":  "Tests: inspect the exit status and actual assertions/output; report skipped checks separately from passed checks.",
	"code":     "Code intelligence: use project_map or semantic/LSP tools when loaded; follow symbol evidence into relevant source files before claiming a dependency or complete architecture.",
	"files":    "Files: use view/grep/glob/ls for scoped discovery and edit/write for changes; preserve unrelated content and exclude unrelated credentials.",
	"shell":    "Shell: respect the host OS and shell quoting, verify available executables, and monitor background jobs through job_output rather than launching duplicate work.",
	"mcp":      "MCP: use the loaded connector schema and returned resource identifiers; distinguish disconnected services from missing resources without accessing unrelated account files.",
	"memory":   "Memory: search relevant records, preserve provenance and freshness, and distinguish remembered facts from current observations.",
	"web":      "Web: use fetch for static source reading and browser for interactive page tasks; attribute current claims to the retrieved source.",
	"config":   "Configuration: inspect exact provider/model/setting identifiers through Atlas tools; change only requested settings and protect credential values.",
	"pipeline": "Pipeline: use the documented steps and dependencies; stop on failed prerequisites and never treat partial completion as workflow success.",
	"agents":   "Agents: delegate only when authorized and useful, provide concrete scope and acceptance criteria, and verify returned evidence before integrating results.",
	"planning": "Planning: track meaningful outcomes and unresolved blockers; update completion only from evidence, not from attempted calls.",
	"workflow": "Workflow: resume from recorded checkpoints, respect cancellation and question/permission pauses, and do not replay completed side effects.",
	"quality":  "Quality: scope audits to requested code and report reproducible findings; do not collect credential values as troubleshooting evidence.",
	"docs":     "Documents: retain source locations and distinguish extracted content from inferred structure; verify any generated artifact before reporting delivery.",
	"ui":       "UI: inspect relevant rendered state, ground interaction targets in fresh observations, and verify requested visual behavior rather than claiming quality from code alone.",
	"platform": "Platform: retain task ownership and persisted progress, respect secret boundaries, and verify scheduler/job state before claiming completion.",
}

// cacheMarkedTool carries the prompt-cache breakpoint for the last advertised
// tool of a step without mutating the shared tool instance, whose position
// in the palette changes as schemas are loaded.
type cacheMarkedTool struct {
	fantasy.AgentTool
	options fantasy.ProviderOptions
}

func (t cacheMarkedTool) ProviderOptions() fantasy.ProviderOptions {
	merged := fantasy.ProviderOptions{}
	for key, value := range t.AgentTool.ProviderOptions() {
		merged[key] = value
	}
	for key, value := range t.options {
		merged[key] = value
	}
	return merged
}

func markLastToolForCache(ts []fantasy.AgentTool, options fantasy.ProviderOptions) []fantasy.AgentTool {
	if len(ts) == 0 || len(options) == 0 {
		return ts
	}
	out := slices.Clone(ts)
	out[len(out)-1] = cacheMarkedTool{AgentTool: out[len(out)-1], options: options}
	return out
}
