package platform

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"nuntius/internal/core/model"
)

const (
	pingHeader = "PING 192.0.2.7 (192.0.2.7) 56(84) bytes of data.\n"
	pingFooter = "\n\n--- 192.0.2.7 ping statistics ---\n"
)

// iputils prints a redirect before the reply. It is a notice, not an error.
func TestPingRedirectIsNotAFailure(t *testing.T) {
	target := netip.MustParseAddr("192.0.2.7")
	redirect := "From 192.0.2.1: icmp_seq=1 Redirect Host(New nexthop: 192.0.2.2)\n"
	got := parsePing(pingHeader+redirect+"64 bytes from 192.0.2.7: icmp_seq=1 ttl=64 time=1.50 ms"+pingFooter, target)
	if !got.Success || got.RTTMS == nil || *got.RTTMS != 1.5 {
		t.Errorf("a received reply was reported as %+v", got)
	}
}

// A target with a rejecting firewall answers with an ICMP error itself.
func TestPingErrorFromTargetItself(t *testing.T) {
	for _, line := range []string{"From 192.0.2.7 icmp_seq=1 Packet filtered", "From 192.0.2.7 icmp_seq=1 Destination Port Unreachable"} {
		if got := parsePing(pingHeader+line+pingFooter, netip.MustParseAddr("192.0.2.7")); got.Status != model.ProbeICMPError {
			t.Errorf("%q: %s, want icmp_error", line, got.Status)
		}
	}
}

// 0 is a measured value. JSON readers must not see it when loss is unknown.
func TestUnknownLossIsNotZero(t *testing.T) {
	var result model.PingResult
	if err := collectSamples(context.Background(), &result, 2, func() model.PingSample {
		return model.PingSample{Status: model.ProbeUnparsed}
	}); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), `"loss_percent":0`) {
		t.Errorf("%s", data)
	}
}
