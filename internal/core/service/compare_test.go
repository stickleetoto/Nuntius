package service

import (
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func observedAt(minutes ...int) []model.Observation {
	out := make([]model.Observation, len(minutes))
	for i, m := range minutes {
		out[i] = model.Observation{ObservedAt: time.Unix(0, 0).Add(time.Duration(m) * time.Minute)}
	}
	return out
}

func TestPickPair(t *testing.T) {
	cases := []struct {
		name         string
		a, b         []int
		wantA, wantB int
	}{
		{"newest pair within the limit", []int{100, 50}, []int{95, 50}, 100, 95},
		{"older exact match does not win", []int{100, 10}, []int{92, 10}, 100, 92},
		{"closer partner for the later side", []int{100, 96, 91}, []int{95}, 96, 95},
		{"skips observations without a partner", []int{300, 200, 100}, []int{101}, 100, 101},
		{"closest pair beyond the limit", []int{300, 200}, []int{100, 50}, 200, 100},
		{"single entries", []int{1000}, []int{1}, 1000, 1},
	}
	for _, tc := range cases {
		a, b := observedAt(tc.a...), observedAt(tc.b...)
		i, j := pickPair(a, b, 10*time.Minute)
		if i, j = tc.a[i], tc.b[j]; i != tc.wantA || j != tc.wantB {
			t.Errorf("%s: got %d/%d want %d/%d", tc.name, i, j, tc.wantA, tc.wantB)
		}
	}
}

func item(t *testing.T, c model.NodeComparison, field string) model.ComparisonItem {
	t.Helper()
	for _, item := range c.Items {
		if item.Field == field {
			return item
		}
	}
	t.Fatalf("no %s in %#v", field, c.Items)
	return model.ComparisonItem{}
}

func TestCompareObservations(t *testing.T) {
	a := BuildObservation(NewID("node"), sampleState(), LinkFacts{Kinds: sampleKinds}, model.DetailBasic)
	state := sampleState()
	state.CapturedAt = state.CapturedAt.Add(3 * time.Hour)
	state.Interfaces[2].MTU = 1280
	state.DNS = model.DNSConfig{}
	state.Warnings = []string{"dns: failed"}
	b := BuildObservation(NewID("node"), state, LinkFacts{Kinds: sampleKinds}, model.DetailBasic)

	c := CompareObservations(model.Node{Alias: "a"}, model.Node{Alias: "b"}, a, b, 10*time.Minute)
	if got := item(t, c, "ipv4.mtu"); got.Status != model.ComparisonDifferent || got.A != "1400" || got.B != "1280" {
		t.Error(got)
	}
	if got := item(t, c, "ipv4.link_kind"); got.Status != model.ComparisonSame || got.A != "wifi" {
		t.Error(got)
	}
	if got := item(t, c, "ipv6.default_route"); got.Status != model.ComparisonSame || got.A != "absent" {
		t.Error(got)
	}
	// A failed query on one side must not be reported as a difference.
	for _, field := range []string{"dns.status", "dns.server_count"} {
		if got := item(t, c, field); got.Status != model.ComparisonUnknown || got.B != "" {
			t.Error(got)
		}
	}
	if len(c.Warnings) != 2 || c.Warnings[0].Code != WarningSkew || c.Warnings[1].Code != WarningMissing || c.SkewSeconds != 10800 {
		t.Error(c.Warnings, c.SkewSeconds)
	}
}

// A list that was cut can miss the very link that makes two devices alike.
func TestTruncatedListsAreUnknown(t *testing.T) {
	a := BuildObservation(NewID("node"), sampleState(), LinkFacts{Kinds: sampleKinds}, model.DetailBasic)
	for field, missing := range map[string]string{"links.up": "links", "dns.server_count": "dns.server_count"} {
		b := a
		b.Missing = []model.MissingField{{Field: missing, Reason: model.MissingTruncated}}
		for _, c := range []model.NodeComparison{
			CompareObservations(model.Node{}, model.Node{}, a, b, time.Minute), CompareObservations(model.Node{}, model.Node{}, b, a, time.Minute),
		} {
			if got := item(t, c, field); got.Status != model.ComparisonUnknown {
				t.Error(got)
			}
		}
		if got := item(t, CompareObservations(model.Node{}, model.Node{}, a, a, time.Minute), field); got.Status != model.ComparisonSame {
			t.Error(got)
		}
	}
}
