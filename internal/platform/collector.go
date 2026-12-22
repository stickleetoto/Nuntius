package platform

import "nuntius/internal/core/port"

// NewCollector reads the full network state.
func NewCollector() port.Collector {
	return nativeCollector{sockets: true}
}

// NewLinkCollector skips sockets and processes. Observations never contain
// them, and reading them is the slowest part on busy hosts.
func NewLinkCollector() port.Collector {
	return nativeCollector{}
}
