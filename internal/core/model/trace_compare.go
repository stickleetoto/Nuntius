package model

// TraceHopAddressChange is a different address at the same distance from the
// last common hop. AfterHop is only set when hops before it moved the number.
type TraceHopAddressChange struct {
	Hop           int    `json:"hop"`
	AfterHop      int    `json:"after_hop,omitempty"`
	BeforeAddress string `json:"before_address,omitempty"`
	AfterAddress  string `json:"after_address,omitempty"`
}

// TraceHopUnknown is a position where at least one trace has no address. It is
// not evidence of a change or of a broken connection.
type TraceHopUnknown struct {
	BeforeHop     int    `json:"before_hop,omitempty"`
	AfterHop      int    `json:"after_hop,omitempty"`
	BeforeAddress string `json:"before_address,omitempty"`
	AfterAddress  string `json:"after_address,omitempty"`
	Reason        string `json:"reason"`
}

const (
	HopUnresponsiveBefore = "no_reply_before"
	HopUnresponsiveAfter  = "no_reply_after"
	HopUnresponsiveBoth   = "no_reply_in_both"
	// The other trace ended before this distance without reaching the target.
	HopNotTracedBefore = "not_traced_before"
	HopNotTracedAfter  = "not_traced_after"
)

type TraceComparison struct {
	RemovedHops    []TraceHop              `json:"removed_hops,omitempty"`
	AddedHops      []TraceHop              `json:"added_hops,omitempty"`
	AddressChanges []TraceHopAddressChange `json:"address_changes,omitempty"`
	UnknownHops    []TraceHopUnknown       `json:"unknown_hops,omitempty"`
	ReachedChanged bool                    `json:"reached_changed"`
	OldReached     bool                    `json:"old_reached"`
	NewReached     bool                    `json:"new_reached"`
}
