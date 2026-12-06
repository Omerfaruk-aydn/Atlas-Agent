package autopsy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMapFramesWithGoCodeGraphAndPathMatching(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n\ngo 1.24\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal", "billing"), 0o755))

	invoiceSrc := `package billing

type Invoice struct {
	Items []int
}

func (inv *Invoice) Total() int {
	sum := 0
	for _, x := range inv.Items {
		sum += x
	}
	return sum
}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "billing", "invoice.go"), []byte(invoiceSrc), 0o644))

	graph, err := BuildGoCodeGraph(context.Background(), root)
	require.NoError(t, err)
	require.NotNil(t, graph)

	raw := `panic: runtime error: invalid memory address or nil pointer dereference

goroutine 1 [running]:
runtime.gopanic(...)
	/usr/local/go/src/runtime/panic.go:770 +0x10
example.com/shop/internal/billing.(*Invoice).Total(0x0)
	/container/build/internal/billing/invoice.go:9 +0x1a`

	inc := ParseIncident(raw)
	require.NoError(t, MapFrames(context.Background(), root, graph, &inc))

	require.Len(t, inc.Frames, 2)
	// First frame is Go runtime stdlib -> must stay external.
	require.False(t, inc.Frames[0].InRepo)
	// Second frame maps cleanly from container path into repo path + symbol.
	require.True(t, inc.Frames[1].InRepo)
	require.Equal(t, "internal/billing/invoice.go", inc.Frames[1].RepoPath)
	require.Contains(t, inc.Frames[1].Symbol, "Total")

	top, ok := inc.TopRepoFrame()
	require.True(t, ok)
	require.Equal(t, "internal/billing/invoice.go", top.RepoPath)
	require.Equal(t, "internal/billing/invoice.go", inc.Signature.TopRepoFile)
}
