package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

type memoryChecks struct {
	targets   []model.TargetProfile
	resolvers []model.ApprovedResolver
}

func (m *memoryChecks) Targets(context.Context) ([]model.TargetProfile, error) { return m.targets, nil }
func (m *memoryChecks) UpdateTargets(_ context.Context, edit func([]model.TargetProfile) ([]model.TargetProfile, error)) error {
	next, err := edit(append([]model.TargetProfile(nil), m.targets...))
	if err == nil {
		m.targets = next
	}
	return err
}
func (m *memoryChecks) Resolvers(context.Context) ([]model.ApprovedResolver, error) {
	return m.resolvers, nil
}
func (m *memoryChecks) UpdateResolvers(_ context.Context, edit func([]model.ApprovedResolver) ([]model.ApprovedResolver, error)) error {
	next, err := edit(append([]model.ApprovedResolver(nil), m.resolvers...))
	if err == nil {
		m.resolvers = next
	}
	return err
}

type scriptedDNS struct {
	outcomes map[string]model.DNSOutcome // by server address, answered otherwise
	asked    []string
	onQuery  func()
}

func (d *scriptedDNS) Query(ctx context.Context, server netip.AddrPort, name string, kind model.DNSRecordType, _ time.Duration) (model.DNSAnswer, error) {
	d.asked = append(d.asked, server.String()+" "+name+" "+string(kind))
	if d.onQuery != nil {
		d.onQuery()
	}
	if err := ctx.Err(); err != nil {
		return model.DNSAnswer{}, err
	}
	outcome := d.outcomes[server.Addr().String()]
	if outcome == "" {
		outcome = model.DNSAnswered
	}
	return model.DNSAnswer{Type: kind, Outcome: outcome}, nil
}

type systemDNS []string

func (s systemDNS) Collect(context.Context) (model.NetworkState, error) {
	return model.NetworkState{DNS: model.DNSConfig{Servers: s}}, nil
}

func newCheckService(store *memoryChecks, probe *fakePathProbe, dns *scriptedDNS) CheckService {
	return CheckService{
		Targets: TargetService{Storage: store},
		Path:    PathService{Probe: probe, Resolver: exampleHost},
		DNS:     DNSService{Client: dns, Storage: store, Collector: systemDNS{"192.0.2.53"}},
	}
}

func goodProbe() *fakePathProbe {
	rtt := 1.0
	return &fakePathProbe{
		ping:  model.PingResult{Sent: 1, Received: 1, Samples: []model.PingSample{{Success: true, RTT: model.RTT{RTTMS: &rtt}}}},
		trace: route(true, "192.0.2.10"),
	}
}

func TestTargetValidation(t *testing.T) {
	ctx := context.Background()
	s := TargetService{Storage: &memoryChecks{}}
	added, err := s.Add(ctx, model.TargetProfile{Name: " web ", Host: "example.com", Checks: []string{"trace", "TCP:443", "ping", "dns", "ping"}})
	if err != nil || added.Name != "web" || !reflect.DeepEqual(added.Checks, []string{"dns", "tcp:443", "ping", "trace"}) {
		t.Fatalf("%v %+v", err, added)
	}
	ping := []string{"ping"}
	for name, target := range map[string]model.TargetProfile{
		"repeated name":    {Name: "WEB", Host: "example.com", Checks: ping},
		"no name":          {Host: "example.com", Checks: ping},
		"option as host":   {Name: "a", Host: "-c", Checks: ping},
		"url":              {Name: "a", Host: "https://example.com/", Checks: ping},
		"port in host":     {Name: "a", Host: "example.com:80", Checks: ping},
		"range":            {Name: "a", Host: "192.0.2.0/24", Checks: ping},
		"broadcast":        {Name: "a", Host: "255.255.255.255", Checks: ping},
		"multicast":        {Name: "a", Host: "224.0.0.1", Checks: ping},
		"no checks":        {Name: "a", Host: "example.com"},
		"unknown check":    {Name: "a", Host: "example.com", Checks: []string{"exec"}},
		"port 0":           {Name: "a", Host: "example.com", Checks: []string{"tcp:0"}},
		"port list":        {Name: "a", Host: "example.com", Checks: []string{"tcp:1-1024"}},
		"signed port":      {Name: "a", Host: "example.com", Checks: []string{"tcp:+80"}},
		"dns of address":   {Name: "a", Host: "192.0.2.1", Checks: []string{"dns"}},
		"family of number": {Name: "a", Host: "192.0.2.1", Checks: ping, Family: model.IPv6},
		"unknown family":   {Name: "a", Host: "example.com", Checks: ping, Family: "ipx"},
	} {
		if _, err := s.Add(ctx, target); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if list, err := s.List(ctx); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if _, err := s.Remove(ctx, "Web"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove(ctx, "web"); !errors.Is(err, port.ErrNotFound) {
		t.Fatal(err)
	}
}

// Only a registered name starts a measurement. A host is not a name, and a
// profile edited by hand is checked again.
func TestCheckRunsOnlyRegisteredTargets(t *testing.T) {
	store := &memoryChecks{targets: []model.TargetProfile{
		{Name: "bad host", Host: "-oProxyCommand", Checks: []string{"ping"}},
		{Name: "bad check", Host: "example.com", Checks: []string{"ping", "shell"}},
	}}
	probe, dns := goodProbe(), &scriptedDNS{}
	s := newCheckService(store, probe, dns)
	for _, name := range []string{"example.com", "192.0.2.10", "", "../targets", "bad host", "bad check"} {
		if _, err := s.Run(context.Background(), name); err == nil {
			t.Errorf("%q was measured", name)
		}
	}
	if len(probe.addresses) != 0 || len(dns.asked) != 0 {
		t.Fatalf("probed %v, asked %v", probe.addresses, dns.asked)
	}
}

func TestCheckRunsOnlyAllowedChecks(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		checks              []string
		pings, traces, asks int
	}{{[]string{"ping"}, 1, 0, 0}, {[]string{"trace"}, 0, 1, 0}, {[]string{"dns"}, 0, 0, 1}, {[]string{"dns", "ping", "trace"}, 1, 1, 1}} {
		store := &memoryChecks{}
		probe, dns := goodProbe(), &scriptedDNS{}
		s := newCheckService(store, probe, dns)
		if _, err := s.Targets.Add(ctx, model.TargetProfile{Name: "web", Host: "example.com", Checks: tc.checks, Family: model.IPv4}); err != nil {
			t.Fatal(err)
		}
		report, err := s.Run(ctx, "web")
		if err != nil || report.Overall != "ok" || len(report.Checks) != len(tc.checks) || probe.pingCalls != tc.pings || probe.traceCalls != tc.traces || len(dns.asked) != tc.asks {
			t.Errorf("%v: %v %+v pings=%d traces=%d asked=%v", tc.checks, err, report, probe.pingCalls, probe.traceCalls, dns.asked)
		}
	}
}

func TestCheckTCPAndMissingFamily(t *testing.T) {
	ctx := context.Background()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	port := func(l net.Listener) string { _, p, _ := net.SplitHostPort(l.Addr().String()); return "tcp:" + p }

	store, probe := &memoryChecks{}, goodProbe()
	s := newCheckService(store, probe, &scriptedDNS{})
	s.Targets.Add(ctx, model.TargetProfile{Name: "local", Host: "127.0.0.1", Checks: []string{port(listener), port(closed)}})
	report, err := s.Run(ctx, "local")
	if err != nil || report.Overall != "failed" || len(report.Checks) != 2 {
		t.Fatalf("%v %+v", err, report)
	}
	for _, check := range report.Checks {
		open := check.Check == port(listener)
		if check.TCP.Connected != open || (check.Status == model.CheckPass) != open || !open && check.Reason != model.ReasonRefused {
			t.Errorf("%+v", check)
		}
	}

	s.Targets.Add(ctx, model.TargetProfile{Name: "six", Host: "v4.example", Checks: []string{"ping", "trace"}, Family: model.IPv6})
	report, err = s.Run(ctx, "six")
	if err != nil || report.Overall != "failed" || report.Checks[0].Reason != model.ReasonNoFamily || report.Checks[1].Reason != model.ReasonNoFamily || len(probe.addresses) != 0 {
		t.Fatalf("%v %+v %v", err, report, probe.addresses)
	}
	if _, err := json.Marshal(report); err != nil {
		t.Fatal(err)
	}
}

func TestCheckCancellationStartsNothingFurther(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store, probe := &memoryChecks{}, goodProbe()
	probe.onPing = cancel
	probe.pingErr = context.Canceled
	s := newCheckService(store, probe, &scriptedDNS{})
	s.Targets.Add(context.Background(), model.TargetProfile{Name: "web", Host: "example.com", Checks: []string{"dns", "ping", "trace"}})
	report, err := s.Run(ctx, "web")
	if !errors.Is(err, context.Canceled) || probe.traceCalls != 0 {
		t.Fatalf("%v, %d traces after cancellation", err, probe.traceCalls)
	}
	if len(report.Checks) != 3 || report.Checks[0].Status != model.CheckPass || report.Checks[1].Reason != model.ReasonCancelled || report.Checks[2].Reason != model.ReasonCancelled || report.Overall != "incomplete" {
		t.Fatalf("%+v", report)
	}
}

func TestCheckTimeLimitSkipsTheRest(t *testing.T) {
	store, probe := &memoryChecks{}, goodProbe()
	s := newCheckService(store, probe, &scriptedDNS{})
	s.Budget.MaxTime = 30 * time.Millisecond
	probe.onPing = func() { time.Sleep(80 * time.Millisecond) }
	probe.ping.Incomplete = true
	s.Targets.Add(context.Background(), model.TargetProfile{Name: "web", Host: "example.com", Checks: []string{"ping", "trace"}})
	report, err := s.Run(context.Background(), "web")
	if err != nil || probe.traceCalls != 0 || report.Overall != "incomplete" || report.Checks[0].Ping == nil || report.Checks[1].Reason != model.ReasonTimeLimit {
		t.Fatalf("%v %+v", err, report)
	}
}

func TestTraceWithoutAnswerIsNotAFailure(t *testing.T) {
	store, probe := &memoryChecks{}, goodProbe()
	probe.trace = route(false, "192.0.2.1", "*", "*")
	s := newCheckService(store, probe, &scriptedDNS{})
	s.Targets.Add(context.Background(), model.TargetProfile{Name: "web", Host: "example.com", Checks: []string{"trace"}})
	report, err := s.Run(context.Background(), "web")
	if err != nil || report.Overall != "degraded" || report.Checks[0].Reason != model.ReasonNotReached {
		t.Fatalf("%v %+v", err, report)
	}
}

func TestDNSCompareAsksOnlyAllowedResolvers(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		opts DNSOptions
		want string
	}{
		"default":     {DNSOptions{}, "system:192.0.2.53 approved:198.51.100.53"},
		"named":       {DNSOptions{Resolvers: []string{"[2001:db8::53]:5353", "192.0.2.53"}}, "requested:[2001:db8::53]:5353 requested:192.0.2.53"},
		"named only":  {DNSOptions{Resolvers: []string{"203.0.113.53"}, SkipSystem: true}, "requested:203.0.113.53"},
		"no system":   {DNSOptions{SkipSystem: true}, "approved:198.51.100.53"},
		"single type": {DNSOptions{SkipSystem: true, Types: []model.DNSRecordType{model.DNSTypeAAAA}}, "approved:198.51.100.53"},
	} {
		store, dns := &memoryChecks{}, &scriptedDNS{}
		s := DNSService{Client: dns, Storage: store, Collector: systemDNS{"192.0.2.53", "fec0:0:0:ffff::1", "junk"}}
		if _, err := s.Approve(ctx, "198.51.100.53"); err != nil {
			t.Fatal(err)
		}
		got, err := s.Compare(ctx, "example.com", tc.opts)
		var used []string
		for _, r := range got.Resolvers {
			used = append(used, r.Source+":"+r.Address)
		}
		if err != nil || strings.Join(used, " ") != tc.want || len(dns.asked) != len(used)*len(got.Types) {
			t.Errorf("%s: %v %v asked=%v", name, err, used, dns.asked)
		}
	}
}

func TestDNSCompareRejectsBadInput(t *testing.T) {
	ctx := context.Background()
	dns := &scriptedDNS{}
	s := DNSService{Client: dns, Storage: &memoryChecks{}, Collector: systemDNS{}}
	for _, name := range []string{"", "192.0.2.1", "http://example.com", "a b"} {
		if _, err := s.Compare(ctx, name, DNSOptions{Resolvers: []string{"192.0.2.53"}}); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
	for _, resolver := range []string{"dns.example", "0.0.0.0", "224.0.0.251", "192.0.2.53:0", "192.0.2.0/24", ""} {
		if _, err := s.Compare(ctx, "example.com", DNSOptions{Resolvers: []string{resolver}}); err == nil {
			t.Errorf("resolver %q was accepted", resolver)
		}
		if _, err := s.Approve(ctx, resolver); err == nil {
			t.Errorf("resolver %q was approved", resolver)
		}
	}
	if _, err := s.Compare(ctx, "example.com", DNSOptions{}); err == nil || len(dns.asked) != 0 {
		t.Errorf("%v %v", err, dns.asked)
	}
}

func TestDNSCheckJudgesOutcomes(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		outcomes map[string]model.DNSOutcome
		status   model.CheckStatus
		reason   string
	}{
		{nil, model.CheckPass, ""},
		{map[string]model.DNSOutcome{"198.51.100.53": model.DNSTimeout}, model.CheckDegraded, model.ReasonResolversVary},
		{map[string]model.DNSOutcome{"192.0.2.53": model.DNSNoName, "198.51.100.53": model.DNSNoName}, model.CheckFail, model.ReasonNoAnswer},
	} {
		s := newCheckService(&memoryChecks{}, goodProbe(), &scriptedDNS{outcomes: tc.outcomes})
		s.DNS.Approve(ctx, "198.51.100.53")
		s.Targets.Add(ctx, model.TargetProfile{Name: "web", Host: "example.com", Checks: []string{"dns"}})
		report, err := s.Run(ctx, "web")
		if err != nil || report.Checks[0].Status != tc.status || report.Checks[0].Reason != tc.reason || len(report.Checks[0].DNS.Resolvers) != 2 {
			t.Errorf("%v: %v %+v", tc.outcomes, err, report)
		}
	}
}
