package model

import "time"

// Checks that a target profile can allow. A TCP check carries its port, as in
// "tcp:443".
const (
	TargetCheckDNS       = "dns"
	TargetCheckTCPPrefix = "tcp:"
	TargetCheckPing      = "ping"
	TargetCheckTrace     = "trace"
)

// TargetProfile is a host the user approved for measurements, with the only
// checks that may run against it.
type TargetProfile struct {
	Name    string        `json:"name"`
	Host    string        `json:"host"`
	Checks  []string      `json:"checks"`
	Family  AddressFamily `json:"family,omitempty"`
	AddedAt time.Time     `json:"added_at"`
}

// ApprovedResolver may be queried by dns compare and by dns checks.
type ApprovedResolver struct {
	Address string    `json:"address"`
	AddedAt time.Time `json:"added_at"`
}

// CheckDegraded means a profile check answered with a limitation.
const CheckDegraded CheckStatus = "degraded"

// Reasons in a ProfileCheck.
const (
	ReasonNoReply       = "no_reply"
	ReasonPacketLoss    = "packet_loss"
	ReasonUnparsed      = "output_not_understood"
	ReasonNotReached    = "target_did_not_answer_trace"
	ReasonRefused       = "refused"
	ReasonTimeout       = "timeout"
	ReasonUnreachable   = "unreachable"
	ReasonResolversVary = "resolvers_disagree_on_outcome"
	ReasonPartialAnswer = "record_type_failed"
	ReasonNoAnswer      = "no_resolver_answered"
	ReasonNotResolved   = "name_not_resolved"
	ReasonBadAddress    = "address_not_allowed"
	ReasonNoFamily      = "address_family_not_available"
	ReasonTimeLimit     = "time_limit"
	ReasonCancelled     = "cancelled"
	ReasonProbeFailed   = "probe_failed"
)

// TCPResult is one connection attempt. Nothing is sent after connecting.
type TCPResult struct {
	Address    string  `json:"address"`
	Port       int     `json:"port"`
	Connected  bool    `json:"connected"`
	DurationMS float64 `json:"duration_ms"`
}

type ProfileCheck struct {
	Check  string         `json:"check"`
	Status CheckStatus    `json:"status"`
	Reason string         `json:"reason,omitempty"`
	DNS    *DNSComparison `json:"dns,omitempty"`
	TCP    *TCPResult     `json:"tcp,omitempty"`
	Ping   *PingResult    `json:"ping,omitempty"`
	Trace  *TraceResult   `json:"trace,omitempty"`
}

// CheckReport is the result of running one target profile. Reason codes replace
// error text, because system errors can contain local details.
type CheckReport struct {
	Version    int            `json:"schema_version"`
	Profile    string         `json:"profile"`
	Host       string         `json:"host"`
	Family     AddressFamily  `json:"family,omitempty"`
	ResolvedIP string         `json:"resolved_ip,omitempty"`
	NodeID     string         `json:"node_id,omitempty"`
	StartedAt  time.Time      `json:"started_at"`
	DurationMS int64          `json:"duration_ms"`
	Overall    string         `json:"overall"`
	Checks     []ProfileCheck `json:"checks"`
}
