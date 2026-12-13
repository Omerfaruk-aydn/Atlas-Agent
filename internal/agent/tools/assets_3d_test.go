package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestAssets3DSearchInfoDownloadAndPathGuard(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/assets":
			_, _ = w.Write([]byte(`{
				"studio_small_09": {"name": "Studio Small 09", "type": 0, "categories": ["studio"], "tags": ["car", "softbox"], "download_count": 500},
				"limestone_wall": {"name": "Limestone Wall", "type": 1, "categories": ["stone"], "tags": ["wall"], "download_count": 300}
			}`))
		case "/files/studio_small_09":
			_, _ = w.Write([]byte(`{
				"hdri": {
					"2k": {"hdr": {"url": "` + srv.URL + `/dl/studio_2k.hdr", "size": 12}}
				}
			}`))
		case "/dl/studio_2k.hdr":
			_, _ = w.Write([]byte("RADIANCE_HDR"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	workDir := t.TempDir()
	tool := NewAssets3DTool(workDir, &Assets3DOptions{BaseURL: srv.URL, Client: srv.Client()})

	run := func(p Assets3DParams) fantasy.ToolResponse {
		b, err := json.Marshal(p)
		require.NoError(t, err)
		resp, err := tool.Run(context.Background(), fantasy.ToolCall{ID: "1", Name: Assets3DToolName, Input: string(b)})
		require.NoError(t, err)
		return resp
	}

	// Search
	searchResp := run(Assets3DParams{Action: "search", Type: "hdris", Query: "studio"})
	require.False(t, searchResp.IsError)
	require.Contains(t, searchResp.Content, "studio_small_09")

	// Info
	infoResp := run(Assets3DParams{Action: "info", AssetID: "studio_small_09"})
	require.False(t, infoResp.IsError)
	require.Contains(t, infoResp.Content, "2k")

	// Download
	dlResp := run(Assets3DParams{Action: "download", AssetID: "studio_small_09", Resolution: "2k"})
	require.False(t, dlResp.IsError)
	require.Contains(t, dlResp.Content, "assets/3d/studio_small_09/env.hdr")
	got, err := os.ReadFile(filepath.Join(workDir, "assets", "3d", "studio_small_09", "env.hdr"))
	require.NoError(t, err)
	require.Equal(t, "RADIANCE_HDR", string(got))

	// Path traversal blocked
	badResp := run(Assets3DParams{Action: "download", AssetID: "studio_small_09", Dest: "../outside"})
	require.True(t, badResp.IsError)
	require.Contains(t, badResp.Content, "inside the workspace")
}
