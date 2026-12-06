package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/voice"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/voice/providers/mock"
	"github.com/stretchr/testify/require"
)

type stubSwarmLister struct {
	mu     sync.Mutex
	active []voice.SwarmSnapshot
}

func (s *stubSwarmLister) ListActiveSwarms(context.Context) ([]voice.SwarmSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]voice.SwarmSnapshot(nil), s.active...), nil
}

type recordingNotifier struct {
	mu       sync.Mutex
	channel  string
	messages []string
}

func (n *recordingNotifier) Channel() string { return n.channel }
func (n *recordingNotifier) Notify(_ context.Context, text string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.messages = append(n.messages, text)
	return nil
}

type recordingDialer struct {
	mu    sync.Mutex
	gw    func() *voice.Gateway
	calls []voice.DialRequest
}

func (d *recordingDialer) Dial(_ context.Context, req voice.DialRequest) (string, error) {
	d.mu.Lock()
	d.calls = append(d.calls, req)
	gw := d.gw
	d.mu.Unlock()
	if gw != nil {
		go gw().HandleStatus("prov-"+req.CallID, voice.StatusNoAnswer)
	}
	return "prov-" + req.CallID, nil
}

func (d *recordingDialer) Cancel(context.Context, string) error { return nil }

type noopRunner struct{}

func (noopRunner) NewSession(context.Context, string) (string, error) { return "s1", nil }
func (noopRunner) RunTurn(context.Context, voice.TurnRequest) (voice.TurnResult, error) {
	return voice.TurnResult{Text: "ok"}, nil
}

func TestService_OnSwarmEvent_WrittenAndCallRouting(t *testing.T) {
	t.Parallel()

	lister := &stubSwarmLister{
		active: []voice.SwarmSnapshot{{
			WorkspaceID:   "ws-1",
			WorkspaceName: "atlas",
			SessionID:     "s-1",
			Active:        true,
			Task:          "ship billing",
			StartedAt:     "2026-12-02T18:00:00Z",
			Budget:        &voice.SwarmBudgetInfo{SpentUSD: 4.5, LimitUSD: 5.0, Warning: true},
		}},
	}
	dialer := &recordingDialer{}
	notifier := &recordingNotifier{channel: voice.ChannelTelegram}

	cfg := voice.Config{
		Enabled:  true,
		Language: "en-US",
		Owner:    voice.OwnerConfig{PhoneNumber: "+905551112233"},
		Outbound: voice.OutboundConfig{
			Fallback:           []string{voice.ChannelTelegram},
			RingTimeoutSeconds: 5,
		},
		SwarmNotify: voice.SwarmNotifyConfig{
			Enabled: true,
			Events:  []string{voice.SwarmEventBudgetWarning, voice.SwarmEventFailed},
			CallOn:  []string{voice.SwarmEventFailed},
		},
	}

	svc, err := New(Options{
		Config:      cfg,
		DataDir:     t.TempDir(),
		Runner:      noopRunner{},
		Providers:   voice.Providers{"elevenlabs": mock.New().Voice()},
		Dialer:      dialer,
		SwarmLister: lister,
	})
	require.NoError(t, err)
	dialer.gw = func() *voice.Gateway { return svc.Gateway }
	// Wire our recording notifier into a fresh router sharing the same store/gateway.
	svc.Router = voice.NewRouter(voice.RouterOptions{
		Config:      cfg,
		Gateway:     svc.Gateway,
		Dialer:      dialer,
		Notifiers:   []voice.Notifier{notifier},
		Store:       svc.Store,
		Budget:      svc.Budget,
		AnswerGrace: 50 * time.Millisecond,
	})

	// Budget warning -> written Telegram notification, no phone call.
	require.NoError(t, svc.SwarmWatcher.PollOnce(t.Context()))
	svc.notifyWG.Wait()

	notifier.mu.Lock()
	require.Len(t, notifier.messages, 1)
	require.Contains(t, notifier.messages[0], "budget warning")
	notifier.mu.Unlock()

	dialer.mu.Lock()
	require.Empty(t, dialer.calls)
	dialer.mu.Unlock()

	// Failed worker -> places an outbound phone call via CallOwner.
	lister.mu.Lock()
	lister.active[0].Workers = []voice.SwarmWorkerInfo{{ID: "a1", Label: "api", State: "failed", Kind: "author"}}
	lister.mu.Unlock()
	require.NoError(t, svc.SwarmWatcher.PollOnce(t.Context()))
	svc.notifyWG.Wait()

	dialer.mu.Lock()
	require.Len(t, dialer.calls, 1)
	dialer.mu.Unlock()
}
