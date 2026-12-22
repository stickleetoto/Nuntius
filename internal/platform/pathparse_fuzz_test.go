package platform

import (
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"nuntius/internal/core/model"
)

func FuzzParsePing(f *testing.F) {
	files, _ := filepath.Glob("testdata/*-ping*.txt")
	for _, file := range files {
		f.Add(fixture(f, strings.TrimSuffix(filepath.Base(file), ".txt")), "192.0.2.1")
	}
	f.Add("\n::1\n::1: time<1ms\n\n", "::1")
	f.Fuzz(func(t *testing.T, output, address string) {
		target, err := netip.ParseAddr(address)
		if err != nil {
			t.Skip()
		}
		got := parsePing(output, target)
		if got.Status == "" || got.Success != (got.Status == model.ProbeReply) || got.Success != (got.RTTMS != nil) {
			t.Fatalf("%+v", got)
		}
		if got.Success && (*got.RTTMS < 0 || *got.RTTMS > maxRTTMS || !strings.ContainsAny(output, "=<")) {
			t.Fatalf("invented RTT %v", *got.RTTMS)
		}
	})
}

func FuzzParseTrace(f *testing.F) {
	f.Add(fixture(f, "windows-ko-tracert-timeout"), "192.0.2.1")
	f.Add(" 1?: [LOCALHOST] pmtu 1500\n 1:  192.0.2.1  0.5ms\n 1:  192.0.2.1  0.7ms reached\n", "192.0.2.1")
	f.Add(" 1  ::1  <1 ms !H\n 2  *\n", "::1")
	f.Fuzz(func(t *testing.T, output, address string) {
		target, err := netip.ParseAddr(address)
		if err != nil {
			t.Skip()
		}
		got := parseTrace(output, target, 20)
		last := 0
		for _, hop := range got.Hops {
			if hop.Hop <= last || hop.Hop > 20 || hop.Status == "" || hop.TimedOut != (hop.Status == model.ProbeNoReply) || (hop.Replies > 0) != (hop.RTTMS != nil) || hop.Probes < hop.Replies {
				t.Fatalf("%+v", hop)
			}
			last = hop.Hop
		}
		if got.Unparsed != (len(got.Hops) == 0) {
			t.Fatalf("%+v", got)
		}
	})
}
