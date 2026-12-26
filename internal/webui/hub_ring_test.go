package webui

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func ringEvent(seq uint64, payload string) hubEvent {
	return hubEvent{
		Seq:     seq,
		Type:    "message",
		Payload: json.RawMessage(payload),
		enc:     &encodedEvent{},
	}
}

func TestEventRingCapsCountAndKeepsOrder(t *testing.T) {
	var ring eventRing
	for i := uint64(1); i <= ringSize+10; i++ {
		ring.add(ringEvent(i, fmt.Sprintf(`{"n":%d}`, i)))
	}
	require.Equal(t, ringSize, ring.count)
	require.Equal(t, uint64(11), ring.oldestSeq())

	replay := ring.after(10)
	require.Len(t, replay, ringSize)
	require.Equal(t, uint64(11), replay[0].Seq)
	require.Equal(t, uint64(ringSize+10), replay[len(replay)-1].Seq)
	for i, ev := range replay {
		require.Equal(t, uint64(11+i), ev.Seq)
	}
	require.Empty(t, ring.after(ringSize+10))
}

func TestEventRingCapsBytes(t *testing.T) {
	var ring eventRing
	payload := `{"body":"` + string(make([]byte, 0)) + `"}`
	big := make([]byte, 1<<20)
	for i := range big {
		big[i] = 'x'
	}
	payload = fmt.Sprintf(`{"body":"%s"}`, string(big))
	for i := uint64(1); i <= 64; i++ {
		ring.add(ringEvent(i, payload))
	}
	require.LessOrEqual(t, ring.bytes, ringByteBudget)
	require.LessOrEqual(t, ring.count, 16)
	require.Greater(t, ring.count, 0)
	// The newest event is always retained and the oldest were dropped first.
	replay := ring.after(0)
	require.Equal(t, uint64(64), replay[len(replay)-1].Seq)
	require.Equal(t, uint64(64)-uint64(ring.count)+1, replay[0].Seq)
}

func TestEventRingKeepsSingleOversizedEvent(t *testing.T) {
	var ring eventRing
	ring.add(ringEvent(1, `{"small":true}`))
	huge := make([]byte, ringByteBudget+1024)
	for i := range huge {
		huge[i] = 'y'
	}
	ring.add(ringEvent(2, string(huge)))
	require.Equal(t, 1, ring.count)
	require.Equal(t, uint64(2), ring.oldestSeq())
	require.Greater(t, ring.bytes, ringByteBudget)
	require.Equal(t, []hubEvent{ring.buf[ring.head]}, ring.after(1))
}

func TestHubEventJSONEncodedOnce(t *testing.T) {
	shared := &encodedEvent{}
	ev := hubEvent{Seq: 7, Type: "message", Payload: json.RawMessage(`{"id":"m1"}`), enc: shared}
	first := ev.jsonBytes()
	second := hubEvent{Seq: 7, Type: "message", Payload: json.RawMessage(`{"id":"m1"}`), enc: shared}.jsonBytes()
	require.Equal(t, `{"seq":7,"type":"message","payload":{"id":"m1"}}`, string(first))
	require.Same(t, &first[0], &second[0], "the encoded bytes must be shared between subscribers")
	require.NotNil(t, shared.data)
}
