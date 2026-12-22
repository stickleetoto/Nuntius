package platform

import (
	"context"
	"errors"
	"nuntius/internal/core/model"
	"testing"
)

func TestDualStackRoutes(t *testing.T) {
	v6 := parseIPRoutes("default via fe80::1 dev eth0 proto ra metric 100\nblackhole 2001:db8::/32\n", true)
	if len(v6) != 1 || v6[0].Destination != "::/0" || v6[0].Metric != 100 || v6[0].Interface != "eth0" {
		t.Fatal(v6)
	}
	got, w := dualStackRoutes(context.Background(), func(ctx context.Context, v6 bool) ([]model.Route, error) {
		if v6 {
			return nil, errors.New("unavailable")
		}
		return parseIPRoutes("default dev wg0", false), nil
	})
	if len(w) != 1 || len(got) != 1 || got[0].Destination != "0.0.0.0/0" {
		t.Fatal(got, w)
	}
}

func TestNetstatRouteColumns(t *testing.T) {
	got := parseNetstatRoutes("Destination Gateway Flags Netif Expire\ndefault fe80::1%en0 UGSc en0 12\nfe80::%en0/64 link#5 UCI en0", true)
	if len(got) != 2 || got[0].Destination != "::/0" || got[0].Interface != "en0" || got[1].Destination != "fe80::/64" {
		t.Fatal(got)
	}
}
