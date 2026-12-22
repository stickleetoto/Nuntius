package dnsprobe

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/dnsprobe/dnstest"
)

// udpServer answers over UDP only.
func udpServer(t *testing.T, reply func(query []byte) []byte) netip.AddrPort {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, from, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			conn.WriteTo(reply(append([]byte(nil), buffer[:n]...)), from)
		}
	}()
	return netip.MustParseAddrPort(conn.LocalAddr().String())
}

// Servers may leave the question out of an error response (RFC 1035 4.1.1,
// FORMERR and REFUSED). The ID and source address still match.
func TestErrorWithoutQuestionIsNotATimeout(t *testing.T) {
	server := udpServer(t, func(q []byte) []byte { return []byte{q[0], q[1], 0x81, 0x85, 0, 0, 0, 0, 0, 0, 0, 0} })
	got, err := Client{}.Query(context.Background(), server, "www.example.com", model.DNSTypeA, 300*time.Millisecond)
	if err != nil || got.Outcome != model.DNSRefused {
		t.Errorf("%v: outcome %s, want refused", err, got.Outcome)
	}
}

func TestTruncatedAnswerWithoutTCPIsNotUnreachable(t *testing.T) {
	server := udpServer(t, func(q []byte) []byte { return dnstest.Reply(q, dnstest.Behavior{}, true) })
	got, err := Client{}.Query(context.Background(), server, "www.example.com", model.DNSTypeA, 5*time.Second)
	if err != nil || got.Outcome == model.DNSUnreachable {
		t.Errorf("%v: outcome %s although the resolver answered over UDP", err, got.Outcome)
	}
}
