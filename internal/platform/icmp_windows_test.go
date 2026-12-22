package platform

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func TestNativePingOnLoopback(t *testing.T) {
	probe, err := NewNativePathProbe()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"127.0.0.1", "::1"} {
		got, err := probe.Ping(context.Background(), netip.MustParseAddr(address), 3, 2*time.Second)
		if err != nil || got.Method != "native" || got.Sent != 3 || got.Received != 3 || got.LossPercent != 0 {
			t.Fatalf("%s: %v %+v", address, err, got)
		}
		for _, sample := range got.Samples {
			if sample.RTTMS == nil || *sample.RTTMS == 0 {
				t.Errorf("%s: %+v", address, sample)
			}
		}
	}
}

func TestNativeStatusCodes(t *testing.T) {
	target, router := netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("203.0.113.1")
	for _, tc := range []struct {
		status    uint32
		responder netip.Addr
		want      model.ProbeStatus
	}{
		{0, target, model.ProbeReply},
		{0, router, model.ProbeICMPError},     // somebody else answered
		{11013, router, model.ProbeICMPError}, // TTL expired in transit
		{11003, router, model.ProbeICMPError}, // host unreachable
		{11010, netip.Addr{}, model.ProbeNoReply},
		{11050, netip.Addr{}, model.ProbeSendFailed},
		{1231, netip.Addr{}, model.ProbeSendFailed}, // ERROR_NETWORK_UNREACHABLE
	} {
		got := echoSample(tc.status, 5, tc.responder, target)
		if got.Status != tc.want || got.Success != (tc.want == model.ProbeReply) || (got.RTTMS != nil) != got.Success {
			t.Errorf("status %d from %s: %+v", tc.status, tc.responder, got)
		}
	}
	if got := echoSample(0, 0, target, target); got.RTTBelowMS != 1 {
		t.Errorf("%+v", got)
	}
}

func TestReadEchoReplyLayouts(t *testing.T) {
	v4 := append([]byte{192, 0, 2, 7, 0x05, 0x2b, 0, 0, 9, 0, 0, 0}, make([]byte, 28)...) // status 11013
	if status, rtt, responder := readEchoReply(v4, false); status != 11013 || rtt != 9 || responder.String() != "192.0.2.7" {
		t.Error(status, rtt, responder)
	}
	v6 := make([]byte, 40)
	address := netip.MustParseAddr("2001:db8::7").As16()
	copy(v6[6:], address[:])
	v6[28], v6[29], v6[32] = 0x05, 0x2b, 9
	if status, rtt, responder := readEchoReply(v6, true); status != 11013 || rtt != 9 || responder.String() != "2001:db8::7" {
		t.Error(status, rtt, responder)
	}
}

func TestNativePingReturnsOnCancel(t *testing.T) {
	probe, err := NewNativePathProbe()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	got, err := probe.Ping(ctx, netip.MustParseAddr("127.0.0.1"), 5, 10*time.Second)
	if !errors.Is(err, context.Canceled) || got.Sent != 0 || time.Since(started) > 5*time.Second {
		t.Fatalf("%v %+v", err, got)
	}
}
