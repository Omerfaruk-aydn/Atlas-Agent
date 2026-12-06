package agent

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSwarmSchemaAttached(t *testing.T) {
	t.Parallel()
	c := &coordinator{}

	author := &AgentParams{Prompt: "do it"}
	c.applySwarmResultSchema("s", author)
	require.Contains(t, author.ResultSchema["properties"], "commit_message")

	single := &AgentParams{Mode: "single"}
	c.applySwarmResultSchema("s", single)
	require.Contains(t, single.ResultSchema["properties"], "status")

	verifier := &AgentParams{QualityOnly: true}
	c.applySwarmResultSchema("s", verifier)
	require.Contains(t, verifier.ResultSchema["properties"], "verdict")

	c.applySwarmResultSchema("s", nil)
}

func TestSwarmSchemaUntouched(t *testing.T) {
	t.Parallel()
	c := &coordinator{}

	own := map[string]any{"type": "string"}
	p := &AgentParams{ResultSchema: own}
	c.applySwarmResultSchema("s", p)
	require.Equal(t, own, p.ResultSchema)

	for _, mode := range []string{"batch", "architect_edit"} {
		p := &AgentParams{Mode: mode}
		c.applySwarmResultSchema("s", p)
		require.Nil(t, p.ResultSchema, mode)
		q := &AgentParams{Mode: mode, QualityOnly: true}
		c.applySwarmResultSchema("s", q)
		require.Nil(t, q.ResultSchema, mode)
	}
}

func TestSwarmSchemaCompilesAndReplies(t *testing.T) {
	t.Parallel()
	for name, doc := range map[string]map[string]any{
		"author":   swarmAuthorSchema(),
		"verifier": swarmVerifierSchema(),
	} {
		data, err := json.Marshal(doc)
		require.NoError(t, err, name)
		require.Less(t, len(data), maxResultSchemaBytes, name)
		compiled, err := compileResultSchema(doc)
		require.NoError(t, err, name)
		require.NotNil(t, compiled, name)
	}

	author, err := compileResultSchema(swarmAuthorSchema())
	require.NoError(t, err)
	clean, problems := author.check("```json\n" + `{"status":"done","summary":"Added limiter.","files_changed":["a.go"],` +
		`"commands_run":[{"command":"go test ./...","exit_code":0,"passed":true}],` +
		`"board_posts":[3],"commit_message":"feat(api): add rate limiter"}` + "\n```")
	require.Empty(t, problems)
	require.Contains(t, clean, "feat(api)")

	for name, bad := range map[string]string{
		"bad status":        `{"status":"ok","summary":"x","files_changed":[],"commands_run":[],"commit_message":"x"}`,
		"missing commit":    `{"status":"done","summary":"x","files_changed":[],"commands_run":[]}`,
		"bad exit code":     `{"status":"done","summary":"x","files_changed":[],"commands_run":[{"command":"go test","exit_code":"0","passed":true}],"commit_message":"x"}`,
		"prose only":        `All done, nothing to report.`,
		"blocked no reason": `{"status":"blocked","summary":"x","files_changed":[],"commands_run":[],"commit_message":"x"}`,
		"multiline commit":  `{"status":"done","summary":"x","files_changed":[],"commands_run":[],"commit_message":"a\nb"}`,
		"empty summary":     `{"status":"done","summary":"","files_changed":[],"commands_run":[],"commit_message":"x"}`,
		"seq zero":          `{"status":"done","summary":"x","files_changed":[],"commands_run":[],"board_posts":[0],"commit_message":"x"}`,
		"files not array":   `{"status":"done","summary":"x","files_changed":"a.go","commands_run":[],"commit_message":"x"}`,
	} {
		_, problems := author.check(bad)
		require.NotEmpty(t, problems, name)
	}

	_, problems = author.check(`{"status":"blocked","summary":"x","files_changed":[],"commands_run":[],` +
		`"commit_message":"chore: nothing","blocked_reason":"Needs the API key."}`)
	require.Empty(t, problems)

	verifier, err := compileResultSchema(swarmVerifierSchema())
	require.NoError(t, err)
	_, problems = verifier.check(`{"verdict":"changes_required","checks_run":[{"command":"go vet ./...","exit_code":1,"passed":false}],` +
		`"findings":[{"severity":"major","file":"a.go","line":12,"issue":"Nil deref.","owner":"worker-1"}],"summary":"One bug."}`)
	require.Empty(t, problems)

	for name, bad := range map[string]string{
		"bad verdict":  `{"verdict":"maybe","checks_run":[],"findings":[],"summary":"x"}`,
		"bad severity": `{"verdict":"pass","checks_run":[],"findings":[{"severity":"huge","issue":"x"}],"summary":"x"}`,
		"missing":      `{"verdict":"pass","summary":"x"}`,
	} {
		_, problems := verifier.check(bad)
		require.NotEmpty(t, problems, name)
	}
}

func TestSwarmSchemaNotShared(t *testing.T) {
	t.Parallel()
	a, b := swarmAuthorSchema(), swarmAuthorSchema()
	a["properties"].(map[string]any)["extra"] = true
	require.NotContains(t, b["properties"], "extra")

	c := &coordinator{}
	empty := &AgentParams{ResultSchema: map[string]any{}}
	c.applySwarmResultSchema("s", empty)
	require.Contains(t, empty.ResultSchema["properties"], "status")
}
