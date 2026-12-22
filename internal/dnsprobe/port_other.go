//go:build !windows

package dnsprobe

import (
	"net"
	"syscall"
)

// Linux and macOS already choose random source ports.
func randomPort(_, _ string, _ syscall.RawConn) error { return nil }

// Connected UDP sockets already report ICMP errors here.
func reportUnreachable(net.Conn) {}
