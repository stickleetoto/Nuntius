package platform

import (
	"os"
	"path/filepath"
	"testing"

	"nuntius/internal/core/model"
)

func TestSysfsLinkKinds(t *testing.T) {
	root := t.TempDir()
	write := func(path, contents string) {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("eth0/type", "1\n")
	write("eth0/device/x", "")
	write("wlan0/type", "1\n")
	write("wlan0/device/x", "")
	write("wlan0/phy80211/x", "")
	write("br0/type", "1\n")
	write("overlay/type", "65534\n")
	want := map[string]model.LinkKind{"eth0": model.LinkEthernet, "wlan0": model.LinkWiFi, "br0": model.LinkVirtual, "overlay": model.LinkTunnel}
	var ifaces []model.NetworkInterface
	for name := range want {
		ifaces = append(ifaces, model.NetworkInterface{Name: name})
	}
	ifaces = append(ifaces, model.NetworkInterface{Name: ".."}, model.NetworkInterface{Name: "gone"})
	got := sysfsLinkKinds(root, ifaces)
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for name, kind := range want {
		if got[name] != kind {
			t.Errorf("%s: got %s want %s", name, got[name], kind)
		}
	}
}
