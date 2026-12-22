//go:build linux || darwin

package platform

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// evaluationEcho is the prototype behind ADR 0003: one echo through an
// unprivileged ICMP socket. It is test code because it was not adopted.
func evaluationEcho(address netip.Addr, timeout time.Duration) error {
	family, protocol, request, reply := syscall.AF_INET, 1, byte(8), byte(0)
	if address.Is6() {
		family, protocol, request, reply = syscall.AF_INET6, 58, 128, 129
	}
	fd, err := syscall.Socket(family, syscall.SOCK_DGRAM, protocol)
	if err != nil {
		return fmt.Errorf("open ICMP socket: %w", err)
	}
	file := os.NewFile(uintptr(fd), "icmp")
	conn, err := net.FilePacketConn(file)
	file.Close()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))

	// Linux replaces the identifier, so the random payload identifies the reply.
	message := make([]byte, 40)
	message[0] = request
	binary.BigEndian.PutUint64(message[8:], uint64(time.Now().UnixNano()))
	binary.BigEndian.PutUint16(message[2:], internetChecksum(message)) // IPv6 sums are made by the system
	if _, err := conn.WriteTo(message, &net.UDPAddr{IP: address.AsSlice()}); err != nil {
		return err
	}
	buffer := make([]byte, 256)
	for {
		n, from, err := conn.ReadFrom(buffer)
		if err != nil {
			return err
		}
		data := buffer[:n]
		if n > 20 && address.Is4() && data[0]>>4 == 4 { // macOS includes the IPv4 header
			data = data[int(data[0]&15)*4:]
		}
		source, _ := netip.AddrFromSlice(from.(*net.UDPAddr).IP)
		if len(data) == len(message) && data[0] == reply && string(data[8:]) == string(message[8:]) && source.Unmap() == address {
			return nil
		}
	}
}

func internetChecksum(data []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(data); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(data[i:]))
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return ^uint16(sum)
}

// CI runs this on macOS too, which is the only macOS evidence for ADR 0003.
func TestUnprivilegedICMPSocket(t *testing.T) {
	for _, text := range []string{"127.0.0.1", "::1"} {
		err := evaluationEcho(netip.MustParseAddr(text), 2*time.Second)
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EADDRNOTAVAIL) {
			t.Logf("%s on %s: not permitted or not available: %v", text, runtime.GOOS, err)
			continue
		}
		switch {
		case err == nil:
			t.Logf("%s on %s: reply", text, runtime.GOOS)
		case runtime.GOOS == "darwin": // never tried on a real Mac, so this is a finding
			t.Logf("%s on %s: %v", text, runtime.GOOS, err)
		default:
			t.Errorf("%s: %v", text, err)
		}
	}
}
