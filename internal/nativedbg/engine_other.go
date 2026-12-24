//go:build (!windows || !amd64) && (!linux || (!amd64 && !arm64))

package nativedbg

import "errors"

// newGoEngine reports that the native Go debugger is not implemented for
// this platform/architecture combination. Supported targets are Windows x64
// and Linux amd64/arm64; other platforms fall back to external adapter
// guidance from the debugger package.
func newGoEngine() (goEngine, error) {
	return nil, errors.New("the built-in Go debugger is available on Windows x64 and Linux amd64/arm64 only")
}

func nativeProcessImage(pid int) (string, error) {
	return "", errors.New("process image lookup is not supported on this platform")
}
