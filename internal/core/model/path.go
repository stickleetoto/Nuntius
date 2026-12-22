package model

import (
	"encoding/json"
	"time"
)

// AddressFamily is empty when the caller has no preference.
type AddressFamily string

const (
	IPv4 AddressFamily = "ipv4"
	IPv6 AddressFamily = "ipv6"
)

func (f AddressFamily) Label() string {
	switch f {
	case IPv4:
		return "IPv4"
	case IPv6:
		return "IPv6"
	}
	return "IP"
}

// ProbeStatus tells what a single probe observed.
type ProbeStatus string

const (
	ProbeReply ProbeStatus = "reply"
	// ProbeNoReply means nothing came back in time. It does not prove that the
	// connection is broken, because many hosts and routers ignore probes.
	ProbeNoReply ProbeStatus = "no_reply"
	// ProbeICMPError means a host answered with an error, such as an expired TTL
	// or an unreachable destination.
	ProbeICMPError  ProbeStatus = "icmp_error"
	ProbeSendFailed ProbeStatus = "send_failed"
	// ProbeUnparsed means the output of the system command was not understood.
	// It is neither a success nor a loss.
	ProbeUnparsed ProbeStatus = "unparsed"
)

// RTT is a measured round trip. A nil RTTMS means no measurement, which differs
// from a measured 0. Some tools only report "less than 1 ms": then RTTBelowMS
// holds that bound and RTTMS its midpoint.
type RTT struct {
	RTTMS      *float64 `json:"rtt_ms,omitempty"`
	RTTBelowMS float64  `json:"rtt_below_ms,omitempty"`
}

type PingSample struct {
	Sequence int  `json:"sequence"`
	Success  bool `json:"success"`
	RTT
	Status ProbeStatus `json:"status,omitempty"`
	// Responder is set when an address other than the target answered.
	Responder string `json:"responder,omitempty"`
	Error     string `json:"error,omitempty"`
}

type PingResult struct {
	Target     string        `json:"target"`
	ResolvedIP string        `json:"resolved_ip,omitempty"`
	Family     AddressFamily `json:"family,omitempty"`
	StartedAt  time.Time     `json:"started_at"`
	DurationMS int64         `json:"duration_ms"`
	// Method is "command" for the ping program or "native" for direct ICMP.
	Method   string `json:"method,omitempty"`
	Sent     int    `json:"sent"`
	Received int    `json:"received"`
	// Unparsed samples count in Sent but not in LossPercent.
	Unparsed    int           `json:"unparsed,omitempty"`
	LossPercent float64       `json:"loss_percent"`
	MinMS       float64       `json:"min_ms,omitempty"`
	AvgMS       float64       `json:"avg_ms,omitempty"`
	MaxMS       float64       `json:"max_ms,omitempty"`
	JitterMS    float64       `json:"jitter_ms,omitempty"`
	Stats       *QualityStats `json:"stats,omitempty"`
	Samples     []PingSample  `json:"samples"`
	// Incomplete is set when the time limit ended the measurement early.
	Incomplete bool `json:"incomplete,omitempty"`
}

// MarshalJSON writes null when no sample was understood, because 0 would claim
// that nothing was lost.
func (p PingResult) MarshalJSON() ([]byte, error) {
	type plain PingResult
	out := struct {
		plain
		LossPercent *float64 `json:"loss_percent"`
	}{plain: plain(p)}
	if p.Sent > p.Unparsed {
		out.LossPercent = &p.LossPercent
	}
	return json.Marshal(out)
}

type TraceHop struct {
	Hop     int    `json:"hop"`
	Address string `json:"address,omitempty"`
	RTT
	TimedOut bool        `json:"timed_out,omitempty"`
	Status   ProbeStatus `json:"status,omitempty"`
	Probes   int         `json:"probes,omitempty"`
	Replies  int         `json:"replies,omitempty"`
	// Note is the traceroute annotation, for example !H for host unreachable.
	Note string `json:"note,omitempty"`
}

type TraceResult struct {
	Target         string        `json:"target"`
	ResolvedIP     string        `json:"resolved_ip,omitempty"`
	Family         AddressFamily `json:"family,omitempty"`
	StartedAt      time.Time     `json:"started_at"`
	DurationMS     int64         `json:"duration_ms"`
	MaxHops        int           `json:"max_hops"`
	Reached        bool          `json:"reached"`
	Tool           string        `json:"tool,omitempty"`
	ProbeTimeoutMS int64         `json:"probe_timeout_ms,omitempty"`
	// Method is "command" for an operating system tool.
	Method   string     `json:"method,omitempty"`
	Protocol string     `json:"protocol,omitempty"`
	Hops     []TraceHop `json:"hops"`
	// Unparsed is set when the tool finished but no hop could be read.
	Unparsed bool `json:"unparsed,omitempty"`
	// Incomplete is set when the time limit ended the trace early.
	Incomplete bool `json:"incomplete,omitempty"`
}

type PathReport struct {
	Target     string       `json:"target"`
	StartedAt  time.Time    `json:"started_at"`
	DurationMS int64        `json:"duration_ms"`
	Overall    string       `json:"overall"`
	Ping       *PingResult  `json:"ping,omitempty"`
	Trace      *TraceResult `json:"trace,omitempty"`
	Warnings   []string     `json:"warnings,omitempty"`
}

// Statistic is a summary value with the number of valid samples behind it.
// Value is absent when there are too few, and Reason then says so.
type Statistic struct {
	Value   *float64 `json:"value,omitempty"`
	Samples int      `json:"samples"`
	Reason  string   `json:"reason,omitempty"`
}

// QualityStats summarizes a series of round trips. All values are milliseconds
// except LossPercent.
type QualityStats struct {
	LossPercent Statistic `json:"loss_percent"`
	JitterMS    Statistic `json:"jitter_ms"`
	MedianMS    Statistic `json:"median_ms"`
	P95MS       Statistic `json:"p95_ms"`
	// BelowResolution counts samples that the tool only reported as "less than".
	// Their midpoint is used above.
	BelowResolution int `json:"below_resolution,omitempty"`
}
