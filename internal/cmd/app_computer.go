package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/spf13/cobra"
	"golang.org/x/image/draw"
)

func init() {
	appCmd.AddCommand(appComputerCmd)
}

var appComputerCmd = &cobra.Command{
	Use:           "computer",
	Short:         "Run the desktop app's private computer service",
	Hidden:        true,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		slog.SetDefault(slog.New(slog.DiscardHandler))
		root, err := ResolveCwd(cmd)
		if err != nil {
			return errors.New("computer service: project unavailable")
		}
		dataDir, _ := cmd.Flags().GetString("data-dir")
		backend, err := computer.Open()
		if err != nil {
			return errors.New("computer service: native backend unavailable")
		}
		service := newAppComputerService(backend, func() (appComputerConfig, error) {
			return loadAppComputerConfig(root, dataDir)
		})
		return service.run(cmd.Context(), os.Stdin, cmd.OutOrStdout())
	},
}

func loadAppComputerConfig(root, dataDir string) (appComputerConfig, error) {
	return config.LoadProviderSnapshot(root, dataDir)
}

const (
	appComputerQueueSize      = 16
	appComputerRequestLimit   = 32 * 1024
	appComputerScreenshotMax  = 64 * 1024 * 1024
	appComputerJPEGMax        = 8 * 1024 * 1024
	appComputerScreenMax      = 16384
	appComputerPixelMax       = 32 * 1024 * 1024
	appComputerCaptureWidth   = 1280
	appComputerCaptureQuality = 70
)

type appComputerConfig interface {
	Config() *config.Config
	Resolve(string) (string, error)
}

type appComputerRequest struct {
	ID         string           `json:"id"`
	Op         string           `json:"op"`
	Generation int              `json:"generation"`
	Mode       string           `json:"mode"`
	Provider   string           `json:"provider"`
	Command    appComputerInput `json:"command"`
}

type appComputerGlassRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
	Radius int `json:"radius"`
}

type appComputerInput struct {
	Op       string                 `json:"op"`
	WindowID string                 `json:"window_id,omitempty"`
	Rects    []appComputerGlassRect `json:"rects,omitempty"`
	X        *int                   `json:"x,omitempty"`
	Y        *int                   `json:"y,omitempty"`
	X1       *int                   `json:"x1,omitempty"`
	Y1       *int                   `json:"y1,omitempty"`
	X2       *int                   `json:"x2,omitempty"`
	Y2       *int                   `json:"y2,omitempty"`
	DX       int                    `json:"dx"`
	DY       int                    `json:"dy"`
	Text     string                 `json:"text"`
	Keys     []string               `json:"keys"`
	Button   string                 `json:"button"`
	Count    int                    `json:"count"`
}

func (command *appComputerInput) UnmarshalJSON(data []byte) error {
	type plain appComputerInput
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, name := range []string{"x", "y", "x1", "y1", "x2", "y2", "dx", "dy", "count"} {
		if value, ok := fields[name]; ok && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errors.New("numeric input must be an integer")
		}
	}
	return json.Unmarshal(data, (*plain)(command))
}

type appComputerProvider struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Model    string `json:"model"`
}

type appComputerReply struct {
	ID       string                 `json:"id"`
	OK       bool                   `json:"ok"`
	Error    string                 `json:"error,omitempty"`
	Dry      bool                   `json:"dry,omitempty"`
	Items    *[]appComputerProvider `json:"items,omitempty"`
	Protocol string                 `json:"protocol,omitempty"`
	Key      string                 `json:"key,omitempty"`
	X        *int                   `json:"x,omitempty"`
	Y        *int                   `json:"y,omitempty"`
	Data     string                 `json:"data,omitempty"`
	Width    int                    `json:"width,omitempty"`
	Height   int                    `json:"height,omitempty"`
	ScreenW  int                    `json:"screenW,omitempty"`
	ScreenH  int                    `json:"screenH,omitempty"`
	At       int64                  `json:"at,omitempty"`
	WindowID string                 `json:"window_id,omitempty"`
}

type appComputerLease struct {
	generation int
	mode       string
}

type appComputerService struct {
	backend  computer.Backend
	load     func() (appComputerConfig, error)
	cfg      appComputerConfig
	lease    atomic.Pointer[appComputerLease]
	dispatch sync.Mutex
}

func newAppComputerService(backend computer.Backend, load func() (appComputerConfig, error)) *appComputerService {
	s := &appComputerService{backend: backend, load: load}
	s.lease.Store(&appComputerLease{})
	return s
}

func appComputerFailure(id, message string) appComputerReply {
	return appComputerReply{ID: id, Error: message}
}

func appComputerMode(mode string) bool {
	return mode == "drive" || mode == "dry" || mode == "guide"
}

func (s *appComputerService) authorize(req appComputerRequest) appComputerReply {
	if req.Generation <= 0 || !appComputerMode(req.Mode) {
		return appComputerFailure(req.ID, "invalid authorization")
	}
	for {
		previous := s.lease.Load()
		if req.Generation <= previous.generation {
			return appComputerFailure(req.ID, "stale generation")
		}
		next := &appComputerLease{generation: req.Generation, mode: req.Mode}
		if s.lease.CompareAndSwap(previous, next) {
			return appComputerReply{ID: req.ID, OK: true}
		}
	}
}

func (s *appComputerService) revoke(generation int) {
	for {
		previous := s.lease.Load()
		if generation > 0 && generation < previous.generation {
			return
		}
		next := &appComputerLease{generation: max(generation, previous.generation)}
		if s.lease.CompareAndSwap(previous, next) {
			return
		}
	}
}

func (s *appComputerService) allowed(ctx context.Context, req appComputerRequest) bool {
	lease := s.lease.Load()
	return ctx.Err() == nil && req.Generation > 0 && appComputerMode(req.Mode) &&
		lease.generation == req.Generation && lease.mode == req.Mode
}

func (s *appComputerService) run(parent context.Context, input io.ReadCloser, output io.Writer) error {
	ctx, stop := context.WithCancel(parent)
	defer stop()
	jobs := make(chan appComputerRequest, appComputerQueueSize)
	var writeMu sync.Mutex
	encoder := json.NewEncoder(output)
	var writeErr error
	reply := func(result appComputerReply) {
		writeMu.Lock()
		defer writeMu.Unlock()
		if writeErr == nil {
			if encoder.Encode(result) != nil {
				writeErr = errors.New("computer service: protocol output unavailable")
				stop()
			}
		}
	}
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		<-ctx.Done()
		s.revoke(0)
		_ = input.Close()
	}()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for req := range jobs {
			reply(s.process(ctx, req))
		}
	}()

	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), appComputerRequestLimit)
	for scanner.Scan() {
		line := scanner.Bytes()
		var req appComputerRequest
		if !utf8.Valid(line) || json.Unmarshal(line, &req) != nil {
			var identity struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(line, &identity) != nil || len(identity.ID) > 128 {
				identity.ID = ""
			}
			reply(appComputerFailure(identity.ID, "invalid request JSON"))
			continue
		}
		if req.ID == "" || len(req.ID) > 128 || len(req.Op) > 32 || len(req.Provider) > 128 {
			reply(appComputerFailure("", "invalid request fields"))
			continue
		}
		if ctx.Err() != nil {
			reply(appComputerFailure(req.ID, "computer service stopped"))
			break
		}
		switch req.Op {
		case "authorize":
			reply(s.authorize(req))
		case "cancel":
			if req.Generation <= 0 {
				reply(appComputerFailure(req.ID, "invalid cancellation generation"))
				continue
			}
			s.revoke(req.Generation)
			reply(appComputerReply{ID: req.ID, OK: true})
		default:
			if req.Op == "execute" && !s.allowed(ctx, req) {
				reply(appComputerFailure(req.ID, "generation is not authorized"))
				continue
			}
			select {
			case jobs <- req:
			default:
				reply(appComputerFailure(req.ID, "computer service queue is full"))
			}
		}
	}
	if scanner.Err() != nil && ctx.Err() == nil {
		reply(appComputerFailure("", "request read failed or line exceeds 32768 bytes"))
	}
	s.revoke(0)
	stop()
	close(jobs)
	<-workerDone
	<-watchDone
	if closer, ok := s.backend.(io.Closer); ok {
		_ = closer.Close()
	}
	return writeErr
}

func (s *appComputerService) process(ctx context.Context, req appComputerRequest) appComputerReply {
	if ctx.Err() != nil {
		return appComputerFailure(req.ID, "computer service stopped")
	}
	switch req.Op {
	case "providers", "credentials":
		return s.providers(req)
	case "execute":
		return s.execute(ctx, req)
	case "glass":
		if err := appComputerGlass(req.Command.WindowID, req.Command.Rects); err != nil {
			return appComputerFailure(req.ID, err.Error())
		}
		return appComputerReply{ID: req.ID, OK: true}
	case "foreground":
		if driver, ok := s.backend.(interface{ ForegroundWindow() string }); ok {
			return appComputerReply{ID: req.ID, OK: true, WindowID: driver.ForegroundWindow()}
		}
		return appComputerFailure(req.ID, "foreground observation unavailable")
	case "pos":
		point, err := s.backend.CursorPosition()
		if err != nil {
			return appComputerFailure(req.ID, "cursor position unavailable")
		}
		return appComputerReply{ID: req.ID, OK: true, X: &point.X, Y: &point.Y}
	case "capture":
		return s.capture(ctx, req.ID)
	default:
		return appComputerFailure(req.ID, "unsupported operation")
	}
}

func (s *appComputerService) providers(req appComputerRequest) appComputerReply {
	if s.cfg == nil {
		if s.load == nil {
			return appComputerFailure(req.ID, "provider configuration unavailable")
		}
		cfg, err := s.load()
		if err != nil || cfg == nil || cfg.Config() == nil {
			return appComputerFailure(req.ID, "read-only provider configuration unavailable")
		}
		s.cfg = cfg
	}
	items := make([]appComputerProvider, 0)
	selectedKey := ""
	selectedProtocol := ""
	providers := s.cfg.Config().Providers
	if providers != nil {
		for id, provider := range providers.Seq2() {
			if provider.Disable || provider.OAuthToken != nil || id == "" || len(id) > 128 {
				continue
			}
			var protocol, model, name string
			switch provider.Type {
			case catwalk.TypeGoogle:
				protocol, model, name = "gemini", "gemini-live-1", "Google Gemini"
			case catwalk.TypeOpenAI:
				protocol, model, name = "openai", "gpt-realtime-2.1", "OpenAI"
			default:
				continue
			}
			endpoint, err := s.cfg.Resolve(provider.BaseURL)
			if err != nil || !appComputerOfficialEndpoint(protocol, endpoint) {
				continue
			}
			key, err := s.cfg.Resolve(provider.APIKey)
			if err != nil || strings.TrimSpace(key) == "" || len(key) > 8192 {
				continue
			}
			if provider.Name != "" && len(provider.Name) <= 128 {
				name = provider.Name
			}
			items = append(items, appComputerProvider{ID: id, Name: name, Protocol: protocol, Model: model})
			if id == req.Provider {
				selectedKey, selectedProtocol = key, protocol
			}
		}
	}
	if req.Op == "credentials" {
		if selectedKey == "" {
			return appComputerFailure(req.ID, "provider is not eligible")
		}
		return appComputerReply{ID: req.ID, OK: true, Protocol: selectedProtocol, Key: selectedKey}
	}
	slices.SortFunc(items, func(a, b appComputerProvider) int { return strings.Compare(a.ID, b.ID) })
	return appComputerReply{ID: req.ID, OK: true, Items: &items}
}

func appComputerOfficialEndpoint(protocol, endpoint string) bool {
	endpoint = strings.TrimSuffix(endpoint, "/")
	switch protocol {
	case "gemini":
		return endpoint == "https://generativelanguage.googleapis.com" ||
			endpoint == "https://generativelanguage.googleapis.com/v1" ||
			endpoint == "https://generativelanguage.googleapis.com/v1beta"
	case "openai":
		return endpoint == "https://api.openai.com" || endpoint == "https://api.openai.com/v1"
	default:
		return false
	}
}

func (s *appComputerService) validate(command appComputerInput) error {
	if !utf8.ValidString(command.Text) || utf8.RuneCountInString(command.Text) > 1000 ||
		len(command.Keys) > 4 || command.Count < 0 || command.Count > 2 ||
		command.DX < -10 || command.DX > 10 || command.DY < -10 || command.DY > 10 {
		return errors.New("input exceeds allowed limits")
	}
	if _, err := computer.ParseButton(command.Button); err != nil {
		return errors.New("invalid mouse button")
	}
	for _, key := range command.Keys {
		if !utf8.ValidString(key) || len(key) > 32 {
			return errors.New("invalid key")
		}
	}
	if len(command.Keys) > 0 {
		if _, ok := computer.ResolveKey(command.Keys[len(command.Keys)-1]); !ok {
			return errors.New("invalid key")
		}
		if _, err := computer.ParseModifiers(command.Keys[:len(command.Keys)-1]); err != nil {
			return errors.New("invalid modifier")
		}
	}
	switch command.Op {
	case "move", "click", "double", "drag":
		size, err := s.backend.ScreenSize()
		if err != nil || size.Width <= 0 || size.Height <= 0 {
			return errors.New("screen size unavailable")
		}
		point := func(x, y *int) bool {
			return x != nil && y != nil && computer.ValidatePointIn(size, *x, *y) == nil
		}
		if command.Op == "drag" {
			if !point(command.X1, command.Y1) || !point(command.X2, command.Y2) {
				return errors.New("invalid drag coordinates")
			}
		} else if !point(command.X, command.Y) {
			return errors.New("invalid screen coordinates")
		}
		if (command.Op == "double" || command.Op == "drag") && command.Button != "" && command.Button != "left" {
			return errors.New("operation requires left mouse button")
		}
	case "focus":
		if command.WindowID == "" || computer.ValidateWindowID(command.WindowID) != nil {
			return errors.New("invalid focus target")
		}
	case "scroll", "type":
	case "press":
		if len(command.Keys) == 0 {
			return errors.New("press requires a key")
		}
	default:
		return errors.New("unsupported execute command")
	}
	if command.Count > 1 && command.Op != "click" && command.Op != "press" {
		return errors.New("count is only supported for click and press")
	}
	return nil
}

func (s *appComputerService) execute(ctx context.Context, req appComputerRequest) appComputerReply {
	s.dispatch.Lock()
	defer s.dispatch.Unlock()
	if !s.allowed(ctx, req) {
		return appComputerFailure(req.ID, "generation is not authorized")
	}
	command := req.Command
	if err := s.validate(command); err != nil {
		return appComputerFailure(req.ID, err.Error())
	}
	if !s.allowed(ctx, req) {
		return appComputerFailure(req.ID, "generation is not authorized")
	}
	if req.Mode != "drive" {
		return appComputerReply{ID: req.ID, OK: true, Dry: true}
	}
	// Revocation is atomic and never waits for this native dispatch lock.
	for range max(1, command.Count) {
		if !s.allowed(ctx, req) {
			return appComputerFailure(req.ID, "generation is not authorized")
		}
		var err error
		switch command.Op {
		case "focus":
			driver, ok := s.backend.(computer.AutomationBackend)
			if !ok {
				return appComputerFailure(req.ID, "native focus unavailable")
			}
			_, err = driver.Automation(ctx, computer.AutomationRequest{Action: "focus", WindowID: command.WindowID})
		case "move":
			err = s.backend.MoveTo(*command.X, *command.Y)
		case "click":
			button, _ := computer.ParseButton(command.Button)
			err = s.backend.Click(*command.X, *command.Y, button)
		case "double":
			err = s.backend.DoubleClick(*command.X, *command.Y)
		case "drag":
			err = s.backend.Drag(*command.X1, *command.Y1, *command.X2, *command.Y2)
		case "scroll":
			err = s.backend.Scroll(command.DX, command.DY)
		case "type":
			err = s.backend.TypeText(command.Text)
		case "press":
			keys := command.Keys
			if len(keys) == 1 {
				err = s.backend.KeyPress(keys[0])
			} else {
				err = s.backend.Hotkey(keys[:len(keys)-1], keys[len(keys)-1])
			}
		}
		if err != nil {
			return appComputerFailure(req.ID, "native input failed")
		}
	}
	if !s.allowed(ctx, req) {
		return appComputerFailure(req.ID, "generation was canceled")
	}
	reply := appComputerReply{ID: req.ID, OK: true}
	if driver, ok := s.backend.(interface{ ForegroundWindow() string }); ok {
		reply.WindowID = driver.ForegroundWindow()
	}
	return reply
}

func appComputerValidSize(width, height int) bool {
	return width > 0 && height > 0 && width <= appComputerScreenMax && height <= appComputerScreenMax &&
		int64(width)*int64(height) <= appComputerPixelMax
}

func (s *appComputerService) capture(ctx context.Context, id string) appComputerReply {
	size, err := s.backend.ScreenSize()
	if err != nil || !appComputerValidSize(size.Width, size.Height) {
		return appComputerFailure(id, "screen size unavailable or exceeds capture limits")
	}
	data, err := s.backend.Screenshot()
	at := time.Now().UnixMilli()
	if err != nil {
		return appComputerFailure(id, "screenshot failed")
	}
	if len(data) == 0 || len(data) > appComputerScreenshotMax {
		return appComputerFailure(id, "screenshot exceeds byte limits or is empty")
	}
	metadata, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || !appComputerValidSize(metadata.Width, metadata.Height) {
		return appComputerFailure(id, "invalid PNG or screenshot dimensions exceed limits")
	}
	if metadata.Width != size.Width || metadata.Height != size.Height {
		return appComputerFailure(id, "screen dimensions changed during capture")
	}
	if ctx.Err() != nil {
		return appComputerFailure(id, "computer service stopped")
	}
	frame, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return appComputerFailure(id, "screenshot PNG decode failed")
	}
	width, height := metadata.Width, metadata.Height
	if width > appComputerCaptureWidth {
		height = max(1, int(int64(height)*appComputerCaptureWidth/int64(width)))
		width = appComputerCaptureWidth
		resized := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.ApproxBiLinear.Scale(resized, resized.Bounds(), frame, frame.Bounds(), draw.Src, nil)
		frame = resized
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, frame, &jpeg.Options{Quality: appComputerCaptureQuality}); err != nil {
		return appComputerFailure(id, "screenshot JPEG encode failed")
	}
	if encoded.Len() > appComputerJPEGMax {
		return appComputerFailure(id, "screenshot JPEG exceeds byte limit")
	}
	if ctx.Err() != nil {
		return appComputerFailure(id, "computer service stopped")
	}
	return appComputerReply{
		ID: id, OK: true, Data: base64.StdEncoding.EncodeToString(encoded.Bytes()),
		Width: width, Height: height, ScreenW: size.Width, ScreenH: size.Height, At: at,
	}
}
