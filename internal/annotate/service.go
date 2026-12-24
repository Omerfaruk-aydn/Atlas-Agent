package annotate

import (
	"errors"
	"fmt"
	"image"
	"sync"
	"time"
)

// platformOverlay is the OS drawing surface behind a [Service]. The service
// validates and renders annotations; the overlay only presents or hides the
// completed image.
type platformOverlay interface {
	show(img *image.RGBA, bounds Rect) error
	hide() error
	close() error
}

// Service owns one annotation overlay window and its auto-hide timer.
// Coordinates and bounds are virtual-screen physical pixels, matching
// internal/computer.
type Service struct {
	mu      sync.Mutex
	overlay platformOverlay
	state   State
	timer   *time.Timer
	closed  bool
}

// NewService opens an independent overlay window. Callers must Close it when
// finished; the agent tool and MCP server share the package-level [Shared]
// instance instead.
func NewService() (*Service, error) {
	bounds, err := platformBounds()
	if err != nil {
		return nil, err
	}
	overlay, err := newPlatformOverlay()
	if err != nil {
		return nil, err
	}
	return &Service{overlay: overlay, state: State{Bounds: bounds}}, nil
}

// Show validates req against the live virtual screen, draws it and replaces
// any visible annotations. An empty annotations list hides the overlay.
func (s *Service) Show(req Request) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return State{}, errors.New("annotate: overlay is closed")
	}
	bounds, err := platformBounds()
	if err != nil {
		return s.state, err
	}
	s.state.Bounds = bounds
	normalized, err := normalizeRequest(req, &bounds)
	if err != nil {
		return s.state, err
	}
	if len(normalized.Annotations) == 0 {
		if err := s.hideLocked(); err != nil {
			return s.state, err
		}
		return s.state, nil
	}
	img := renderCanvas(bounds, normalized.Annotations)
	if err := s.overlay.show(img, bounds); err != nil {
		return s.state, fmt.Errorf("annotate: draw overlay: %w", err)
	}
	s.stopTimerLocked()
	s.state.Visible = true
	s.state.Count = len(normalized.Annotations)
	s.state.AutoHideMS = normalized.AutoHideMS
	if normalized.AutoHideMS > 0 {
		delay := time.Duration(normalized.AutoHideMS) * time.Millisecond
		s.timer = time.AfterFunc(delay, s.autoHide)
	}
	return s.state, nil
}

// Hide removes the overlay and cancels any pending auto-hide. Hiding an
// already hidden overlay is a no-op.
func (s *Service) Hide() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return s.hideLocked()
}

// State reports the current overlay status.
func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Close hides the overlay and releases its native window. It is safe to call
// more than once.
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.stopTimerLocked()
	err := s.overlay.close()
	s.state = State{}
	return err
}

func (s *Service) hideLocked() error {
	s.stopTimerLocked()
	err := s.overlay.hide()
	s.state.Visible = false
	s.state.Count = 0
	s.state.AutoHideMS = 0
	return err
}

func (s *Service) autoHide() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.state.Visible {
		return
	}
	_ = s.hideLocked()
}

func (s *Service) stopTimerLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

var (
	sharedMu sync.Mutex
	shared   *Service
)

// Shared returns the process-wide overlay service, creating it on first use.
// The agent tool and MCP server share one overlay so annotations from either
// replace each other instead of stacking windows.
func Shared() (*Service, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if shared != nil {
		return shared, nil
	}
	svc, err := NewService()
	if err != nil {
		return nil, err
	}
	shared = svc
	return svc, nil
}

// CloseShared closes the process-wide overlay service, if it was opened.
func CloseShared() {
	sharedMu.Lock()
	svc := shared
	shared = nil
	sharedMu.Unlock()
	if svc != nil {
		_ = svc.Close()
	}
}
