package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMCPIdleTimeoutConfig(t *testing.T) {
	t.Setenv("ATLAS_MCP_IDLE_TIMEOUT", "")
	require.Equal(t, defaultMCPIdleTimeout, mcpIdleTimeout())

	t.Setenv("ATLAS_MCP_IDLE_TIMEOUT", "0")
	require.Zero(t, mcpIdleTimeout())
	t.Setenv("ATLAS_MCP_IDLE_TIMEOUT", "off")
	require.Zero(t, mcpIdleTimeout())
	t.Setenv("ATLAS_MCP_IDLE_TIMEOUT", "90s")
	require.Equal(t, 90*time.Second, mcpIdleTimeout())
	t.Setenv("ATLAS_MCP_IDLE_TIMEOUT", "not-a-duration")
	require.Equal(t, defaultMCPIdleTimeout, mcpIdleTimeout())
}

func TestCloseIdleMCPClearsRegistryAndCycle(t *testing.T) {
	const name = "test-idle-close"
	t.Cleanup(func() {
		states.Del(name)
		allTools.Del(name)
		allPrompts.Del(name)
		allResources.Del(name)
		sessions.Del(name)
	})

	// Stand in for a connected server.
	allTools.Set(name, []*Tool{{Name: "idle_tool"}})
	allPrompts.Set(name, []*Prompt{{Name: "idle_prompt"}})
	allResources.Set(name, []*Resource{{URI: "idle://resource"}})
	updateState(name, StateConnected, nil, nil, Counts{Tools: 1, Prompts: 1, Resources: 1})

	lazyMu.Lock()
	origArmed, origStarted, origCfg := lazyArmed, lazyStarted, lazyCfg
	lazyArmed, lazyStarted, lazyCfg = true, true, nil
	lazyMu.Unlock()
	t.Cleanup(func() {
		lazyMu.Lock()
		lazyArmed, lazyStarted, lazyCfg = origArmed, origStarted, origCfg
		lazyMu.Unlock()
	})

	closeIdleMCP()

	_, hasState := states.Get(name)
	_, hasTools := allTools.Get(name)
	_, hasPrompts := allPrompts.Get(name)
	_, hasResources := allResources.Get(name)
	require.False(t, hasState)
	require.False(t, hasTools)
	require.False(t, hasPrompts)
	require.False(t, hasResources)

	lazyMu.Lock()
	require.False(t, lazyStarted)
	lazyMu.Unlock()

	initMu.Lock()
	require.False(t, initStarted)
	initMu.Unlock()
}

func TestBeginActivityHoldsIdleClose(t *testing.T) {
	lazyMu.Lock()
	origArmed := lazyArmed
	lazyArmed = true
	lazyMu.Unlock()
	t.Cleanup(func() {
		lazyMu.Lock()
		lazyArmed = origArmed
		lazyMu.Unlock()
		lazyActive.Store(0)
	})

	release := BeginActivity()
	require.EqualValues(t, 1, lazyActive.Load())
	release()
	release() // idempotent
	require.EqualValues(t, 0, lazyActive.Load())
}

func TestArmLazyDoesNotStartServers(t *testing.T) {
	lazyMu.Lock()
	origArmed, origStarted, origCtx := lazyArmed, lazyStarted, lazyCtx
	origPerms, origCfg := lazyPermissions, lazyCfg
	lazyArmed, lazyStarted, lazyCtx, lazyPermissions, lazyCfg = false, false, nil, nil, nil
	lazyMu.Unlock()
	t.Cleanup(func() {
		lazyMu.Lock()
		lazyArmed, lazyStarted, lazyCtx = origArmed, origStarted, origCtx
		lazyPermissions, lazyCfg = origPerms, origCfg
		lazyMu.Unlock()
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ArmLazy(ctx, nil, nil)
	lazyMu.Lock()
	require.True(t, lazyArmed)
	require.False(t, lazyStarted, "ArmLazy must not start any MCP server")
	lazyMu.Unlock()
	require.True(t, lazilyManaged(), "an armed lazy manager defers reconcile while not started")
}
