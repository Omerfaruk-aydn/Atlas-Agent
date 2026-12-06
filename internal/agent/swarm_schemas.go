package agent

// Default structured results for swarm workers. Free-text worker reports
// make the coordinator's aggregation inconsistent, so every swarm worker
// answers in one of three fixed shapes: an author report, a verifier verdict
// or a red-team attack report.

// applySwarmResultSchema attaches a default result_schema to swarm workers.
// It leaves calls alone that already carry a schema or that run in a mode
// where result_schema is not supported.
func (c *coordinator) applySwarmResultSchema(sessionID string, params *AgentParams) {
	if params == nil || len(params.ResultSchema) > 0 {
		return
	}
	if params.Mode != "" && params.Mode != "single" {
		return
	}
	if params.QualityOnly {
		params.ResultSchema = swarmVerifierSchema()
		return
	}
	if params.RedTeam {
		params.ResultSchema = swarmRedTeamSchema()
		return
	}
	params.ResultSchema = swarmAuthorSchema()
}

// swarmCommandSchema describes one command a worker ran.
func swarmCommandSchema(commandDesc string) map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command":   map[string]any{"type": "string", "description": commandDesc},
			"exit_code": map[string]any{"type": "integer"},
			"passed":    map[string]any{"type": "boolean"},
		},
		"required": []any{"command", "exit_code", "passed"},
	}
}

func swarmStringList(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"items":       map[string]any{"type": "string"},
		"description": desc,
	}
}

// swarmAuthorSchema is the result shape for workers that edit files.
func swarmAuthorSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"status": map[string]any{
				"type":        "string",
				"enum":        []any{"done", "blocked", "failed"},
				"description": "done only if the slice is finished and verified.",
			},
			"summary": map[string]any{
				"type":        "string",
				"minLength":   1,
				"description": "What you did and the outcome, at most 600 characters.",
			},
			"files_changed": swarmStringList("Every file you created, edited or deleted, as repo-relative paths."),
			"commands_run":  map[string]any{"type": "array", "items": swarmCommandSchema("Build, test or lint command you ran."), "description": "Verification commands with their real exit codes."},
			"tests_added":   swarmStringList("Test names or files you added."),
			"risks":         swarmStringList("Open risks, follow-ups or things you did not verify."),
			"board_posts": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "integer", "minimum": 1},
				"description": "Team board #seq numbers of the messages you posted.",
			},
			"commit_message": map[string]any{
				"type":        "string",
				"minLength":   1,
				"pattern":     "^[^\r\n]+$",
				"description": "One-line semantic commit for this slice, e.g. feat(api): add rate limiter.",
			},
			"blocked_reason": map[string]any{
				"type":        "string",
				"description": "Why you could not finish; only when status is not done.",
			},
		},
		"required": []any{"status", "summary", "files_changed", "commands_run", "commit_message"},
		// A worker that did not finish must say why.
		"if": map[string]any{
			"properties": map[string]any{"status": map[string]any{"enum": []any{"blocked", "failed"}}},
			"required":   []any{"status"},
		},
		"then": map[string]any{
			"properties": map[string]any{"blocked_reason": map[string]any{"type": "string", "minLength": 1}},
			"required":   []any{"blocked_reason"},
		},
	}
}

// swarmVerifierSchema is the result shape for read-only verifier workers.
func swarmVerifierSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"verdict": map[string]any{
				"type":        "string",
				"enum":        []any{"pass", "changes_required", "blocked"},
				"description": "pass only if every check passed and there are no blocker or major findings.",
			},
			"checks_run": map[string]any{"type": "array", "items": swarmCommandSchema("Check you ran."), "description": "Checks with their real exit codes."},
			"findings": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"severity": map[string]any{"type": "string", "enum": []any{"blocker", "major", "minor"}},
						"file":     map[string]any{"type": "string"},
						"line":     map[string]any{"type": "integer", "minimum": 0},
						"issue":    map[string]any{"type": "string", "minLength": 1},
						"owner":    map[string]any{"type": "string", "description": "Worker name who should fix it."},
					},
					"required": []any{"severity", "issue"},
				},
				"description": "Problems found; empty when none.",
			},
			"summary": map[string]any{
				"type":        "string",
				"minLength":   1,
				"description": "Overall assessment, at most 400 characters.",
			},
		},
		"required": []any{"verdict", "checks_run", "findings", "summary"},
	}
}

// swarmRedTeamSchema is the result shape for adversarial red-team workers.
func swarmRedTeamSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"verdict": map[string]any{
				"type":        "string",
				"enum":        []any{"clean", "findings"},
				"description": "clean only if no defects or failing red-team tests were found; findings otherwise.",
			},
			"findings": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":           map[string]any{"type": "string", "minLength": 1, "description": "Short unique finding identifier, e.g. RT-1."},
						"technique":    map[string]any{"type": "string", "enum": []any{"mutation", "fuzz", "adversarial"}},
						"severity":     map[string]any{"type": "string", "enum": []any{"critical", "high", "medium", "low"}},
						"file":         map[string]any{"type": "string", "minLength": 1, "description": "Repo-relative path of the attacked product file."},
						"test":         map[string]any{"type": "string", "minLength": 1, "description": "Failing test reference as path::name, e.g. pkg/foo_test.go::TestFooEdge."},
						"reproduction": map[string]any{"type": "string", "minLength": 1, "description": "Exact command or input that reproduces the failure."},
						"expected":     map[string]any{"type": "string", "minLength": 1},
						"actual":       map[string]any{"type": "string", "minLength": 1},
					},
					"required": []any{"id", "technique", "severity", "file", "test", "reproduction", "expected", "actual"},
				},
				"description": "Real defects backed by failing tests in the working tree; empty when clean.",
			},
			"survived_mutants": map[string]any{
				"type":        "integer",
				"minimum":     0,
				"description": "Number of realistic mutants that survived the test suite.",
			},
			"summary": map[string]any{
				"type":        "string",
				"description": "Brief summary of attacks run and outcome.",
			},
		},
		"required": []any{"verdict", "findings", "survived_mutants"},
	}
}
