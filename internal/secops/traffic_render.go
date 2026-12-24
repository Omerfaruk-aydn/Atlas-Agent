package secops

import (
	"fmt"
	"strings"
)

// RenderTrafficLogMarkdown renders a persisted proxy traffic log for
// terminals, tools and reports. Bodies and headers are already redacted when
// recorded.
func RenderTrafficLogMarkdown(log TrafficLog, limit int) string {
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Traffic log %s\n\n", log.ID)
	fmt.Fprintf(&b, "- **Listen:** %s\n", log.Listen)
	fmt.Fprintf(&b, "- **Started:** %s\n", log.StartedAt.UTC().Format("2006-01-02T15:04:05Z"))
	if !log.FinishedAt.IsZero() {
		fmt.Fprintf(&b, "- **Finished:** %s\n", log.FinishedAt.UTC().Format("2006-01-02T15:04:05Z"))
	}
	fmt.Fprintf(&b, "- **Requests:** %d\n", len(log.Records))
	if log.Dropped > 0 {
		fmt.Fprintf(&b, "- **Dropped (limit reached):** %d\n", log.Dropped)
	}
	shown := len(log.Records)
	if shown > limit {
		shown = limit
	}
	fmt.Fprintf(&b, "\n## Requests (%d shown of %d)\n\n", shown, len(log.Records))
	for _, record := range log.Records[:shown] {
		if record.Blocked {
			fmt.Fprintf(&b, "### [blocked] %s %s\n\n- **Scope:** %s\n\n", record.Method, record.URL, record.BlockReason)
			continue
		}
		fmt.Fprintf(&b, "### %s %s\n\n", record.Method, record.URL)
		if record.Error != "" {
			fmt.Fprintf(&b, "- **Error:** %s\n", record.Error)
		} else {
			fmt.Fprintf(&b, "- **Status:** %d — %d bytes — %dms\n", record.Status, record.RespBytes, record.DurationMS)
		}
		if record.ReqBody != "" {
			fmt.Fprintf(&b, "\nRequest body:\n\n```\n%s\n```\n", truncateText(record.ReqBody, 1200))
		}
		if record.RespBody != "" {
			fmt.Fprintf(&b, "\nResponse body:\n\n```\n%s\n```\n", truncateText(record.RespBody, 1800))
		}
		b.WriteString("\n")
	}
	if len(log.Records) > shown {
		fmt.Fprintf(&b, "... and %d more request(s).\n", len(log.Records)-shown)
	}
	return b.String()
}
