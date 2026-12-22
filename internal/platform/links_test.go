package platform

import (
	"context"
	"reflect"
	"runtime"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func TestHardwarePortKinds(t *testing.T) {
	got := hardwarePortKinds("\nHardware Port: Ethernet Adapter (en4)\nDevice: en4\nEthernet Address: 00:00:00:00:00:00\n\nHardware Port: Wi-Fi\nDevice: en0\nEthernet Address: N/A\n\nHardware Port: Thunderbolt Bridge\nDevice: bridge0\n\nHardware Port: iPhone USB\nDevice: en7\n")
	want := map[string]model.LinkKind{"en4": model.LinkEthernet, "en0": model.LinkWiFi, "bridge0": model.LinkVirtual, "en7": model.LinkOther}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%#v", got)
	}
}

func TestLinkKindsUseNamesForSoftwareInterfaces(t *testing.T) {
	ifaces := []model.NetworkInterface{
		{Name: "Loopback Pseudo-Interface 1", Flags: []string{"up", "loopback"}},
		{Name: "Tailscale"}, {Name: "utun4"}, {Name: "wg0"}, {Name: "vEthernet (WSL)"}, {Name: "docker0"}, {Name: "mystery"},
	}
	got := LinkInspector{}.Kinds(context.Background(), ifaces)
	want := []model.LinkKind{model.LinkLoopback, model.LinkTunnel, model.LinkTunnel, model.LinkTunnel, model.LinkVirtual, model.LinkVirtual, model.LinkOther}
	for i, iface := range ifaces {
		if got[iface.Name] != want[i] {
			t.Errorf("%s: got %s want %s", iface.Name, got[iface.Name], want[i])
		}
	}
}

// This runs against the real host on every CI platform.
func TestNativeLinkCollection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	state, err := NewLinkCollector().Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Listeners)+len(state.Connections) != 0 {
		t.Fatal("link collector read sockets")
	}
	kinds := LinkInspector{}.Kinds(ctx, state.Interfaces)
	loopback := 0
	for _, iface := range state.Interfaces {
		t.Logf("%s/%s: %s", runtime.GOOS, kinds[iface.Name], map[bool]string{true: "up", false: "down"}[hasInterfaceFlag(iface, "up")])
		if kinds[iface.Name] == model.LinkLoopback {
			loopback++
		}
	}
	if loopback == 0 {
		t.Error("no loopback interface recognized")
	}
	v4, v6 := LinkInspector{}.Egress(ctx, state.Interfaces)
	t.Logf("egress found: IPv4 %t, IPv6 %t", v4 != "", v6 != "")
}
