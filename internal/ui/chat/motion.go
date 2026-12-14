package chat

import (
	"os"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

// ReduceMotion reports whether transcript animation should freeze. It is
// a package-level switch because chat items are built in many places
// without a shared config handle; the UI layer sets it from the config
// option (and the ATLAS_REDUCE_MOTION env override for quick testing).
var reduceMotion bool

// SetReduceMotion pins the transcript motion mode for this process.
func SetReduceMotion(on bool) { reduceMotion = on }

// ReducedMotion reports the current transcript motion mode.
func ReducedMotion() bool { return reduceMotion }

// motionFrozen reports whether spinners created now should be frozen.
func motionFrozen(sty *styles.Styles) bool {
	return reduceMotion || envReduceMotion()
}

var envReduceMotionCache *bool

func envReduceMotion() bool {
	if envReduceMotionCache != nil {
		return *envReduceMotionCache
	}
	v := false
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ATLAS_REDUCE_MOTION"))) {
	case "1", "true", "yes", "on":
		v = true
	}
	envReduceMotionCache = &v
	return v
}
