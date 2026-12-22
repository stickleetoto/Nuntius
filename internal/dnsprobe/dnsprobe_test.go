package dnsprobe

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/dnsprobe/dnstest"
)

func query(t *testing.T, b dnstest.Behavior, kind model.DNSRecordType, timeout time.Duration) model.DNSAnswer {
	t.Helper()
	got, err := Client{}.Query(context.Background(), dnstest.Start(t, b), "Service.Example", kind, timeout)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestQueryOutcomes(t *testing.T) {
	both := []string{"192.0.2.80", "2001:db8::80"}
	for name, tc := range map[string]struct {
		behavior dnstest.Behavior
		kind     model.DNSRecordType
		want     model.DNSOutcome
		rcode    int
	}{
		"address":      {dnstest.Behavior{Addresses: both}, model.DNSTypeA, model.DNSAnswered, 0},
		"ipv6 address": {dnstest.Behavior{Addresses: both}, model.DNSTypeAAAA, model.DNSAnswered, 0},
		"empty":        {dnstest.Behavior{Addresses: both[:1]}, model.DNSTypeAAAA, model.DNSEmpty, 0},
		"no such name": {dnstest.Behavior{RCode: 3}, model.DNSTypeA, model.DNSNoName, 3},
		"server error": {dnstest.Behavior{RCode: 2}, model.DNSTypeA, model.DNSServFail, 2},
		"refused":      {dnstest.Behavior{RCode: 5}, model.DNSTypeA, model.DNSRefused, 5},
		"other code":   {dnstest.Behavior{RCode: 4}, model.DNSTypeA, model.DNSOtherCode, 4},
	} {
		got := query(t, tc.behavior, tc.kind, 5*time.Second)
		if got.Outcome != tc.want || got.RCode == nil || *got.RCode != tc.rcode || got.Transport != "udp" || (len(got.Addresses) == 1) != (tc.want == model.DNSAnswered) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestQueryTimeoutIsNotUnreachable(t *testing.T) {
	got := query(t, dnstest.Behavior{Silent: true}, model.DNSTypeA, 80*time.Millisecond)
	if got.Outcome != model.DNSTimeout || got.RCode != nil || got.DurationMS < 60 {
		t.Fatalf("%+v", got)
	}
	closed, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := netip.MustParseAddrPort(closed.LocalAddr().String())
	closed.Close()
	got, err = Client{}.Query(context.Background(), address, "service.example", model.DNSTypeA, 5*time.Second)
	if err != nil || got.Outcome != model.DNSUnreachable {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestQueryMeasuresDelay(t *testing.T) {
	got := query(t, dnstest.Behavior{Delay: 120 * time.Millisecond, Addresses: []string{"192.0.2.80"}}, model.DNSTypeA, 5*time.Second)
	if got.Outcome != model.DNSAnswered || got.DurationMS < 100 {
		t.Fatalf("%+v", got)
	}
}

func TestTruncatedReplyIsRepeatedOverTCP(t *testing.T) {
	got := query(t, dnstest.Behavior{Truncate: true, Addresses: []string{"192.0.2.80"}}, model.DNSTypeA, 5*time.Second)
	if got.Outcome != model.DNSAnswered || got.Transport != "tcp" || !slices.Equal(got.Addresses, []string{"192.0.2.80"}) {
		t.Fatalf("%+v", got)
	}
}

// Forged datagrams arrive first and must not be used.
func TestForgedRepliesAreIgnored(t *testing.T) {
	forge := func(change func([]byte)) func([]byte) [][]byte {
		return func(reply []byte) [][]byte {
			forged := append([]byte(nil), reply...)
			forged[len(forged)-1] = 66
			change(forged)
			return [][]byte{forged, reply}
		}
	}
	for name, change := range map[string]func([]byte){
		"wrong ID":       func(m []byte) { m[0]++ },
		"other name":     func(m []byte) { m[13] = 'x' },
		"other type":     func(m []byte) { m[12+17+1] = typeAAAA },
		"not a response": func(m []byte) { m[2] &^= 0x80 },
	} {
		got := query(t, dnstest.Behavior{Addresses: []string{"192.0.2.80"}, Replies: forge(change)}, model.DNSTypeA, 5*time.Second)
		if got.Outcome != model.DNSAnswered || !slices.Equal(got.Addresses, []string{"192.0.2.80"}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	broken := dnstest.Behavior{Addresses: []string{"192.0.2.80"}, Replies: func(reply []byte) [][]byte { return [][]byte{reply[:len(reply)-2]} }}
	if got := query(t, broken, model.DNSTypeA, 100*time.Millisecond); got.Outcome != model.DNSMalformed || got.RCode != nil {
		t.Errorf("cut off reply: %+v", got)
	}
}

func TestQueryStopsWhenCancelled(t *testing.T) {
	server := dnstest.Start(t, dnstest.Behavior{Silent: true})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	started := time.Now()
	if _, err := (Client{}).Query(ctx, server, "service.example", model.DNSTypeA, time.Minute); !errors.Is(err, context.Canceled) || time.Since(started) > 10*time.Second {
		t.Fatal(err, time.Since(started))
	}
}

func TestSourcePortsAreNotSequential(t *testing.T) {
	steps := map[int]int{}
	last := 0
	for range 12 {
		conn, err := dial(func() (net.Conn, error) { return (&net.Dialer{Control: randomPort}).Dial("udp", "127.0.0.1:53") })
		if err != nil {
			t.Fatal(err)
		}
		port := conn.LocalAddr().(*net.UDPAddr).Port
		conn.Close()
		steps[port-last]++
		last = port
	}
	if len(steps) < 6 {
		t.Fatalf("source ports follow a pattern: %v", steps)
	}
}

func TestDialRepeatsOnlyWithoutPort(t *testing.T) {
	noPort := &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", errNoPort)}
	refused := errors.New("refused")
	for _, tt := range []struct {
		errs  []error
		calls int
		want  error
	}{
		{[]error{nil}, 1, nil}, {[]error{noPort, noPort, nil}, 3, nil}, {[]error{refused}, 1, refused},
		{[]error{noPort, noPort, noPort, noPort, noPort}, 5, errNoPort},
	} {
		calls := 0
		_, err := dial(func() (net.Conn, error) { calls++; return nil, tt.errs[calls-1] })
		if calls != tt.calls || !errors.Is(err, tt.want) {
			t.Errorf("%d calls, %v", calls, err)
		}
	}
}

func TestAliasesAreFollowed(t *testing.T) {
	name, _ := encodeName("www.example")
	alias, _ := encodeName("cdn.example")
	other, _ := encodeName("other.example")
	msg := buildQuery(7, name, typeA)
	binary.BigEndian.PutUint16(msg[2:], 0x8180)
	add := func(owner string, kind uint16, data []byte) {
		msg = append(msg, owner...)
		msg = binary.BigEndian.AppendUint16(msg, kind)
		msg = append(msg, 0, 1, 0, 0, 0, 1)
		msg = append(binary.BigEndian.AppendUint16(msg, uint16(len(data))), data...)
		binary.BigEndian.PutUint16(msg[6:], binary.BigEndian.Uint16(msg[6:])+1)
	}
	add(alias, typeA, []byte{192, 0, 2, 1})
	add(name, typeCNAME, []byte(alias))
	add(other, typeA, []byte{192, 0, 2, 66}) // unrelated record
	add(alias, typeCNAME, []byte(name))      // loop
	got, err := parseResponse(msg, 7, name, typeA)
	if err != nil || len(got.addresses) != 1 || got.addresses[0] != netip.MustParseAddr("192.0.2.1") {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestNameLimits(t *testing.T) {
	for _, name := range []string{"", ".", "a..b", strings.Repeat("a", 64), strings.Repeat("a.", 128)} {
		if _, err := encodeName(name); err == nil {
			t.Errorf("%.20q was accepted", name)
		}
	}
	// A pointer to itself, forward, and a pair that points at each other.
	for _, tail := range [][]byte{{0xc0, 12}, {0xc0, 20}, {1, 'a', 0xc0, 12}, {0xc0}, {5, 'a'}} {
		msg := append(make([]byte, 12), tail...)
		if _, _, err := readName(msg, 12); err == nil {
			t.Errorf("% x was accepted", tail)
		}
	}
}

func FuzzParseResponse(f *testing.F) {
	name, _ := encodeName("service.example")
	base := buildQuery(7, name, typeA)
	f.Add(dnstest.Reply(base, dnstest.Behavior{Addresses: []string{"192.0.2.1", "192.0.2.2"}}, false))
	f.Add(dnstest.Reply(base, dnstest.Behavior{RCode: 3}, false))
	f.Add(dnstest.Reply(base, dnstest.Behavior{}, true))
	f.Add(append(base, 0xc0, 12, 0, 5, 0, 1, 0, 0, 0, 0, 0, 2, 0xc0, 12))
	f.Fuzz(func(t *testing.T, msg []byte) {
		got, err := parseResponse(msg, 7, name, typeA)
		if err != nil {
			if len(got.addresses) != 0 {
				t.Fatal("a rejected message returned addresses")
			}
			return
		}
		if len(got.addresses) > maxAddresses || got.rcode > 15 {
			t.Fatalf("%+v", got)
		}
		for _, address := range got.addresses {
			if !address.Is4() {
				t.Fatalf("A query returned %s", address)
			}
		}
	})
}
