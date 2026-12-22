package dnsprobe

import (
	"net"
	"syscall"
	"unsafe"
)

// soRandomizePort is SO_RANDOMIZE_PORT. Without it Windows hands out source
// ports in sequence, which makes a forged reply much easier.
const soRandomizePort = 0x3005

// errNoPort is WSAENOBUFS. Windows returned it on a server although a repeated
// request succeeds.
const errNoPort = syscall.Errno(10055)

// sioUDPConnReset is SIO_UDP_CONNRESET.
const sioUDPConnReset = 0x9800000c

func randomPort(_, _ string, conn syscall.RawConn) error {
	var err error
	if controlErr := conn.Control(func(fd uintptr) {
		err = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, soRandomizePort, 1)
	}); controlErr != nil {
		return controlErr
	}
	return err
}

// reportUnreachable makes a refused UDP query fail at once. Go turns these
// ICMP reports off on Windows, which would make every closed port a timeout.
func reportUnreachable(conn net.Conn) {
	udp, ok := conn.(*net.UDPConn)
	if !ok {
		return
	}
	raw, err := udp.SyscallConn()
	if err != nil {
		return
	}
	raw.Control(func(fd uintptr) {
		enable, returned := uint32(1), uint32(0)
		syscall.WSAIoctl(syscall.Handle(fd), sioUDPConnReset, (*byte)(unsafe.Pointer(&enable)), 4, nil, 0, &returned, nil, 0)
	})
}
