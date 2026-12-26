package tools

import (
	"context"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/stretchr/testify/require"
)

func TestActiveSecurityRunsRequireAllowActiveAndUserPermission(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	perms := &recordingPermissionService{Broker: pubsub.NewBroker[permission.PermissionRequest]()}
	runTool := NewSecurityRunTool(perms, root)

	scope := secops.DefaultScope()
	_, err := scope.Add("example.com")
	require.NoError(t, err)
	require.False(t, scope.AllowActive)
	require.NoError(t, secops.NewStore(root).SaveScope(scope))

	active := `{"adapter":"web","target":"https://example.com","active":true}`
	resp, err := runTool.Run(context.Background(), fantasy.ToolCall{ID: "a1", Name: SecurityRunToolName, Input: active})
	require.NoError(t, err)
	require.True(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "allow_active")
	require.Zero(t, perms.requestCount, "a rejected request must not ask for permission")

	preset := `{"preset":"web","target":"https://example.com","active":true}`
	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "a2", Name: SecurityRunToolName, Input: preset})
	require.NoError(t, err)
	require.True(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "allow_active")
	require.Zero(t, perms.requestCount)

	// allow_active alone is not approval: the user is still asked and a
	// denied prompt blocks the run before any target is contacted.
	scope.AllowActive = true
	require.NoError(t, secops.NewStore(root).SaveScope(scope))
	perms.allow = false
	resp, err = runTool.Run(context.Background(), fantasy.ToolCall{ID: "a3", Name: SecurityRunToolName, Input: active})
	require.NoError(t, err)
	require.True(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "denied")
	require.Equal(t, 1, perms.requestCount)
}

func TestSecurityPlaybookSaveRejectsDestructivePayloads(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tool := NewSecurityPlaybookTool(&mockPermissionService{}, root)
	input := `{"action":"save","playbook":{
		"id":"pb-dangerous","title":"Dangerous cleanup","description":"Cleanup checks.",
		"category":"Injection","phase":"testing",
		"checks":["Check whether cleanup is safe."],
		"validation":["Confirm cleanup does nothing harmful."],
		"probes":["cleanup with rm -rf /tmp/target"]
	}}`
	resp := runSecurityPlaybookTool(t, tool, input)
	require.True(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "destructive")
	exists, err := secops.NewStore(root).PlaybookExists("pb-dangerous")
	require.NoError(t, err)
	require.False(t, exists)
}
