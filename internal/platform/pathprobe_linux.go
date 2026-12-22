package platform

import (
	"net/netip"
	"strconv"
	"time"
)

func pingCommand(address netip.Addr, timeout time.Duration) (string, []string) {
	return "ping", []string{"-n", "-c", "1", "-W", strconv.Itoa(wholeSeconds(timeout)), address.String()}
}

func traceTools(address netip.Addr, maxHops int, timeout time.Duration) []traceTool {
	hops := strconv.Itoa(maxHops)
	return []traceTool{
		{name: "traceroute", protocol: "udp", args: []string{"-n", "-m", hops, "-w", strconv.Itoa(wholeSeconds(timeout)), "-q", "1", address.String()}},
		{name: "tracepath", protocol: "udp", args: []string{"-n", "-m", hops, address.String()}},
	}
}
