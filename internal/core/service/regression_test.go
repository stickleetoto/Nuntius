package service

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func gapSeries(id string, clockError time.Duration, bursts ...model.SeriesPoint) model.DeviceSeries {
	return model.DeviceSeries{NodeID: id, ClockError: &clockError, Points: bursts}
}

func gapPoints(from time.Time, n int, rtt float64) (out []model.SeriesPoint) {
	for i := range n {
		out = append(out, model.SeriesPoint{At: from.Add(time.Duration(i) * time.Second), RTTMS: &rtt})
	}
	return out
}

// A measured in the first half minute and B in the last one. One stray sample
// per device widens the outer bounds, but nothing was measured together.
func TestSeriesWithGapsAreNotCompared(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := gapSeries("a", 0, append(gapPoints(t0, 30, 10), gapPoints(t0.Add(time.Hour), 1, 10)...)...)
	b := gapSeries("b", 0, append(gapPoints(t0, 1, 50), gapPoints(t0.Add(59*time.Minute), 30, 50)...)...)
	if got := CompareSeries(a, b); got.Comparable || got.Difference != nil {
		t.Errorf("compared samples that are 58 minutes apart: %+v", *got.Difference)
	}
}

func TestSeriesClockErrorOverflow(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := gapSeries("a", 1<<63-1, gapPoints(t0, 30, 10)...)
	b := gapSeries("b", time.Second, gapPoints(t0.Add(240*time.Hour), 30, 50)...)
	if got := CompareSeries(a, b); got.Comparable {
		t.Errorf("compared with clock error %s", got.ClockError)
	}
}

type fixedAddresses []netip.Addr

func (q fixedAddresses) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	if len(q) == 0 {
		return nil, errors.New("no such host")
	}
	return q, nil
}

func webCheck(checks ...string) (*memoryChecks, *fakePathProbe, CheckService) {
	store := &memoryChecks{targets: []model.TargetProfile{{Name: "web", Host: "service.example", Checks: checks}}}
	probe := goodProbe()
	return store, probe, newCheckService(store, probe, &scriptedDNS{})
}

// ValidateHost refuses these as literals. A name must not lead there either.
func TestCheckRefusesResolvedGroupAddresses(t *testing.T) {
	for _, address := range []string{"224.0.0.1", "255.255.255.255", "0.0.0.0", "ff02::1", "::"} {
		_, _, s := webCheck("ping")
		s.Path.Resolver = fixedAddresses{netip.MustParseAddr(address)}
		if got, err := s.Run(context.Background(), "web"); err == nil && got.Overall == "ok" {
			t.Errorf("%s was measured", address)
		}
	}
}

type dnsFunc func(ctx context.Context, server netip.AddrPort, kind model.DNSRecordType) (model.DNSAnswer, error)

func (q dnsFunc) Query(ctx context.Context, server netip.AddrPort, _ string, kind model.DNSRecordType, _ time.Duration) (model.DNSAnswer, error) {
	return q(ctx, server, kind)
}

func TestCheckWithUnfinishedDNSIsNotOK(t *testing.T) {
	store, _, s := webCheck("dns")
	store.resolvers = []model.ApprovedResolver{{Address: "192.0.2.54"}}
	s.Budget.MaxTime = 100 * time.Millisecond
	s.DNS.Client = dnsFunc(func(ctx context.Context, server netip.AddrPort, kind model.DNSRecordType) (model.DNSAnswer, error) {
		if server.Addr().String() == "192.0.2.54" {
			<-ctx.Done()
			return model.DNSAnswer{}, ctx.Err()
		}
		return model.DNSAnswer{Type: kind, Outcome: model.DNSAnswered}, nil
	})
	if got, err := s.Run(context.Background(), "web"); err != nil || got.Overall == "ok" {
		t.Errorf("%v: overall %s although the second resolver was not heard", err, got.Overall)
	}
}

func TestCheckReportsOneFailingRecordType(t *testing.T) {
	_, _, s := webCheck("dns")
	s.DNS.Client = dnsFunc(func(_ context.Context, _ netip.AddrPort, kind model.DNSRecordType) (model.DNSAnswer, error) {
		if kind == model.DNSTypeAAAA {
			return model.DNSAnswer{Type: kind, Outcome: model.DNSTimeout}, nil
		}
		return model.DNSAnswer{Type: kind, Outcome: model.DNSAnswered}, nil
	})
	if got, err := s.Run(context.Background(), "web"); err != nil || got.Overall == "ok" {
		t.Errorf("%v: overall %s although every AAAA query timed out", err, got.Overall)
	}
}

type slowTrace struct{ *fakePathProbe }

func (q slowTrace) Trace(ctx context.Context, _ netip.Addr, _ int, _ time.Duration) (model.TraceResult, error) {
	<-ctx.Done()
	return model.TraceResult{Incomplete: true}, ctx.Err()
}

// v0.5 returned the finished ping with a warning when the trace ran out of time.
func TestPathDeadlineKeepsPing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s := PathService{Probe: slowTrace{goodProbe()}}
	if got, err := s.Inspect(ctx, "192.0.2.10", 1, 5, time.Second); err != nil || got.Ping == nil {
		t.Errorf("err=%v ping kept in report=%v (the CLI and MCP drop the report on an error)", err, got.Ping != nil)
	}
}

func TestCheckNamesLossAndUnfinishedProbes(t *testing.T) {
	for name, tc := range map[string]struct {
		change          func(*fakePathProbe)
		overall, reason string
	}{
		"loss":       {func(p *fakePathProbe) { p.ping.Sent, p.ping.LossPercent = 4, 25 }, "degraded", model.ReasonPacketLoss},
		"ping cut":   {func(p *fakePathProbe) { p.ping.Incomplete = true }, "incomplete", model.ReasonTimeLimit},
		"trace cut":  {func(p *fakePathProbe) { p.trace.Incomplete = true }, "incomplete", model.ReasonTimeLimit},
		"trace lost": {func(p *fakePathProbe) { p.trace.Reached = false }, "degraded", model.ReasonNotReached},
	} {
		_, probe, s := webCheck("ping", "trace")
		s.Path.Resolver = fixedAddresses{netip.MustParseAddr("192.0.2.10")}
		tc.change(probe)
		got, err := s.Run(context.Background(), "web")
		if err != nil || got.Overall != tc.overall || got.Checks[0].Reason+got.Checks[1].Reason != tc.reason {
			t.Errorf("%s: %v %+v", name, err, got)
		}
	}
}

func TestDNSAsksAtMostEightResolvers(t *testing.T) {
	store, dns := &memoryChecks{}, &scriptedDNS{}
	for i := range 12 {
		store.resolvers = append(store.resolvers, model.ApprovedResolver{Address: netip.AddrFrom4([4]byte{192, 0, 2, byte(100 + i)}).String()})
	}
	s := newCheckService(store, goodProbe(), dns)
	got, err := s.DNS.Compare(context.Background(), "example.com", DNSOptions{Types: []model.DNSRecordType{model.DNSTypeA}})
	if err != nil || len(dns.asked) != 8 || len(got.Warnings) != 1 {
		t.Fatalf("%v, asked %d, %q", err, len(dns.asked), got.Warnings)
	}
}
