//go:build windows

package annotate

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/activity"
)

var (
	annotateUser32   = syscall.NewLazyDLL("user32.dll")
	annotateGDI32    = syscall.NewLazyDLL("gdi32.dll")
	annotateKernel32 = syscall.NewLazyDLL("kernel32.dll")
	annotateClassSeq atomic.Uint64
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020
	wsExToolWindow  = 0x00000080
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000
	wsPopup         = 0x80000000

	wdaExcludeFromCapture = 0x00000011

	swHide           = 0
	swShowNoActivate = 4

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010
	swpShowWindow = 0x0040

	ulwAlpha = 2
)

type annotatePoint struct{ X, Y int32 }

type annotateMessage struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   annotatePoint
	Private uint32
}

type annotateWndClass struct {
	Size, Style                        uint32
	Procedure                          uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}

type annotateBitmapInfoHeader struct {
	Size                         uint32
	Width, Height                int32
	Planes, BitCount             uint16
	Compression, ImageSize       uint32
	XPelsPerMeter, YPelsPerMeter int32
	ColorsUsed, ColorsImportant  uint32
}

// annotateWndProc keeps the overlay click-through and focusless and ignores
// background erasure, matching the activity overlay surfaces.
var annotateWndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case 0x0084: // WM_NCHITTEST -> HTTRANSPARENT
		return ^uintptr(0)
	case 0x0021: // WM_MOUSEACTIVATE -> MA_NOACTIVATE
		return 3
	case 0x0014: // WM_ERASEBKGND
		return 1
	}
	result, _, _ := annotateUser32.NewProc("DefWindowProcW").Call(hwnd, uintptr(msg), wparam, lparam)
	return result
})

// platformBounds reports the virtual screen dimensions in physical pixels.
// The coordinate origin is the top-left of the full virtual-screen capture,
// matching screenshots and pointer coordinates from internal/computer.
func platformBounds() (Rect, error) {
	w := systemMetric(smCXVirtualScreen)
	h := systemMetric(smCYVirtualScreen)
	if w <= 0 || h <= 0 {
		return Rect{}, fmt.Errorf("annotate: unexpected virtual screen size %dx%d", w, h)
	}
	return Rect{X: 0, Y: 0, Width: w, Height: h}, nil
}

func systemMetric(index int) int {
	r, _, _ := annotateUser32.NewProc("GetSystemMetrics").Call(uintptr(index))
	return int(int32(r))
}

type overlayOp uint8

const (
	opShow overlayOp = iota
	opHide
	opClose
)

type overlayRequest struct {
	op     overlayOp
	img    *image.RGBA
	bounds Rect
	reply  chan error
}

type windowsOverlay struct {
	requests  chan overlayRequest
	done      chan struct{}
	closeOnce sync.Once
}

func newPlatformOverlay() (platformOverlay, error) {
	o := &windowsOverlay{
		requests: make(chan overlayRequest),
		done:     make(chan struct{}),
	}
	ready := make(chan error, 1)
	go o.loop(ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return o, nil
}

func (o *windowsOverlay) show(img *image.RGBA, bounds Rect) error {
	return o.request(overlayRequest{op: opShow, img: img, bounds: bounds})
}

func (o *windowsOverlay) hide() error {
	return o.request(overlayRequest{op: opHide})
}

func (o *windowsOverlay) close() error {
	o.closeOnce.Do(func() {
		req := overlayRequest{op: opClose, reply: make(chan error, 1)}
		select {
		case o.requests <- req:
			<-req.reply
		case <-o.done:
		}
		<-o.done
	})
	return nil
}

func (o *windowsOverlay) request(req overlayRequest) error {
	req.reply = make(chan error, 1)
	select {
	case o.requests <- req:
	case <-o.done:
		return errors.New("annotate: overlay is closed")
	}
	select {
	case err := <-req.reply:
		return err
	case <-o.done:
		select {
		case err := <-req.reply:
			return err
		default:
			return errors.New("annotate: overlay closed")
		}
	}
}

// loop owns the overlay window on a single OS thread. The window is created
// hidden and only shows while annotations are active.
func (o *windowsOverlay) loop(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(o.done)

	if dpi := annotateUser32.NewProc("SetThreadDpiAwarenessContext"); dpi.Find() == nil {
		previous, _, _ := dpi.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
		if previous != 0 {
			defer dpi.Call(previous)
		}
	}

	className, err := syscall.UTF16PtrFromString(
		fmt.Sprintf("AtlasAgentAnnotationOverlay%d", annotateClassSeq.Add(1)),
	)
	if err != nil {
		ready <- err
		return
	}
	instance, _, _ := annotateKernel32.NewProc("GetModuleHandleW").Call(0)
	class := annotateWndClass{
		Procedure: annotateWndProc,
		Instance:  instance,
		Name:      className,
	}
	class.Size = uint32(unsafe.Sizeof(class))
	atom, _, _ := annotateUser32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		ready <- errors.New("annotate: RegisterClassExW failed")
		return
	}
	defer annotateUser32.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(className)), instance)

	exStyle := uintptr(wsExTopmost | wsExToolWindow | wsExTransparent | wsExLayered | wsExNoActivate)
	hwnd, _, _ := annotateUser32.NewProc("CreateWindowExW").Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		wsPopup,
		0, 0, 1, 1,
		0, 0, instance, 0,
	)
	if hwnd == 0 {
		ready <- errors.New("annotate: CreateWindowExW failed")
		return
	}
	activity.RegisterOverlayWindow(hwnd)

	var surface dibSurface
	defer func() {
		surface.close()
		activity.UnregisterOverlayWindow(hwnd)
		annotateUser32.NewProc("DestroyWindow").Call(hwnd)
	}()
	ready <- nil

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	visible := false
	var tick <-chan time.Time
	for {
		select {
		case req := <-o.requests:
			var showErr error
			switch req.op {
			case opShow:
				showErr = applyOverlay(hwnd, &surface, req.img, req.bounds)
				if showErr == nil {
					visible = true
				}
			case opHide:
				annotateUser32.NewProc("ShowWindow").Call(hwnd, swHide)
				visible = false
			case opClose:
				annotateUser32.NewProc("ShowWindow").Call(hwnd, swHide)
			}
			req.reply <- showErr
			if req.op == opClose {
				return
			}
			if visible {
				tick = ticker.C
			} else {
				tick = nil
			}
		case <-tick:
			pumpOverlayMessages()
		}
	}
}

func pumpOverlayMessages() {
	var message annotateMessage
	for {
		ok, _, _ := annotateUser32.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 1)
		if ok == 0 {
			return
		}
		annotateUser32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&message)))
		annotateUser32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&message)))
	}
}

func applyOverlay(hwnd uintptr, surface *dibSurface, img *image.RGBA, bounds Rect) error {
	if bounds.Width <= 0 || bounds.Height <= 0 {
		return fmt.Errorf("invalid overlay bounds %dx%d", bounds.Width, bounds.Height)
	}
	if img == nil || img.Bounds().Dx() != bounds.Width || img.Bounds().Dy() != bounds.Height {
		return errors.New("rendered image does not match overlay bounds")
	}
	if err := surface.ensure(bounds.Width, bounds.Height); err != nil {
		return err
	}
	surface.blit(img)

	// The overlay window is placed at the native origin of the virtual
	// screen, which is negative when a monitor sits left of or above the
	// primary display, while coordinates stay relative to the capture.
	position := annotatePoint{X: int32(systemMetric(smXVirtualScreen)), Y: int32(systemMetric(smYVirtualScreen))}
	size := annotatePoint{X: int32(bounds.Width), Y: int32(bounds.Height)}
	origin := annotatePoint{}
	blend := uint32(0x01ff0000) // AC_SRC_OVER, alpha 255, AC_SRC_ALPHA.
	ok, _, callErr := annotateUser32.NewProc("UpdateLayeredWindow").Call(
		hwnd, 0,
		uintptr(unsafe.Pointer(&position)),
		uintptr(unsafe.Pointer(&size)),
		surface.dc,
		uintptr(unsafe.Pointer(&origin)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ulwAlpha,
	)
	if ok == 0 {
		return fmt.Errorf("UpdateLayeredWindow failed: %v", callErr)
	}
	// Keep the guide above normal windows without stealing activation. On
	// Windows 10 layered UpdateLayeredWindow surfaces may not honor capture
	// exclusion; the attempt is best effort.
	annotateUser32.NewProc("SetWindowDisplayAffinity").Call(hwnd, wdaExcludeFromCapture)
	annotateUser32.NewProc("ShowWindow").Call(hwnd, swShowNoActivate)
	annotateUser32.NewProc("SetWindowPos").Call(
		hwnd, ^uintptr(0), 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoActivate|swpShowWindow,
	)
	return nil
}

// dibSurface is a top-down 32bpp premultiplied BGRA DIB selected into a
// memory DC for UpdateLayeredWindow.
type dibSurface struct {
	dc, bitmap, old uintptr
	w, h            int
	pixels          []byte
}

func (s *dibSurface) ensure(width, height int) error {
	if s.dc != 0 && s.w == width && s.h == height {
		return nil
	}
	s.close()
	dc, _, _ := annotateGDI32.NewProc("CreateCompatibleDC").Call(0)
	if dc == 0 {
		return errors.New("CreateCompatibleDC failed")
	}
	info := annotateBitmapInfoHeader{
		Width:       int32(width),
		Height:      -int32(height),
		Planes:      1,
		BitCount:    32,
		Compression: 0,
	}
	info.Size = uint32(unsafe.Sizeof(info))
	var bits unsafe.Pointer
	bitmap, _, _ := annotateGDI32.NewProc("CreateDIBSection").Call(
		dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0,
	)
	if bitmap == 0 || bits == nil {
		if bitmap != 0 {
			annotateGDI32.NewProc("DeleteObject").Call(bitmap)
		}
		annotateGDI32.NewProc("DeleteDC").Call(dc)
		return errors.New("CreateDIBSection failed")
	}
	old, _, _ := annotateGDI32.NewProc("SelectObject").Call(dc, bitmap)
	if old == 0 || old == ^uintptr(0) {
		annotateGDI32.NewProc("DeleteObject").Call(bitmap)
		annotateGDI32.NewProc("DeleteDC").Call(dc)
		return errors.New("SelectObject failed")
	}
	s.dc, s.bitmap, s.old = dc, bitmap, old
	s.w, s.h = width, height
	s.pixels = unsafe.Slice((*byte)(bits), width*height*4)
	return nil
}

func (s *dibSurface) blit(img *image.RGBA) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	for y := range h {
		src := img.Pix[y*img.Stride : y*img.Stride+w*4]
		dst := s.pixels[y*s.w*4 : (y+1)*s.w*4]
		for x := range w {
			i := x * 4
			// RGBA premultiplied -> BGRA premultiplied.
			dst[i+0] = src[i+2]
			dst[i+1] = src[i+1]
			dst[i+2] = src[i+0]
			dst[i+3] = src[i+3]
		}
	}
	annotateGDI32.NewProc("GdiFlush").Call()
}

func (s *dibSurface) close() {
	if s.dc != 0 {
		annotateGDI32.NewProc("SelectObject").Call(s.dc, s.old)
		annotateGDI32.NewProc("DeleteObject").Call(s.bitmap)
		annotateGDI32.NewProc("DeleteDC").Call(s.dc)
	}
	*s = dibSurface{}
}
