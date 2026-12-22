package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/platform"
)

// takeFamily removes -4, -6 and --family from args.
func takeFamily(args []string) (model.AddressFamily, []string, error) {
	var family model.AddressFamily
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		var chosen string
		switch name, value, inline := strings.Cut(args[i], "="); {
		case args[i] == "-4":
			chosen = "ipv4"
		case args[i] == "-6":
			chosen = "ipv6"
		case name != "--family":
			rest = append(rest, args[i])
			continue
		case inline:
			chosen = value
		case i+1 < len(args):
			i++
			chosen = args[i]
		}
		next, err := service.ParseFamily(chosen)
		if err != nil || next == "" {
			return "", nil, errors.New("--family must be ipv4 or ipv6")
		}
		if family != "" && family != next {
			return "", nil, errors.New("choose either IPv4 or IPv6, not both")
		}
		family = next
	}
	return family, rest, nil
}

func (a *App) pathFor(opts pathArgs) service.PathService {
	path := a.path
	path.Family = opts.Family
	return path
}

// takeMethod removes --method from args. The native method is opt-in; see ADR 0003.
func (a *App) takeMethod(args []string) (service.PathService, []string, error) {
	path := a.path
	for i, arg := range args {
		name, method, inline := strings.Cut(arg, "=")
		if name != "--method" {
			continue
		}
		end := i + 1
		if !inline && end < len(args) {
			method = args[end]
			end++
		}
		var err error
		switch method {
		case "command":
		case "native":
			path.Probe, err = platform.NewNativePathProbe()
		default:
			err = errors.New("--method must be command or native")
		}
		return path, append(slices.Clone(args[:i]), args[end:]...), err
	}
	return path, args, nil
}

func rttText(rtt model.RTT) string {
	switch {
	case rtt.RTTMS == nil:
		return "-"
	case rtt.RTTBelowMS > 0:
		return fmt.Sprintf("<%gms", rtt.RTTBelowMS)
	}
	return fmt.Sprintf("%.2fms", *rtt.RTTMS)
}

func sampleText(sample model.PingSample) string {
	switch {
	case sample.Success:
		return rttText(sample.RTT)
	case sample.Status == model.ProbeICMPError && sample.Responder != "":
		return "ICMP error from " + sample.Responder
	case sample.Status == model.ProbeICMPError:
		return "ICMP error"
	case sample.Status == model.ProbeSendFailed:
		return "not sent"
	case sample.Status == model.ProbeUnparsed:
		return "output not understood"
	}
	return "timeout"
}

func lossText(p model.PingResult) string {
	if p.Sent == p.Unparsed {
		return "unknown"
	}
	return fmt.Sprintf("%.1f%%", p.LossPercent)
}

func hopText(hop model.TraceHop) string {
	switch hop.Status {
	case model.ProbeNoReply:
		return fmt.Sprintf("  %2d  *", hop.Hop)
	case model.ProbeUnparsed:
		return fmt.Sprintf("  %2d  ? (output not understood)", hop.Hop)
	}
	text := fmt.Sprintf("  %2d  %-39s %10s", hop.Hop, hop.Address, rttText(hop.RTT))
	switch {
	case hop.Note != "":
		text += "  " + hop.Note
	case hop.Status == model.ProbeICMPError:
		text += "  (reported an error)"
	}
	return text
}

func (a *App) printTraceNotes(t model.TraceResult) {
	if t.Unparsed {
		fmt.Fprintf(a.out, "The output of %s was not understood.\n", t.Tool)
	}
	if t.Incomplete {
		fmt.Fprintln(a.out, "Stopped early: the time limit was reached.")
	}
}

func (a *App) printStats(stats *model.QualityStats) {
	if stats == nil {
		return
	}
	for _, line := range []struct {
		name string
		s    model.Statistic
	}{{"jitter", stats.JitterMS}, {"median", stats.MedianMS}, {"p95", stats.P95MS}} {
		if line.s.Value == nil {
			fmt.Fprintf(a.out, "%-6s not available: %s, got %d\n", line.name, line.s.Reason, line.s.Samples)
			continue
		}
		fmt.Fprintf(a.out, "%-6s %.2fms from %d samples\n", line.name, *line.s.Value, line.s.Samples)
	}
	if stats.BelowResolution > 0 {
		fmt.Fprintf(a.out, "%d samples were only reported as less than a bound. Half of the bound is used for them.\n", stats.BelowResolution)
	}
}
