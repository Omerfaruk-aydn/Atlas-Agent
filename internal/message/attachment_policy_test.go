package message

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAttachmentPolicyAcceptsMediaDocumentsAndData(t *testing.T) {
	t.Parallel()
	cases := []struct {
		mime string
		name string
		want string
	}{
		{"", "clip.mp4", "video/mp4"},
		{"application/octet-stream", "voice.wav", "audio/wav"},
		{"video/quicktime", "recording.mov", "video/quicktime"},
		{"audio/mp3", "song.mp3", "audio/mpeg"},
		{"application/octet-stream", "paper.pdf", "application/pdf"},
		{"application/pdf", "paper.pdf", "application/pdf"},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"application/octet-stream", "archive.zip", "application/zip"},
		{"application/octet-stream", "mystery.bin", "application/octet-stream"},
		{"text/plain; charset=utf-8", "notes.txt", "text/plain"},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, NormalizeAttachmentMime(tc.mime, tc.name), tc.name)
		require.True(t, AllowedAttachment(tc.mime, tc.name), tc.name)
	}
}

func TestAttachmentPolicyRefusesExecutablesAndSVG(t *testing.T) {
	t.Parallel()
	require.False(t, AllowedAttachment("application/x-msdownload", "a.exe"))
	require.False(t, AllowedAttachment("application/x-executable", "run.sh"))
	require.False(t, AllowedAttachment("application/octet-stream", "setup.msi"))
	require.False(t, AllowedAttachment("application/octet-stream", "evil.svg"))
	require.False(t, AllowedAttachment("image/svg+xml", "icon.svg"))
	require.False(t, AllowedAttachment("application/octet-stream", "driver.sys"))
	require.True(t, IsExecutableContent([]byte("MZ\x90\x00")))
	require.True(t, IsExecutableContent([]byte("\x7fELF")))
	require.False(t, IsExecutableContent([]byte("%PDF-1.4\n")))
	require.False(t, IsExecutableContent([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}))
}

func TestPromptWithAttachmentsListsMedia(t *testing.T) {
	t.Parallel()
	prompt := PromptWithTextAttachments("look at these", []Attachment{
		{FileName: "clip.mp4", FilePath: "clip.mp4", MimeType: "video/mp4", Content: []byte("video-bytes")},
		{FileName: "voice.wav", FilePath: "voice.wav", MimeType: "audio/wav", Content: []byte("audio-bytes")},
		{FileName: "notes.txt", FilePath: "notes.txt", MimeType: "text/plain", Content: []byte("hello")},
	})
	require.Contains(t, prompt, `<attachment name="clip.mp4" type="video/mp4"`)
	require.Contains(t, prompt, `<attachment name="voice.wav" type="audio/wav"`)
	require.Contains(t, prompt, "hello")
	require.True(t, strings.Contains(prompt, "The user attached the following media/files"))
}
