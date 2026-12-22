package service

import (
	"reflect"
	"testing"

	"nuntius/internal/core/model"
)

func TestCompareTraces(t *testing.T) {
	tests := []struct {
		name string
		old  model.TraceResult
		new  model.TraceResult
		want model.TraceComparison
	}{
		{
			name: "unchanged trace",
			old: model.TraceResult{
				Reached: true,
				Hops: []model.TraceHop{
					{Hop: 1, Address: "192.0.2.1"},
					{Hop: 2, Address: "192.0.2.2"},
				},
			},
			new: model.TraceResult{
				Reached: true,
				Hops: []model.TraceHop{
					{Hop: 1, Address: "192.0.2.1"},
					{Hop: 2, Address: "192.0.2.2"},
				},
			},
			want: model.TraceComparison{
				OldReached: true,
				NewReached: true,
			},
		},
		{
			name: "address changed at same hop",
			old: model.TraceResult{
				Hops: []model.TraceHop{{Hop: 2, Address: "192.0.2.2"}},
			},
			new: model.TraceResult{
				Hops: []model.TraceHop{{Hop: 2, Address: "198.51.100.2"}},
			},
			want: model.TraceComparison{
				AddressChanges: []model.TraceHopAddressChange{
					{
						Hop:           2,
						BeforeAddress: "192.0.2.2",
						AfterAddress:  "198.51.100.2",
					},
				},
			},
		},
		{
			name: "added and removed hops",
			old: model.TraceResult{
				Hops: []model.TraceHop{
					{Hop: 1, Address: "192.0.2.1"},
					{Hop: 3, Address: "192.0.2.3"},
				},
			},
			new: model.TraceResult{
				Hops: []model.TraceHop{
					{Hop: 2, Address: "198.51.100.2"},
					{Hop: 3, Address: "192.0.2.3"},
				},
			},
			want: model.TraceComparison{
				RemovedHops: []model.TraceHop{{Hop: 1, Address: "192.0.2.1"}},
				AddedHops:   []model.TraceHop{{Hop: 2, Address: "198.51.100.2"}},
			},
		},
		{
			name: "reachability changed",
			old:  model.TraceResult{Reached: false},
			new:  model.TraceResult{Reached: true},
			want: model.TraceComparison{
				ReachedChanged: true,
				OldReached:     false,
				NewReached:     true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CompareTraces(tt.old, tt.new)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("CompareTraces() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// route builds a trace from hop addresses. "*" is a hop without a reply.
func route(reached bool, addresses ...string) model.TraceResult {
	out := model.TraceResult{Reached: reached}
	for i, address := range addresses {
		hop := model.TraceHop{Hop: i + 1, Address: address, Status: model.ProbeReply}
		if address == "*" {
			hop = model.TraceHop{Hop: i + 1, TimedOut: true, Status: model.ProbeNoReply}
		}
		out.Hops = append(out.Hops, hop)
	}
	return out
}

func numbers(hops []model.TraceHop) []int {
	out := []int{}
	for _, hop := range hops {
		out = append(out, hop.Hop)
	}
	return out
}

func TestCompareTracesAlignsHops(t *testing.T) {
	const a, b, c, d, e, x, y = "192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "198.51.100.1", "198.51.100.2"
	cases := []struct {
		name           string
		old, new       model.TraceResult
		added, removed []int
		changed        []model.TraceHopAddressChange
		unknown        []string
	}{
		{"one hop inserted", route(true, a, b, c, d), route(true, a, x, b, c, d), []int{2}, []int{}, nil, nil},
		{"one hop removed", route(true, a, x, b, c, d), route(true, a, b, c, d), []int{}, []int{2}, nil, nil},
		{"first hop inserted", route(true, a, b), route(true, x, a, b), []int{1}, []int{}, nil, nil},
		{"insert and later change", route(true, a, b, c, d), route(true, a, x, b, y, d), []int{2}, []int{}, []model.TraceHopAddressChange{{Hop: 3, AfterHop: 4, BeforeAddress: c, AfterAddress: y}}, nil},
		{"silent hop now", route(true, a, b, c), route(true, a, "*", c), []int{}, []int{}, nil, []string{model.HopUnresponsiveAfter}},
		{"silent hop before", route(true, a, "*", c), route(true, a, b, c), []int{}, []int{}, nil, []string{model.HopUnresponsiveBefore}},
		{"silent in both", route(true, a, "*", c), route(true, a, "*", c), []int{}, []int{}, nil, []string{model.HopUnresponsiveBoth}},
		{"silent hop inserted", route(true, a, b, c), route(true, a, "*", b, c), []int{}, []int{}, nil, []string{model.HopUnresponsiveAfter}},
		{"target stopped answering", route(true, a, b, c), route(false, a, b, "*", "*"), []int{}, []int{}, nil, []string{model.HopUnresponsiveAfter, model.HopUnresponsiveAfter}},
		{"second trace cut short", route(true, a, b, c, d), route(false, a, b), []int{}, []int{}, nil, []string{model.HopNotTracedAfter, model.HopNotTracedAfter}},
		{"first trace cut short", route(false, a), route(true, a, b), []int{}, []int{}, nil, []string{model.HopNotTracedBefore}},
		{"different destination", route(true, a, b, d), route(true, a, b, e), []int{}, []int{}, []model.TraceHopAddressChange{{Hop: 3, BeforeAddress: d, AfterAddress: e}}, nil},
	}
	for _, tc := range cases {
		got := CompareTraces(tc.old, tc.new)
		var unknown []string
		for _, hop := range got.UnknownHops {
			unknown = append(unknown, hop.Reason)
		}
		if !reflect.DeepEqual(numbers(got.AddedHops), tc.added) || !reflect.DeepEqual(numbers(got.RemovedHops), tc.removed) || !reflect.DeepEqual(got.AddressChanges, tc.changed) || !reflect.DeepEqual(unknown, tc.unknown) {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}

func TestCompareTracesWithItselfFindsNothing(t *testing.T) {
	// A routing loop repeats addresses.
	loop := route(false, "192.0.2.1", "192.0.2.2", "192.0.2.1", "192.0.2.2", "192.0.2.1")
	if got := CompareTraces(loop, loop); !reflect.DeepEqual(got, model.TraceComparison{}) {
		t.Fatalf("%+v", got)
	}
}
