package speech

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	targetSampleRate = 16000
	minSampleRate    = 8000
	maxSampleRate    = 192000
	wavHeaderSize    = 44
)

// NormalizeWAV parses a RIFF/WAVE PCM buffer and converts it to mono 16-bit
// PCM at 16 kHz. If data is already 16 kHz mono 16-bit PCM in a layout
// accepted by Vosk, data is returned unchanged without copying.
func NormalizeWAV(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("audio is empty")
	}
	if len(data) > MaxAudioBytes {
		return nil, errors.New("audio exceeds maximum size of 24 MB")
	}
	if len(data) < wavHeaderSize {
		return nil, errors.New("audio is too short to be a valid WAV file")
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, errors.New("audio must contain a RIFF/WAVE header")
	}

	var (
		hasFmt        bool
		hasData       bool
		fmtBeforeData bool
		audioFormat   uint16
		channels      uint16
		sampleRate    uint32
		byteRate      uint32
		blockAlign    uint16
		bitsPerSample uint16
		pcmData       []byte
	)

	pos := 12
	for pos+8 <= len(data) {
		tag := string(data[pos : pos+4])
		chunkLen := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		chunkStart := pos + 8
		chunkEnd := chunkStart + chunkLen
		if chunkLen < 0 || chunkEnd > len(data) {
			return nil, fmt.Errorf("truncated WAV chunk %q", tag)
		}

		switch tag {
		case "fmt ":
			if chunkLen < 16 {
				return nil, errors.New("invalid WAV fmt chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(data[chunkStart : chunkStart+2])
			channels = binary.LittleEndian.Uint16(data[chunkStart+2 : chunkStart+4])
			sampleRate = binary.LittleEndian.Uint32(data[chunkStart+4 : chunkStart+8])
			byteRate = binary.LittleEndian.Uint32(data[chunkStart+8 : chunkStart+12])
			blockAlign = binary.LittleEndian.Uint16(data[chunkStart+12 : chunkStart+14])
			bitsPerSample = binary.LittleEndian.Uint16(data[chunkStart+14 : chunkStart+16])
			hasFmt = true
		case "data":
			pcmData = data[chunkStart:chunkEnd]
			hasData = true
			if hasFmt {
				fmtBeforeData = true
			}
		}

		pos = chunkEnd
		if chunkLen%2 != 0 {
			pos++
		}
	}

	if !hasFmt {
		return nil, errors.New("WAV input is missing fmt chunk")
	}
	if !hasData || len(pcmData) == 0 {
		return nil, errors.New("WAV input has no PCM data")
	}
	if audioFormat != 1 {
		return nil, fmt.Errorf("unsupported WAV audio format %d: only PCM is supported", audioFormat)
	}
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("unsupported WAV channel count %d: only mono or stereo is supported", channels)
	}
	if bitsPerSample != 8 && bitsPerSample != 16 {
		return nil, fmt.Errorf("unsupported WAV bit depth %d: only 8-bit or 16-bit PCM is supported", bitsPerSample)
	}
	if sampleRate < minSampleRate || sampleRate > maxSampleRate {
		return nil, fmt.Errorf("unsupported WAV sample rate %d Hz: must be between %d and %d Hz", sampleRate, minSampleRate, maxSampleRate)
	}

	expectedBlockAlign := channels * (bitsPerSample / 8)
	if blockAlign != expectedBlockAlign {
		return nil, fmt.Errorf("invalid WAV block align %d (expected %d)", blockAlign, expectedBlockAlign)
	}
	if len(pcmData)%int(blockAlign) != 0 {
		return nil, errors.New("invalid WAV PCM data length")
	}

	// Fast path: already 16 kHz mono 16-bit PCM in Vosk-compatible layout.
	if fmtBeforeData && channels == 1 && sampleRate == targetSampleRate &&
		byteRate == targetSampleRate*2 && blockAlign == 2 && bitsPerSample == 16 {
		return data, nil
	}

	mono := decodeToMonoInt16(pcmData, int(channels), int(bitsPerSample))
	if sampleRate != targetSampleRate {
		mono = resampleMono(mono, int(sampleRate), targetSampleRate)
	}

	outSize := wavHeaderSize + len(mono)*2
	if outSize > MaxAudioBytes {
		return nil, errors.New("normalized audio exceeds maximum size of 24 MB")
	}
	return encodeMono16kWAV(mono), nil
}

func decodeToMonoInt16(pcm []byte, channels, bitsPerSample int) []int16 {
	bytesPerSample := bitsPerSample / 8
	frameSize := channels * bytesPerSample
	frames := len(pcm) / frameSize
	mono := make([]int16, frames)

	if bitsPerSample == 16 {
		if channels == 1 {
			for i := range frames {
				mono[i] = int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
			}
			return mono
		}
		for i := range frames {
			off := i * 4
			left := int32(int16(binary.LittleEndian.Uint16(pcm[off : off+2])))
			right := int32(int16(binary.LittleEndian.Uint16(pcm[off+2 : off+4])))
			mono[i] = int16((left + right) / 2)
		}
		return mono
	}

	// 8-bit PCM is unsigned [0, 255] centered at 128.
	if channels == 1 {
		for i := range frames {
			mono[i] = (int16(pcm[i]) - 128) << 8
		}
		return mono
	}
	for i := range frames {
		off := i * 2
		left := int32((int16(pcm[off]) - 128) << 8)
		right := int32((int16(pcm[off+1]) - 128) << 8)
		mono[i] = int16((left + right) / 2)
	}
	return mono
}

func resampleMono(in []int16, srcRate, dstRate int) []int16 {
	if len(in) == 0 {
		return nil
	}
	outLen := int(math.Round(float64(len(in)) * float64(dstRate) / float64(srcRate)))
	if outLen < 1 {
		outLen = 1
	}
	out := make([]int16, outLen)
	ratio := float64(srcRate) / float64(dstRate)

	if srcRate > dstRate {
		// Anti-aliased box filter averaging over each output sample's source
		// window [srcStart, srcEnd).
		maxIdx := len(in) - 1
		for i := range outLen {
			srcStart := float64(i) * ratio
			srcEnd := float64(i+1) * ratio
			if srcEnd > float64(len(in)) {
				srcEnd = float64(len(in))
			}
			first := int(math.Floor(srcStart))
			last := int(math.Ceil(srcEnd)) - 1
			if first > maxIdx {
				first = maxIdx
			}
			if last > maxIdx {
				last = maxIdx
			}
			var sum, weightSum float64
			for j := first; j <= last; j++ {
				lo := math.Max(float64(j), srcStart)
				hi := math.Min(float64(j+1), srcEnd)
				w := hi - lo
				if w <= 0 {
					continue
				}
				sum += float64(in[j]) * w
				weightSum += w
			}
			if weightSum > 0 {
				out[i] = clampInt16(sum / weightSum)
			}
		}
		return out
	}

	// Linear interpolation for upsampling.
	for i := range outLen {
		pos := float64(i) * ratio
		idx := int(pos)
		if idx >= len(in)-1 {
			out[i] = in[len(in)-1]
			continue
		}
		frac := pos - float64(idx)
		val := float64(in[idx])*(1-frac) + float64(in[idx+1])*frac
		out[i] = clampInt16(val)
	}
	return out
}

func clampInt16(v float64) int16 {
	r := math.Round(v)
	if r < math.MinInt16 {
		return math.MinInt16
	}
	if r > math.MaxInt16 {
		return math.MaxInt16
	}
	return int16(r)
}

func encodeMono16kWAV(samples []int16) []byte {
	dataLen := uint32(len(samples) * 2)
	buf := make([]byte, wavHeaderSize+int(dataLen))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataLen)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], targetSampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], targetSampleRate*2)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataLen)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(s))
	}
	return buf
}
