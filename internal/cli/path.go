package cli

import (
	"fmt"

	"nuntius/internal/core/model"
)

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
	case sample.Status == model.ProbeICMPError:
		return "ICMP error from " + sample.Responder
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
