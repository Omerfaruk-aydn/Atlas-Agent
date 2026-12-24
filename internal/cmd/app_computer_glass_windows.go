//go:build windows

package cmd

import (
	"errors"
	"os"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

func appComputerGlass(windowID string, shapes []appComputerGlassRect) error {
	id, err := strconv.ParseUint(windowID, 10, 64)
	if err != nil || id == 0 {
		return errors.New("invalid glass window")
	}
	user := windows.NewLazySystemDLL("user32.dll")
	var pid uint32
	user.NewProc("GetWindowThreadProcessId").Call(uintptr(id), uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getppid()) {
		return errors.New("glass window is not owned by the desktop app")
	}
	var rect struct{ Left, Top, Right, Bottom int32 }
	user.NewProc("GetWindowRect").Call(uintptr(id), uintptr(unsafe.Pointer(&rect)))
	width, height := rect.Right-rect.Left, rect.Bottom-rect.Top
	if width <= 0 || height <= 0 || width > 4096 || height > 4096 || len(shapes) > 24 {
		return errors.New("invalid glass dimensions")
	}
	if len(shapes) == 0 {
		shapes = []appComputerGlassRect{{Width: int(width), Height: int(height), Radius: 24}}
	}
	gdi := windows.NewLazySystemDLL("gdi32.dll")
	region, _, _ := gdi.NewProc("CreateRectRgn").Call(0, 0, 0, 0)
	if region == 0 {
		return errors.New("glass region unavailable")
	}
	defer func() {
		if region != 0 {
			gdi.NewProc("DeleteObject").Call(region)
		}
	}()
	for _, shape := range shapes {
		if shape.X < 0 || shape.Y < 0 || shape.Width <= 0 || shape.Height <= 0 || shape.Width > int(width)-shape.X || shape.Height > int(height)-shape.Y || shape.Radius < 0 || shape.Radius > 1024 {
			return errors.New("invalid glass shape")
		}
		part, _, _ := gdi.NewProc("CreateRoundRectRgn").Call(uintptr(shape.X), uintptr(shape.Y), uintptr(shape.X+shape.Width+1), uintptr(shape.Y+shape.Height+1), uintptr(shape.Radius*2), uintptr(shape.Radius*2))
		if part == 0 {
			return errors.New("glass shape unavailable")
		}
		combined, _, _ := gdi.NewProc("CombineRgn").Call(region, region, part, 2)
		gdi.NewProc("DeleteObject").Call(part)
		if combined == 0 {
			return errors.New("glass region could not be combined")
		}
	}
	applied, _, _ := user.NewProc("SetWindowRgn").Call(uintptr(id), region, 1)
	if applied == 0 {
		return errors.New("glass region could not be applied")
	}
	region = 0
	proc := user.NewProc("SetWindowCompositionAttribute")
	if proc.Find() != nil {
		return errors.New("native glass is unavailable")
	}
	accent := struct {
		State, Flags int32
		Color        uint32
		Animation    int32
	}{State: 4, Flags: 2, Color: 0xa0f7f5f0}
	data := struct {
		Attribute int32
		Padding   int32
		Data      unsafe.Pointer
		Size      uintptr
	}{Attribute: 19, Data: unsafe.Pointer(&accent), Size: unsafe.Sizeof(accent)}
	ok, _, _ := proc.Call(uintptr(id), uintptr(unsafe.Pointer(&data)))
	if ok == 0 {
		return errors.New("native glass could not be applied")
	}
	return nil
}
