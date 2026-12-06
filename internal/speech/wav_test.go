package speech

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func buildTestWAV(t *testing.T, sampleRate uint32, channels, bitsPerSample uint16, durationSec float64, extraChunkTag string, extraChunkPayload []byte) []byte {
	t.Helper()
	frames := int(math.Round(float64(sampleRate) * durationSec))
	bytesPerSample := int(bitsPerSample / 8)
	blockAlign := channels * uint16(bytesPerSample)
	byteRate := sampleRate * uint32(blockAlign)

	pcm := make([]byte, frames*int(blockAlign))
	for i := range frames {
		// 440 Hz sine wave.
		val := math.Sin(2 * math.Pi * 440 * float64(i) / float64(sampleRate))
		if bitsPerSample == 16 {
			s := int16(math.Round(val * 16000))
			for ch := range int(channels) {
				off := i*int(blockAlign) + ch*2
				binary.LittleEndian.PutUint16(pcm[off:off+2], uint16(s))
			}
		} else {
			u := uint8(math.Round(val*60) + 128)
			for ch := range int(channels) {
				pcm[i*int(blockAlign)+ch] = u
			}
		}
	}

	var chunks bytes.Buffer
	// fmt chunk.
	chunks.WriteString("fmt ")
	_ = binary.Write(&chunks, binary.LittleEndian, uint32(16))
	_ = binary.Write(&chunks, binary.LittleEndian, uint16(1))
	_ = binary.Write(&chunks, binary.LittleEndian, channels)
	_ = binary.Write(&chunks, binary.LittleEndian, sampleRate)
	_ = binary.Write(&chunks, binary.LittleEndian, byteRate)
	_ = binary.Write(&chunks, binary.LittleEndian, blockAlign)
	_ = binary.Write(&chunks, binary.LittleEndian, bitsPerSample)

	// Optional extra chunk before data (e.g. LIST).
	if extraChunkTag != "" {
		chunks.WriteString(extraChunkTag)
		_ = binary.Write(&chunks, binary.LittleEndian, uint32(len(extraChunkPayload)))
		chunks.Write(extraChunkPayload)
		if len(extraChunkPayload)%2 != 0 {
			chunks.WriteByte(0)
		}
	}

	// data chunk.
	chunks.WriteString("data")
	_ = binary.Write(&chunks, binary.LittleEndian, uint32(len(pcm)))
	chunks.Write(pcm)

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(4+chunks.Len()))
	out.WriteString("WAVE")
	out.Write(chunks.Bytes())
	return out.Bytes()
}

func TestNormalizeWAV(t *testing.T) {
	t.Parallel()

	const durationSec = 0.5

	tests := []struct {
		name         string
		build        func(t *testing.T) []byte
		expectSame   bool
		wantErr      string
		wantDuration float64
	}{
		{
			name: "16k mono 16-bit passthrough without copy",
			build: func(t *testing.T) []byte {
				return buildTestWAV(t, 16000, 1, 16, durationSec, "", nil)
			},
			expectSame:   true,
			wantDuration: durationSec,
		},
		{
			name: "48k mono 16-bit downsampled",
			build: func(t *testing.T) []byte {
				return buildTestWAV(t, 48000, 1, 16, durationSec, "", nil)
			},
			wantDuration: durationSec,
		},
		{
			name: "44.1k stereo 16-bit downmixed and downsampled",
			build: func(t *testing.T) []byte {
				return buildTestWAV(t, 44100, 2, 16, durationSec, "", nil)
			},
			wantDuration: durationSec,
		},
		{
			name: "8k mono 8-bit upsampled to 16k 16-bit",
			build: func(t *testing.T) []byte {
				return buildTestWAV(t, 8000, 1, 8, durationSec, "", nil)
			},
			wantDuration: durationSec,
		},
		{
			name: "48k mono with odd-length LIST chunk before data",
			build: func(t *testing.T) []byte {
				return buildTestWAV(t, 48000, 1, 16, durationSec, "LIST", []byte("INFOISFT\x05test"))
			},
			wantDuration: durationSec,
		},
		{
			name: "empty input",
			build: func(t *testing.T) []byte {
				return nil
			},
			wantErr: "empty",
		},
		{
			name: "garbage input",
			build: func(t *testing.T) []byte {
				return bytes.Repeat([]byte("not-a-wav"), 10)
			},
			wantErr: "RIFF/WAVE",
		},
		{
			name: "truncated chunk",
			build: func(t *testing.T) []byte {
				wav := buildTestWAV(t, 48000, 1, 16, 0.1, "", nil)
				return wav[:len(wav)-100]
			},
			wantErr: "truncated",
		},
		{
			name: "unsupported sample rate too low",
			build: func(t *testing.T) []byte {
				return buildTestWAV(t, 4000, 1, 16, 0.1, "", nil)
			},
			wantErr: "sample rate",
		},
		{
			name: "oversized input",
			build: func(t *testing.T) []byte {
				return make([]byte, MaxAudioBytes+1)
			},
			wantErr: "maximum size",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := tc.build(t)
			out, err := NormalizeWAV(in)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			if tc.expectSame {
				require.Same(t, &in[0], &out[0], "expected zero-copy passthrough")
			}

			// Verify output WAV header fields.
			require.GreaterOrEqual(t, len(out), 44)
			require.Equal(t, "RIFF", string(out[0:4]))
			require.Equal(t, "WAVE", string(out[8:12]))
			require.Equal(t, "fmt ", string(out[12:16]))
			require.Equal(t, uint16(1), binary.LittleEndian.Uint16(out[20:22]), "PCM format")
			require.Equal(t, uint16(1), binary.LittleEndian.Uint16(out[22:24]), "mono")
			require.Equal(t, uint32(16000), binary.LittleEndian.Uint32(out[24:28]), "16 kHz")
			require.Equal(t, uint32(32000), binary.LittleEndian.Uint32(out[28:32]), "byte rate")
			require.Equal(t, uint16(2), binary.LittleEndian.Uint16(out[32:34]), "block align")
			require.Equal(t, uint16(16), binary.LittleEndian.Uint16(out[34:36]), "16-bit")
			require.Equal(t, "data", string(out[36:40]))

			dataLen := binary.LittleEndian.Uint32(out[40:44])
			require.Equal(t, uint32(len(out)-44), dataLen)
			require.Zero(t, dataLen%2)

			gotDuration := float64(dataLen/2) / 16000.0
			require.InDelta(t, tc.wantDuration, gotDuration, tc.wantDuration*0.01, "duration preserved within 1%%")
		})
	}
}
