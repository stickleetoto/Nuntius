// Package dnstest runs a small DNS server on loopback for tests.
package dnstest

import (
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"testing"
	"time"
)

// Behavior describes how the server answers every query.
type Behavior struct {
	Delay     time.Duration
	RCode     int
	Addresses []string // answers of the queried family
	Truncate  bool     // sets TC over UDP, so the client must repeat over TCP
	Silent    bool
	// Replies replaces the normal UDP reply. It receives that reply and returns
	// the datagrams to send.
	Replies func(reply []byte) [][]byte
}

// Start serves UDP and TCP on one loopback port until the test ends.
func Start(t testing.TB, b Behavior) netip.AddrPort {
	t.Helper()
	var udp net.PacketConn
	var tcp net.Listener
	var err error
	// The port must be free for both protocols. Windows reserves whole blocks,
	// so trying neighbors would keep failing.
	for range 50 {
		address := fmt.Sprintf("127.0.0.1:%d", 20000+rand.IntN(40000))
		if tcp, err = net.Listen("tcp", address); err != nil {
			continue
		}
		if udp, err = net.ListenPacket("udp", address); err == nil {
			break
		}
		tcp.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close(); tcp.Close() })
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, from, err := udp.ReadFrom(buffer)
			if err != nil {
				return
			}
			query := append([]byte(nil), buffer[:n]...)
			if b.Silent {
				continue
			}
			time.AfterFunc(b.Delay, func() {
				replies := [][]byte{Reply(query, b, b.Truncate)}
				if b.Replies != nil {
					replies = b.Replies(replies[0])
				}
				for _, reply := range replies {
					udp.WriteTo(reply, from)
				}
			})
		}
	}()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var size [2]byte
				if _, err := io.ReadFull(conn, size[:]); err != nil {
					return
				}
				query := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(conn, query); err != nil {
					return
				}
				time.Sleep(b.Delay)
				reply := Reply(query, b, false)
				conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(reply))), reply...))
			}()
		}
	}()
	return netip.MustParseAddrPort(udp.LocalAddr().String())
}

// Reply builds a response to a query with one question.
func Reply(query []byte, b Behavior, truncate bool) []byte {
	kind := binary.BigEndian.Uint16(query[len(query)-4:])
	out := append([]byte(nil), query...)
	flags := uint16(0x8180 | b.RCode)
	if truncate {
		flags |= 0x0200
	}
	binary.BigEndian.PutUint16(out[2:], flags)
	if truncate {
		return out
	}
	count := uint16(0)
	for _, text := range b.Addresses {
		address := netip.MustParseAddr(text)
		if address.Is4() != (kind == 1) {
			continue
		}
		count++
		out = append(out, 0xc0, 12)
		out = binary.BigEndian.AppendUint16(out, kind)
		out = append(out, 0, 1, 0, 0, 0, 60)
		out = binary.BigEndian.AppendUint16(out, uint16(address.BitLen()/8))
		out = append(out, address.AsSlice()...)
	}
	binary.BigEndian.PutUint16(out[6:], count)
	return out
}
