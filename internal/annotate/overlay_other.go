//go:build !windows

package annotate

func newPlatformOverlay() (platformOverlay, error) {
	return nil, ErrUnsupportedPlatform
}

func platformBounds() (Rect, error) {
	return Rect{}, ErrUnsupportedPlatform
}
