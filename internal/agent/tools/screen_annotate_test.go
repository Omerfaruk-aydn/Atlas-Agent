package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/annotate"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/stretchr/testify/require"
)

type fakeAnnotator struct {
	state  annotate.State
	show   []annotate.Request
	hidden int
	err    error
}

func (f *fakeAnnotator) Show(req annotate.Request) (annotate.State, error) {
	if f.err != nil {
		return f.state, f.err
	}
	f.show = append(f.show, req)
	f.state.Visible = len(req.Annotations) > 0
	f.state.Count = len(req.Annotations)
	f.state.AutoHideMS = req.AutoHideMS
	return f.state, nil
}

func (f *fakeAnnotator) Hide() error {
	f.hidden++
	f.state.Visible = false
	f.state.Count = 0
	return nil
}

func (f *fakeAnnotator) State() annotate.State { return f.state }

type fakeAnnotatePerms struct {
	permission.Service
	grant  bool
	called bool
	req    permission.CreatePermissionRequest
}

func (f *fakeAnnotatePerms) Request(_ context.Context, req permission.CreatePermissionRequest) (bool, error) {
	f.called = true
	f.req = req
	return f.grant, nil
}

func (f *fakeAnnotatePerms) Mode() permission.PermissionMode { return permission.ModeManual }

func TestScreenAnnotateShowValidatesAndRequiresPermission(t *testing.T) {
	t.Parallel()

	ann := &fakeAnnotator{}
	perms := &fakeAnnotatePerms{grant: true}
	tool := NewScreenAnnotateTool(perms, ann)

	// Malformed input is rejected before any permission prompt or draw.
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "c1", Input: `{"action":"show","annotations":[{"type":"arrow","x":10,"y":10}]}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.False(t, perms.called)
	require.Empty(t, ann.show)

	input := `{"action":"show","auto_hide_ms":3000,"annotations":[{"type":"circle","x":100,"y":120,"radius":30,"color":"yellow"},{"type":"text","x":40,"y":40,"text":"step 1"}]}`
	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "c2", Input: input})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.True(t, perms.called)
	require.Equal(t, ScreenAnnotateToolName, perms.req.ToolName)
	require.Equal(t, "show", perms.req.Action)
	require.Len(t, ann.show, 1)
	require.Equal(t, 3000, ann.show[0].AutoHideMS)

	var out struct {
		OK    bool           `json:"ok"`
		State annotate.State `json:"state"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &out))
	require.True(t, out.OK)
	require.True(t, out.State.Visible)
	require.Equal(t, 2, out.State.Count)
}

func TestScreenAnnotateDeniedDoesNotDraw(t *testing.T) {
	t.Parallel()

	ann := &fakeAnnotator{}
	perms := &fakeAnnotatePerms{grant: false}
	tool := NewScreenAnnotateTool(perms, ann)

	resp, err := tool.Run(t.Context(), fantasy.ToolCall{
		ID:    "deny-1",
		Input: `{"action":"show","annotations":[{"type":"rect","x":0,"y":0,"width":10,"height":10}]}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.True(t, perms.called)
	require.Empty(t, ann.show)
}

func TestScreenAnnotateHideStateAndEmptyShow(t *testing.T) {
	t.Parallel()

	ann := &fakeAnnotator{state: annotate.State{Bounds: annotate.Rect{X: -1920, Y: 0, Width: 3840, Height: 1080}}}
	perms := &fakeAnnotatePerms{grant: true}
	tool := NewScreenAnnotateTool(perms, ann)

	resp, err := tool.Run(t.Context(), fantasy.ToolCall{Input: `{"action":"state"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.False(t, perms.called)

	// Empty annotations hide without asking permission.
	resp, err = tool.Run(t.Context(), fantasy.ToolCall{Input: `{"action":"show","annotations":[]}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.False(t, perms.called)
	require.Equal(t, 1, ann.hidden)

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{Input: `{"action":"hide"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Equal(t, 2, ann.hidden)

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{Input: `{"action":"draw"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)

	// Unknown fields are rejected instead of ignored.
	resp, err = tool.Run(t.Context(), fantasy.ToolCall{Input: `{"action":"hide","bogus":1}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
}

func TestScreenAnnotateOverlayError(t *testing.T) {
	t.Parallel()

	ann := &fakeAnnotator{err: errors.New("boom")}
	tool := NewScreenAnnotateTool(nil, ann)
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{
		Input: `{"action":"show","annotations":[{"type":"line","x":0,"y":0,"end_x":10,"end_y":10}]}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "boom")
}
