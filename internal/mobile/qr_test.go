package mobile

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQRSVGAndDataURL(t *testing.T) {
	t.Parallel()

	svg, err := QRSVG("https://127.0.0.1:8443/?pair=abc123")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(svg, "<svg "))
	require.Contains(t, svg, `shape-rendering="crispEdges"`)
	require.Contains(t, svg, `<rect width="`)
	require.Contains(t, svg, `<path fill="#000000" d="M`)
	require.True(t, strings.HasSuffix(svg, "</svg>"))

	dataURL, err := QRDataURL("https://127.0.0.1:8443/?pair=abc123")
	require.NoError(t, err)
	const prefix = "data:image/svg+xml;base64,"
	require.True(t, strings.HasPrefix(dataURL, prefix))
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err)
	require.Equal(t, svg, string(decoded))
}
