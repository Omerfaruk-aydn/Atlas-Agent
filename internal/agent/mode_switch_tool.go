package agent

import (
	"context"
	_ "embed"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
)

// ModeSwitchToolName is the tool name for inspecting, switching, clearing, and
// authoring session modes.
const ModeSwitchToolName = "mode_switch"

// maxModeInstructionsLength bounds the Markdown instructions of an
// agent-authored mode to guard against prompt bloat and prompt injection.
const maxModeInstructionsLength = 16384

//go:embed templates/mode_switch_tool.md
var modeSwitchToolDescription string

var kebabCaseModeName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var reservedModeNames = map[string]bool{
	"auto":         true,
	"default":      true,
	"none":         true,
	"off":          true,
	"clear":        true,
	"coder":        true,
	"task":         true,
	"swarm":        true,
	"orchestrator": true,
	"all":          true,
	"system":       true,
	"admin":        true,
	"root":         true,
	"con":          true,
	"prn":          true,
	"aux":          true,
	"nul":          true,
}

// ModeSwitchParams are the input arguments for mode_switch.
type ModeSwitchParams struct {
	Action          string   `json:"action" enum:"list,use,clear,create" description:"Action to perform: list, use, clear, or create."`
	Name            string   `json:"name,omitempty" description:"Mode name (lowercase kebab-case) for use or create."`
	Reason          string   `json:"reason,omitempty" description:"Short explanation of why you are switching to or clearing a mode."`
	Description     string   `json:"description,omitempty" description:"For create: concise description of when this mode should be selected."`
	Instructions    string   `json:"instructions,omitempty" description:"For create: Markdown instructions for the new mode."`
	Tools           []string `json:"tools,omitempty" description:"For create: optional subset of currently allowed tool names; defaults to read-only tools."`
	AllowWrite      bool     `json:"allow_write,omitempty" description:"For create: set true to explicitly permit non-read-only tools in tools; otherwise non-read-only tools are rejected."`
	PreferredSkills []string `json:"preferred_skills,omitempty" description:"For create: optional list of up to 8 preferred skill names."`
	Scope           string   `json:"scope,omitempty" enum:"project,user" description:"For create: project (default) or user."`
}

// modeSwitchTool builds the mode_switch tool for the main coordinator session.
// It is read-only/self-directed (requires no interactive permission prompt)
// and enforces strict subset-only tool permissions when authoring new modes.
func (c *coordinator) modeSwitchTool(callerAllowed func() []string) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		ModeSwitchToolName,
		modeSwitchToolDescription,
		func(ctx context.Context, p ModeSwitchParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			action := strings.ToLower(strings.TrimSpace(p.Action))
			sessionID := tools.GetSessionFromContext(ctx)

			switch action {
			case "list":
				return c.handleModeList(sessionID), nil
			case "use":
				return c.handleModeUse(ctx, sessionID, p), nil
			case "clear":
				return c.handleModeClear(ctx, sessionID, p), nil
			case "create":
				var allowed []string
				if callerAllowed != nil {
					allowed = callerAllowed()
				}
				return c.handleModeCreate(ctx, sessionID, p, allowed), nil
			default:
				return fantasy.NewTextErrorResponse("action must be one of list, use, clear, or create"), nil
			}
		},
	)
}

func (c *coordinator) handleModeList(sessionID string) fantasy.ToolResponse {
	modes := c.discoverModes()
	active := c.ActiveMode(sessionID)

	var b strings.Builder
	if active != "" {
		fmt.Fprintf(&b, "Active mode: %s\n\n", active)
	} else {
		b.WriteString("Active mode: none (ordinary coder prompt)\n\n")
	}
	b.WriteString("Available modes:\n")
	for _, m := range modes {
		origin := "custom"
		if m.Builtin {
			origin = "builtin"
		}
		note := ""
		if strings.EqualFold(m.Name, subagents.OrchestratorMode) {
			note = " [explicit config only]"
		} else if m.ReadOnly {
			note = " [read-only]"
		}
		fmt.Fprintf(&b, "- %s (%s%s): %s\n", m.Name, origin, note, strings.TrimSpace(m.Description))
	}
	return fantasy.NewTextResponse(strings.TrimSpace(b.String()))
}

func (c *coordinator) isExplicitConfigMode() (string, bool) {
	if c.cfg == nil {
		return "", false
	}
	cfg := c.cfg.Config()
	if cfg == nil || cfg.Options == nil {
		return "", false
	}
	configured := strings.TrimSpace(cfg.Options.SessionMode)
	if subagents.IsAutoSessionMode(configured) {
		return "", false
	}
	return configured, true
}

func (c *coordinator) handleModeUse(ctx context.Context, sessionID string, p ModeSwitchParams) fantasy.ToolResponse {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return fantasy.NewTextErrorResponse("name is required for action=use")
	}
	if strings.EqualFold(name, subagents.OrchestratorMode) {
		return fantasy.NewTextErrorResponse("orchestrator mode can only be enabled explicitly via options.session_mode or --mode")
	}
	if pinned, ok := c.isExplicitConfigMode(); ok {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("session mode is explicitly pinned to %q by user configuration and cannot be switched automatically", pinned))
	}

	mode, ok := subagents.Find(c.discoverModes(), name)
	if !ok {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown mode %q; call mode_switch with action=\"list\" to see available modes or action=\"create\" to author a new one", name))
	}

	if c.ensureModeRouter().Use(sessionID, mode.Name) {
		c.refreshSessionModeTools(ctx, sessionID)
	}
	reason := strings.TrimSpace(p.Reason)
	if reason == "" {
		reason = "selected by agent"
	}
	if c.notify != nil {
		c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
			SessionID: sessionID,
			Type:      notify.TypeCapabilityNotice,
			Message:   fmt.Sprintf("Switched to mode %q (%s)", mode.Name, reason),
		})
	}
	return fantasy.NewTextResponse(fmt.Sprintf(
		"Active mode set to %q (%s). Its instructions and tool permissions will apply to subsequent steps of this session.\nDescription: %s",
		mode.Name, reason, strings.TrimSpace(mode.Description),
	))
}

func (c *coordinator) handleModeClear(ctx context.Context, sessionID string, p ModeSwitchParams) fantasy.ToolResponse {
	if pinned, ok := c.isExplicitConfigMode(); ok {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("session mode is explicitly pinned to %q by user configuration and cannot be cleared", pinned))
	}
	if c.ensureModeRouter().Clear(sessionID) {
		c.refreshSessionModeTools(ctx, sessionID)
	}
	reason := strings.TrimSpace(p.Reason)
	if reason != "" {
		return fantasy.NewTextResponse(fmt.Sprintf("Cleared active mode (%s). Returned to the ordinary coder prompt and tools.", reason))
	}
	return fantasy.NewTextResponse("Cleared active mode. Returned to the ordinary coder prompt and tools.")
}

func (c *coordinator) handleModeCreate(ctx context.Context, sessionID string, p ModeSwitchParams, callerAllowed []string) fantasy.ToolResponse {
	name := strings.TrimSpace(p.Name)
	if err := validateAuthoredModeName(name); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}

	existing := c.discoverModes()
	if found, ok := subagents.Find(existing, name); ok {
		if found.Builtin {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("cannot overwrite built-in mode %q; choose a distinct kebab-case name", name))
		}
		return fantasy.NewTextErrorResponse(fmt.Sprintf("mode %q already exists; choose a distinct name or use action=\"use\"", name))
	}

	description := strings.TrimSpace(p.Description)
	if err := validateAuthoredText("description", description, subagents.MaxDescriptionLength); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}

	instructions := strings.TrimSpace(p.Instructions)
	if err := validateAuthoredInstructions(instructions); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}

	permitted := c.effectiveCallerTools(sessionID, callerAllowed)
	chosenTools, readOnly, nonReadOnly, err := resolveAuthoredTools(p.Tools, permitted, p.AllowWrite)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}

	scope := strings.ToLower(strings.TrimSpace(p.Scope))
	if scope == "" {
		scope = "project"
	}
	var targetDir string
	switch scope {
	case "project":
		if c.cfg == nil || strings.TrimSpace(c.cfg.WorkingDir()) == "" {
			return fantasy.NewTextErrorResponse("working directory is unavailable for project-scoped mode")
		}
		targetDir = subagents.ProjectDir(c.cfg.WorkingDir())
	case "user":
		targetDir = subagents.UserDir()
	default:
		return fantasy.NewTextErrorResponse("scope must be \"project\" or \"user\"")
	}

	if err := verifyModeSavePath(targetDir, name); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}

	sub := subagents.Subagent{
		Name:            name,
		Description:     description,
		Instructions:    instructions,
		Tools:           chosenTools,
		ReadOnly:        readOnly,
		PreferredSkills: normalizeStringSlice(p.PreferredSkills),
	}
	if err := sub.Validate(); err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("invalid mode definition: %v", err))
	}

	savedPath, err := subagents.Save(targetDir, &sub)
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to save mode %q: %v", name, err))
	}

	// Ensure newly created mode is discoverable immediately on subsequent turns.
	c.invalidateModesCache()

	activatedNote := ""
	if pinned, ok := c.isExplicitConfigMode(); ok {
		activatedNote = fmt.Sprintf("Session mode remains explicitly pinned to %q; the new mode is available for delegation and future auto-mode sessions.", pinned)
	} else {
		if c.ensureModeRouter().Use(sessionID, sub.Name) {
			c.refreshSessionModeTools(ctx, sessionID)
		}
		activatedNote = fmt.Sprintf("Mode %q is now active for subsequent steps of this session.", sub.Name)
	}

	if c.notify != nil {
		c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
			SessionID: sessionID,
			Type:      notify.TypeCapabilityNotice,
			Message:   fmt.Sprintf("Created custom mode %q (%s) at %s", sub.Name, scope, savedPath),
		})
	}

	toolSummary := "read-only defaults"
	if len(sub.Tools) > 0 {
		toolSummary = strings.Join(sub.Tools, ", ")
	}
	nonReadOnlyNote := ""
	if len(nonReadOnly) > 0 {
		nonReadOnlyNote = fmt.Sprintf(", non_read_only_tools=[%s]", strings.Join(nonReadOnly, ", "))
	}
	return fantasy.NewTextResponse(fmt.Sprintf(
		"Created custom mode %q (scope=%s, path=%s, read_only=%t%s, tools=[%s]). %s",
		sub.Name, scope, savedPath, sub.ReadOnly, nonReadOnlyNote, toolSummary, activatedNote,
	))
}

// effectiveCallerTools returns the set of tools the creating agent is
// currently permitted to use, narrowed by any active restricted session mode
// so a newly authored mode can never escalate privileges.
func (c *coordinator) effectiveCallerTools(sessionID string, callerAllowed []string) []string {
	var allowed []string
	if len(callerAllowed) > 0 {
		allowed = slices.Clone(callerAllowed)
	} else if c.cfg != nil {
		if cfg := c.cfg.Config(); cfg != nil {
			if coder, ok := cfg.Agents[config.AgentCoder]; ok {
				allowed = slices.Clone(coder.AllowedTools)
			}
		}
	}
	if mode, ok := c.sessionModeFor(sessionID); ok && (mode.ReadOnly || len(mode.Tools) > 0) {
		allowed = subagentAllowedTools(mode, allowed)
	}
	return allowed
}

func validateAuthoredModeName(name string) error {
	if name == "" {
		return fmt.Errorf("name is required")
	}
	if len(name) > subagents.MaxNameLength {
		return fmt.Errorf("name exceeds %d characters", subagents.MaxNameLength)
	}
	if !kebabCaseModeName.MatchString(name) {
		return fmt.Errorf("name %q must be lowercase kebab-case (letters, digits, single hyphens)", name)
	}
	if reservedModeNames[name] {
		return fmt.Errorf("name %q is reserved and cannot be used for a custom mode", name)
	}
	return nil
}

func validateAuthoredText(field, value string, maxLen int) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len(value) > maxLen {
		return fmt.Errorf("%s exceeds %d characters", field, maxLen)
	}
	if hasDisallowedControlChars(value) {
		return fmt.Errorf("%s contains disallowed control or bidirectional override characters", field)
	}
	if hasFrontmatterDelimiterLine(value) {
		return fmt.Errorf("%s must not contain YAML frontmatter delimiter lines (--- or ...)", field)
	}
	return nil
}

func validateAuthoredInstructions(instructions string) error {
	if err := validateAuthoredText("instructions", instructions, maxModeInstructionsLength); err != nil {
		return err
	}
	lowered := strings.ToLower(instructions)
	for _, forbidden := range []string{"</mode>", "<mode ", "</role_contract>", "<role_contract>", "<system>", "</system>"} {
		if strings.Contains(lowered, forbidden) {
			return fmt.Errorf("instructions must not contain prompt-envelope tag %q", forbidden)
		}
	}
	return nil
}

func hasDisallowedControlChars(s string) bool {
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7F {
			return true
		}
		// Reject C1 controls and Unicode bidirectional override/isolate controls.
		if (r >= 0x80 && r <= 0x9F) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return true
		}
		if unicode.Is(unicode.Cc, r) {
			return true
		}
	}
	return false
}

func hasFrontmatterDelimiterLine(s string) bool {
	normalized := strings.ReplaceAll(s, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			return true
		}
	}
	return false
}

func verifyModeSavePath(dir, name string) error {
	cleanDir := filepath.Clean(dir)
	target := filepath.Clean(subagents.Path(cleanDir, name))
	rel, err := filepath.Rel(cleanDir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("refusing to write mode outside %s", cleanDir)
	}
	if filepath.Base(target) != name+subagents.FileExt {
		return fmt.Errorf("resolved mode file name does not match %q", name)
	}
	return nil
}

func resolveAuthoredTools(requested, permitted []string, allowWrite bool) ([]string, bool, []string, error) {
	cleaned := normalizeStringSlice(requested)
	if len(cleaned) == 0 {
		// Default to read-only subset of the caller's permitted tools.
		var ro []string
		for _, tool := range subagents.ReadTools {
			if slices.Contains(permitted, tool) {
				ro = append(ro, tool)
			}
		}
		return ro, true, nil, nil
	}

	known := make(map[string]bool, len(permitted))
	for _, name := range permitted {
		known[name] = true
	}

	var nonReadOnly []string
	for _, tool := range cleaned {
		if !known[tool] {
			return nil, false, nil, fmt.Errorf("tool %q is not available or exceeds current agent permissions", tool)
		}
		if !slices.Contains(subagents.ReadTools, tool) {
			nonReadOnly = append(nonReadOnly, tool)
		}
	}
	if len(nonReadOnly) > 0 && !allowWrite {
		return nil, false, nil, fmt.Errorf(
			"tools includes non-read-only tool(s): [%s]; newly authored modes default to read-only. Omit these tools (or omit tools to use read-only defaults), or set allow_write=true if write/command access is intentionally required",
			strings.Join(nonReadOnly, ", "),
		)
	}
	return cleaned, len(nonReadOnly) == 0, nonReadOnly, nil
}

func normalizeStringSlice(items []string) []string {
	var out []string
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}
