package cmd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWaitForNPMVersionWaitsUntilPublished(t *testing.T) {
	oldWait, oldPoll, oldFetch := npmVersionWait, npmVersionPoll, fetchNPMVersion
	t.Cleanup(func() {
		npmVersionWait, npmVersionPoll, fetchNPMVersion = oldWait, oldPoll, oldFetch
	})
	npmVersionWait = time.Second
	npmVersionPoll = time.Millisecond
	calls := 0
	fetchNPMVersion = func(context.Context) (string, error) {
		calls++
		if calls < 3 {
			return "0.23.3", nil
		}
		return "0.23.4", nil
	}

	version, err := waitForNPMVersion(t.Context(), "0.23.4")
	require.NoError(t, err)
	require.Equal(t, "0.23.4", version)
	require.GreaterOrEqual(t, calls, 3)
}

func TestWaitForNPMVersionReturnsOlderVersionAfterTimeout(t *testing.T) {
	oldWait, oldPoll, oldFetch := npmVersionWait, npmVersionPoll, fetchNPMVersion
	t.Cleanup(func() {
		npmVersionWait, npmVersionPoll, fetchNPMVersion = oldWait, oldPoll, oldFetch
	})
	npmVersionWait = 20 * time.Millisecond
	npmVersionPoll = time.Millisecond
	fetchNPMVersion = func(context.Context) (string, error) {
		return "0.23.3", nil
	}

	version, err := waitForNPMVersion(t.Context(), "0.23.4")
	require.NoError(t, err)
	require.Equal(t, "0.23.3", version)
}

func TestWaitForNPMVersionAcceptsNewerRegistryVersion(t *testing.T) {
	oldWait, oldPoll, oldFetch := npmVersionWait, npmVersionPoll, fetchNPMVersion
	t.Cleanup(func() {
		npmVersionWait, npmVersionPoll, fetchNPMVersion = oldWait, oldPoll, oldFetch
	})
	npmVersionWait = time.Second
	npmVersionPoll = time.Millisecond
	fetchNPMVersion = func(context.Context) (string, error) {
		return "0.23.5", nil
	}

	version, err := waitForNPMVersion(t.Context(), "0.23.4")
	require.NoError(t, err)
	require.Equal(t, "0.23.5", version)
}

func TestWaitForNPMVersionReportsRegistryFailure(t *testing.T) {
	oldWait, oldPoll, oldFetch := npmVersionWait, npmVersionPoll, fetchNPMVersion
	t.Cleanup(func() {
		npmVersionWait, npmVersionPoll, fetchNPMVersion = oldWait, oldPoll, oldFetch
	})
	npmVersionWait = 20 * time.Millisecond
	npmVersionPoll = time.Millisecond
	fetchNPMVersion = func(context.Context) (string, error) {
		return "", errors.New("registry down")
	}

	_, err := waitForNPMVersion(t.Context(), "0.23.4")
	require.ErrorContains(t, err, "registry down")
}
