package tools

import (
	"context"
	"encoding/json"
	"testing"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
	"github.com/stretchr/testify/require"
)

func toolTestSpec() speccore.Spec {
	return speccore.Spec{
		ID:     "health-endpoint",
		Title:  "Health endpoint",
		Goal:   "GET /healthz returns 200 with a JSON status body.",
		Owners: []string{"backend"},
		Requirements: []speccore.Requirement{
			{
				ID:         "R1",
				Title:      "Healthz route",
				Text:       "GET /healthz responds 200 with a JSON body.",
				Priority:   speccore.PriorityMust,
				Acceptance: []string{"GET /healthz returns HTTP 200 with {\"status\":\"ok\"}"},
				Verify:     []string{"go test ./internal/health/..."},
				Paths:      []string{"internal/health/health.go"},
			},
		},
		Verify: []string{"go test ./internal/health/..."},
	}
}

func specDecode(t *testing.T, resp fantasy.ToolResponse) map[string]any {
	t.Helper()
	require.False(t, resp.IsError, resp.Content)
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &payload), resp.Content)
	return payload
}

func TestSpecToolLifecycleAndVerification(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	perms := &planPermissionStub{mockPermissionService: &mockPermissionService{}, approveGrant: true}
	reviewCalls := 0
	tool := NewSpecTool(SpecToolOptions{
		WorkingDir:  root,
		Permissions: perms,
		Review: func(_ context.Context, req SpecReviewRequest) (SpecReviewResult, error) {
			reviewCalls++
			require.Equal(t, "health-endpoint", req.Spec.ID)
			require.NotEmpty(t, req.Digest)
			return SpecReviewResult{Verdict: speccore.VerdictPass, Reviewer: "review"}, nil
		},
	})
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session-spec")

	created := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"create","spec":`+toolTestSpecJSON(t)+`}`))
	require.Equal(t, "create", created["action"])
	require.Equal(t, "health-endpoint", created["spec_id"])
	require.Equal(t, "draft", created["status"])

	show := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"show","spec_id":"health-endpoint"}`))
	require.Contains(t, show["markdown"], "Health endpoint")
	drift := show["drift"].(map[string]any)
	require.Equal(t, true, drift["unverified"])

	review := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"review","spec_id":"health-endpoint","context":"add health endpoint"}`))
	require.Equal(t, 1, reviewCalls)
	require.Equal(t, "in_review", review["status"])

	approved := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"approve","spec_id":"health-endpoint"}`))
	require.Equal(t, "approved", approved["status"])
	require.Equal(t, "user", approved["approved_by"])

	seeded := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"seed_plan","spec_id":"health-endpoint"}`))
	require.Equal(t, "health-endpoint", seeded["spec_id"])
	require.NotEmpty(t, seeded["plan"])

	implemented := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"implement","spec_id":"health-endpoint"}`))
	require.Equal(t, "implementing", implemented["status"])

	missing := mustRunTool(t, tool, ctx, `{"action":"verify","spec_id":"health-endpoint","evidence":[]}`)
	require.True(t, missing.IsError)
	require.Contains(t, missing.Content, "evidence is required")

	verified := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"verify","spec_id":"health-endpoint","evidence":[{"kind":"test","command":"go test ./internal/health/...","result":"pass","detail":"ok"}]}`))
	require.Equal(t, "verified", verified["status"])

	list := specDecode(t, mustRunTool(t, tool, ctx, `{"action":"list"}`))
	require.Equal(t, float64(1), list["count"])
}

func TestSpecToolReadOnlyBlocksMutations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tool := NewSpecTool(SpecToolOptions{WorkingDir: root, ReadOnly: true})
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "worker")
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "c", Name: SpecToolName, Input: `{"action":"create","spec":{"title":"x","goal":"y"}}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "sub-agents cannot modify project specifications")
	read := mustRunTool(t, tool, ctx, `{"action":"list"}`)
	require.False(t, read.IsError, read.Content)
}

func TestSpecToolApproveRequiresPermissionAndHandlesDenial(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec := toolTestSpec()
	_, err := speccore.Create(root, spec, false)
	require.NoError(t, err)
	perms := &planPermissionStub{mockPermissionService: &mockPermissionService{}, approveGrant: false}
	tool := NewSpecTool(SpecToolOptions{
		WorkingDir:  root,
		Permissions: perms,
		Review: func(context.Context, SpecReviewRequest) (SpecReviewResult, error) {
			return SpecReviewResult{Verdict: speccore.VerdictPass, Reviewer: "review"}, nil
		},
	})
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session")
	mustRunTool(t, tool, ctx, `{"action":"review","spec_id":"health-endpoint"}`)
	resp := mustRunTool(t, tool, ctx, `{"action":"approve","spec_id":"health-endpoint"}`)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "did not approve")
	require.Equal(t, 1, perms.approveCalls)
	loaded, err := speccore.Load(root, "health-endpoint")
	require.NoError(t, err)
	require.Equal(t, speccore.StatusInReview, loaded.Status)
	// User-visible permission request is for the spec tool and approve action.
	require.Equal(t, "spec", SpecToolName)
	require.Equal(t, permission.CategoryReadOnly, permission.CategoryForTool(SpecToolName))
}

func mustRunTool(t *testing.T, tool fantasy.AgentTool, ctx context.Context, input string) fantasy.ToolResponse {
	t.Helper()
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "call", Name: SpecToolName, Input: input})
	require.NoError(t, err)
	return resp
}

func toolTestSpecJSON(t *testing.T) string {
	t.Helper()
	data, err := json.Marshal(toolTestSpec())
	require.NoError(t, err)
	return string(data)
}
