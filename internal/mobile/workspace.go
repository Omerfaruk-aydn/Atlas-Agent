package mobile

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/app"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/question"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	xdraw "golang.org/x/image/draw"
)

// ErrRemoteWorkspace is returned in client/server mode, where questions and
// events live in another process.
var ErrRemoteWorkspace = errors.New("phone control needs Atlas running in local mode (not ATLAS_AGENT_CLIENT_SERVER)")

type appBackend struct {
	app *app.App
}

func (b appBackend) ListSessions(ctx context.Context) ([]session.Session, error) {
	if b.app == nil || b.app.Sessions == nil {
		return nil, errors.New("sessions not initialized")
	}
	return b.app.Sessions.List(ctx)
}

func (b appBackend) GetSession(ctx context.Context, id string) (session.Session, error) {
	if b.app == nil || b.app.Sessions == nil {
		return session.Session{}, errors.New("sessions not initialized")
	}
	return b.app.Sessions.Get(ctx, id)
}

func (b appBackend) ListMessages(ctx context.Context, sessionID string) ([]message.Message, error) {
	if b.app == nil || b.app.Messages == nil {
		return nil, errors.New("messages not initialized")
	}
	return b.app.Messages.List(ctx, sessionID)
}

func (b appBackend) AgentRun(ctx context.Context, sessionID, prompt string, attachments ...message.Attachment) error {
	if b.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	_, err := b.app.AgentCoordinator.Run(ctx, sessionID, prompt, attachments...)
	return err
}

func (b appBackend) AgentIsSessionBusy(sessionID string) bool {
	return b.app.AgentCoordinator != nil && b.app.AgentCoordinator.IsSessionBusy(sessionID)
}

func (b appBackend) PermissionGrant(perm permission.PermissionRequest) bool {
	return b.app.Permissions.Grant(perm)
}

func (b appBackend) PermissionGrantPersistent(perm permission.PermissionRequest) bool {
	return b.app.Permissions.GrantPersistent(perm)
}

func (b appBackend) PermissionDeny(perm permission.PermissionRequest) bool {
	return b.app.Permissions.Deny(perm)
}

func (b appBackend) QuestionAnswerRequest(id string, answers []question.Answer) bool {
	return b.app.Questions.AnswerRequest(id, answers)
}

func (b appBackend) QuestionCancelRequest(id string) bool {
	return b.app.Questions.CancelRequest(id)
}

func (b appBackend) WorkflowSnapshot(ctx context.Context, id string) (engineering.WorkflowSnapshot, error) {
	if b.app.AgentCoordinator == nil {
		return engineering.WorkflowSnapshot{}, errors.New("agent coordinator not initialized")
	}
	return b.app.AgentCoordinator.WorkflowSnapshot(ctx, id)
}

func (b appBackend) WorkflowControl(ctx context.Context, id string, control engineering.WorkflowControl) error {
	if b.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	if err := b.app.AgentCoordinator.WorkflowControl(ctx, id, control); err != nil {
		return err
	}
	snapshot, _ := b.app.AgentCoordinator.WorkflowSnapshot(ctx, id)
	b.app.SendEvent(pubsub.Event[engineering.WorkflowChanged]{
		Type:    pubsub.UpdatedEvent,
		Payload: engineering.WorkflowChanged{SessionID: id, Revision: snapshot.Revision},
	})
	return nil
}

func (b appBackend) ModelState(_ context.Context) (ModelState, error) {
	if b.app == nil || b.app.Store() == nil || b.app.Store().Config() == nil {
		return ModelState{Models: []ModelOption{}}, errors.New("config not initialized")
	}
	cfg := b.app.Store().Config()
	active := cfg.Models[config.SelectedModelTypeLarge]
	state := ModelState{
		Provider: active.Provider,
		Model:    active.Model,
		Name:     active.Model,
		Effort:   active.ReasoningEffort,
		Models:   []ModelOption{},
	}
	for id, p := range cfg.Providers.Seq2() {
		if p.Disable || len(p.Models) == 0 {
			continue
		}
		pName := strings.TrimSpace(p.Name)
		if pName == "" {
			pName = id
		}
		for _, m := range p.Models {
			mName := strings.TrimSpace(m.Name)
			if mName == "" {
				mName = m.ID
			}
			var levels []string
			var defEffort string
			if m.CanReason && len(m.ReasoningLevels) > 0 {
				levels = append([]string(nil), m.ReasoningLevels...)
				defEffort = m.DefaultReasoningEffort
			}
			isActive := id == active.Provider && m.ID == active.Model
			if isActive {
				state.Name = mName
				state.EffortLevels = levels
				state.DefaultEffort = defEffort
			}
			state.Models = append(state.Models, ModelOption{
				Provider:      id,
				ProviderName:  pName,
				Model:         m.ID,
				Name:          mName,
				Active:        isActive,
				EffortLevels:  levels,
				DefaultEffort: defEffort,
			})
		}
	}
	slices.SortFunc(state.Models, func(a, b ModelOption) int {
		if c := cmp.Compare(strings.ToLower(a.ProviderName), strings.ToLower(b.ProviderName)); c != 0 {
			return c
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return state, nil
}

func (b appBackend) SetModel(ctx context.Context, provider, model, effort string) (ModelState, error) {
	if b.app == nil || b.app.Store() == nil || b.app.Store().Config() == nil {
		return ModelState{Models: []ModelOption{}}, errors.New("config not initialized")
	}
	cfg := b.app.Store().Config()
	p, ok := cfg.Providers.Get(provider)
	if !ok || p.Disable {
		return ModelState{}, errors.New("unknown or disabled provider")
	}
	target := cfg.GetModel(provider, model)
	if target == nil {
		return ModelState{}, errors.New("unknown model for provider")
	}
	active := cfg.Models[config.SelectedModelTypeLarge]
	isAuto := effort == config.ReasoningEffortAuto
	if effort != "" {
		if !target.CanReason || (isAuto && len(target.ReasoningLevels) == 0) || (len(target.ReasoningLevels) > 0 && !isAuto && !slices.Contains(target.ReasoningLevels, effort)) {
			return ModelState{}, errors.New("model does not support that reasoning effort")
		}
	} else if active.ReasoningEffort == config.ReasoningEffortAuto && target.CanReason && len(target.ReasoningLevels) > 0 {
		effort = config.ReasoningEffortAuto
	} else if active.Provider == provider && active.Model == model {
		effort = active.ReasoningEffort
	} else {
		effort = target.DefaultReasoningEffort
	}
	var selected config.SelectedModel
	if active.Provider == provider && active.Model == model {
		selected = active
	}
	selected.Provider = provider
	selected.Model = model
	selected.ReasoningEffort = effort
	if err := b.app.Store().UpdatePreferredModel(config.ScopeWorkspace, config.SelectedModelTypeLarge, selected); err != nil {
		return ModelState{}, err
	}
	if b.app.AgentCoordinator != nil {
		if err := b.app.UpdateAgentModel(ctx); err != nil {
			return ModelState{}, err
		}
	}
	return b.ModelState(ctx)
}

func (b appBackend) AgentSummarize(ctx context.Context, sessionID string) error {
	if b.app == nil || b.app.AgentCoordinator == nil {
		return errors.New("agent coordinator not initialized")
	}
	return b.app.AgentCoordinator.Summarize(ctx, sessionID)
}

// FromApp adapts the running local app: the backend, the event stream (the
// same one the TUI consumes) and a screen preview source.
func FromApp(a *app.App) (Backend, func(context.Context) <-chan any, func() ([]byte, error), error) {
	if a == nil {
		return nil, nil, nil, ErrRemoteWorkspace
	}
	events := func(ctx context.Context) <-chan any {
		src := a.Events(ctx)
		out := make(chan any, 256)
		go func() {
			defer close(out)
			for {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-src:
					if !ok {
						return
					}
					select {
					case out <- any(ev.Payload):
					case <-ctx.Done():
						return
					}
				}
			}
		}()
		return out
	}
	var preview func() ([]byte, error)
	if backend := computer.OpenOrNil(); backend != nil {
		preview = func() ([]byte, error) { return screenPreview(backend) }
	}
	return appBackend{app: a}, events, preview, nil
}

// DesktopScreen returns the live screen source of this computer, or nil
// when the desktop cannot be captured. It prefers direct downscaled frame
// capture and falls back to full screenshots where that is unavailable.
func DesktopScreen() ScreenSource {
	backend := computer.OpenOrNil()
	if backend == nil {
		return nil
	}
	return ScreenSourceFunc(func(maxWidth int) (*image.RGBA, int, int, time.Time, error) {
		f, err := computer.CaptureFrame(maxWidth)
		if err == nil {
			return f.Image, f.Screen.Width, f.Screen.Height, f.Captured, nil
		}
		if !errors.Is(err, computer.ErrFrameCaptureUnsupported) {
			return nil, 0, 0, time.Time{}, err
		}
		data, err := backend.Screenshot()
		captured := time.Now()
		if err != nil {
			return nil, 0, 0, captured, err
		}
		src, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, 0, 0, captured, err
		}
		sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
		w, h := computer.FrameScale(sw, sh, maxWidth)
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
		return dst, sw, sh, captured, nil
	})
}

// screenPreview captures the screen and returns a small JPEG: at most 800
// pixels wide at quality 55, to bound both bandwidth and detail.
func screenPreview(b computer.Backend) ([]byte, error) {
	data, err := b.Screenshot()
	if err != nil {
		return nil, err
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w > 800 {
		h = h * 800 / w
		w = 800
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 55}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
