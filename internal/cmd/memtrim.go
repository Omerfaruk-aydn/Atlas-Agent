package cmd

import (
	"context"
	"log/slog"
	"os"
	"runtime"
	rdebug "runtime/debug"
	"strings"
	"time"
)

const (
	// memTrimEvery is how often the idle check runs. A process has to look
	// idle on two checks in a row before pages are returned, so a burst of
	// work is never interrupted by a collection.
	memTrimEvery = 30 * time.Second
	// memTrimStable is how much the live heap may move between two checks and
	// still count as idle.
	memTrimStable = 8 << 20
	// memTrimMinIdle is the least idle heap worth the collection.
	memTrimMinIdle = 16 << 20
)

func memTrimDisabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("ATLAS_APP_MEMTRIM")))
	return v == "0" || v == "off" || v == "false"
}

func heapDrift(a, b uint64) uint64 {
	if a > b {
		return a - b
	}
	return b - a
}

// startMemTrim returns freed Go heap pages to the OS once the process has
// been idle for a while. Both the desktop gateway and the shared server are
// long-lived and mostly idle between turns; the runtime keeps released spans
// mapped until a scavenge, so after startup bursts they hold tens of
// megabytes more than their live heap. ATLAS_APP_MEMTRIM=0 disables it.
func startMemTrim(ctx context.Context, logger *slog.Logger) {
	if memTrimDisabled() {
		return
	}
	go func() {
		ticker := time.NewTicker(memTrimEvery)
		defer ticker.Stop()
		var previousInuse uint64
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				var ms runtime.MemStats
				runtime.ReadMemStats(&ms)
				if previousInuse == 0 || heapDrift(ms.HeapInuse, previousInuse) > memTrimStable {
					previousInuse = ms.HeapInuse
					continue
				}
				previousInuse = ms.HeapInuse
				if ms.HeapIdle-ms.HeapReleased < memTrimMinIdle {
					continue
				}
				rdebug.FreeOSMemory()
				if logger != nil {
					logger.Debug("Returned idle Go heap to the OS", "heap_inuse_mb", ms.HeapInuse>>20, "heap_idle_mb", ms.HeapIdle>>20)
				}
			}
		}
	}()
}
