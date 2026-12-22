package platform

import (
	"context"
	"syscall"

	"nuntius/internal/core/model"
)

// IANA interface types returned by GetIfEntry.
const (
	ifTypeEthernet = 6
	ifTypePPP      = 23
	ifTypeLoopback = 24
	ifTypeWiFi     = 71
	ifTypeTunnel   = 131
)

func nativeLinkKinds(_ context.Context, ifaces []model.NetworkInterface) map[string]model.LinkKind {
	out := map[string]model.LinkKind{}
	for _, iface := range ifaces {
		row := syscall.MibIfRow{Index: uint32(iface.Index)}
		if err := syscall.GetIfEntry(&row); err != nil {
			continue
		}
		switch row.Type {
		case ifTypeEthernet:
			out[iface.Name] = model.LinkEthernet
		case ifTypeWiFi:
			out[iface.Name] = model.LinkWiFi
		case ifTypeLoopback:
			out[iface.Name] = model.LinkLoopback
		case ifTypePPP, ifTypeTunnel:
			out[iface.Name] = model.LinkTunnel
		}
	}
	return out
}
