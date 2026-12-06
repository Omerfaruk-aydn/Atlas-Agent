package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"runtime"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speech"
	"github.com/stretchr/testify/require"
)

func TestSpeechStatusValidatesLanguageAndRejectsUnsupported(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	status, _ := b.raw(http.MethodGet, wsPath(ws.ID, "/speech?language=../../invalid"), nil)
	require.Equal(t, http.StatusBadRequest, status)

	wantMsg := "no offline speech recognizer"
	if runtime.GOOS != "windows" {
		wantMsg = speech.ErrUnsupported.Error()
	}

	t.Setenv("ATLAS_AGENT_SPEECH_HOME", t.TempDir())
	status, body := b.raw(http.MethodGet, wsPath(ws.ID, "/speech?language=ar"), nil)
	require.Equal(t, http.StatusServiceUnavailable, status)
	require.Contains(t, body, wantMsg)
}

func TestSpeechTranscribeNormalizes48kWAVAndRejectsMalformed(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)
	t.Setenv("ATLAS_AGENT_SPEECH_HOME", t.TempDir())

	postWAV := func(payload []byte) (int, string) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, b.h.base+wsPath(ws.ID, "/speech?language=ar"), bytes.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "audio/wav")
		req.Header.Set("Origin", b.h.base)
		req.Header.Set(csrfHeader, b.csrf)
		rsp, err := b.http.Do(req)
		require.NoError(t, err)
		defer rsp.Body.Close()
		raw, err := io.ReadAll(rsp.Body)
		require.NoError(t, err)
		return rsp.StatusCode, string(raw)
	}

	wantMsg := "no offline speech recognizer"
	if runtime.GOOS != "windows" {
		wantMsg = speech.ErrUnsupported.Error()
	}

	// Malformed WAV is rejected before transcription with a WAV format error.
	status, body := postWAV([]byte("not-a-valid-wav-file"))
	require.Equal(t, http.StatusUnprocessableEntity, status)
	require.Contains(t, body, "WAV")
	require.NotContains(t, body, wantMsg)

	// Valid 48 kHz mono 16-bit WAV passes normalization and reaches the
	// recognizer (which fails because no recognizer is installed in the empty
	// speech home, not because of WAV format validation).
	wav48k := makeTestWAV48k(4800)
	status, body = postWAV(wav48k)
	require.Equal(t, http.StatusUnprocessableEntity, status)
	require.Contains(t, body, wantMsg)
}

func makeTestWAV48k(samples int) []byte {
	dataLen := uint32(samples * 2)
	buf := make([]byte, 44+int(dataLen))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataLen)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], 48000)
	binary.LittleEndian.PutUint32(buf[28:32], 96000)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataLen)
	return buf
}
