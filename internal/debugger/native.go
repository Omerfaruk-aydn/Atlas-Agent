package debugger

import (
	"context"
	"errors"
	"net"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/nativedbg"
)

func nativeLaunchConfig(spec LaunchSpec) nativedbg.LaunchConfig {
	return nativedbg.LaunchConfig{
		Kind:      string(spec.Kind),
		Request:   spec.Request,
		Dir:       spec.Dir,
		Arguments: spec.Arguments,
		PID:       spec.PID,
	}
}

// startNativeSession tries to run spec on Atlas's built-in debug engine. The
// bool result reports whether a built-in backend exists for this target; when
// it is false the caller keeps the external adapter guidance. Errors from a
// backend that did start (build failures, launch errors) are returned with
// used == true.
func startNativeSession(ctx context.Context, opts Options, spec LaunchSpec) (*Session, bool, error) {
	// Built-in backends serve a single session; js-debug's child-session
	// protocol (ExpectChild) is not used.
	spec.ExpectChild = false
	cfg := nativeLaunchConfig(spec)
	backend, err := nativedbg.New(cfg, nativedbg.Options{
		PythonPath: opts.PythonPath,
		NodePath:   opts.NodePath,
	})
	if err != nil {
		if errors.Is(err, nativedbg.ErrUnsupported) {
			return nil, false, nil
		}
		return nil, true, err
	}
	clientConn, serverConn := net.Pipe()
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = nativedbg.Serve(context.Background(), serverConn, backend, cfg)
	}()
	s := newSession(clientConn, opts.withDefaults(), spec)
	switch spec.Kind {
	case KindGo:
		s.adapterLabel = "built-in native debugger (no external adapter needed)"
	case KindPython:
		s.adapterLabel = "built-in Python tracer (no debugpy needed)"
	case KindNode:
		s.adapterLabel = "built-in Node inspector (no js-debug needed)"
	}
	if err := s.launch(ctx); err != nil {
		s.Close()
		<-serveDone
		return nil, true, err
	}
	return s, true, nil
}

// NativeStatus reports whether a built-in backend can serve kind, for
// diagnostics alongside external adapter checks.
func NativeStatus(kind Kind, opts Options, spec LaunchSpec) (string, bool) {
	cfg := nativeLaunchConfig(spec)
	if cfg.Kind == "" {
		cfg.Kind = string(kind)
	}
	if cfg.Dir == "" {
		cfg.Dir = "."
	}
	if cfg.Arguments == nil {
		cfg.Arguments = map[string]any{}
	}
	switch kind {
	case KindGo:
		if cfg.Request == "" {
			cfg.Request = "launch"
		}
	case KindPython, KindNode:
		if cfg.Request == "" {
			cfg.Request = "launch"
		}
	}
	_, err := nativedbg.New(cfg, nativedbg.Options{PythonPath: opts.PythonPath, NodePath: opts.NodePath})
	if err != nil {
		return "", false
	}
	return "built-in native adapter", true
}
