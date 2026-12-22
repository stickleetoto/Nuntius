package platform

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os/exec"
	"strings"
	"time"

	"nuntius/internal/core/model"
)

type commandPathProbe struct{}

func NewPathProbe() *commandPathProbe { return &commandPathProbe{} }

func resolveTarget(ctx context.Context, target string) (netip.Addr, error) {
	host := target
	if h, _, err := net.SplitHostPort(target); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if address, err := netip.ParseAddr(host); err == nil {
		return address.Unmap(), nil
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return netip.Addr{}, err
	}
	return addresses[0].Unmap(), nil
}

// traceTool is one way to trace a route on this platform.
type traceTool struct {
	name     string
	protocol string
	args     []string
}

func (p *commandPathProbe) Ping(ctx context.Context, target string, count int, timeout time.Duration) (model.PingResult, error) {
	started := time.Now()
	result := model.PingResult{Target: target, StartedAt: started.UTC()}
	address, err := resolveTarget(ctx, target)
	if err != nil {
		return result, err
	}
	result.ResolvedIP = address.String()
	name, args := pingCommand(address, timeout)
	if _, err := exec.LookPath(name); err != nil {
		return result, commandNotFound(name)
	}
	err = collectSamples(ctx, &result, count, func() model.PingSample {
		// Leave the command time to start and to report its own timeout.
		probeCtx, cancel := context.WithTimeout(ctx, timeout+time.Second)
		defer cancel()
		out, err := runTree(probeCtx, name, args...)
		sample := parsePing(string(out), address)
		switch {
		case sample.Status == model.ProbeUnparsed && errors.Is(probeCtx.Err(), context.DeadlineExceeded):
			sample.Status = model.ProbeNoReply
		case sample.Status == model.ProbeNoReply && err == nil:
			// The command saw a reply that the parser did not recognize.
			sample.Status = model.ProbeUnparsed
		}
		return sample
	})
	result.DurationMS = time.Since(started).Milliseconds()
	return result, err
}

var sampleErrors = map[model.ProbeStatus]string{
	model.ProbeNoReply:    "no reply within the time limit",
	model.ProbeICMPError:  "answered with an ICMP error",
	model.ProbeSendFailed: "the request could not be sent",
	model.ProbeUnparsed:   "the ping output was not understood",
}

// collectSamples runs up to count probes. A probe cut off by ctx is not a loss,
// so it is left out. Samples taken before a deadline are kept as an incomplete
// result; cancellation is returned as an error.
func collectSamples(ctx context.Context, result *model.PingResult, count int, probe func() model.PingSample) error {
	result.Samples = []model.PingSample{}
	for i := 1; i <= count && ctx.Err() == nil; i++ {
		sample := probe()
		if ctx.Err() != nil && !sample.Success {
			break
		}
		sample.Sequence, sample.Error = i, sampleErrors[sample.Status]
		result.Samples = append(result.Samples, sample)
	}
	result.Sent = len(result.Samples)
	summarizePing(result)
	if result.Sent == count {
		return nil
	}
	result.Incomplete = true
	if result.Sent > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil
	}
	return ctx.Err()
}

func summarizePing(result *model.PingResult) {
	var values []float64
	for _, sample := range result.Samples {
		if sample.Success {
			values = append(values, *sample.RTTMS)
		}
		if sample.Status == model.ProbeUnparsed {
			result.Unparsed++
		}
	}
	result.Received = len(values)
	if known := result.Sent - result.Unparsed; known > 0 {
		result.LossPercent = float64(known-result.Received) * 100 / float64(known)
	}
	if len(values) == 0 {
		return
	}
	result.MinMS, result.MaxMS = values[0], values[0]
	var sum float64
	for _, v := range values {
		sum += v
		result.MinMS = math.Min(result.MinMS, v)
		result.MaxMS = math.Max(result.MaxMS, v)
	}
	result.AvgMS = sum / float64(len(values))
	if len(values) > 1 {
		var jitter float64
		for i := 1; i < len(values); i++ {
			jitter += math.Abs(values[i] - values[i-1])
		}
		result.JitterMS = jitter / float64(len(values)-1)
	}
}

func (p *commandPathProbe) Trace(ctx context.Context, target string, maxHops int, timeout time.Duration) (model.TraceResult, error) {
	started := time.Now()
	result := model.TraceResult{Target: target, StartedAt: started.UTC(), MaxHops: maxHops, Hops: []model.TraceHop{}}
	address, err := resolveTarget(ctx, target)
	if err != nil {
		return result, err
	}
	result.ResolvedIP = address.String()
	tool, err := findTool(traceTools(address, maxHops, timeout))
	if err != nil {
		return result, err
	}
	out, runErr := runTree(ctx, tool.name, tool.args...)
	parsed := parseTrace(string(out), address, maxHops)
	result.Hops, result.Reached, result.Unparsed = parsed.Hops, parsed.Reached, parsed.Unparsed
	result.Tool, result.Protocol = tool.name, tool.protocol
	result.DurationMS = time.Since(started).Milliseconds()
	if err := ctx.Err(); err != nil && runErr != nil {
		result.Incomplete, result.Unparsed = true, false
		if len(result.Hops) > 0 && errors.Is(err, context.DeadlineExceeded) {
			return result, nil
		}
		return result, err
	}
	if runErr != nil && len(result.Hops) == 0 {
		return result, fmt.Errorf("%s failed: %w", tool.name, runErr)
	}
	return result, nil
}

func findTool(tools []traceTool) (traceTool, error) {
	names := make([]string, len(tools))
	for i, tool := range tools {
		if _, err := exec.LookPath(tool.name); err == nil {
			return tool, nil
		}
		names[i] = tool.name
	}
	return traceTool{}, commandNotFound(strings.Join(names, "/"))
}

func commandNotFound(name string) error {
	return fmt.Errorf("required system command %q was not found", name)
}

// wholeSeconds rounds up, because rounding down would end a probe early.
func wholeSeconds(d time.Duration) int { return int((d + time.Second - 1) / time.Second) }
