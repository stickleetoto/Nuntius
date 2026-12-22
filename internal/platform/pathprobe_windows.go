package platform

import (
	"net/netip"
	"strconv"
	"time"
)

func pingCommand(address netip.Addr, timeout time.Duration) (string, []string) {
	return "ping", []string{"-n", "1", "-w", strconv.FormatInt(timeout.Milliseconds(), 10), address.String()}
}

func traceTools(address netip.Addr, maxHops int, timeout time.Duration) []traceTool {
	return []traceTool{{name: "tracert", protocol: "icmp", args: []string{"-d", "-h", strconv.Itoa(maxHops), "-w", strconv.FormatInt(timeout.Milliseconds(), 10), address.String()}}}
}
