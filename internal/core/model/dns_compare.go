package model

import "time"

// DNSOutcome is what one query to one resolver ended with.
type DNSOutcome string

const (
	DNSAnswered DNSOutcome = "answered"
	// DNSEmpty means the name exists but has no record of the queried type.
	DNSEmpty    DNSOutcome = "empty"
	DNSNoName   DNSOutcome = "nxdomain"
	DNSServFail DNSOutcome = "servfail"
	DNSRefused  DNSOutcome = "refused"
	// DNSOtherCode is any other response code. RCode has the number.
	DNSOtherCode   DNSOutcome = "other_rcode"
	DNSTimeout     DNSOutcome = "timeout"
	DNSUnreachable DNSOutcome = "unreachable"
	// DNSTruncated means that the server answered over UDP with a cut answer and
	// could not be asked over TCP.
	DNSTruncated DNSOutcome = "truncated"
	// DNSMalformed means only damaged responses arrived.
	DNSMalformed DNSOutcome = "malformed"
)

type DNSRecordType string

const (
	DNSTypeA    DNSRecordType = "A"
	DNSTypeAAAA DNSRecordType = "AAAA"
)

type DNSAnswer struct {
	Type    DNSRecordType `json:"type"`
	Outcome DNSOutcome    `json:"outcome"`
	// RCode is absent when no valid response arrived.
	RCode      *int     `json:"rcode,omitempty"`
	DurationMS float64  `json:"duration_ms"`
	Addresses  []string `json:"addresses,omitempty"`
	// Transport is "tcp" when the UDP response was truncated.
	Transport string `json:"transport"`
}

// Resolver sources.
const (
	ResolverSystem    = "system"
	ResolverApproved  = "approved"
	ResolverRequested = "requested"
)

type DNSResolver struct {
	Address string `json:"address"`
	Source  string `json:"source"`
}

type DNSResolverResult struct {
	DNSResolver
	Answers []DNSAnswer `json:"answers"`
}

type DNSComparison struct {
	Name       string              `json:"name"`
	StartedAt  time.Time           `json:"started_at"`
	DurationMS int64               `json:"duration_ms"`
	Types      []DNSRecordType     `json:"types"`
	Resolvers  []DNSResolverResult `json:"resolvers"`
	Incomplete bool                `json:"incomplete,omitempty"`
	Warnings   []string            `json:"warnings,omitempty"`
}
