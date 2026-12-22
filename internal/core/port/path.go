package port

import (
	"context"
	"net/netip"
	"time"

	"nuntius/internal/core/model"
)

// PathProbe measures one numeric address. It fills in what it observed; the
// caller adds the requested name, address family and timing.
type PathProbe interface {
	Ping(ctx context.Context, address netip.Addr, count int, timeout time.Duration) (model.PingResult, error)
	Trace(ctx context.Context, address netip.Addr, maxHops int, timeout time.Duration) (model.TraceResult, error)
}

// Resolver is satisfied by *net.Resolver.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}
