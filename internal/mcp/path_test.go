package mcp

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
)

type recordingProbe struct{ addresses []netip.Addr }

func (p *recordingProbe) Ping(_ context.Context, address netip.Addr, count int, _ time.Duration) (model.PingResult, error) {
	p.addresses = append(p.addresses, address)
	return model.PingResult{Sent: count, Received: count}, nil
}

func (p *recordingProbe) Trace(_ context.Context, address netip.Addr, _ int, _ time.Duration) (model.TraceResult, error) {
	p.addresses = append(p.addresses, address)
	return model.TraceResult{Reached: true}, nil
}

func TestPathToolsHonorFamily(t *testing.T) {
	probe := &recordingProbe{}
	server := New(Dependencies{Path: service.PathService{Probe: probe}})
	for _, name := range []string{"nuntius_ping", "nuntius_trace", "nuntius_path"} {
		result, err := call(t, server, name, `{"target":"::1","family":"ipv6"}`)
		if err != nil || result["isError"] != false {
			t.Fatalf("%s: %v %v", name, result, err)
		}
		probe.addresses = nil
		result, err = call(t, server, name, `{"target":"::1","family":"ipv4"}`)
		if err != nil || result["isError"] != true || len(probe.addresses) != 0 {
			t.Fatalf("%s fell back: %v %v", name, probe.addresses, err)
		}
		for _, bad := range []string{`"ipx"`, `4`} {
			if _, err := call(t, server, name, `{"target":"::1","family":`+bad+`}`); err == nil {
				t.Fatalf("%s accepted family %s", name, bad)
			}
		}
	}
}
