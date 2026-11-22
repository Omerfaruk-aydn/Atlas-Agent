package tools

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// The rewrite guard stops the most expensive way to change a large file:
// regenerating all of it with write when only a few parts change. Output
// tokens cost several times input tokens, and a full rewrite also risks
// dropping content by accident. The first such write is refused with the
// size of the real change; a second write to the same file soon after is
// accepted, so a deliberate full replacement is never blocked.

const (
	// rewriteMinBytes is the smallest existing file the guard protects.
	rewriteMinBytes = 12 << 10
	// rewriteKeptShare is the share of unchanged lines above which a full
	// rewrite is treated as an edit in disguise.
	rewriteKeptShare = 0.6
	// rewriteInsistWindow is how long a refused rewrite may be repeated
	// and go through.
	rewriteInsistWindow = 15 * time.Minute
)

type rewriteGuardKey struct{}

// WithRewriteGuard enables the rewrite guard for tool calls made with ctx.
func WithRewriteGuard(ctx context.Context) context.Context {
	return context.WithValue(ctx, rewriteGuardKey{}, true)
}

var rewriteRefusals sync.Map // session + path -> time of the refusal

// checkRewrite returns a refusal for a write that would regenerate most of
// a large existing file unchanged, or "" when the write may proceed.
func checkRewrite(ctx context.Context, sessionID, path, old string, additions, removals int) string {
	if on, _ := ctx.Value(rewriteGuardKey{}).(bool); !on || len(old) < rewriteMinBytes {
		return ""
	}
	lines := strings.Count(old, "\n") + 1
	kept := float64(lines-removals) / float64(lines)
	if kept < rewriteKeptShare {
		return ""
	}
	key := sessionID + "\x00" + path
	if at, ok := rewriteRefusals.Load(key); ok && time.Since(at.(time.Time)) < rewriteInsistWindow {
		rewriteRefusals.Delete(key)
		return ""
	}
	rewriteRefusals.Store(key, time.Now())
	return fmt.Sprintf("Not written: %s already has %d lines (%d KB) and this write keeps %.0f%% of them, changing only %d added and %d removed lines. Regenerating the whole file costs far more output and can drop content by accident. Make the change with edit or multiedit on the parts that differ instead. If replacing the entire file is really intended, call write again with the same path and it will go through.",
		path, lines, len(old)>>10, kept*100, additions, removals)
}
