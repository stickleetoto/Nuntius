package service

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const (
	DefaultPingCount    = 4
	DefaultProbeTimeout = 2 * time.Second
	DefaultMaxHops      = 20
)

// PathService measures the path to a target. Every method resolves the target
// first and probes only the chosen address.
type PathService struct {
	Probe    port.PathProbe
	Resolver port.Resolver
	// Family restricts the address choice. Empty accepts the first address.
	Family model.AddressFamily
	Budget Budget
}

func (s PathService) Ping(ctx context.Context, target string, count int, timeout time.Duration) (model.PingResult, error) {
	ctx, leave, err := s.Budget.enter(ctx)
	if err != nil {
		return model.PingResult{Target: target}, err
	}
	defer leave()
	started := time.Now()
	address, err := ResolveAddress(ctx, s.Resolver, target, s.Family)
	if err != nil {
		return model.PingResult{Target: target, StartedAt: started.UTC()}, err
	}
	return s.ping(ctx, started, target, address, count, timeout)
}

func (s PathService) ping(ctx context.Context, started time.Time, target string, address netip.Addr, count int, timeout time.Duration) (model.PingResult, error) {
	if s.Probe == nil {
		return model.PingResult{}, fmt.Errorf("path probe is not configured")
	}
	if count <= 0 {
		count = DefaultPingCount
	}
	if count > 100 {
		return model.PingResult{}, fmt.Errorf("ping count must be 100 or less")
	}
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	result, err := s.Probe.Ping(ctx, address, count, timeout)
	result.Stats = pingStats(result.Samples)
	result.Target, result.ResolvedIP, result.Family = target, address.String(), FamilyOf(address)
	result.StartedAt, result.DurationMS = started.UTC(), time.Since(started).Milliseconds()
	return result, err
}

func (s PathService) Trace(ctx context.Context, target string, maxHops int, timeout time.Duration) (model.TraceResult, error) {
	ctx, leave, err := s.Budget.enter(ctx)
	if err != nil {
		return model.TraceResult{Target: target}, err
	}
	defer leave()
	started := time.Now()
	address, err := ResolveAddress(ctx, s.Resolver, target, s.Family)
	if err != nil {
		return model.TraceResult{Target: target, StartedAt: started.UTC()}, err
	}
	return s.trace(ctx, started, target, address, maxHops, timeout)
}

func (s PathService) trace(ctx context.Context, started time.Time, target string, address netip.Addr, maxHops int, timeout time.Duration) (model.TraceResult, error) {
	if s.Probe == nil {
		return model.TraceResult{}, fmt.Errorf("path probe is not configured")
	}
	if maxHops <= 0 {
		maxHops = DefaultMaxHops
	}
	if maxHops > 64 {
		return model.TraceResult{}, fmt.Errorf("max hops must be 64 or less")
	}
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	result, err := s.Probe.Trace(ctx, address, maxHops, timeout)
	result.Target, result.ResolvedIP, result.Family = target, address.String(), FamilyOf(address)
	result.StartedAt, result.DurationMS = started.UTC(), time.Since(started).Milliseconds()
	result.MaxHops, result.ProbeTimeoutMS = maxHops, timeout.Milliseconds()
	return result, err
}

func (s PathService) Inspect(ctx context.Context, target string, count, maxHops int, timeout time.Duration) (model.PathReport, error) {
	started := time.Now()
	report := model.PathReport{Target: target, StartedAt: started.UTC(), Overall: "ok"}
	finish := func(err error) (model.PathReport, error) {
		report.DurationMS = time.Since(started).Milliseconds()
		if err != nil && report.Overall == "ok" {
			report.Overall = "degraded"
		}
		return report, err
	}

	if err := ctx.Err(); err != nil {
		return finish(err)
	}
	ctx, leave, err := s.Budget.enter(ctx)
	if err != nil {
		return finish(err)
	}
	defer leave()
	address, err := ResolveAddress(ctx, s.Resolver, target, s.Family)
	if err != nil {
		return finish(err)
	}

	ping, pingErr := s.ping(ctx, time.Now(), target, address, count, timeout)
	if pingErr == nil {
		report.Ping = &ping
		if ping.Sent > 0 && ping.Unparsed == ping.Sent {
			report.Overall = "degraded"
			report.Warnings = append(report.Warnings, "the ping output was not understood, so reachability is unknown")
		} else if ping.Received == 0 {
			report.Overall = "unreachable"
		} else if ping.LossPercent > 0 || ping.JitterMS > 50 {
			report.Overall = "degraded"
		}
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && report.Ping != nil {
			report.Warnings = append(report.Warnings, "trace: the time limit was reached before it could start")
			if report.Overall == "ok" {
				report.Overall = "degraded"
			}
			return finish(nil)
		}
		return finish(err)
	}
	if pingErr != nil {
		report.Warnings = append(report.Warnings, "ping: "+pingErr.Error())
		report.Overall = "degraded"
	}

	trace, traceErr := s.trace(ctx, time.Now(), target, address, maxHops, timeout)
	if traceErr == nil {
		report.Trace = &trace
		if trace.Reached && report.Overall == "unreachable" {
			// ICMP echo can be filtered independently of general path reachability.
			report.Overall = "degraded"
			report.Warnings = append(report.Warnings, "ICMP echo received no replies, but traceroute reached the target")
		}
		if !trace.Reached && report.Overall == "ok" {
			report.Overall = "degraded"
		}
	}
	// The time limit ends the trace. Finished ping results and hops stay usable.
	if err := ctx.Err(); err != nil && (!errors.Is(err, context.DeadlineExceeded) || report.Ping == nil && report.Trace == nil) {
		return finish(err)
	}
	if traceErr != nil {
		report.Warnings = append(report.Warnings, "trace: "+traceErr.Error())
		if report.Overall == "ok" {
			report.Overall = "degraded"
		}
	}
	return finish(nil)
}
