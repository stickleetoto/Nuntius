package service

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"syscall"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const (
	CheckReportVersion = 1
	// DefaultProfileTime bounds one run of a target profile.
	DefaultProfileTime = 90 * time.Second
	tcpTimeout         = 5 * time.Second
	traceProbeTimeout  = time.Second
)

// CheckService runs registered target profiles. It has no way to measure a
// host that is not registered on this device.
type CheckService struct {
	Targets TargetService
	Path    PathService
	DNS     DNSService
	Nodes   port.NodeStorage
	Budget  Budget
}

// Run measures the profile with the given name and only its allowed checks, one
// after the other. A check that the time limit prevented is reported as skipped.
// Cancelling ctx stops the running check, starts no further one, and returns
// ctx's error together with the partial report.
func (s CheckService) Run(ctx context.Context, name string) (model.CheckReport, error) {
	target, err := s.Targets.Get(ctx, name)
	if err != nil {
		return model.CheckReport{}, err
	}
	budget := s.Budget
	if budget.MaxTime <= 0 {
		budget.MaxTime = DefaultProfileTime
	}
	parent := ctx
	ctx, leave, err := budget.enter(ctx)
	if err != nil {
		return model.CheckReport{}, err
	}
	defer leave()

	started := time.Now()
	report := model.CheckReport{Version: CheckReportVersion, Profile: target.Name, Host: target.Host, Family: target.Family, StartedAt: started.UTC(), Checks: []model.ProfileCheck{}}
	if s.Nodes != nil {
		identity, err := s.Nodes.Identity(ctx)
		if err != nil && !errors.Is(err, port.ErrNoIdentity) {
			return model.CheckReport{}, err
		}
		report.NodeID = identity.ID
	}
	run := profileRun{service: s, target: target}
	for _, check := range target.Checks {
		result := model.ProfileCheck{Check: check, Status: model.CheckSkipped, Reason: stopReason(ctx)}
		if ctx.Err() == nil {
			result = run.check(ctx, check)
		}
		report.Checks = append(report.Checks, result)
	}
	if run.address.IsValid() {
		report.ResolvedIP, report.Family = run.address.String(), FamilyOf(run.address)
	}
	report.Overall = overall(report.Checks)
	report.DurationMS = time.Since(started).Milliseconds()
	if errors.Is(parent.Err(), context.Canceled) {
		return report, parent.Err()
	}
	return report, nil
}

func stopReason(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.Canceled) {
		return model.ReasonCancelled
	}
	return model.ReasonTimeLimit
}

func overall(checks []model.ProfileCheck) string {
	out := "ok"
	for _, check := range checks {
		switch check.Status {
		case model.CheckFail:
			return "failed"
		case model.CheckSkipped:
			out = "incomplete"
		case model.CheckDegraded:
			if out == "ok" {
				out = "degraded"
			}
		}
	}
	return out
}

// profileRun resolves the host once, so all checks measure the same address.
type profileRun struct {
	service CheckService
	target  model.TargetProfile
	address netip.Addr
	failure string
}

func (r *profileRun) check(ctx context.Context, check string) model.ProfileCheck {
	out := model.ProfileCheck{Check: check, Status: model.CheckPass}
	fail := func(status model.CheckStatus, reason string) model.ProfileCheck {
		if ctx.Err() != nil {
			status, reason = model.CheckSkipped, stopReason(ctx)
		}
		out.Status, out.Reason = status, reason
		return out
	}
	if check == model.TargetCheckDNS {
		result, err := r.service.DNS.compare(ctx, r.target.Host, DNSOptions{Types: typesOf(r.target.Family)})
		if len(result.Resolvers) > 0 {
			out.DNS = &result
		}
		if err != nil {
			return fail(model.CheckFail, model.ReasonProbeFailed)
		}
		if result.Incomplete {
			return fail(model.CheckSkipped, model.ReasonTimeLimit)
		}
		if reason, status := judgeDNS(result); reason != "" {
			return fail(status, reason)
		}
		return out
	}

	if !r.address.IsValid() && r.failure == "" {
		address, err := ResolveAddress(ctx, r.service.Path.Resolver, r.target.Host, r.target.Family)
		switch {
		case err == nil && !singleHost(address):
			// A name must not lead where a literal address is refused.
			r.failure = model.ReasonBadAddress
		case err == nil:
			r.address = address
		case ctx.Err() != nil:
			return fail(model.CheckSkipped, "")
		case errors.Is(err, ErrNoFamilyAddress):
			r.failure = model.ReasonNoFamily
		default:
			r.failure = model.ReasonNotResolved
		}
	}
	if r.failure != "" {
		return fail(model.CheckFail, r.failure)
	}
	started := time.Now()
	switch check {
	case model.TargetCheckPing:
		result, err := r.service.Path.ping(ctx, started, r.target.Host, r.address, DefaultPingCount, DefaultProbeTimeout)
		if len(result.Samples) > 0 {
			out.Ping = &result
		}
		switch {
		case err != nil:
			return fail(model.CheckFail, model.ReasonProbeFailed)
		case result.Incomplete:
			return fail(model.CheckSkipped, model.ReasonTimeLimit)
		case result.Unparsed == result.Sent:
			return fail(model.CheckDegraded, model.ReasonUnparsed)
		case result.Received == 0:
			return fail(model.CheckFail, model.ReasonNoReply)
		case result.LossPercent > 0:
			return fail(model.CheckDegraded, model.ReasonPacketLoss)
		}
	case model.TargetCheckTrace:
		result, err := r.service.Path.trace(ctx, started, r.target.Host, r.address, DefaultMaxHops, traceProbeTimeout)
		if len(result.Hops) > 0 {
			out.Trace = &result
		}
		switch {
		case err != nil:
			return fail(model.CheckFail, model.ReasonProbeFailed)
		case result.Incomplete:
			return fail(model.CheckSkipped, model.ReasonTimeLimit)
		case result.Unparsed:
			return fail(model.CheckDegraded, model.ReasonUnparsed)
		case !result.Reached:
			// Hosts and routers may ignore trace probes, so this is no failure.
			return fail(model.CheckDegraded, model.ReasonNotReached)
		}
	default:
		result, err := connect(ctx, r.address, checkPort(check))
		out.TCP = &result
		if err != nil {
			return fail(model.CheckFail, dialReason(err))
		}
	}
	return out
}

func typesOf(family model.AddressFamily) []model.DNSRecordType {
	switch family {
	case model.IPv4:
		return []model.DNSRecordType{model.DNSTypeA}
	case model.IPv6:
		return []model.DNSRecordType{model.DNSTypeAAAA}
	}
	return nil
}

// judgeDNS compares outcomes only. Different addresses are normal for services
// that answer by location.
func judgeDNS(result model.DNSComparison) (string, model.CheckStatus) {
	answered, varies, failed := false, false, false
	for _, resolver := range result.Resolvers {
		for i, answer := range resolver.Answers {
			switch answer.Outcome {
			case model.DNSAnswered:
				answered = true
			case model.DNSEmpty, model.DNSNoName:
			default:
				failed = true
			}
			if first := result.Resolvers[0].Answers; i < len(first) && first[i].Outcome != answer.Outcome {
				varies = true
			}
		}
	}
	switch {
	case !answered:
		return model.ReasonNoAnswer, model.CheckFail
	case varies:
		return model.ReasonResolversVary, model.CheckDegraded
	case failed:
		return model.ReasonPartialAnswer, model.CheckDegraded
	}
	return "", model.CheckPass
}

func connect(ctx context.Context, address netip.Addr, port int) (model.TCPResult, error) {
	started := time.Now()
	dialer := net.Dialer{Timeout: tcpTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address.String(), strconv.Itoa(port)))
	result := model.TCPResult{Address: address.String(), Port: port, Connected: err == nil, DurationMS: float64(time.Since(started).Microseconds()) / 1000}
	if err == nil {
		conn.Close()
	}
	return result, err
}

// wsaConnRefused is what Windows returns instead of ECONNREFUSED.
const wsaConnRefused = syscall.Errno(10061)

func dialReason(err error) string {
	var network net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, wsaConnRefused):
		return model.ReasonRefused
	case errors.As(err, &network) && network.Timeout():
		return model.ReasonTimeout
	}
	return model.ReasonUnreachable
}
