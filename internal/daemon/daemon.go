package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lock"
)

// State is the loopback endpoint and token written while a daemon runs.
type State struct {
	Addr      string `json:"addr"`
	Token     string `json:"token"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"started_at"`
}

const stateFileName = "daemon.json"

func statePath(dir string) string { return filepath.Join(dir, stateFileName) }

// LoadState reads the daemon endpoint file.
func LoadState(dir string) (*State, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("daemon state directory is required")
	}
	data, err := os.ReadFile(statePath(dir))
	if err != nil {
		return nil, err
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("parse daemon state: %w", err)
	}
	if state.Addr == "" || state.Token == "" {
		return nil, errors.New("daemon state is incomplete")
	}
	return &state, nil
}

// WriteState atomically writes the daemon endpoint file with owner-only
// permissions.
func WriteState(dir string, state State) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := statePath(dir)
	tmp, err := os.CreateTemp(dir, ".daemon-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if err := tmp.Chmod(0o600); err != nil {
		// Windows ignores most permission bits; the file is still user-scoped
		// under the per-user daemon directory.
		_ = err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func removeState(dir, addr string) {
	state, err := LoadState(dir)
	if err != nil {
		return
	}
	if addr == "" || state.Addr == addr {
		_ = os.Remove(statePath(dir))
	}
}

func newToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Config configures a Daemon.
type Config struct {
	Dir            string
	Addr           string
	MaxConcurrent  int
	LeaseDuration  time.Duration
	PollInterval   time.Duration
	Executor       Executor
	RetryDelay     func(attempt int) time.Duration
	Logger         *slog.Logger
	ShutdownGrace  time.Duration
	DisableHTTPLog bool
}

// Daemon owns one daemon state directory: its store, scheduler, loopback API
// server, exclusive lock and endpoint state file.
type Daemon struct {
	dir    string
	addr   string
	store  *Store
	sched  *Scheduler
	token  string
	logger *slog.Logger

	mu        sync.Mutex
	started   bool
	stopped   bool
	ln        net.Listener
	httpSrv   *http.Server
	state     State
	release   func()
	stopOnce  sync.Once
	stopErr   error
	graceDur  time.Duration
	startedAt time.Time
	done      chan struct{}
}

// New prepares a daemon (without starting it).
func New(cfg Config) (*Daemon, error) {
	dir := strings.TrimSpace(cfg.Dir)
	if dir == "" {
		dir = DefaultDir()
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	store, err := Open(abs)
	if err != nil {
		return nil, err
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	exec := cfg.Executor
	if exec == nil {
		exec = &CommandExecutor{LogDir: filepath.Join(store.Dir(), "logs")}
	}
	now := time.Now()
	workerPID := os.Getpid()
	sched, err := NewScheduler(SchedulerOptions{
		Store: store, Executor: exec, MaxConcurrent: cfg.MaxConcurrent,
		LeaseDuration: cfg.LeaseDuration, PollInterval: cfg.PollInterval,
		RetryDelay: cfg.RetryDelay, Logger: logger,
		PID: workerPID, StartedAt: now.UnixMilli(),
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	token, err := newToken()
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	grace := cfg.ShutdownGrace
	if grace <= 0 {
		grace = 10 * time.Second
	}
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	return &Daemon{
		dir: abs, addr: addr, store: store, sched: sched, token: token, logger: logger,
		graceDur: grace, startedAt: now, done: make(chan struct{}),
	}, nil
}

// Dir returns the daemon state directory.
func (d *Daemon) Dir() string { return d.dir }

// Store returns the underlying job store.
func (d *Daemon) Store() *Store { return d.store }

// Scheduler returns the scheduler.
func (d *Daemon) Scheduler() *Scheduler { return d.sched }

// State returns the current endpoint state (valid after Start).
func (d *Daemon) State() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state
}

// Start acquires the exclusive daemon lock, binds the loopback API, publishes
// the endpoint state file and starts scheduling jobs.
func (d *Daemon) Start(ctx context.Context) error {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return errors.New("daemon already started")
	}
	if d.stopped {
		d.mu.Unlock()
		return errors.New("daemon is stopped")
	}
	d.mu.Unlock()

	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return err
	}
	release, err := lock.TryFile(filepath.Join(d.dir, "daemon.lock"))
	if err != nil {
		if errors.Is(err, lock.ErrContended) {
			return fmt.Errorf("another daemon is already running for %s", d.dir)
		}
		return fmt.Errorf("acquire daemon lock: %w", err)
	}

	addr := d.addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := listenLoopback(addr)
	if err != nil {
		release()
		return err
	}
	actualAddr := ln.Addr().String()
	state := State{Addr: actualAddr, Token: d.token, PID: os.Getpid(), StartedAt: d.startedAt.UnixMilli()}
	handler := newAPI(d.sched, d.store, state, func() {
		go func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), d.graceDur+2*time.Second)
			defer cancel()
			_ = d.Stop(stopCtx)
		}()
	})
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	if err := d.sched.Start(context.Background()); err != nil {
		_ = ln.Close()
		release()
		return err
	}
	if err := WriteState(d.dir, state); err != nil {
		_ = d.sched.Stop(context.Background())
		_ = ln.Close()
		release()
		return fmt.Errorf("write daemon state: %w", err)
	}
	d.mu.Lock()
	d.started = true
	d.ln = ln
	d.httpSrv = srv
	d.state = state
	d.release = release
	d.mu.Unlock()

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.logger.Error("Daemon API server stopped", "error", err)
		}
	}()
	d.logger.Info("Atlas daemon started", "addr", actualAddr, "dir", d.dir, "max_concurrent", d.sched.opts.MaxConcurrent)
	return nil
}

func listenLoopback(addr string) (net.Listener, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("daemon addr %q must be host:port: %w", addr, err)
	}
	switch host {
	case "", "127.0.0.1", "localhost", "::1":
	default:
		return nil, fmt.Errorf("daemon API binds loopback only; refusing %q", host)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("listen daemon API on %s: %w", addr, err)
	}
	return ln, nil
}

// Stop shuts the daemon down gracefully. Running jobs are interrupted,
// requeued when attempts remain, and the endpoint state file is removed.
func (d *Daemon) Stop(ctx context.Context) error {
	d.stopOnce.Do(func() {
		d.mu.Lock()
		started := d.started
		srv := d.httpSrv
		addr := d.state.Addr
		rel := d.release
		d.stopped = true
		d.mu.Unlock()

		var errs []error
		if started && d.sched != nil {
			if err := d.sched.Stop(ctx); err != nil {
				errs = append(errs, err)
			}
		}
		if srv != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs = append(errs, err)
			}
			cancel()
		}
		removeState(d.dir, addr)
		if rel != nil {
			rel()
		}
		if d.store != nil {
			if err := d.store.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		d.stopErr = errors.Join(errs...)
		close(d.done)
	})
	return d.stopErr
}

// Done is closed once Stop has finished shutting the daemon down.
func (d *Daemon) Done() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done == nil {
		d.done = make(chan struct{})
	}
	return d.done
}
