package secmcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ProgramAssetInput is one in-scope bug bounty asset.
type ProgramAssetInput struct {
	Target string `json:"target" jsonschema:"Host, domain, wildcard, CIDR or URL."`
	Type   string `json:"type,omitempty" jsonschema:"web (default), api, mobile, source, network, cloud or other."`
	Note   string `json:"note,omitempty" jsonschema:"Optional note."`
}

// ProgramInput manages the bug bounty / engagement profile.
type ProgramInput struct {
	Name          string              `json:"name,omitempty" jsonschema:"Program name."`
	Platform      string              `json:"platform,omitempty" jsonschema:"Platform (hackerone, bugcrowd, intigriti, yeswehack, private, other)."`
	Handle        string              `json:"handle,omitempty" jsonschema:"Program handle or reference."`
	URL           string              `json:"url,omitempty" jsonschema:"Program page URL."`
	Policy        string              `json:"policy,omitempty" jsonschema:"Policy or rules reference."`
	Notes         string              `json:"notes,omitempty" jsonschema:"Engagement notes and testing rules."`
	RateLimit     *int                `json:"rate_limit,omitempty" jsonschema:"Requests-per-second cap, 0-1000."`
	Asset         *ProgramAssetInput  `json:"asset,omitempty" jsonschema:"Asset for program_add."`
	Assets        []ProgramAssetInput `json:"assets,omitempty" jsonschema:"Multiple assets for program_add."`
	OutOfScope    []string            `json:"out_of_scope,omitempty" jsonschema:"Out-of-scope targets for program_exclude."`
	Sync          bool                `json:"sync,omitempty" jsonschema:"Apply the program scope to the workspace scope after import/set."`
	ImportContent string              `json:"import_content,omitempty" jsonschema:"JSON/YAML program document or plain target list for program_import."`
	ImportFile    string              `json:"import_file,omitempty" jsonschema:"Workspace-relative program document file for program_import."`
}

// ScriptInput manages workspace security scripts.
type ScriptInput struct {
	Name    string `json:"name,omitempty" jsonschema:"Script file name with .py/.js/.mjs/.cjs/.ps1/.sh extension."`
	Content string `json:"content,omitempty" jsonschema:"Script source for script_save (max 128 KiB)."`
}

// TriageInput updates finding triage metadata.
type TriageInput struct {
	Status      string   `json:"status,omitempty" jsonschema:"unconfirmed, confirmed, rejected, duplicate or fixed."`
	Severity    string   `json:"severity,omitempty" jsonschema:"Severity override: critical, high, medium, low or info."`
	CVSS        string   `json:"cvss,omitempty" jsonschema:"CVSS 3.1 base vector."`
	ClearCVSS   bool     `json:"clear_cvss,omitempty" jsonschema:"Remove stored CVSS."`
	CWE         []string `json:"cwe,omitempty" jsonschema:"CWE identifiers (replaces the list)."`
	Impact      *string  `json:"impact,omitempty" jsonschema:"Impact statement for the report."`
	Steps       *string  `json:"steps,omitempty" jsonschema:"Reproduction steps for the report."`
	Notes       *string  `json:"notes,omitempty" jsonschema:"Internal notes."`
	POC         *string  `json:"poc,omitempty" jsonschema:"Proof-of-concept description or commands."`
	DuplicateOf *string  `json:"duplicate_of,omitempty" jsonschema:"Reference of the duplicate finding."`
}

// ValidationInput configures a controlled validation request.
type ValidationInput struct {
	Kind            string            `json:"kind,omitempty" jsonschema:"auto (default), replay, request or oob."`
	Method          string            `json:"method,omitempty" jsonschema:"HTTP method (default GET)."`
	URL             string            `json:"url,omitempty" jsonschema:"In-scope URL (default finding matched location; {{CallbackURL}}/{{CallbackHost}} expand with oob)."`
	Headers         map[string]string `json:"headers,omitempty" jsonschema:"Extra headers (redacted)."`
	Cookies         string            `json:"cookies,omitempty" jsonschema:"Cookie header (redacted)."`
	Body            string            `json:"body,omitempty" jsonschema:"Request body (POST/PUT/PATCH/DELETE, max 16 KiB)."`
	BodyContains    []string          `json:"body_contains,omitempty" jsonschema:"Strings that must appear in the response body."`
	BodyNotContains []string          `json:"body_not_contains,omitempty" jsonschema:"Strings that must not appear in the response body."`
	Regex           string            `json:"regex,omitempty" jsonschema:"Regex that must match the response body."`
	ExpectStatus    []int             `json:"expect_status,omitempty" jsonschema:"Acceptable response status codes."`
	OOB             bool              `json:"oob,omitempty" jsonschema:"Expand callback placeholders and confirm on an out-of-band callback."`
	WaitMS          int               `json:"wait_ms,omitempty" jsonschema:"OOB wait window in milliseconds (100-10000)."`
	Note            string            `json:"note,omitempty" jsonschema:"What this validation proves."`
}

// BountyInput drives the security_bounty tool.
type BountyInput struct {
	Action     string            `json:"action" jsonschema:"program_show, program_set, program_add, program_remove, program_exclude, program_unexclude, program_import, program_sync, scripts, script_save, script_remove, triage_list, triage_set, validate, retest, traffic_list or traffic_show."`
	Program    *ProgramInput     `json:"program,omitempty" jsonschema:"Program settings for program_* actions."`
	Script     *ScriptInput      `json:"script,omitempty" jsonschema:"Script settings for script_save/script_remove."`
	Targets    []string          `json:"targets,omitempty" jsonschema:"Targets for program_remove/program_exclude/program_unexclude or retest headers context."`
	RunID      string            `json:"run_id,omitempty" jsonschema:"Run id for validate/triage_set/retest (default latest)."`
	FindingID  string            `json:"finding_id,omitempty" jsonschema:"Finding id for validate/triage_set."`
	FindingKey string            `json:"finding_key,omitempty" jsonschema:"Finding triage key (K-...) for validate/triage_set."`
	Triage     *TriageInput      `json:"triage,omitempty" jsonschema:"Triage update for triage_set."`
	Validation *ValidationInput  `json:"validation,omitempty" jsonschema:"Validation settings for validate."`
	Headers    map[string]string `json:"headers,omitempty" jsonschema:"Header overrides for retest/validate."`
	Cookies    string            `json:"cookies,omitempty" jsonschema:"Cookie override for retest."`
	Note       string            `json:"note,omitempty" jsonschema:"Note for validate/retest."`
	Status     string            `json:"status,omitempty" jsonschema:"Filter for triage_list or traffic_list."`
	TrafficID  string            `json:"traffic_id,omitempty" jsonschema:"Traffic log id for traffic_show."`
	Limit      int               `json:"limit,omitempty" jsonschema:"Maximum items, 1-100."`
}

var bountyWriteActions = map[string]bool{
	"program_set": true, "program_add": true, "program_remove": true, "program_exclude": true,
	"program_unexclude": true, "program_import": true, "program_sync": true,
	"script_save": true, "script_remove": true, "triage_set": true, "validate": true, "retest": true,
}

func (s *Server) registerBountyTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "security_bounty",
		Description: "Bug bounty workflow for the workspace: manage the program profile and sync in-scope/out-of-scope assets into the authorized scope, manage workspace scripts for the script adapter, validate findings with scope-gated proof requests (replay/request/OOB callback), retest runs, update triage (status, CVSS 3.1, CWE, impact, steps, PoC) and inspect recorded MITM traffic logs. Mutations, validate and retest require the MCP server to be started with --allow-write; all requests remain scope- and allow_active-gated.",
		Annotations: actionAnnotations("Manage bug bounty workflow and validation", false, true),
	}, s.handleBountyTool)
}

func (s *Server) handleBountyTool(ctx context.Context, _ *mcp.CallToolRequest, in BountyInput) (*mcp.CallToolResult, any, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		return failure(fmt.Errorf("action is required"))
	}
	switch action {
	case "program_show", "program_set", "program_add", "program_remove", "program_exclude", "program_unexclude",
		"program_import", "program_sync", "scripts", "script_save", "script_remove",
		"triage_list", "triage_set", "validate", "retest", "traffic_list", "traffic_show":
	default:
		return failure(fmt.Errorf("unknown action %q", in.Action))
	}
	if bountyWriteActions[action] && !s.allowWrite {
		return failure(fmt.Errorf("%s requires the MCP server to be started with --allow-write", action))
	}
	store := secops.NewStore(s.root)
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	switch action {
	case "program_show", "program_set", "program_add", "program_remove", "program_exclude", "program_unexclude", "program_import", "program_sync":
		return s.handleProgramAction(ctx, store, action, in)
	case "scripts", "script_save", "script_remove":
		return s.handleScriptAction(store, action, in)
	case "triage_list":
		records, err := store.ListTriage()
		if err != nil {
			return failure(err)
		}
		filter := strings.ToLower(strings.TrimSpace(in.Status))
		if filter != "" {
			if _, statusErr := secops.ParseTriageStatus(filter); statusErr != nil {
				return failure(statusErr)
			}
		}
		filtered := make([]secops.TriageRecord, 0, len(records))
		for _, record := range records {
			if filter != "" && string(record.Status) != filter {
				continue
			}
			filtered = append(filtered, record)
		}
		if len(filtered) > limit {
			filtered = filtered[:limit]
		}
		return success(filtered)
	case "triage_set":
		if in.Triage == nil {
			return failure(fmt.Errorf("triage is required for triage_set"))
		}
		update := secops.TriageUpdate{RunID: in.RunID, FindingID: in.FindingID, Key: in.FindingKey}
		t := in.Triage
		update.Status, update.Severity, update.CVSS, update.ClearCVSS, update.CWE = t.Status, t.Severity, t.CVSS, t.ClearCVSS, t.CWE
		update.Impact, update.Steps, update.Notes, update.ProofOfConcept, update.DuplicateOf = t.Impact, t.Steps, t.Notes, t.POC, t.DuplicateOf
		if update.FindingID == "" && update.Key == "" {
			return failure(fmt.Errorf("finding_id or finding_key is required for triage_set"))
		}
		record, err := s.service().UpdateTriage(ctx, update)
		if err != nil {
			return failure(err)
		}
		return success(record)
	case "validate":
		if strings.TrimSpace(in.FindingID) == "" && strings.TrimSpace(in.FindingKey) == "" {
			return failure(fmt.Errorf("finding_id or finding_key is required for validate"))
		}
		req := secops.ValidateRequest{RunID: in.RunID, FindingID: in.FindingID, Key: in.FindingKey}
		if in.Validation != nil {
			v := in.Validation
			req.Kind, req.Method, req.URL, req.Headers, req.Cookies, req.Body = v.Kind, v.Method, v.URL, v.Headers, v.Cookies, v.Body
			req.BodyContains, req.BodyNotContains, req.Regex, req.ExpectStatus = v.BodyContains, v.BodyNotContains, v.Regex, v.ExpectStatus
			req.OOB, req.WaitMS, req.Note = v.OOB, v.WaitMS, v.Note
		}
		if req.Headers == nil {
			req.Headers = in.Headers
		}
		if req.Note == "" {
			req.Note = in.Note
		}
		outcome, err := s.service().ValidateFinding(ctx, req)
		if err != nil {
			return failure(err)
		}
		return success(outcome)
	case "retest":
		result, err := s.service().Retest(ctx, secops.RetestRequest{RunID: in.RunID, Headers: in.Headers, Cookies: in.Cookies, Note: in.Note})
		if err != nil {
			return failure(err)
		}
		return success(result)
	case "traffic_list":
		logs, err := store.ListTrafficLogs(limit)
		if err != nil {
			return failure(err)
		}
		return success(logs)
	case "traffic_show":
		log, err := store.LoadTrafficLog(strings.TrimSpace(in.TrafficID))
		if err != nil {
			return failure(err)
		}
		return success(log)
	}
	return failure(fmt.Errorf("unhandled action %q", action))
}

func (s *Server) handleProgramAction(_ context.Context, store *secops.Store, action string, in BountyInput) (*mcp.CallToolResult, any, error) {
	program, err := store.LoadProgram()
	if err != nil {
		return failure(err)
	}
	changed := false
	switch action {
	case "program_show":
		// Read-only view is returned below.
	case "program_set":
		if in.Program == nil {
			return failure(fmt.Errorf("program is required for program_set"))
		}
		p := in.Program
		if p.Name != "" {
			program.Name = p.Name
		}
		if p.Platform != "" {
			program.Platform = p.Platform
		}
		if p.Handle != "" {
			program.Handle = p.Handle
		}
		if p.URL != "" {
			program.URL = p.URL
		}
		if p.Policy != "" {
			program.Policy = p.Policy
		}
		if p.Notes != "" {
			program.Notes = p.Notes
		}
		if p.RateLimit != nil {
			program.RateLimit = *p.RateLimit
		}
		changed = true
	case "program_add":
		if in.Program == nil {
			return failure(fmt.Errorf("program is required for program_add"))
		}
		assets := append([]ProgramAssetInput{}, in.Program.Assets...)
		if in.Program.Asset != nil {
			assets = append(assets, *in.Program.Asset)
		}
		for _, target := range in.Targets {
			assets = append(assets, ProgramAssetInput{Target: target})
		}
		if len(assets) == 0 {
			return failure(fmt.Errorf("program.asset, program.assets or targets is required for program_add"))
		}
		for _, asset := range assets {
			if addErr := program.AddAsset(secops.ProgramAsset{Target: asset.Target, Type: asset.Type, Note: asset.Note}); addErr != nil {
				return failure(addErr)
			}
		}
		changed = true
	case "program_remove":
		if len(in.Targets) == 0 {
			return failure(fmt.Errorf("targets is required for program_remove"))
		}
		for _, target := range in.Targets {
			if _, removeErr := program.RemoveAsset(target); removeErr != nil {
				return failure(removeErr)
			}
		}
		changed = true
	case "program_exclude":
		targets := append([]string{}, in.Targets...)
		if in.Program != nil {
			targets = append(targets, in.Program.OutOfScope...)
		}
		if len(targets) == 0 {
			return failure(fmt.Errorf("targets or program.out_of_scope is required for program_exclude"))
		}
		program.OutOfScope = append(program.OutOfScope, targets...)
		changed = true
	case "program_unexclude":
		if len(in.Targets) == 0 {
			return failure(fmt.Errorf("targets is required for program_unexclude"))
		}
		remove := map[string]bool{}
		for _, target := range in.Targets {
			canonical, parseErr := secops.ParseScopeTarget(target)
			if parseErr != nil {
				return failure(parseErr)
			}
			remove[strings.ToLower(canonical)] = true
		}
		kept := make([]string, 0, len(program.OutOfScope))
		for _, existing := range program.OutOfScope {
			if !remove[strings.ToLower(existing)] {
				kept = append(kept, existing)
			}
		}
		program.OutOfScope = kept
		changed = true
	case "program_import":
		var content []byte
		filename := "program.yaml"
		if in.Program != nil && strings.TrimSpace(in.Program.ImportContent) != "" {
			content = []byte(in.Program.ImportContent)
		} else if in.Program != nil && strings.TrimSpace(in.Program.ImportFile) != "" {
			rel := strings.TrimSpace(in.Program.ImportFile)
			if filepath.IsAbs(rel) {
				return failure(fmt.Errorf("program.import_file must be relative to the workspace"))
			}
			abs := filepath.Join(s.root, filepath.FromSlash(rel))
			clean, relErr := filepath.Rel(s.root, abs)
			if relErr != nil || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
				return failure(fmt.Errorf("program.import_file must stay inside the workspace"))
			}
			info, statErr := os.Stat(abs)
			if statErr != nil || info.IsDir() {
				return failure(fmt.Errorf("program import file not found: %s", rel))
			}
			if info.Size() > 1<<20 {
				return failure(fmt.Errorf("program import file exceeds 1 MiB"))
			}
			data, readErr := os.ReadFile(abs)
			if readErr != nil {
				return failure(readErr)
			}
			content, filename = data, filepath.Base(rel)
		}
		if len(content) == 0 {
			return failure(fmt.Errorf("program.import_content or program.import_file is required for program_import"))
		}
		imported, err := secops.ParseProgramImport(content, filename)
		if err != nil {
			return failure(err)
		}
		program = imported.Program
		if in.Program != nil {
			if in.Program.Name != "" {
				program.Name = in.Program.Name
			}
			if in.Program.Platform != "" {
				program.Platform = in.Program.Platform
			}
			if in.Program.Handle != "" {
				program.Handle = in.Program.Handle
			}
			if in.Program.URL != "" {
				program.URL = in.Program.URL
			}
			if in.Program.Policy != "" {
				program.Policy = in.Program.Policy
			}
			if in.Program.Notes != "" {
				program.Notes = in.Program.Notes
			}
			if in.Program.RateLimit != nil {
				program.RateLimit = *in.Program.RateLimit
			}
		}
		changed = true
	case "program_sync":
		if len(program.InScope) == 0 {
			return failure(fmt.Errorf("program has no in-scope assets; add assets before syncing"))
		}
		scope, err := store.LoadScope()
		if err != nil {
			return failure(err)
		}
		scope = secops.ApplyProgramToScope(scope, program)
		if err := store.SaveScope(scope); err != nil {
			return failure(err)
		}
		changed = true
		return success(map[string]any{"program": program, "scope": scope, "changed": true})
	}
	if changed {
		if err := store.SaveProgram(program); err != nil {
			return failure(err)
		}
	}
	if in.Program != nil && in.Program.Sync && (action == "program_set" || action == "program_import") {
		scope, err := store.LoadScope()
		if err != nil {
			return failure(err)
		}
		scope = secops.ApplyProgramToScope(scope, program)
		if err := store.SaveScope(scope); err != nil {
			return failure(err)
		}
	}
	scope, scopeErr := store.LoadScope()
	if scopeErr != nil {
		return failure(scopeErr)
	}
	return success(map[string]any{"program": program, "scope": scope, "program_file": store.ProgramPath(), "changed": changed})
}

func (s *Server) handleScriptAction(store *secops.Store, action string, in BountyInput) (*mcp.CallToolResult, any, error) {
	switch action {
	case "scripts":
		scripts, err := store.ListScripts()
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"directory": store.ScriptsDir(), "scripts": scripts})
	case "script_save":
		if in.Script == nil {
			return failure(fmt.Errorf("script is required for script_save"))
		}
		info, err := store.SaveScript(in.Script.Name, []byte(in.Script.Content))
		if err != nil {
			return failure(err)
		}
		return success(info)
	case "script_remove":
		if in.Script == nil || strings.TrimSpace(in.Script.Name) == "" {
			return failure(fmt.Errorf("script.name is required for script_remove"))
		}
		if err := store.DeleteScript(in.Script.Name); err != nil {
			return failure(err)
		}
		scripts, _ := store.ListScripts()
		return success(map[string]any{"removed": in.Script.Name, "scripts": scripts})
	}
	return failure(fmt.Errorf("unhandled script action %q", action))
}
