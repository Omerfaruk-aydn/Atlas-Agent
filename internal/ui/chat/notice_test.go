package chat

import (
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

func TestNoticeItemShowsLabelAndFirstLineOnly(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	n := NewNoticeItem(&sty, "notice-1", "Queued", "first line\nsecond line")

	if n.ID() != "notice-1" {
		t.Fatalf("ID() = %q", n.ID())
	}
	if !n.Finished() {
		t.Fatal("a notice is finished immediately")
	}
	out := n.Render(80)
	if !strings.Contains(out, "Queued") || !strings.Contains(out, "first line") {
		t.Fatalf("notice missing label or first line: %q", out)
	}
	if strings.Contains(out, "second line") {
		t.Fatalf("notice must show only the first line: %q", out)
	}
}
