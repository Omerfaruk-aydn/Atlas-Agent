package mobile

import (
	"encoding/base64"
	"fmt"
	"mime"
	"strings"
	"sync"

	"rsc.io/qr"
)

var manifestTypeOnce sync.Once

// registerManifestType teaches Go's MIME table the .webmanifest type. It runs
// when the mobile gateway is built, not in init: the first MIME call loads the
// system table (the registry on Windows), which would otherwise be paid on
// every start of the CLI.
func registerManifestType() {
	manifestTypeOnce.Do(func() {
		_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	})
}

// QRLines renders text as a QR code using Unicode half blocks, two modules
// per character row, with the quiet zone the spec requires. Dark modules
// are drawn as spaces on a light background by the caller's style, so the
// code scans on both light and dark terminals.
func QRLines(text string) ([]string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	const quiet = 2
	n := code.Size
	black := func(x, y int) bool {
		if x < 0 || y < 0 || x >= n || y >= n {
			return false
		}
		return code.Black(x, y)
	}
	var lines []string
	for y := -quiet; y < n+quiet; y += 2 {
		var b strings.Builder
		for x := -quiet; x < n+quiet; x++ {
			top, bottom := black(x, y), black(x, y+1)
			switch {
			case top && bottom:
				b.WriteRune(' ')
			case top:
				b.WriteRune('▄')
			case bottom:
				b.WriteRune('▀')
			default:
				b.WriteRune('█')
			}
		}
		lines = append(lines, b.String())
	}
	return lines, nil
}

// QRSVG renders text as a crisp, self-contained SVG QR code with a 2-module
// quiet zone so it can be displayed in web and desktop UIs.
func QRSVG(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 2
	n := code.Size
	size := n + quiet*2
	var path strings.Builder
	for y := range n {
		for x := range n {
			if code.Black(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	return fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#ffffff"/><path fill="#000000" d="%s"/></svg>`,
		size, size, size, size, path.String(),
	), nil
}

// QRDataURL renders text as a base64-encoded SVG data URL suitable for <img src>.
func QRDataURL(text string) (string, error) {
	svg, err := QRSVG(text)
	if err != nil {
		return "", err
	}
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)), nil
}
