package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/envprobe"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speech"
)

var mcpNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// registerManage exposes the management surfaces the desktop settings pages
// need: subagents, skills, language servers, MCP configuration, project
// scoping, usage, environment, voice, developer flags and chat import.
func (g *Gateway) registerManage(api *http.ServeMux) {
	api.HandleFunc("GET /api/workspaces/{id}/agents", g.withHub(g.relayGet("/agents")))
	api.HandleFunc("POST /api/workspaces/{id}/agents", g.withHub(g.relayBody(http.MethodPost, "/agents", 512<<10, upstreamTimeout)))
	api.HandleFunc("DELETE /api/workspaces/{id}/agents/{name}", g.withHub(g.relayDelete("/agents/{name}")))
	api.HandleFunc("GET /api/workspaces/{id}/sage", g.withHub(g.handleSageGet))
	api.HandleFunc("POST /api/workspaces/{id}/sage", g.withHub(g.handleSageUpdate))
	api.HandleFunc("POST /api/workspaces/{id}/sage/personas", g.withHub(g.handleSagePersonaSave))
	api.HandleFunc("DELETE /api/workspaces/{id}/sage/personas/{name}", g.withHub(g.handleSagePersonaDelete))
	api.HandleFunc("GET /api/workspaces/{id}/skills", g.withHub(g.relayGet("/skills")))
	api.HandleFunc("POST /api/workspaces/{id}/skills/read", g.withHub(g.handleSkillRead))
	api.HandleFunc("GET /api/workspaces/{id}/lsps", g.withHub(g.relayGet("/lsps")))
	api.HandleFunc("POST /api/workspaces/{id}/lsps/start", g.withHub(g.relayPost("/lsps/start")))
	api.HandleFunc("POST /api/workspaces/{id}/lsps/stop", g.withHub(g.relayPost("/lsps/stop")))
	api.HandleFunc("GET /api/workspaces/{id}/mcp/servers", g.withHub(g.handleMCPServers))
	api.HandleFunc("PUT /api/workspaces/{id}/mcp/{name}", g.withHub(g.handleMCPUpsert))
	api.HandleFunc("DELETE /api/workspaces/{id}/mcp/{name}", g.withHub(g.handleMCPDelete))
	api.HandleFunc("POST /api/workspaces/{id}/mcp/{name}/refresh", g.withHub(g.handleMCPRefresh))
	api.HandleFunc("GET /api/workspaces/{id}/project", g.withHub(g.handleProject))
	api.HandleFunc("GET /api/workspaces/{id}/project/needs-init", g.withHub(g.relayGet("/project/needs-init")))
	api.HandleFunc("GET /api/workspaces/{id}/project/init-prompt", g.withHub(g.relayGet("/project/init-prompt")))
	api.HandleFunc("POST /api/workspaces/{id}/project/init", g.withHub(g.relayPost("/project/init")))
	api.HandleFunc("GET /api/workspaces/{id}/import/sources", g.withHub(g.relayGet("/import/sources")))
	api.HandleFunc("GET /api/workspaces/{id}/import/conversations", g.withHub(g.handleImportConversations))
	api.HandleFunc("POST /api/workspaces/{id}/import", g.withHub(g.relayBody(http.MethodPost, "/import", 2<<20, upstreamTimeout)))
	api.HandleFunc("POST /api/workspaces/{id}/import/upload", g.withHub(g.relayBody(http.MethodPost, "/import/upload", 48<<20, 2*time.Minute)))
	api.HandleFunc("GET /api/workspaces/{id}/usage", g.withHub(g.handleUsage))
	api.HandleFunc("GET /api/workspaces/{id}/environment", g.withHub(g.handleEnvironment))
	api.HandleFunc("POST /api/workspaces/{id}/environment", g.withHub(g.handleSetEnvironment))
	api.HandleFunc("GET /api/workspaces/{id}/developer", g.withHub(g.handleDeveloper))
	api.HandleFunc("POST /api/workspaces/{id}/developer", g.withHub(g.handleSetDeveloper))
	api.HandleFunc("GET /api/workspaces/{id}/voice", g.withHub(g.handleVoice))
	api.HandleFunc("POST /api/workspaces/{id}/voice", g.withHub(g.handleSetVoice))
}

func (g *Gateway) relayBody(method, suffix string, limit int64, timeout time.Duration) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
				return
			}
			writeError(w, http.StatusBadRequest, "could not read request body")
			return
		}
		var body io.Reader
		if len(data) > 0 {
			body = bytes.NewReader(data)
		}
		g.relayWithTimeout(w, r, method, upstreamPath(r, h, suffix), nil, body, timeout)
	}
}

func (g *Gateway) handleSkillRead(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		SkillID string `json:"skill_id"`
	}
	if !decodeJSON(w, r, 64<<10, &req) {
		return
	}
	if strings.TrimSpace(req.SkillID) == "" {
		writeError(w, http.StatusBadRequest, "skill_id is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var out struct {
		Content []byte                `json:"content"`
		Result  proto.SkillReadResult `json:"result"`
	}
	if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+url.PathEscape(h.workspaceID())+"/skills/read", nil, map[string]string{"skill_id": req.SkillID}, &out); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": string(out.Content), "result": out.Result})
}

// --- MCP configuration ---

type mcpServerView struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Command    string   `json:"command,omitempty"`
	Args       []string `json:"args,omitempty"`
	URL        string   `json:"url,omitempty"`
	OAuth      bool     `json:"oauth"`
	Timeout    int      `json:"timeout,omitempty"`
	Disabled   bool     `json:"disabled"`
	EnvKeys    []string `json:"env_keys,omitempty"`
	HeaderKeys []string `json:"header_keys,omitempty"`
}

func (g *Gateway) handleMCPServers(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	cfg, err := g.workspaceConfig(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	names := make([]string, 0, len(cfg.MCP))
	for name := range cfg.MCP {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]mcpServerView, 0, len(names))
	for _, name := range names {
		server := cfg.MCP[name]
		typ := string(server.Type)
		if typ == "" {
			typ = string(config.MCPStdio)
		}
		out = append(out, mcpServerView{
			Name:       name,
			Type:       typ,
			Command:    server.Command,
			Args:       server.Args,
			URL:        server.URL,
			OAuth:      server.OAuth,
			Timeout:    server.Timeout,
			Disabled:   server.Disabled,
			EnvKeys:    sortedKeys(server.Env),
			HeaderKeys: sortedKeys(server.Headers),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type mcpSaveRequest struct {
	Type     string   `json:"type"`
	Command  string   `json:"command"`
	Args     []string `json:"args"`
	URL      string   `json:"url"`
	OAuth    bool     `json:"oauth"`
	Timeout  int      `json:"timeout"`
	Disabled *bool    `json:"disabled"`
}

func (g *Gateway) handleMCPUpsert(w http.ResponseWriter, r *http.Request, h *hub) {
	name := r.PathValue("name")
	if !mcpNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, "MCP server names may contain letters, digits, hyphens and underscores")
		return
	}
	var req mcpSaveRequest
	if !decodeJSON(w, r, 64<<10, &req) {
		return
	}
	typ := config.MCPType(strings.ToLower(strings.TrimSpace(req.Type)))
	if typ == "" {
		typ = config.MCPStdio
	}
	if typ != config.MCPStdio && typ != config.MCPSSE && typ != config.MCPHttp {
		writeError(w, http.StatusBadRequest, "type must be stdio, sse or http")
		return
	}
	command := strings.TrimSpace(req.Command)
	serverURL := strings.TrimSpace(req.URL)
	if typ == config.MCPStdio {
		if command == "" {
			writeError(w, http.StatusBadRequest, "command is required for a stdio server")
			return
		}
		serverURL = ""
	} else {
		parsed, err := url.Parse(serverURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			writeError(w, http.StatusBadRequest, "a valid http or https URL is required")
			return
		}
		if typ == config.MCPSSE && req.OAuth {
			writeError(w, http.StatusBadRequest, "OAuth is only supported for http servers")
			return
		}
		command = ""
	}
	args := make([]string, 0, len(req.Args))
	for _, arg := range req.Args {
		if len(arg) > 2048 {
			writeError(w, http.StatusBadRequest, "an argument is too long")
			return
		}
		args = append(args, arg)
	}
	if len(args) > 64 {
		writeError(w, http.StatusBadRequest, "too many arguments")
		return
	}
	if req.Timeout < 0 || req.Timeout > 600 {
		writeError(w, http.StatusBadRequest, "timeout must be between 0 and 600 seconds")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*upstreamTimeout)
	defer cancel()
	cfg, err := g.workspaceConfig(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	idle, err := g.agentIdle(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	if !idle {
		writeError(w, http.StatusConflict, "wait for the current run before changing MCP servers")
		return
	}
	existing, exists := cfg.MCP[name]
	updated := existing
	updated.Type = typ
	updated.Command = command
	updated.Args = args
	updated.URL = serverURL
	updated.OAuth = req.OAuth && typ == config.MCPHttp
	updated.Timeout = req.Timeout
	if req.Disabled != nil {
		updated.Disabled = *req.Disabled
	}
	scope := config.ScopeGlobal
	if exists && workspaceDefinesMCP(h.path, name) {
		scope = config.ScopeWorkspace
	}
	if err := g.setMCPConfig(ctx, h, scope, name, updated); err != nil {
		writeUpstreamError(w, err)
		return
	}
	if err := g.reloadAgent(ctx, h); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "scope": scope.String()})
}

func (g *Gateway) handleMCPDelete(w http.ResponseWriter, r *http.Request, h *hub) {
	name := r.PathValue("name")
	if !mcpNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, "invalid MCP server name")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*upstreamTimeout)
	defer cancel()
	cfg, err := g.workspaceConfig(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	if _, exists := cfg.MCP[name]; !exists {
		writeError(w, http.StatusNotFound, "MCP server is not configured")
		return
	}
	idle, err := g.agentIdle(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	if !idle {
		writeError(w, http.StatusConflict, "wait for the current run before changing MCP servers")
		return
	}
	id := url.PathEscape(h.workspaceID())
	key := mcpConfigKey(name)
	if workspaceDefinesMCP(h.path, name) {
		if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+id+"/config/remove", nil, proto.ConfigRemoveRequest{Scope: config.ScopeWorkspace, Key: key}, nil); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+id+"/config/remove", nil, proto.ConfigRemoveRequest{Scope: config.ScopeGlobal, Key: key}, nil); err != nil {
		writeUpstreamError(w, err)
		return
	}
	if err := g.reloadAgent(ctx, h); err != nil {
		writeUpstreamError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *Gateway) handleMCPRefresh(w http.ResponseWriter, r *http.Request, h *hub) {
	name := r.PathValue("name")
	ctx, cancel := context.WithTimeout(r.Context(), 2*upstreamTimeout)
	defer cancel()
	if err := g.configuredMCP(ctx, h, name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+url.PathEscape(h.workspaceID())+"/mcp/refresh-tools", nil, proto.MCPNameRequest{Name: name}, nil); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"refreshed": true})
}

func (g *Gateway) agentIdle(ctx context.Context, h *hub) (bool, error) {
	var agent proto.AgentInfo
	if err := g.getJSON(ctx, "/workspaces/"+url.PathEscape(h.workspaceID())+"/agent", nil, &agent); err != nil {
		return false, err
	}
	return !agent.IsBusy, nil
}

func (g *Gateway) reloadAgent(ctx context.Context, h *hub) error {
	return g.sendJSON(ctx, http.MethodPost, "/workspaces/"+url.PathEscape(h.workspaceID())+"/agent/update", nil, nil, nil)
}

func (g *Gateway) setMCPConfig(ctx context.Context, h *hub, scope config.Scope, name string, server config.MCPConfig) error {
	body := proto.ConfigSetRequest{Scope: scope, Key: mcpConfigKey(name), Value: server}
	return g.sendJSON(ctx, http.MethodPost, "/workspaces/"+url.PathEscape(h.workspaceID())+"/config/set", nil, body, nil)
}

func mcpConfigKey(name string) string {
	escaped := strings.NewReplacer("\\", "\\\\", ".", "\\.", ":", "\\:").Replace(name)
	return "mcp." + escaped
}

// workspaceDefinesMCP reports whether the project's own .atlas/atlas.json
// declares this MCP server. Updates stay in the scope that owns the entry so
// a workspace override is not silently shadowed by a global copy.
func workspaceDefinesMCP(workspacePath, name string) bool {
	raw, ok := readWorkspaceConfigFile(workspacePath)
	if !ok {
		return false
	}
	var shape struct {
		MCP map[string]json.RawMessage `json:"mcp"`
	}
	if json.Unmarshal(raw, &shape) != nil {
		return false
	}
	_, exists := shape.MCP[name]
	return exists
}

func sortedKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// --- Project ---

type workspaceOverrideConfig struct {
	Models map[string]struct {
		Provider        string `json:"provider"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoning_effort,omitempty"`
		Think           bool   `json:"think,omitempty"`
	} `json:"models"`
	Options struct {
		SessionMode string `json:"session_mode,omitempty"`
	} `json:"options"`
}

func readWorkspaceConfigFile(workspacePath string) ([]byte, bool) {
	if workspacePath == "" {
		return nil, false
	}
	file := filepath.Join(workspacePath, ".atlas", "atlas.json")
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return nil, false
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	return raw, true
}

func (g *Gateway) handleProject(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	id := url.PathEscape(h.workspaceID())
	cfg, err := g.workspaceConfig(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	needsInit := false
	var initState proto.ProjectNeedsInitResponse
	if err := g.getJSON(ctx, "/workspaces/"+id+"/project/needs-init", nil, &initState); err == nil {
		needsInit = initState.NeedsInit
	}
	dataDir := ".atlas"
	sessionMode := ""
	effectiveMode := ""
	initFile := "AGENTS.md"
	detectToolchains := true
	if cfg.Options != nil {
		if cfg.Options.DataDirectory != "" {
			dataDir = cfg.Options.DataDirectory
		}
		sessionMode = strings.TrimSpace(cfg.Options.SessionMode)
		effectiveMode = sessionMode
		if cfg.Options.InitializeAs != "" {
			initFile = cfg.Options.InitializeAs
		}
		detectToolchains = cfg.Options.Harness.EnvironmentEnabled()
	}
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(h.path, dataDir)
	}
	override := workspaceOverrideConfig{}
	_, configExists := readWorkspaceConfigFile(h.path)
	if raw, ok := readWorkspaceConfigFile(h.path); ok {
		_ = json.Unmarshal(raw, &override)
	}
	overrideMode := strings.TrimSpace(override.Options.SessionMode)
	instructionsPath := filepath.Join(h.path, initFile)
	_, instructionsErr := os.Stat(instructionsPath)
	out := map[string]any{
		"path":                   h.path,
		"name":                   baseName(h.path),
		"data_directory":         dataDir,
		"config_exists":          configExists,
		"needs_init":             needsInit,
		"instructions_file":      initFile,
		"instructions_path":      instructionsPath,
		"instructions_exists":    instructionsErr == nil,
		"context_files":          contextFiles(h.path),
		"workspace_session_mode": overrideMode,
		"effective_session_mode": effectiveMode,
		"detect_toolchains":      detectToolchains,
		"workspace_models":       override.Models,
	}
	writeJSON(w, http.StatusOK, out)
}

func contextFiles(workspacePath string) []string {
	known := []string{"AGENTS.md", "ATLAS-AGENT.md", "CLAUDE.md", "GEMINI.md", "AGENTS.local.md", ".cursorrules"}
	entries, err := os.ReadDir(workspacePath)
	if err != nil {
		return []string{}
	}
	names := make(map[string]string, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			names[strings.ToLower(entry.Name())] = entry.Name()
		}
	}
	out := []string{}
	for _, name := range known {
		if actual, ok := names[strings.ToLower(name)]; ok {
			out = append(out, actual)
		}
	}
	return out
}

// --- Import ---

func (g *Gateway) handleImportConversations(w http.ResponseWriter, r *http.Request, h *hub) {
	q := url.Values{"source": {r.URL.Query().Get("source")}}
	g.relay(w, r, http.MethodGet, upstreamPath(r, h, "/import/conversations"), q, nil)
}

// --- Usage ---

type usageSessionView struct {
	ID               string  `json:"id"`
	Title            string  `json:"title"`
	MessageCount     int64   `json:"message_count"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
	UpdatedAt        int64   `json:"updated_at"`
}

type usageView struct {
	Sessions         int                `json:"sessions"`
	SideChats        int                `json:"side_chats"`
	Messages         int64              `json:"messages"`
	PromptTokens     int64              `json:"prompt_tokens"`
	CompletionTokens int64              `json:"completion_tokens"`
	Cost             float64            `json:"cost"`
	Top              []usageSessionView `json:"top"`
}

func (g *Gateway) handleUsage(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var sessions []proto.Session
	q := url.Values{"include_side": {"1"}}
	if err := g.getJSON(ctx, "/workspaces/"+url.PathEscape(h.workspaceID())+"/sessions", q, &sessions); err != nil {
		writeUpstreamError(w, err)
		return
	}
	view := usageView{Top: []usageSessionView{}}
	for _, s := range sessions {
		view.Messages += s.MessageCount
		view.PromptTokens += s.PromptTokens
		view.CompletionTokens += s.CompletionTokens
		view.Cost += s.Cost
		side := false
		for _, tag := range s.Tags {
			if strings.HasPrefix(tag, "side-of:") {
				side = true
				break
			}
		}
		if side {
			view.SideChats++
			continue
		}
		view.Sessions++
		view.Top = append(view.Top, usageSessionView{
			ID:               s.ID,
			Title:            s.Title,
			MessageCount:     s.MessageCount,
			PromptTokens:     s.PromptTokens,
			CompletionTokens: s.CompletionTokens,
			Cost:             s.Cost,
			UpdatedAt:        s.UpdatedAt,
		})
	}
	sort.SliceStable(view.Top, func(i, j int) bool {
		if view.Top[i].Cost != view.Top[j].Cost {
			return view.Top[i].Cost > view.Top[j].Cost
		}
		if view.Top[i].PromptTokens+view.Top[i].CompletionTokens != view.Top[j].PromptTokens+view.Top[j].CompletionTokens {
			return view.Top[i].PromptTokens+view.Top[i].CompletionTokens > view.Top[j].PromptTokens+view.Top[j].CompletionTokens
		}
		return view.Top[i].UpdatedAt > view.Top[j].UpdatedAt
	})
	if len(view.Top) > 8 {
		view.Top = view.Top[:8]
	}
	writeJSON(w, http.StatusOK, view)
}

// --- Environment ---

type environmentView struct {
	OS             string          `json:"os"`
	Arch           string          `json:"arch"`
	GoVersion      string          `json:"go_version"`
	WorkspacePath  string          `json:"workspace_path"`
	DataDirectory  string          `json:"data_directory"`
	DetectTools    bool            `json:"detect_toolchains"`
	Toolchains     []envprobe.Tool `json:"toolchains"`
	Missing        []string        `json:"missing"`
	Scanning       bool            `json:"scanning"`
	ServerVersion  string          `json:"server_version,omitempty"`
	ServerPlatform string          `json:"server_platform,omitempty"`
	AgentReady     bool            `json:"agent_ready"`
	AgentBusy      bool            `json:"agent_busy"`
	ActiveMode     string          `json:"active_mode,omitempty"`
}

func (g *Gateway) buildEnvironment(ctx context.Context, h *hub) (environmentView, error) {
	cfg, err := g.workspaceConfig(ctx, h)
	if err != nil {
		return environmentView{}, err
	}
	envprobe.Start()
	tools, missing, done := envprobe.Snapshot()
	if tools == nil {
		tools = []envprobe.Tool{}
	}
	if missing == nil {
		missing = []string{}
	}
	dataDir := ".atlas"
	detect := true
	if cfg.Options != nil {
		if cfg.Options.DataDirectory != "" {
			dataDir = cfg.Options.DataDirectory
		}
		detect = cfg.Options.Harness.EnvironmentEnabled()
	}
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(h.path, dataDir)
	}
	view := environmentView{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		GoVersion:     runtime.Version(),
		WorkspacePath: h.path,
		DataDirectory: dataDir,
		DetectTools:   detect,
		Toolchains:    tools,
		Missing:       missing,
		Scanning:      !done,
	}
	id := url.PathEscape(h.workspaceID())
	var version proto.VersionInfo
	if err := g.getJSON(ctx, "/version", nil, &version); err == nil {
		view.ServerVersion = version.Version
		view.ServerPlatform = version.Platform
	}
	var agent proto.AgentInfo
	if err := g.getJSON(ctx, "/workspaces/"+id+"/agent", nil, &agent); err == nil {
		view.AgentReady = agent.IsReady
		view.AgentBusy = agent.IsBusy
		view.ActiveMode = agent.ActiveMode
	}
	return view, nil
}

func (g *Gateway) handleEnvironment(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	view, err := g.buildEnvironment(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (g *Gateway) handleSetEnvironment(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		DetectToolchains *bool `json:"detect_toolchains"`
	}
	if !decodeJSON(w, r, 16<<10, &req) {
		return
	}
	if req.DetectToolchains == nil {
		writeError(w, http.StatusBadRequest, "detect_toolchains is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	body := proto.ConfigSetRequest{Scope: config.ScopeWorkspace, Key: "options.harness.environment", Value: *req.DetectToolchains}
	if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+url.PathEscape(h.workspaceID())+"/config/set", nil, body, nil); err != nil {
		writeUpstreamError(w, err)
		return
	}
	view, err := g.buildEnvironment(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// --- Developer ---

func (g *Gateway) handleDeveloper(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	cfg, err := g.workspaceConfig(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	debug, debugLSP := false, false
	if cfg.Options != nil {
		debug = cfg.Options.Debug
		debugLSP = cfg.Options.DebugLSP
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"debug":          debug,
		"debug_lsp":      debugLSP,
		"workspace_path": h.path,
		"config_file":    filepath.Join(h.path, ".atlas", "atlas.json"),
	})
}

func (g *Gateway) handleSetDeveloper(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		Debug    *bool `json:"debug"`
		DebugLSP *bool `json:"debug_lsp"`
	}
	if !decodeJSON(w, r, 16<<10, &req) {
		return
	}
	if req.Debug == nil && req.DebugLSP == nil {
		writeError(w, http.StatusBadRequest, "debug or debug_lsp is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	id := url.PathEscape(h.workspaceID())
	if req.Debug != nil {
		body := proto.ConfigSetRequest{Scope: config.ScopeGlobal, Key: "options.debug", Value: *req.Debug}
		if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+id+"/config/set", nil, body, nil); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	if req.DebugLSP != nil {
		body := proto.ConfigSetRequest{Scope: config.ScopeGlobal, Key: "options.debug_lsp", Value: *req.DebugLSP}
		if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+id+"/config/set", nil, body, nil); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"debug":     req.Debug != nil && *req.Debug,
		"debug_lsp": req.DebugLSP != nil && *req.DebugLSP,
	})
}

// --- Voice ---

func (g *Gateway) voiceView(ctx context.Context, h *hub) (map[string]any, error) {
	cfg, err := g.workspaceConfig(ctx, h)
	if err != nil {
		return nil, err
	}
	opts := speech.DictationOptions{}
	if cfg.Options != nil {
		opts = cfg.Options.Voice
	}
	view := map[string]any{
		"language":    opts.Language,
		"backend":     opts.Backend,
		"max_seconds": opts.MaxSeconds,
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, statusErr := speech.Check(checkCtx, opts)
	if statusErr == nil {
		view["status"] = status
	} else {
		view["status_error"] = statusErr.Error()
	}
	return view, nil
}

func (g *Gateway) handleVoice(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	view, err := g.voiceView(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (g *Gateway) handleSetVoice(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		Language   string `json:"language"`
		Backend    string `json:"backend"`
		MaxSeconds int    `json:"max_seconds"`
	}
	if !decodeJSON(w, r, 16<<10, &req) {
		return
	}
	req.Language = strings.TrimSpace(req.Language)
	req.Backend = strings.TrimSpace(req.Backend)
	opts := speech.DictationOptions{Language: req.Language, Backend: req.Backend, MaxSeconds: req.MaxSeconds}
	if err := opts.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	id := url.PathEscape(h.workspaceID())
	fields := map[string]any{
		"options.voice.language":    req.Language,
		"options.voice.backend":     req.Backend,
		"options.voice.max_seconds": req.MaxSeconds,
	}
	for _, key := range []string{"options.voice.language", "options.voice.backend", "options.voice.max_seconds"} {
		body := proto.ConfigSetRequest{Scope: config.ScopeGlobal, Key: key, Value: fields[key]}
		if err := g.sendJSON(ctx, http.MethodPost, "/workspaces/"+id+"/config/set", nil, body, nil); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	view, err := g.voiceView(ctx, h)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
