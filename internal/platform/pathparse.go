package platform

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"nuntius/internal/core/model"
)

// The parsers below avoid translated words. Windows prints ping and tracert
// output in the display language and an OEM code page, so they only rely on
// addresses, "=12ms" or "<1ms" values, TTL, "*" and line layout.

const maxRTTMS = 1e6

var (
	ipv4Pattern = regexp.MustCompile(`[0-9]{1,3}(?:\.[0-9]{1,3}){3}`)
	ipv6Pattern = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:]*:[0-9A-Fa-f:.]*`)
	// valuePattern captures the key, the operator, the number and its unit. The
	// unit can be any text: Spanish Windows prints "<1m", Russian "<1мс".
	valuePattern = regexp.MustCompile(`([A-Za-z_]*)\s*([=<])\s*([0-9]+(?:[.,][0-9]+)?)\s*([^\s0-9=<,()]*)`)
	hopPattern   = regexp.MustCompile(`^\s*([0-9]{1,3}):?\s+(\S.*)$`)
	hopRTT       = regexp.MustCompile(`(?:^|\s)(<?)\s*([0-9]+(?:[.,][0-9]+)?)\s*(\S*)`)
	seqPattern   = regexp.MustCompile(`(?i)[a-z_]*seq\s*=\s*[0-9]+`)
	hopNote      = regexp.MustCompile(`(?:^|\s)(![A-Z]?|!<[0-9]+>|![0-9]+)(?:\s|$)`)
)

// parsePing reads the output of a ping command that sent one echo request to
// the numeric address target.
func parsePing(output string, target netip.Addr) model.PingSample {
	target = target.WithZone("")
	var icmpError *model.PingSample
	header, closed, sendFailed, unclear := false, false, false, false
	for _, line := range strings.Split(strings.TrimSuffix(output, "\n"), "\n") {
		line = strings.TrimSpace(line)
		// Every ping prefixes its own errors with its name.
		if lower := strings.ToLower(line); strings.HasPrefix(lower, "ping: ") || strings.HasPrefix(lower, "ping6: ") {
			sendFailed = sendFailed || !strings.Contains(lower, "warning")
			continue
		}
		if !header {
			header = mentions(line, target)
			continue
		}
		if line == "" {
			closed = true
			break
		}
		_, address, rest := cutAddress(line)
		// A redirect is a notice. The echo request still reaches the target.
		if !address.IsValid() || strings.Contains(rest, "Redirect") {
			continue
		}
		if address == target {
			if rtt, ok := echoRTT(rest); ok {
				return model.PingSample{Success: true, Status: model.ProbeReply, RTT: rtt}
			}
			// An error from the target itself has at most a sequence number.
			if strings.ContainsAny(seqPattern.ReplaceAllString(rest, ""), "=<") {
				unclear = true
				continue
			}
		}
		if icmpError == nil {
			icmpError = &model.PingSample{Status: model.ProbeICMPError, Responder: address.String()}
		}
	}
	switch {
	case icmpError != nil:
		return *icmpError
	case unclear:
	case sendFailed:
		return model.PingSample{Status: model.ProbeSendFailed}
	case closed:
		return model.PingSample{Status: model.ProbeNoReply}
	}
	return model.PingSample{Status: model.ProbeUnparsed}
}

// echoRTT reads the time from the part of a reply line after the address. The
// time is the last value with a unit; size, sequence and TTL have none.
func echoRTT(line string) (model.RTT, bool) {
	var out model.RTT
	found := false
	for _, m := range valuePattern.FindAllStringSubmatchIndex(line, -1) {
		key, unit := strings.ToLower(line[m[2]:m[3]]), line[m[8]:m[9]]
		if strings.HasSuffix(key, "ttl") || key == "hlim" || strings.HasSuffix(key, "seq") {
			continue
		}
		// In "bytes=32 time=5ms" the word after 32 is the next key, not a unit.
		if next := strings.TrimSpace(line[m[1]:]); unit == "" || strings.EqualFold(unit, "ttl") || strings.HasPrefix(next, "=") || strings.HasPrefix(next, "<") {
			continue
		}
		if rtt, ok := newRTT(line[m[4]:m[5]] == "<", line[m[6]:m[7]]); ok {
			out, found = rtt, true
		}
	}
	return out, found
}

func newRTT(below bool, number string) (model.RTT, bool) {
	value, err := strconv.ParseFloat(strings.Replace(number, ",", ".", 1), 64)
	if err != nil || value > maxRTTMS {
		return model.RTT{}, false
	}
	if !below {
		return model.RTT{RTTMS: &value}, true
	}
	if value == 0 {
		return model.RTT{}, false
	}
	middle := value / 2
	return model.RTT{RTTMS: &middle, RTTBelowMS: value}, true
}

// cutAddress returns the first IP address in line and the text around it.
func cutAddress(line string) (before string, address netip.Addr, after string) {
	start, end := len(line), len(line)
	for _, at := range ipv4Pattern.FindAllStringIndex(line, -1) {
		if v4, err := netip.ParseAddr(line[at[0]:at[1]]); err == nil {
			address, start, end = v4, at[0], at[1]
			break
		}
	}
	for _, at := range ipv6Pattern.FindAllStringIndex(line, -1) {
		if at[0] >= start {
			break
		}
		// "from ::1: time" puts punctuation directly after the address.
		stop := at[1]
		v6, err := netip.ParseAddr(line[at[0]:stop])
		for err != nil && stop > at[0] && strings.ContainsRune(":.", rune(line[stop-1])) {
			stop--
			v6, err = netip.ParseAddr(line[at[0]:stop])
		}
		if err == nil {
			address, start, end = v6, at[0], stop
			break
		}
	}
	return line[:start], address.Unmap(), line[end:]
}

func mentions(line string, target netip.Addr) bool {
	for line != "" {
		_, address, rest := cutAddress(line)
		if address == target {
			return true
		}
		line = rest
	}
	return false
}

// parseTrace reads hop lines of tracert, traceroute and tracepath.
func parseTrace(output string, target netip.Addr, maxHops int) model.TraceResult {
	target = target.WithZone("")
	result := model.TraceResult{Hops: []model.TraceHop{}}
	for _, line := range strings.Split(output, "\n") {
		m := hopPattern.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		number, _ := strconv.Atoi(m[1])
		last := len(result.Hops) - 1
		if number < 1 || number > maxHops || last >= 0 && number < result.Hops[last].Hop {
			continue
		}
		hop := parseHop(number, m[2])
		// tracepath repeats a hop number when it probes again.
		if last >= 0 && result.Hops[last].Hop == number {
			result.Hops[last] = mergeHops(result.Hops[last], hop)
		} else {
			result.Hops = append(result.Hops, hop)
		}
	}
	for _, hop := range result.Hops {
		if hop.Replies > 0 && hop.Address == target.String() {
			result.Reached = true
		}
	}
	result.Unparsed = len(result.Hops) == 0
	return result
}

func parseHop(number int, text string) model.TraceHop {
	hop := model.TraceHop{Hop: number}
	if before, address, after := cutAddress(text); address.IsValid() {
		hop.Address = address.String()
		text = before + " | " + after // keeps address digits from being read as a time
	}
	silent := 0
	for _, field := range strings.Fields(text) {
		if field == "*" {
			silent++
		}
	}
	if strings.TrimSpace(text) == "no reply" { // tracepath
		silent = 1
	}
	var sum float64
	belowAll := true
	for _, m := range hopRTT.FindAllStringSubmatch(text, -1) {
		rtt, ok := newRTT(m[1] == "<", m[2])
		if !ok || !isMillisecond(m[3]) {
			continue
		}
		hop.Replies++
		sum += *rtt.RTTMS
		belowAll = belowAll && rtt.RTTBelowMS > 0
		hop.RTTBelowMS = max(hop.RTTBelowMS, rtt.RTTBelowMS)
	}
	hop.Probes = hop.Replies + silent
	if hop.Replies > 0 {
		mean := sum / float64(hop.Replies)
		hop.RTTMS = &mean
	}
	if !belowAll {
		hop.RTTBelowMS = 0
	}
	if m := hopNote.FindStringSubmatch(text); m != nil {
		hop.Note = m[1]
	}
	switch {
	case hop.Address == "" && silent > 0:
		hop.Status, hop.TimedOut = model.ProbeNoReply, true
	case hop.Address == "":
		hop.Status = model.ProbeUnparsed
	case hop.Replies == 0 || len(hop.Note) > 1:
		hop.Status = model.ProbeICMPError
	default:
		hop.Status = model.ProbeReply
	}
	return hop
}

func mergeHops(a, b model.TraceHop) model.TraceHop {
	if a.Address == b.Address && a.Replies > 0 && b.Replies > 0 {
		total := a.Replies + b.Replies
		mean := (*a.RTTMS*float64(a.Replies) + *b.RTTMS*float64(b.Replies)) / float64(total)
		a.RTTMS = &mean
		if a.RTTBelowMS == 0 || b.RTTBelowMS == 0 {
			a.RTTBelowMS = 0
		}
		a.Replies = total
	} else if a.Replies == 0 && b.Replies > 0 {
		b.Probes += a.Probes
		return b
	}
	a.Probes += b.Probes
	return a
}

// isMillisecond accepts "ms" and short non-ASCII units such as the Russian one.
// tracepath also prints plain numbers for MTU and hop counts.
func isMillisecond(unit string) bool {
	unit = strings.TrimRight(unit, ".,")
	return strings.EqualFold(unit, "ms") || unit != "" && unit[0] >= 0x80 && len(unit) <= 4
}
