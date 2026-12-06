package designstudio

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/designsync"
	"github.com/stretchr/testify/require"
)

func TestDesignSyncHandlers(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	store := design.NewStore(root)
	doc := design.New("Demo")
	txt := "Hello"
	doc.Pages[0].Children = []*design.Node{
		{
			ID: "n1", Type: design.TypeText, Name: "Heading", Width: 200, Height: 30, Text: &txt,
			Fills: []design.Paint{{Type: "solid", Color: "#111111"}},
		},
	}
	_, err := store.Save("demo", doc, "", true)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(`<p data-atlas-id="n1" class="h">Hello</p>`+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "style.css"), []byte(".h {\n  color: #111111;\n}\n"), 0o644))

	// Unlinked status.
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/design/sync/status?name=demo", nil)
	DesignSyncStatus(rec, req, root)
	require.Equal(t, http.StatusOK, rec.Code)
	var status designsync.StatusReport
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	require.False(t, status.Linked)
	require.Equal(t, "unlinked", status.State)

	// Link via engine, then check status and pull via HTTP.
	_, err = designsync.NewEngine(root).Link(designsync.LinkOptions{
		DesignFile: "demo",
		Files:      []string{"index.html", "style.css"},
	})
	require.NoError(t, err)

	rec = httptest.NewRecorder()
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/design/sync/status?name=demo", nil)
	DesignSyncStatus(rec, req, root)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	require.True(t, status.Linked)
	require.Equal(t, "synced", status.State)

	// Pull endpoint.
	body := bytes.NewBufferString(`{"name":"demo"}`)
	rec = httptest.NewRecorder()
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/design/sync/pull", body)
	DesignSyncPull(rec, req, root)
	require.Equal(t, http.StatusOK, rec.Code)

	// Artifact endpoint refuses path outside contracts dir.
	rec = httptest.NewRecorder()
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/design/sync/artifact?path=index.html", nil)
	DesignSyncArtifact(rec, req, root)
	require.Equal(t, http.StatusForbidden, rec.Code)
}
