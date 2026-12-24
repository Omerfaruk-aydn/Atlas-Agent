package nativedbg

import (
	"strings"
)

// New builds the built-in backend for a launch configuration. It returns an
// error wrapping ErrUnsupported when the configuration needs an external
// adapter.
func New(cfg LaunchConfig, opts Options) (Backend, error) {
	switch strings.ToLower(cfg.Kind) {
	case "go":
		return newGoBackend(cfg, opts)
	case "python":
		return newPythonBackend(cfg, opts)
	case "node":
		return newNodeBackend(cfg, opts)
	default:
		return nil, ErrUnsupported
	}
}
