// Package localserver provides shared local Atlas server discovery, host URL
// parsing, transport dialing (Windows named pipe, Unix domain socket, TCP),
// read-only bearer token lookup, and a lightweight typed HTTP client for swarm
// control. It is a leaf package so internal/server, internal/agent, and
// internal/voice/service can share it without import cycles.
package localserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
)

// DummyHost is used to satisfy http.Client's host requirement when talking
// over a named pipe or Unix domain socket.
const DummyHost = "api.atlas.localhost"

// MaxUnixSocketPathLen is the maximum length of a Unix domain socket path.
// macOS sun_path is 104 bytes; Linux allows 108.
const MaxUnixSocketPathLen = 104

func socketDir() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return dir
	}
	return os.TempDir()
}

// ParseHostURL parses a host URL (npipe://, unix://, or tcp://) into a
// *url.URL.
func ParseHostURL(host string) (*url.URL, error) {
	scheme, addr, ok := strings.Cut(host, "://")
	if !ok {
		return nil, fmt.Errorf("invalid host format: %s", host)
	}
	var basePath string
	if scheme == "tcp" {
		parsed, err := url.Parse("tcp://" + addr)
		if err != nil {
			return nil, fmt.Errorf("invalid tcp address: %v", err)
		}
		addr = parsed.Host
		basePath = parsed.Path
	}
	return &url.URL{
		Scheme: scheme,
		Host:   addr,
		Path:   basePath,
	}, nil
}

// DefaultHost returns the default local Atlas server address: a Windows named
// pipe on Windows, or a Unix domain socket in XDG_RUNTIME_DIR/TempDir on
// POSIX systems.
func DefaultHost() string {
	sock := "atlas.sock"
	usr, err := user.Current()
	if err == nil && usr.Uid != "" {
		sock = fmt.Sprintf("Atlas-Agent-%s.sock", usr.Uid)
	}
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("npipe:////./pipe/%s", sock)
	}
	path := filepath.Join(socketDir(), sock)
	if len(path) > MaxUnixSocketPathLen {
		path = filepath.Join("/tmp", sock)
	}
	return "unix://" + path
}

// ConfiguredHost returns ATLAS_HOST if set, otherwise DefaultHost.
func ConfiguredHost() string {
	if h := strings.TrimSpace(os.Getenv("ATLAS_HOST")); h != "" {
		return h
	}
	return DefaultHost()
}

// IsLoopbackHost reports whether host is localhost or a loopback IP address.
func IsLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// TokenDir returns the directory storing per-port loopback server auth tokens.
func TokenDir() string {
	return filepath.Join(config.GlobalWorkspaceDir(), "server-auth")
}

// TokenPath returns the private token file path for a loopback TCP port.
func TokenPath(port string) string {
	sum := sha256.Sum256([]byte(port))
	return filepath.Join(TokenDir(), hex.EncodeToString(sum[:16])+".token")
}

// ReadToken performs a read-only lookup of the bearer token for network and
// address. ATLAS_SERVER_TOKEN takes precedence; otherwise, for loopback TCP
// connections, it reads the per-port token file without creating it. Missing
// files return "", nil.
func ReadToken(network, address string) (string, error) {
	if token := os.Getenv("ATLAS_SERVER_TOKEN"); token != "" {
		return token, nil
	}
	if !strings.HasPrefix(network, "tcp") {
		return "", nil
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", nil
	}
	if !IsLoopbackHost(host) {
		return "", nil
	}
	path := TokenPath(port)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return "", errors.New("local server credential file is not private")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(data) != 64 {
		return "", errors.New("invalid local server credential")
	}
	if _, err := hex.DecodeString(string(data)); err != nil {
		return "", errors.New("invalid local server credential")
	}
	return string(data), nil
}

// Dial opens a connection to the local server using network ("npipe", "unix",
// or "tcp") and addr, with localhost -> 127.0.0.1 / ::1 fallback for TCP.
func Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	switch network {
	case "npipe":
		pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return dialPipe(pctx, addr)
	case "unix":
		return d.DialContext(ctx, "unix", addr)
	default:
		if host, port, err := net.SplitHostPort(addr); err == nil && strings.EqualFold(host, "localhost") {
			if conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", port)); err == nil {
				return conn, nil
			}
			return d.DialContext(ctx, "tcp", net.JoinHostPort("::1", port))
		}
		return d.DialContext(ctx, "tcp", addr)
	}
}
