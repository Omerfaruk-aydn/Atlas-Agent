package openai

import (
	"testing"

	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/stretchr/testify/require"
)

func TestStreamErrorOutputDataInspectionIsRetryable(t *testing.T) {
	t.Parallel()

	// Alibaba's in-band error envelope: an output-side moderation hit is
	// transient and worth another sample.
	err := toProviderErrFromStreamError(&ssestream.StreamError{
		Message: "Output data may contain inappropriate content.",
		Event: ssestream.Event{
			Type: "error",
			Data: []byte(`{"error":{"code":"data_inspection_failed","message":"Output data may contain inappropriate content.","type":"data_inspection_failed"}}`),
		},
	})
	require.Equal(t, "Output data may contain inappropriate content.", err.Message)
	require.True(t, err.IsRetryable())

	// Input-side inspection is deterministic; retrying the same prompt will
	// fail again, so it stays a permanent error.
	err = toProviderErrFromStreamError(&ssestream.StreamError{
		Message: "Input data may contain inappropriate content.",
		Event: ssestream.Event{
			Type: "error",
			Data: []byte(`{"code":"data_inspection_failed","message":"Input data may contain inappropriate content."}`),
		},
	})
	require.Equal(t, "Input data may contain inappropriate content.", err.Message)
	require.False(t, err.IsRetryable())
}
