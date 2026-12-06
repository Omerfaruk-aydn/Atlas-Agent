//go:build !windows

package localserver

import (
	"context"
	"net"
	"syscall"
)

func dialPipe(context.Context, string) (net.Conn, error) {
	return nil, syscall.EAFNOSUPPORT
}
