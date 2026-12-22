package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func sampleState() model.NetworkState {
	return model.NetworkState{
		CapturedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Hostname:   "secret-host", OS: "linux", Arch: "arm64",
		Interfaces: []model.NetworkInterface{
			{Name: "lo", MTU: 65536, Flags: []string{"up", "loopback"}, Addresses: []model.IPAddress{{CIDR: "127.0.0.1/8"}}},
			{Name: "enx00e04c680001", MAC: "00:e0:4c:68:00:01", MTU: 1500, Flags: []string{"up"}, Addresses: []model.IPAddress{{CIDR: "192.168.7.21/24"}}},
			{Name: "wlan-kim", MTU: 1400, Flags: []string{"up"}},
		},
		Routes: []model.Route{
			{Destination: "0.0.0.0/0", Gateway: "192.168.7.1", Interface: "wlan-kim", Metric: 100},
			{Destination: "0.0.0.0/0", Gateway: "192.168.7.1", Interface: "enx00e04c680001", Metric: 600},
		},
		DNS:         model.DNSConfig{Servers: []string{"192.168.7.1", "fec0:0:0:ffff::1", "fec0:0:0:ffff::2%1"}, Search: []string{"corp.example"}},
		Listeners:   []model.Listener{{Local: "0.0.0.0:22", Process: "sshd"}},
		Connections: []model.Connection{{Remote: "203.0.113.9:443", Process: "browser"}},
	}
}

var sampleKinds = map[string]model.LinkKind{"lo": model.LinkLoopback, "enx00e04c680001": model.LinkEthernet, "wlan-kim": model.LinkWiFi}

func TestBasicObservationHoldsNoIdentifiers(t *testing.T) {
	o := BuildObservation(NewID("node"), sampleState(), LinkFacts{Kinds: sampleKinds}, model.DetailBasic)
	data, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"192.168", "127.0.0.1", "203.0.113", "00:e0:4c", "enx", "wlan-kim", "secret-host", "corp.example", "sshd", "browser", "fec0"} {
		if strings.Contains(string(data), private) {
			t.Errorf("basic export contains %q: %s", private, data)
		}
	}
	if o.DNS.ServerCount != 1 || o.DNS.Status != model.DNSConfigured {
		t.Errorf("DNS %#v", o.DNS)
	}
	if o.Routes.IPv4.LinkRef != "wifi-1" || o.Routes.IPv6.Default != model.Absent || len(o.Missing) != 0 {
		t.Errorf("routes %#v missing %#v", o.Routes, o.Missing)
	}
}

func TestEgressOverridesRouteMetric(t *testing.T) {
	o := BuildObservation(NewID("node"), sampleState(), LinkFacts{Kinds: sampleKinds, EgressIPv4: "enx00e04c680001"}, model.DetailBasic)
	if o.Routes.IPv4.LinkRef != "ethernet-1" {
		t.Fatal(o.Routes)
	}
}

// Full-tunnel VPNs either split the default route in two halves or leave the
// physical default route in place and use a policy rule.
func TestFullTunnelIsTheDefaultLink(t *testing.T) {
	halves := []model.Route{{Destination: "0.0.0.0/1", Interface: "tun0"}, {Destination: "128.0.0.0/1", Interface: "tun0"}}
	physical := sampleState().Routes
	for name, routes := range map[string][]model.Route{"halves": halves, "halves over physical": append(halves, physical...), "policy rule": physical} {
		state := sampleState()
		state.Interfaces = append(state.Interfaces, model.NetworkInterface{Name: "tun0", MTU: 1420, Flags: []string{"up"}})
		state.Routes = routes
		kinds := map[string]model.LinkKind{"tun0": model.LinkTunnel}
		o := BuildObservation(NewID("node"), state, LinkFacts{Kinds: kinds, EgressIPv4: "tun0"}, model.DetailBasic)
		if link := routeLink(o, o.Routes.IPv4); o.Routes.IPv4.Default != model.Present || link.Kind != model.LinkTunnel || link.MTU != 1420 {
			t.Errorf("%s: %#v %#v", name, o.Routes.IPv4, link)
		}
	}
}

func TestExtendedObservationListsOnlyConsentedFields(t *testing.T) {
	o := BuildObservation(NewID("node"), sampleState(), LinkFacts{Kinds: sampleKinds}, model.DetailExtended)
	data, _ := json.Marshal(o)
	for _, want := range []string{"secret-host", "192.168.7.21/24", "192.168.7.1", "wlan-kim"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, never := range []string{"00:e0:4c", "sshd", "browser", "203.0.113", "corp.example"} {
		if strings.Contains(string(data), never) {
			t.Errorf("extended export contains %q", never)
		}
	}
}

// Consent covers names and addresses, not the hardware address inside them.
func TestExtendedObservationHidesEmbeddedMAC(t *testing.T) {
	state := sampleState()
	state.Hostname = "pi-00E04C680001"
	state.Interfaces[1].Addresses = []model.IPAddress{
		{CIDR: "fe80::2e0:4cff:fe68:1/64"}, {CIDR: "2001:db8:7:1:2e0:4cff:fe68:1/64"}, {CIDR: "2001:db8:7:1:1234:5678:9abc:def0/64"},
	}
	state.Interfaces[2].Name = "lan 00-e0-4c-68-00-01"
	state.Routes = []model.Route{
		{Destination: "::/0", Gateway: "fe80::2e0:4cff:fe68:9%enx00e04c680001", Interface: "enx00e04c680001"},
		{Destination: "::/0", Gateway: "fe80::1%enx00e04c680001", Interface: "enx00e04c680001"},
	}
	state.DNS.Servers = []string{"fe80::2e0:4cff:fe68:9%3", "fd00::53"}
	built := BuildObservation("node-"+strings.Repeat("0", 32), state, LinkFacts{Kinds: sampleKinds}, model.DetailExtended)
	built.ID = "obs-" + strings.Repeat("0", 32) // a random one can contain the digits below
	data, err := EncodeObservation(built)
	if err != nil {
		t.Fatal(err)
	}
	for _, mac := range []string{"e04c68", "e0-4c", "4cff", "fe68"} {
		if strings.Contains(strings.ToLower(string(data)), mac) {
			t.Errorf("contains %q", mac)
		}
	}
	o, err := DecodeObservation(data)
	if err != nil {
		t.Fatal(err)
	}
	e := o.Extended
	got := fmt.Sprintf("%v %v %v %v %v", e.Hostname, e.Links[1], e.Links[2], e.Gateways, e.DNSServers)
	const want = "pi-(hidden) {ethernet-1 enx(hidden) [fe80::/64 2001:db8:7:1::/64 2001:db8:7:1:1234:5678:9abc:def0/64]} {other-1 lan (hidden) []} [fe80::/64 fe80::1%enx(hidden)] [fe80::/64 fd00::53]"
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestFailedCollectionIsUnknownNotAbsent(t *testing.T) {
	state := sampleState()
	state.Routes, state.DNS = nil, model.DNSConfig{}
	state.Warnings = []string{"routes: ::/0: exit status 1", "dns: secret path /home/kim"}
	o := BuildObservation(NewID("node"), state, LinkFacts{Kinds: sampleKinds}, model.DetailBasic)
	if o.Routes.IPv4.Default != model.Absent || o.Routes.IPv6.Default != model.PresenceUnknown || o.DNS.Status != model.DNSUnknown {
		t.Fatalf("%#v %#v", o.Routes, o.DNS)
	}
	if len(o.Missing) != 2 || o.Missing[0].Field != "routes.ipv6" || o.Missing[1].Field != "dns" {
		t.Fatal(o.Missing)
	}
	if data, _ := json.Marshal(o); strings.Contains(string(data), "kim") {
		t.Fatal("collector error text leaked")
	}
}

func TestCaptureNeedsRegistration(t *testing.T) {
	store := &memoryNodes{}
	s := ObservationService{Nodes: store}
	if _, err := s.Capture(context.Background(), model.DetailBasic); err == nil || !strings.Contains(err.Error(), "node add") {
		t.Fatal(err)
	}
	if store.identity.ID != "" {
		t.Fatal("capture created an identity")
	}
}

// Windows reports the loopback MTU as 0xFFFFFFFF, which net.Interface turns into -1.
func TestUnlimitedMTUSurvivesExchange(t *testing.T) {
	state := sampleState()
	state.Interfaces[0].MTU = -1
	data, err := EncodeObservation(BuildObservation(NewID("node"), state, LinkFacts{Kinds: sampleKinds}, model.DetailBasic))
	if err != nil {
		t.Fatal(err)
	}
	if o, err := DecodeObservation(data); err != nil || o.Links[0].MTU != 0 {
		t.Fatal(o.Links, err)
	}
}

func TestManyInterfacesStayImportable(t *testing.T) {
	state, kinds := sampleState(), map[string]model.LinkKind{"uplink": model.LinkEthernet}
	state.Interfaces, state.Routes = nil, []model.Route{{Destination: "::/0", Interface: "uplink"}}
	for i := range 400 {
		name := fmt.Sprint("veth", i)
		kinds[name] = model.LinkVirtual
		state.Interfaces = append(state.Interfaces, model.NetworkInterface{Name: name, MTU: 1500})
	}
	state.Interfaces = append(state.Interfaces, model.NetworkInterface{Name: "uplink", MTU: 9000})
	for _, detail := range []model.DetailLevel{model.DetailBasic, model.DetailExtended} {
		data, err := EncodeObservation(BuildObservation(NewID("node"), state, LinkFacts{Kinds: kinds, EgressIPv4: "veth399"}, detail))
		if err != nil {
			t.Fatal(err)
		}
		o, err := DecodeObservation(data)
		if err != nil {
			t.Fatal(err)
		}
		if len(o.Links) != maxObservedItems || routeLink(o, o.Routes.IPv6).MTU != 9000 || routeLink(o, o.Routes.IPv4).Kind != model.LinkVirtual {
			t.Fatal(len(o.Links), o.Routes)
		}
		if len(o.Missing) != 1 || o.Missing[0] != (model.MissingField{Field: "links", Reason: model.MissingTruncated}) {
			t.Fatal(o.Missing)
		}
		if o.Extended != nil && (len(o.Extended.Links) != maxObservedItems || o.Extended.Links[0].Name != "veth0" || o.Extended.Links[255].Name != "uplink") {
			t.Fatal(len(o.Extended.Links))
		}
	}
}
