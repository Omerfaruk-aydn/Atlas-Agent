package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

// SecurityProgramAssetParams describes one in-scope bug bounty asset.
type SecurityProgramAssetParams struct {
	Target string `json:"target,omitempty" description:"Host, domain, wildcard (*.example.com), CIDR or URL."`
	Type   string `json:"type,omitempty" description:"web (default), api, mobile, source, network, cloud or other."`
	Note   string `json:"note,omitempty" description:"Optional note about the asset."`
}

// SecurityProgramParams manages the workspace bug bounty / engagement
// profile for the program_* actions.
type SecurityProgramParams struct {
	Name          string                       `json:"name,omitempty" description:"Program name."`
	Platform      string                       `json:"platform,omitempty" description:"Platform (hackerone, bugcrowd, intigriti, yeswehack, private, other)."`
	Handle        string                       `json:"handle,omitempty" description:"Program handle or reference."`
	URL           string                       `json:"url,omitempty" description:"Program page URL."`
	Policy        string                       `json:"policy,omitempty" description:"Policy or rules reference (URL or short text)."`
	Notes         string                       `json:"notes,omitempty" description:"Engagement notes and testing rules."`
	RateLimit     *int                         `json:"rate_limit,omitempty" description:"Program requests-per-second cap (0-1000)."`
	Asset         *SecurityProgramAssetParams  `json:"asset,omitempty" description:"Asset for program_add."`
	Assets        []SecurityProgramAssetParams `json:"assets,omitempty" description:"Multiple assets for program_add."`
	OutOfScope    []string                     `json:"out_of_scope,omitempty" description:"Out-of-scope targets for program_exclude."`
	Sync          bool                         `json:"sync,omitempty" description:"Also sync the program scope into the workspace scope after import/set."`
	ImportContent string                       `json:"import_content,omitempty" description:"JSON/YAML program document or target list for program_import."`
	ImportFile    string                       `json:"import_file,omitempty" description:"Workspace-relative file with the program document for program_import."`
}

// SecurityScriptParams manages workspace security scripts for the script_*
// actions.
type SecurityScriptParams struct {
	Name    string `json:"name,omitempty" description:"Script file name with .py, .js, .mjs, .cjs, .ps1 or .sh extension (lowercase)."`
	Content string `json:"content,omitempty" description:"Script source for script_save (max 128 KiB)."`
}

func readProgramImportFile(root, rel string) ([]byte, string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return nil, "", fmt.Errorf("program.import_file is empty")
	}
	if filepath.IsAbs(rel) {
		return nil, "", fmt.Errorf("program.import_file must be relative to the workspace")
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	cleanRel, err := filepath.Rel(root, abs)
	if err != nil || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return nil, "", fmt.Errorf("program.import_file must stay inside the workspace")
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return nil, "", fmt.Errorf("program import file not found: %s", rel)
	}
	if info.Size() > 1<<20 {
		return nil, "", fmt.Errorf("program import file exceeds 1 MiB")
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, "", err
	}
	return data, filepath.Base(rel), nil
}

func scopesMatch(scope secops.Scope, program secops.Program) bool {
	expected := secops.ApplyProgramToScope(scope, program)
	if len(scope.Targets) != len(expected.Targets) || len(scope.Exclude) != len(expected.Exclude) {
		return false
	}
	for i := range scope.Targets {
		if !strings.EqualFold(scope.Targets[i], expected.Targets[i]) {
			return false
		}
	}
	for i := range scope.Exclude {
		if !strings.EqualFold(scope.Exclude[i], expected.Exclude[i]) {
			return false
		}
	}
	return true
}

func runSecurityProgramOrScriptAction(ctx context.Context, perms permission.Service, root string, store *secops.Store, action string, p SecurityScopeParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	readOnly := action == "program_show" || action == "scripts"
	if !readOnly {
		ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   GetSessionFromContext(ctx),
			Path:        root,
			ToolCallID:  call.ID,
			ToolName:    SecurityScopeToolName,
			Action:      "write",
			Description: fmt.Sprintf("Update workspace security program or scripts (%s)", action),
			Params:      p,
		})
		if permErr != nil {
			return fantasy.ToolResponse{}, permErr
		}
		if !ok {
			return NewPermissionDeniedResponse(perms), nil
		}
	}
	changed := false
	var payload any
	var err error
	switch action {
	case "program_show":
		program, loadErr := store.LoadProgram()
		if loadErr != nil {
			return fantasy.NewTextErrorResponse(loadErr.Error()), nil
		}
		scope, scopeErr := store.LoadScope()
		if scopeErr != nil {
			return fantasy.NewTextErrorResponse(scopeErr.Error()), nil
		}
		payload = map[string]any{
			"program": program, "program_file": store.ProgramPath(),
			"scope": scope, "scope_in_sync": scopesMatch(scope, program),
		}
	case "program_set":
		program, loadErr := store.LoadProgram()
		if loadErr != nil {
			return fantasy.NewTextErrorResponse(loadErr.Error()), nil
		}
		if p.Program == nil {
			return fantasy.NewTextErrorResponse("program is required for program_set"), nil
		}
		if value := strings.TrimSpace(p.Program.Name); value != "" {
			program.Name = value
		}
		if value := strings.TrimSpace(p.Program.Platform); value != "" {
			program.Platform = value
		}
		if value := strings.TrimSpace(p.Program.Handle); value != "" {
			program.Handle = value
		}
		if value := strings.TrimSpace(p.Program.URL); value != "" {
			program.URL = value
		}
		if value := strings.TrimSpace(p.Program.Policy); value != "" {
			program.Policy = value
		}
		if value := strings.TrimSpace(p.Program.Notes); value != "" {
			program.Notes = value
		}
		if p.Program.RateLimit != nil {
			program.RateLimit = *p.Program.RateLimit
		}
		if p.Program.Sync {
			scope, scopeErr := store.LoadScope()
			if scopeErr != nil {
				return fantasy.NewTextErrorResponse(scopeErr.Error()), nil
			}
			scope = secops.ApplyProgramToScope(scope, program)
			if saveErr := store.SaveScope(scope); saveErr != nil {
				return fantasy.NewTextErrorResponse(saveErr.Error()), nil
			}
		}
		err = store.SaveProgram(program)
		payload = program
		changed = err == nil
	case "program_add":
		if p.Program == nil {
			return fantasy.NewTextErrorResponse("program is required for program_add"), nil
		}
		program, loadErr := store.LoadProgram()
		if loadErr != nil {
			return fantasy.NewTextErrorResponse(loadErr.Error()), nil
		}
		assets := append([]SecurityProgramAssetParams{}, p.Program.Assets...)
		if p.Program.Asset != nil {
			assets = append(assets, *p.Program.Asset)
		}
		if len(assets) == 0 {
			for _, target := range p.Targets {
				assets = append(assets, SecurityProgramAssetParams{Target: target})
			}
		}
		if len(assets) == 0 {
			return fantasy.NewTextErrorResponse("program.asset, program.assets or targets is required for program_add"), nil
		}
		for _, asset := range assets {
			if addErr := program.AddAsset(secops.ProgramAsset{Target: asset.Target, Type: asset.Type, Note: asset.Note}); addErr != nil {
				return fantasy.NewTextErrorResponse(addErr.Error()), nil
			}
		}
		err = store.SaveProgram(program)
		payload = program
		changed = err == nil
	case "program_remove":
		if len(p.Targets) == 0 {
			return fantasy.NewTextErrorResponse("targets is required for program_remove"), nil
		}
		program, loadErr := store.LoadProgram()
		if loadErr != nil {
			return fantasy.NewTextErrorResponse(loadErr.Error()), nil
		}
		removed := []string{}
		for _, target := range p.Targets {
			ok, removeErr := program.RemoveAsset(target)
			if removeErr != nil {
				return fantasy.NewTextErrorResponse(removeErr.Error()), nil
			}
			if ok {
				removed = append(removed, target)
			}
		}
		err = store.SaveProgram(program)
		payload = map[string]any{"removed": removed, "program": program}
		changed = err == nil
	case "program_exclude":
		program, loadErr := store.LoadProgram()
		if loadErr != nil {
			return fantasy.NewTextErrorResponse(loadErr.Error()), nil
		}
		targets := append([]string{}, p.Targets...)
		if p.Program != nil {
			targets = append(targets, p.Program.OutOfScope...)
		}
		if len(targets) == 0 {
			return fantasy.NewTextErrorResponse("targets or program.out_of_scope is required for program_exclude"), nil
		}
		program.OutOfScope = append(program.OutOfScope, targets...)
		err = store.SaveProgram(program)
		payload = program
		changed = err == nil
	case "program_unexclude":
		if len(p.Targets) == 0 {
			return fantasy.NewTextErrorResponse("targets is required for program_unexclude"), nil
		}
		program, loadErr := store.LoadProgram()
		if loadErr != nil {
			return fantasy.NewTextErrorResponse(loadErr.Error()), nil
		}
		removeSet := map[string]bool{}
		for _, target := range p.Targets {
			canonical, parseErr := secops.ParseScopeTarget(target)
			if parseErr != nil {
				return fantasy.NewTextErrorResponse(parseErr.Error()), nil
			}
			removeSet[strings.ToLower(canonical)] = true
		}
		kept := make([]string, 0, len(program.OutOfScope))
		for _, existing := range program.OutOfScope {
			if !removeSet[strings.ToLower(existing)] {
				kept = append(kept, existing)
			}
		}
		program.OutOfScope = kept
		err = store.SaveProgram(program)
		payload = program
		changed = err == nil
	case "program_import":
		var content []byte
		filename := "program.yaml"
		if p.Program != nil {
			if strings.TrimSpace(p.Program.ImportContent) != "" {
				content = []byte(p.Program.ImportContent)
			} else if strings.TrimSpace(p.Program.ImportFile) != "" {
				var readErr error
				content, filename, readErr = readProgramImportFile(root, p.Program.ImportFile)
				if readErr != nil {
					return fantasy.NewTextErrorResponse(readErr.Error()), nil
				}
			}
		}
		if len(content) == 0 {
			return fantasy.NewTextErrorResponse("program.import_content or program.import_file is required for program_import"), nil
		}
		imported, parseErr := secops.ParseProgramImport(content, filename)
		if parseErr != nil {
			return fantasy.NewTextErrorResponse(parseErr.Error()), nil
		}
		program := imported.Program
		if p.Program != nil {
			if value := strings.TrimSpace(p.Program.Name); value != "" {
				program.Name = value
			}
			if value := strings.TrimSpace(p.Program.Platform); value != "" {
				program.Platform = value
			}
			if value := strings.TrimSpace(p.Program.Handle); value != "" {
				program.Handle = value
			}
			if value := strings.TrimSpace(p.Program.URL); value != "" {
				program.URL = value
			}
			if value := strings.TrimSpace(p.Program.Policy); value != "" {
				program.Policy = value
			}
			if value := strings.TrimSpace(p.Program.Notes); value != "" {
				program.Notes = value
			}
			if p.Program.RateLimit != nil {
				program.RateLimit = *p.Program.RateLimit
			}
		}
		if saveErr := store.SaveProgram(program); saveErr != nil {
			return fantasy.NewTextErrorResponse(saveErr.Error()), nil
		}
		changed = true
		result := map[string]any{"format": imported.Format, "program": program}
		if p.Program != nil && p.Program.Sync {
			scope, scopeErr := store.LoadScope()
			if scopeErr != nil {
				return fantasy.NewTextErrorResponse(scopeErr.Error()), nil
			}
			scope = secops.ApplyProgramToScope(scope, program)
			if saveErr := store.SaveScope(scope); saveErr != nil {
				return fantasy.NewTextErrorResponse(saveErr.Error()), nil
			}
			result["scope"] = scope
		}
		payload = result
	case "program_sync":
		program, loadErr := store.LoadProgram()
		if loadErr != nil {
			return fantasy.NewTextErrorResponse(loadErr.Error()), nil
		}
		if len(program.InScope) == 0 {
			return fantasy.NewTextErrorResponse("program has no in-scope assets; add assets before syncing"), nil
		}
		scope, scopeErr := store.LoadScope()
		if scopeErr != nil {
			return fantasy.NewTextErrorResponse(scopeErr.Error()), nil
		}
		scope = secops.ApplyProgramToScope(scope, program)
		err = store.SaveScope(scope)
		payload = map[string]any{"program": program, "scope": scope}
		changed = err == nil
	case "scripts":
		scripts, listErr := store.ListScripts()
		if listErr != nil {
			return fantasy.NewTextErrorResponse(listErr.Error()), nil
		}
		payload = map[string]any{"directory": store.ScriptsDir(), "scripts": scripts}
	case "script_save":
		if p.Script == nil {
			return fantasy.NewTextErrorResponse("script is required for script_save"), nil
		}
		info, saveErr := store.SaveScript(p.Script.Name, []byte(p.Script.Content))
		if saveErr != nil {
			return fantasy.NewTextErrorResponse(saveErr.Error()), nil
		}
		changed = true
		payload = info
	case "script_remove":
		if p.Script == nil || strings.TrimSpace(p.Script.Name) == "" {
			return fantasy.NewTextErrorResponse("script.name is required for script_remove"), nil
		}
		if removeErr := store.DeleteScript(p.Script.Name); removeErr != nil {
			return fantasy.NewTextErrorResponse(removeErr.Error()), nil
		}
		scripts, _ := store.ListScripts()
		changed = true
		payload = map[string]any{"removed": p.Script.Name, "scripts": scripts}
	default:
		return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown program/script action %q", action)), nil
	}
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	data, marshalErr := json.MarshalIndent(payload, "", "  ")
	if marshalErr != nil {
		return fantasy.ToolResponse{}, marshalErr
	}
	meta := SecurityScopeResponseMetadata{Changed: changed, ChangedAction: action}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(string(data)), meta), nil
}
