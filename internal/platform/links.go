package platform

import (
	"context"
	"net"
	"regexp"

	"nuntius/internal/core/model"
)

// LinkInspector classifies interfaces from local OS data only.
type LinkInspector struct{}

var (
	tunnelInterface  = regexp.MustCompile(`(?i)^(tailscale|zerotier|wireguard|openvpn|utun|tun|tap|wg|zt|ppp|ipsec|gif|stf)([0-9]|[ _.-]|$)`)
	virtualInterface = regexp.MustCompile(`(?i)^(veth|docker|br-|virbr|vmnet|vEthernet|bridge|awdl|llw|ap[0-9]|anpi|dummy|podman|cni|flannel|cali)`)
)

func (LinkInspector) Kinds(ctx context.Context, ifaces []model.NetworkInterface) map[string]model.LinkKind {
	native := nativeLinkKinds(ctx, ifaces)
	out := make(map[string]model.LinkKind, len(ifaces))
	for _, iface := range ifaces {
		kind := native[iface.Name]
		switch {
		case hasInterfaceFlag(iface, "loopback"):
			kind = model.LinkLoopback
		// Tunnel drivers such as Wintun report a generic or Ethernet type.
		case tunnelInterface.MatchString(iface.Name):
			kind = model.LinkTunnel
		case virtualInterface.MatchString(iface.Name):
			kind = model.LinkVirtual
		case kind == "":
			kind = model.LinkOther
		}
		out[iface.Name] = kind
	}
	return out
}

func hasInterfaceFlag(iface model.NetworkInterface, want string) bool {
	for _, flag := range iface.Flags {
		if flag == want {
			return true
		}
	}
	return false
}

// Egress asks the kernel which source address it would use. Connecting a UDP
// socket selects a route but sends nothing. The targets are reserved for
// documentation, so even a later mistake could not reach a real host.
func (LinkInspector) Egress(ctx context.Context, ifaces []model.NetworkInterface) (string, string) {
	return egressInterface(ctx, ifaces, "udp4", "192.0.2.1:9"), egressInterface(ctx, ifaces, "udp6", "[2001:db8::1]:9")
}

func egressInterface(ctx context.Context, ifaces []model.NetworkInterface, network, target string) string {
	conn, err := (&net.Dialer{}).DialContext(ctx, network, target)
	if err != nil {
		return ""
	}
	defer conn.Close()
	local, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return ""
	}
	for _, iface := range ifaces {
		for _, address := range iface.Addresses {
			if ip := net.ParseIP(address.Address); ip != nil && ip.Equal(local.IP) {
				return iface.Name
			}
		}
	}
	return ""
}
