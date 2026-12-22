package service

import (
	"testing"

	"nuntius/internal/core/model"
)

func TestCompareSnapshotsIgnoresDNSOrder(t *testing.T) {
	from := model.Snapshot{Name: "a", State: model.NetworkState{DNS: model.DNSConfig{Servers: []string{"1.1.1.1", "8.8.8.8"}}}}
	to := model.Snapshot{Name: "b", State: model.NetworkState{DNS: model.DNSConfig{Servers: []string{"8.8.8.8", "1.1.1.1"}}}}

	got := CompareSnapshots(from, to)
	if len(got.Changes) != 0 {
		t.Fatalf("expected no changes, got %#v", got.Changes)
	}
}

func TestCompareSnapshotsDetectsAddedDNS(t *testing.T) {
	from := model.Snapshot{Name: "a", State: model.NetworkState{DNS: model.DNSConfig{Servers: []string{"1.1.1.1"}}}}
	to := model.Snapshot{Name: "b", State: model.NetworkState{DNS: model.DNSConfig{Servers: []string{"1.1.1.1", "8.8.8.8"}}}}

	got := CompareSnapshots(from, to)
	if len(got.Changes) != 1 {
		t.Fatalf("expected 1 change, got %#v", got.Changes)
	}
	if got.Changes[0].Kind != "added" || got.Changes[0].After != "8.8.8.8" {
		t.Fatalf("unexpected change: %#v", got.Changes[0])
	}
}

func TestCompareSnapshotsDetectsInterfaceFlagChange(t *testing.T) {
	from := model.Snapshot{Name: "a", State: model.NetworkState{Interfaces: []model.NetworkInterface{{Name: "eth0", Flags: []string{"up"}}}}}
	to := model.Snapshot{Name: "b", State: model.NetworkState{Interfaces: []model.NetworkInterface{{Name: "eth0", Flags: []string{"down"}}}}}

	got := CompareSnapshots(from, to)
	if len(got.Changes) != 2 {
		t.Fatalf("expected removed+added interface state, got %#v", got.Changes)
	}
}

func TestCompareSnapshotsOrdersChanges(t *testing.T) {
	var to model.Snapshot
	for _, last := range "9517382640" {
		to.State.DNS.Servers = append(to.State.DNS.Servers, "192.0.2."+string(last))
	}
	for range 20 {
		for i, change := range CompareSnapshots(model.Snapshot{}, to).Changes {
			if want := "192.0.2." + string(rune('0'+i)); change.After != want {
				t.Fatal(change.After, want)
			}
		}
	}
}
