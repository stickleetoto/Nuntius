package platform

import (
	"net/netip"
	"strconv"
	"time"
)

func pingCommand(address netip.Addr, timeout time.Duration) (string, []string) {
	if address.Is6() {
		// ping6 has no reply timeout option. The caller ends it instead.
		return "ping6", []string{"-n", "-c", "1", address.String()}
	}
	return "ping", []string{"-n", "-c", "1", "-W", strconv.FormatInt(timeout.Milliseconds(), 10), address.String()}
}

func traceTools(address netip.Addr, maxHops int, timeout time.Duration) []traceTool {
	name := "traceroute"
	if address.Is6() {
		name = "traceroute6"
	}
	return []traceTool{{name: name, protocol: "udp", args: []string{"-n", "-m", strconv.Itoa(maxHops), "-w", strconv.Itoa(wholeSeconds(timeout)), "-q", "1", address.String()}}}
}
