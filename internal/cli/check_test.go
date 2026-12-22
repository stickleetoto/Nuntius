package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"runtime"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/dnsprobe/dnstest"
	"nuntius/internal/storage/nodestore"
)

type fixedHost string

func (h fixedHost) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(string(h))}, nil
}

// The v0.8 roadmap scenario: two devices measure the same service, one of them
// behind a slow resolver. The reports show the DNS time difference, and a silent
// hop is not presented as a broken connection.
func TestSlowResolverOnOneDevice(t *testing.T) {
	const delay = 300 * time.Millisecond
	measure := func(wait time.Duration, hops ...string) (model.CheckReport, string) {
		d := newDevice(t, model.NetworkState{})
		d.checks.Path.Probe = &scriptedProbe{routes: [][]string{hops, hops}}
		d.checks.Path.Resolver = fixedHost("192.0.2.80")
		d.checks.DNS.Collector = fixedState{}
		server := dnstest.Start(t, dnstest.Behavior{Delay: wait, Addresses: []string{"192.0.2.80"}})
		d.run(t, "dns", "resolver", "add", server.String())
		d.run(t, "target", "add", "service", "service.example", "--checks", "dns,trace", "-4")
		var report model.CheckReport
		if err := json.Unmarshal([]byte(d.run(t, "check", "service", "--json")), &report); err != nil {
			t.Fatal(err)
		}
		return report, d.run(t, "check", "SERVICE")
	}
	fast, _ := measure(0, "192.0.2.1", "192.0.2.2", "192.0.2.80")
	slow, text := measure(delay, "192.0.2.1", "*", "192.0.2.80")

	query := func(r model.CheckReport) model.DNSAnswer { return r.Checks[0].DNS.Resolvers[0].Answers[0] }
	if query(fast).Outcome != model.DNSAnswered || query(slow).Outcome != model.DNSAnswered {
		t.Fatalf("%+v %+v", query(fast), query(slow))
	}
	if difference := query(slow).DurationMS - query(fast).DurationMS; difference < 200 {
		t.Fatalf("DNS difference is %.1fms", difference)
	}
	if fast.Overall != "ok" || slow.Overall != "ok" || !slow.Checks[1].Trace.Reached || !slow.Checks[1].Trace.Hops[1].TimedOut {
		t.Fatalf("%+v\n%+v", fast, slow)
	}
	if !strings.Contains(text, "Overall: OK") || !strings.Contains(text, "   2  *") {
		t.Fatal(text)
	}
}

// The same scenario through a hub: both devices send their results, and the hub
// shows the slow resolver without blaming the silent hop.
func TestHubComparesTwoDevices(t *testing.T) {
	h := newDevice(t, model.NetworkState{})
	h.run(t, "hub", "init")
	report, enroll := h.serve(t)
	devices := []device{}
	for i, name := range []string{"desktop", "pi"} {
		d := newDevice(t, model.NetworkState{})
		hops := []string{"192.0.2.1", []string{"192.0.2.2", "*"}[i], "192.0.2.80"}
		probe := &scriptedProbe{}
		for range 8 {
			probe.routes = append(probe.routes, hops)
		}
		d.checks.Path.Probe = probe
		d.checks.Path.Resolver = fixedHost("192.0.2.80")
		d.checks.DNS.Collector = fixedState{}
		server := dnstest.Start(t, dnstest.Behavior{Delay: time.Duration(i) * 150 * time.Millisecond, Addresses: []string{"192.0.2.80"}})
		d.run(t, "dns", "resolver", "add", server.String())
		d.run(t, "target", "add", "service", "service.example", "--checks", "dns,trace", "-4")
		d.in = strings.NewReader(strings.TrimSpace(h.run(t, "hub", "code", name)) + "\n")
		d.run(t, "agent", "enroll", enroll, "--report-address", report)
		devices = append(devices, d)
	}
	devices[0].fail(t, "agent", "run", "--once", "--check", "other")
	for range 8 {
		for _, d := range devices {
			d.run(t, "agent", "run", "--once", "--check", "SERVICE")
		}
	}
	if text := devices[1].run(t, "agent", "status"); !strings.Contains(text, "Checked targets: service") || !strings.Contains(text, "Waiting to be sent: 0") {
		t.Fatal(text)
	}
	devices[1].run(t, "agent", "configure", "--interval", "1m", "--check", "service")
	if text := devices[1].run(t, "agent", "configure"); !strings.Contains(text, "1m0s") || !strings.Contains(text, "service") {
		t.Fatal(text)
	}
	devices[1].fail(t, "agent", "configure", "--check", "other")
	devices[1].run(t, "target", "remove", "service")
	if err := devices[1].fail(t, "agent", "run", "--once"); !strings.Contains(err.Error(), `check of "service"`) {
		t.Fatal(err)
	}
	var result model.TargetComparison
	if err := json.Unmarshal([]byte(h.run(t, "hub", "compare", "desktop", "pi", "service", "--json")), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Comparable || len(result.Metrics) != 1 || result.Metrics[0].Metric != "dns:A (approved)" || *result.Metrics[0].Difference.MedianMS < 100 {
		t.Fatalf("%+v", result)
	}
	if result.B.Outcomes["trace: pass"] != 8 || result.B.Trace.Silent != 1 || !result.B.Trace.Reached {
		t.Fatalf("%+v", result.B)
	}
	text := h.run(t, "hub", "compare", "desktop", "pi", "service")
	if !strings.Contains(text, "no answer from 1 of them, which does not show a broken connection") {
		t.Fatal(text)
	}
}

func TestTargetCommands(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	d.run(t, "target", "add", "web", "service.example", "--checks", "ping,tcp:443", "--family", "ipv6")
	if out := d.run(t, "target", "list"); !strings.Contains(out, "service.example  tcp:443,ping  IPv6 only") {
		t.Fatal(out)
	}
	for _, args := range [][]string{
		{"check", "service.example"}, {"check"}, {"check", "web", "ping"},
		{"target", "add", "b", "b.example"}, {"target", "add", "b", "--checks", "ping"},
		{"target", "add", "b", "b.example", "--checks", "arp"}, {"target", "remove", "nope"}, {"target"},
	} {
		d.fail(t, args...)
	}
	d.run(t, "target", "remove", "web")
	if out := d.run(t, "target", "list", "--json"); strings.TrimSpace(out) != "[]" {
		t.Fatal(out)
	}
}

func TestDNSCommands(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	d.checks.DNS.Collector = fixedState{}
	good := dnstest.Start(t, dnstest.Behavior{Addresses: []string{"192.0.2.80"}}).String()
	missing := dnstest.Start(t, dnstest.Behavior{RCode: 3}).String()
	silent := dnstest.Start(t, dnstest.Behavior{Silent: true}).String()
	var result model.DNSComparison
	out := d.run(t, "dns", "compare", "service.example", "--resolver", good, "--resolver="+missing+","+silent, "--no-system", "--probe-timeout", "200ms", "--json")
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Resolvers) != 3 {
		t.Fatal(err, out)
	}
	want := [][]model.DNSOutcome{{model.DNSAnswered, model.DNSEmpty}, {model.DNSNoName, model.DNSNoName}, {model.DNSTimeout, model.DNSTimeout}}
	for i, resolver := range result.Resolvers {
		for j, answer := range resolver.Answers {
			if answer.Outcome != want[i][j] {
				t.Errorf("%s %s: %s, want %s", resolver.Address, answer.Type, answer.Outcome, want[i][j])
			}
		}
	}
	if text := d.run(t, "dns", "compare", "service.example", "--resolver", good, "--no-system", "--type", "a"); !strings.Contains(text, "answered    192.0.2.80") {
		t.Fatal(text)
	}
	for _, args := range [][]string{
		{"dns", "compare"}, {"dns", "compare", "service.example", "--no-system"}, {"dns", "compare", "a.example", "--resolver"},
		{"dns", "compare", "a.example", "--type", "mx"}, {"dns", "resolver", "add", "dns.example"}, {"dns", "nonsense"},
	} {
		d.fail(t, args...)
	}
}

func TestPingMethod(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	d.fail(t, "ping", "127.0.0.1", "--method", "raw")
	d.fail(t, "ping", "127.0.0.1", "--method")
	if runtime.GOOS != "windows" {
		d.fail(t, "ping", "127.0.0.1", "--method", "native")
		return
	}
	if out := d.run(t, "ping", "--method=native", "127.0.0.1", "--count", "1", "--json"); !strings.Contains(out, `"method": "native"`) {
		t.Fatal(out)
	}
}

func TestFamilyOptionsReachEveryCommand(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	d.path.Probe = &scriptedProbe{}
	for _, command := range []string{"ping", "trace", "path"} {
		for option, address := range map[string]string{"-4": "::1", "-6": "127.0.0.1", "--family=ipv6": "127.0.0.1"} {
			if err := d.fail(t, command, address, option); !errors.Is(err, service.ErrNoFamilyAddress) {
				t.Errorf("%s %s %s: %v", command, address, option, err)
			}
		}
	}
}

// Four holders fill the slots that every Nuntius process of this directory
// shares, so the program itself has to wait.
func TestProgramWaitsForASlot(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	d.path.Probe = &scriptedProbe{}
	slots := nodestore.NewChecks(d.root)
	var release func()
	for range 4 {
		next, err := slots.AcquireSlot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if release == nil {
			release = next
		} else {
			defer next()
		}
	}
	if err := d.fail(t, "ping", "127.0.0.1", "--timeout", "100ms"); !errors.Is(err, port.ErrChecksBusy) {
		t.Fatal(err)
	}
	release()
	d.run(t, "ping", "127.0.0.1")
}
