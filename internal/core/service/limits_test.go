package service

import (
	"bytes"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func manyInterfaces(n int) model.NetworkState {
	state := sampleState()
	state.Interfaces = nil
	for i := range n {
		state.Interfaces = append(state.Interfaces, model.NetworkInterface{Name: fmt.Sprint("veth", i), MTU: 1500})
	}
	state.Routes = []model.Route{{Destination: "0.0.0.0/0", Gateway: "192.0.2.1", Interface: fmt.Sprint("veth", n-1)}}
	return state
}

func addresses(n int) []model.IPAddress {
	out := make([]model.IPAddress, n)
	for i := range out {
		out[i].CIDR = fmt.Sprintf("2001:db8::%x/64", i+1)
	}
	return out
}

// exchange sends an observation through the exchange format and requires that
// nothing is refused or changed.
func exchange(t *testing.T, state model.NetworkState, facts LinkFacts, detail model.DetailLevel) model.Observation {
	t.Helper()
	want := BuildObservation(NewID("node"), state, facts, detail)
	data, err := EncodeObservation(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadObservation(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("changed in exchange\n%.2000s", data)
	}
	return got
}

func truncated(o model.Observation) string {
	var fields []string
	for _, m := range o.Missing {
		if m.Reason == model.MissingTruncated {
			fields = append(fields, m.Field)
		}
	}
	return strings.Join(fields, " ")
}

func TestInterfaceLimit(t *testing.T) {
	for n, want := range map[int]string{255: "", 256: "", 257: "links"} {
		for _, detail := range []model.DetailLevel{model.DetailBasic, model.DetailExtended} {
			o := exchange(t, manyInterfaces(n), LinkFacts{}, detail)
			if len(o.Links) != min(n, 256) || truncated(o) != want || o.Routes.IPv4.LinkRef == "" {
				t.Errorf("%d %s: %d links, truncated %q, route %v", n, detail, len(o.Links), truncated(o), o.Routes.IPv4)
			}
		}
	}
}

func TestDetailListLimits(t *testing.T) {
	for n, cut := range map[int]bool{256: false, 257: true} {
		for field, fill := range map[string]func(*model.NetworkState){
			"extended.links.addresses": func(s *model.NetworkState) { s.Interfaces[0].Addresses = addresses(n) },
			"extended.dns_servers": func(s *model.NetworkState) {
				s.DNS.Servers = nil
				for i := range n {
					s.DNS.Servers = append(s.DNS.Servers, fmt.Sprintf("2001:db8::%x", i+1))
				}
			},
			"extended.default_gateways": func(s *model.NetworkState) {
				for i := range n - 1 { // one is there already
					s.Routes = append(s.Routes, model.Route{Destination: "::/0", Gateway: fmt.Sprintf("fe80::%x", i+1), Interface: "veth0"})
				}
			},
		} {
			state := manyInterfaces(1)
			fill(&state)
			o := exchange(t, state, LinkFacts{}, model.DetailExtended)
			e := o.Extended
			if longest := max(len(e.Links[0].Addresses), len(e.DNSServers), len(e.Gateways)); longest != 256 || (truncated(o) == field) != cut {
				t.Errorf("%s with %d: kept %d, truncated %q", field, n, longest, truncated(o))
			}
		}
	}
}

func TestDecoderListLimits(t *testing.T) {
	state := manyInterfaces(256)
	state.Interfaces[0].Addresses = addresses(256)
	data, err := EncodeObservation(BuildObservation(NewID("node"), state, LinkFacts{}, model.DetailExtended))
	if err != nil {
		t.Fatal(err)
	}
	texts := make([]any, 257)
	links := make([]any, 257)
	for i := range texts {
		texts[i], links[i] = "a", map[string]any{"ref": "other-1", "name": "a"}
	}
	for pointer, list := range map[string][]any{
		"/links": links, "/missing": texts, "/extended/links": links, "/extended/links/0/addresses": texts,
		"/extended/dns_servers": texts, "/extended/default_gateways": texts,
	} {
		if _, err := DecodeObservation(edit(t, data, pointer, list)); err == nil || !strings.Contains(err.Error(), pointer+": has more than 256 entries") {
			t.Errorf("%s: %.200v", pointer, err)
		}
	}
	for _, pointer := range []string{"/extended/links", "/extended/dns_servers", "/extended/default_gateways"} {
		list := texts
		if pointer == "/extended/links" {
			list = links
		}
		if _, err := DecodeObservation(edit(t, data, pointer, list[:256])); err != nil {
			t.Errorf("%s: %.200v", pointer, err)
		}
	}
}

func TestDetailTextIsMadeReadable(t *testing.T) {
	for name, want := range map[string]string{
		strings.Repeat("n", 256): "", strings.Repeat("n", 257): "extended.links.name", strings.Repeat("가", 90): "extended.links.name",
		"a\x1b[2J": "extended.links.name", "pc\u202egnp": "extended.links.name", "\xff": "extended.links.name",
	} {
		state := manyInterfaces(1)
		state.Interfaces[0].Name = name
		o := exchange(t, state, LinkFacts{}, model.DetailExtended)
		if truncated(o) != want || len(o.Extended.Links[0].Name) == 0 {
			t.Errorf("%q: %q, truncated %q", name, o.Extended.Links[0].Name, truncated(o))
		}
	}
}

func TestFileSizeLimitIsExact(t *testing.T) {
	data, want := encodedSample(t, model.DetailExtended)
	full := append(data, bytes.Repeat([]byte(" "), MaxObservationBytes-len(data))...)
	if got, err := ReadObservation(bytes.NewReader(full)); err != nil || got.ID != want.ID {
		t.Fatal(err)
	}
	if _, err := ReadObservation(bytes.NewReader(append(full, ' '))); err == nil || !strings.Contains(err.Error(), "larger than 256 KiB") {
		t.Fatal(err)
	}
}

func TestOversizedDetailIsReduced(t *testing.T) {
	state := manyInterfaces(256)
	for i := range state.Interfaces {
		state.Interfaces[i].Addresses = addresses(200)
	}
	o := exchange(t, state, LinkFacts{}, model.DetailExtended)
	if truncated(o) != "extended.links.addresses" || len(o.Extended.Links) != 256 || len(o.Extended.Links[255].Addresses) == 0 {
		t.Fatal(truncated(o), len(o.Extended.Links))
	}
	// JSON writes < as six bytes, so these names alone exceed the file size.
	for i := range state.Interfaces {
		state.Interfaces[i].Name = strings.Repeat("<", 250) + fmt.Sprint(i)
	}
	o = exchange(t, state, LinkFacts{}, model.DetailExtended)
	if truncated(o) != "extended.links.addresses extended.links" || o.Extended.Hostname != "secret-host" || len(o.Links) != 256 {
		t.Fatal(truncated(o), o.Extended.Hostname)
	}
}

func TestEncodeRefusesWhatDecodeRefuses(t *testing.T) {
	for name, change := range map[string]func(*model.Observation){
		"links":     func(o *model.Observation) { o.Links = make([]model.ObservedLink, 257) },
		"platform":  func(o *model.Observation) { o.Source.OS = "" },
		"node ID":   func(o *model.Observation) { o.NodeID = "me" },
		"time":      func(o *model.Observation) { o.ObservedAt = time.Time{} },
		"nil list":  func(o *model.Observation) { o.Missing = nil },
		"file size": func(o *model.Observation) { o.Extended.Hostname = strings.Repeat("x", MaxObservationBytes) },
	} {
		_, o := encodedSample(t, model.DetailExtended)
		change(&o)
		if data, err := EncodeObservation(o); err == nil || data != nil {
			t.Errorf("%s: wrote %d bytes", name, len(data))
		}
	}
}

func TestRandomStatesSurviveExchange(t *testing.T) {
	seed := time.Now().UnixNano()
	r := rand.New(rand.NewSource(seed))
	t.Logf("seed %d", seed)
	alphabet := []rune("ab0f:-%/.<&\"\\ 가\u1100\x1b\n\u202e\U000e0041\ufffd")
	text := func(limit int) string {
		out := make([]rune, r.Intn(limit))
		for i := range out {
			out[i] = alphabet[r.Intn(len(alphabet))]
		}
		return string(out) + strings.Repeat("\xff", r.Intn(2))
	}
	// Mostly small, sometimes far beyond every limit.
	count := func() int { return r.Intn([]int{3, 20, 300, 700}[r.Intn(4)]) }
	kinds := []model.LinkKind{"", model.LinkEthernet, model.LinkVirtual, model.LinkTunnel}
	for range 40 {
		state := model.NetworkState{CapturedAt: time.Unix(r.Int63n(4e9), r.Int63n(1e9)), Hostname: text(400), OS: "linux", Arch: "arm64"}
		facts := LinkFacts{Kinds: map[string]model.LinkKind{}}
		total := count()
		perLink := r.Intn([]int{3, 20, 300}[r.Intn(3)])
		for i := range total {
			iface := model.NetworkInterface{Name: text(20) + fmt.Sprint(i), MTU: r.Intn(70000) - 1}
			if r.Intn(10) == 0 {
				iface.Name = text(500)
			}
			for a := range r.Intn(perLink + 1) {
				iface.Addresses = append(iface.Addresses, model.IPAddress{CIDR: fmt.Sprintf("10.0.%d.%d/16", a/256, a%256)})
			}
			facts.Kinds[iface.Name] = kinds[r.Intn(len(kinds))]
			state.Interfaces = append(state.Interfaces, iface)
			if r.Intn(5) == 0 {
				state.Routes = append(state.Routes, model.Route{Destination: []string{"0.0.0.0/0", "::/0"}[r.Intn(2)], Gateway: text(300), Interface: iface.Name, Metric: r.Intn(9)})
				facts.EgressIPv4 = iface.Name
			}
		}
		for range r.Intn(1500) * r.Intn(2) {
			state.DNS.Servers = append(state.DNS.Servers, text(40))
		}
		for _, detail := range []model.DetailLevel{model.DetailBasic, model.DetailExtended} {
			exchange(t, state, facts, detail)
		}
	}
}
