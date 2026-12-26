package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/stretchr/testify/require"
)

func TestValidateCallAllowsAttachmentOnlyPrompt(t *testing.T) {
	t.Parallel()
	err := ValidateCall(SessionAgentCall{
		SessionID: "s1",
		Attachments: []message.Attachment{{
			FileName: "clip.mp4",
			FilePath: "clip.mp4",
			MimeType: "video/mp4",
			Content:  []byte("video-bytes"),
		}},
	})
	require.NoError(t, err)
	require.ErrorIs(t, ValidateCall(SessionAgentCall{SessionID: "s1"}), ErrEmptyPrompt)
	require.ErrorIs(t, ValidateCall(SessionAgentCall{Attachments: []message.Attachment{{MimeType: "image/png"}}}), ErrSessionMissing)
}
