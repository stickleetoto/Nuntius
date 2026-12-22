package platform

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"nuntius/internal/core/model"
)

func nativeLinkKinds(_ context.Context, ifaces []model.NetworkInterface) map[string]model.LinkKind {
	return sysfsLinkKinds("/sys/class/net", ifaces)
}

func sysfsLinkKinds(root string, ifaces []model.NetworkInterface) map[string]model.LinkKind {
	out := map[string]model.LinkKind{}
	exists := func(parts ...string) bool {
		_, err := os.Stat(filepath.Join(append([]string{root}, parts...)...))
		return err == nil
	}
	for _, iface := range ifaces {
		// Interface names come from the kernel but still end up in a path.
		if strings.ContainsAny(iface.Name, `/\`) || iface.Name == ".." {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, iface.Name, "type"))
		if err != nil {
			continue
		}
		hardware := strings.TrimSpace(string(raw))
		switch {
		case exists(iface.Name, "wireless"), exists(iface.Name, "phy80211"):
			out[iface.Name] = model.LinkWiFi
		case exists(iface.Name, "tun_flags"), hardware == "65534", hardware == "768", hardware == "769", hardware == "776", hardware == "778":
			out[iface.Name] = model.LinkTunnel
		case hardware == "1" && exists(iface.Name, "device"):
			out[iface.Name] = model.LinkEthernet
		case hardware == "1":
			out[iface.Name] = model.LinkVirtual
		}
	}
	return out
}
