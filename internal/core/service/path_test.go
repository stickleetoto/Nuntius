package service

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

type fakePathProbe struct {
	ping       model.PingResult
	trace      model.TraceResult
	pingErr    error
	traceErr   error
	pingCalls  int
	traceCalls int
	onPing     func()
	onTrace    func()
	addresses  []netip.Addr
}

// hosts answers like a resolver that knows the listed addresses.
type hosts map[string][]string

func (h hosts) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	var out []netip.Addr
	for _, text := range h[host] {
		address := netip.MustParseAddr(text)
		if network == "ip" || network == "ip4" && address.Is4() || network == "ip6" && address.Is6() {
			out = append(out, address)
		}
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

var exampleHost = hosts{"example.com": {"192.0.2.10", "2001:db8::10"}, "v4.example": {"192.0.2.4"}}

func (f *fakePathProbe) Ping(_ context.Context, address netip.Addr, _ int, _ time.Duration) (model.PingResult, error) {
	f.pingCalls++
	f.addresses = append(f.addresses, address)
	if f.onPing != nil {
		f.onPing()
	}
	return f.ping, f.pingErr
}

func (f *fakePathProbe) Trace(_ context.Context, address netip.Addr, _ int, _ time.Duration) (model.TraceResult, error) {
	f.traceCalls++
	f.addresses = append(f.addresses, address)
	if f.onTrace != nil {
		f.onTrace()
	}
	return f.trace, f.traceErr
}

func TestPathInspectDegradedOnLoss(t *testing.T) {
	s := PathService{Resolver: exampleHost, Probe: &fakePathProbe{
		ping:  model.PingResult{Sent: 4, Received: 3, LossPercent: 25, AvgMS: 10},
		trace: model.TraceResult{Reached: true},
	}}
	got, err := s.Inspect(context.Background(), "example.com", 4, 20, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.Overall != "degraded" {
		t.Fatalf("overall=%q", got.Overall)
	}
}

func TestPathInspectKeepsPartialResult(t *testing.T) {
	s := PathService{Resolver: exampleHost, Probe: &fakePathProbe{
		ping:     model.PingResult{Sent: 4, Received: 4},
		traceErr: errors.New("traceroute missing"),
	}}
	got, err := s.Inspect(context.Background(), "example.com", 4, 20, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.Ping == nil || len(got.Warnings) != 1 || got.Overall != "degraded" {
		t.Fatalf("unexpected report: %#v", got)
	}
}

func TestPathInspectCanceledBeforeProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	probe := &fakePathProbe{}
	s := PathService{Probe: probe, Resolver: exampleHost}
	got, err := s.Inspect(ctx, "example.com", 4, 20, time.Second)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if probe.pingCalls != 0 || probe.traceCalls != 0 {
		t.Fatalf("probe calls: ping=%d trace=%d", probe.pingCalls, probe.traceCalls)
	}
	if got.Target != "example.com" || got.StartedAt.IsZero() {
		t.Fatalf("metadata not preserved: %#v", got)
	}
	if got.DurationMS < 0 || got.Overall == "ok" {
		t.Fatalf("unexpected interrupted report: %#v", got)
	}
}

func TestPathInspectExpiredBeforeProbe(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	probe := &fakePathProbe{}
	s := PathService{Probe: probe, Resolver: exampleHost}
	got, err := s.Inspect(ctx, "example.com", 4, 20, time.Second)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
	if probe.pingCalls != 0 || probe.traceCalls != 0 {
		t.Fatalf("probe calls: ping=%d trace=%d", probe.pingCalls, probe.traceCalls)
	}
	if got.Target != "example.com" || got.StartedAt.IsZero() || got.Overall == "ok" {
		t.Fatalf("unexpected interrupted report: %#v", got)
	}
}

func TestPathInspectCancellationDuringPingSkipsTraceAndKeepsPing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	probe := &fakePathProbe{
		ping: model.PingResult{Sent: 4, Received: 4, AvgMS: 10},
		onPing: func() {
			cancel()
		},
	}
	s := PathService{Probe: probe, Resolver: exampleHost}
	got, err := s.Inspect(ctx, "example.com", 4, 20, time.Second)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if probe.pingCalls != 1 || probe.traceCalls != 0 {
		t.Fatalf("probe calls: ping=%d trace=%d", probe.pingCalls, probe.traceCalls)
	}
	if got.Ping == nil || got.Trace != nil {
		t.Fatalf("unexpected partial results: %#v", got)
	}
	if got.Target != "example.com" || got.StartedAt.IsZero() || got.DurationMS < 0 || got.Overall == "ok" {
		t.Fatalf("unexpected interrupted report: %#v", got)
	}
}

func TestPathInspectCancellationDuringTraceReturnsContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	probe := &fakePathProbe{
		ping:  model.PingResult{Sent: 4, Received: 4, AvgMS: 10},
		trace: model.TraceResult{Reached: true},
		onTrace: func() {
			cancel()
		},
	}
	s := PathService{Probe: probe, Resolver: exampleHost}
	got, err := s.Inspect(ctx, "example.com", 4, 20, time.Second)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if probe.pingCalls != 1 || probe.traceCalls != 1 {
		t.Fatalf("probe calls: ping=%d trace=%d", probe.pingCalls, probe.traceCalls)
	}
	if got.Ping == nil || got.Trace == nil {
		t.Fatalf("successful probe results not retained: %#v", got)
	}
	if got.Overall == "ok" || got.DurationMS < 0 {
		t.Fatalf("unexpected interrupted report: %#v", got)
	}
}

func TestPathInspectNormalBehavior(t *testing.T) {
	probe := &fakePathProbe{
		ping:  model.PingResult{Sent: 4, Received: 4, AvgMS: 10},
		trace: model.TraceResult{Reached: true},
	}
	s := PathService{Probe: probe, Resolver: exampleHost}
	got, err := s.Inspect(context.Background(), "example.com", 4, 20, time.Second)

	if err != nil {
		t.Fatal(err)
	}
	if probe.pingCalls != 1 || probe.traceCalls != 1 {
		t.Fatalf("probe calls: ping=%d trace=%d", probe.pingCalls, probe.traceCalls)
	}
	if got.Ping == nil || got.Trace == nil || got.Overall != "ok" || len(got.Warnings) != 0 {
		t.Fatalf("unexpected report: %#v", got)
	}
}

func TestFamilyChoiceNeverFallsBack(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		target string
		family model.AddressFamily
		want   string
	}{
		{"example.com", "", "192.0.2.10"},
		{"example.com", model.IPv4, "192.0.2.10"},
		{"example.com", model.IPv6, "2001:db8::10"},
		{"[2001:db8::1]:443", model.IPv6, "2001:db8::1"},
		{"::ffff:192.0.2.9", model.IPv4, "192.0.2.9"},
		{"v4.example", model.IPv6, ""},
		{"192.0.2.1", model.IPv6, ""},
		{"2001:db8::1", model.IPv4, ""},
		{"::ffff:192.0.2.9", model.IPv6, ""},
	} {
		probe := &fakePathProbe{}
		s := PathService{Probe: probe, Resolver: exampleHost, Family: tc.family}
		ping, pingErr := s.Ping(ctx, tc.target, 1, time.Second)
		trace, traceErr := s.Trace(ctx, tc.target, 5, time.Second)
		_, pathErr := s.Inspect(ctx, tc.target, 1, 5, time.Second)
		if tc.want == "" {
			for _, err := range []error{pingErr, traceErr, pathErr} {
				if !errors.Is(err, ErrNoFamilyAddress) || !strings.Contains(err.Error(), tc.family.Label()) {
					t.Errorf("%s %s: %v", tc.target, tc.family, err)
				}
			}
			if len(probe.addresses) != 0 {
				t.Errorf("%s %s: probed %v instead", tc.target, tc.family, probe.addresses)
			}
			continue
		}
		if pingErr != nil || traceErr != nil || pathErr != nil || len(probe.addresses) != 4 {
			t.Fatalf("%s: %v %v %v %v", tc.target, pingErr, traceErr, pathErr, probe.addresses)
		}
		for _, address := range probe.addresses {
			if address.String() != tc.want {
				t.Errorf("%s %s: probed %s", tc.target, tc.family, address)
			}
		}
		if ping.ResolvedIP != tc.want || ping.Target != tc.target || trace.ResolvedIP != tc.want || trace.Family != FamilyOf(probe.addresses[0]) || trace.MaxHops != 5 || trace.ProbeTimeoutMS != 1000 {
			t.Errorf("%+v %+v", ping, trace)
		}
	}
}

func TestPathInspectUnparsedPingIsNotUnreachable(t *testing.T) {
	s := PathService{Resolver: exampleHost, Probe: &fakePathProbe{ping: model.PingResult{Sent: 4, Unparsed: 4}}}
	got, err := s.Inspect(context.Background(), "example.com", 4, 20, time.Second)
	if err != nil || got.Overall != "degraded" || len(got.Warnings) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
}

// A trace that ran into the time limit still has usable hops.
func TestPathInspectKeepsIncompleteTrace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s := PathService{Resolver: exampleHost, Probe: &fakePathProbe{
		ping:    model.PingResult{Sent: 1, Received: 1},
		trace:   model.TraceResult{Incomplete: true, Hops: []model.TraceHop{{Hop: 1}}},
		onTrace: func() { <-ctx.Done() },
	}}
	got, err := s.Inspect(ctx, "example.com", 1, 20, time.Second)
	if err != nil || got.Trace == nil || !got.Trace.Incomplete || got.Overall != "degraded" {
		t.Fatalf("%v %+v", err, got)
	}
}
