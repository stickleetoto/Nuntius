package model

import "time"

type HubNodeState string

const (
	HubNodeActive  HubNodeState = "active"
	HubNodeRevoked HubNodeState = "revoked"
)

// HubNode is one device enrolled at a hub.
type HubNode struct {
	Node
	State     HubNodeState `json:"state"`
	RevokedAt *time.Time   `json:"revoked_at,omitempty"`
	// Certificates holds the current certificate first, then new ones that the
	// device has not used yet. The first use of one ends those before it.
	Certificates []IssuedCertificate `json:"certificates"`
}

type IssuedCertificate struct {
	Serial   string    `json:"serial"`
	IssuedAt time.Time `json:"issued_at"`
	NotAfter time.Time `json:"not_after"`
	// Renewal marks a certificate that came from a renewal, not an enrollment.
	Renewal bool `json:"renewal,omitempty"`
}

// EnrollmentCode stores only a digest, so the file cannot be used to enroll.
type EnrollmentCode struct {
	ID        string     `json:"code_id"`
	Digest    string     `json:"sha256"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	Alias     string     `json:"alias,omitempty"`
	Group     string     `json:"group,omitempty"`
	NodeID    string     `json:"node_id,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	// Certificate (DER) lets the same device ask again after a lost answer.
	Certificate []byte `json:"certificate,omitempty"`
	// CancelledAt is set when the device was revoked before the code was used.
	CancelledAt *time.Time `json:"cancelled_at,omitempty"`
}

// HubReport is one stored observation with the hub's view of its arrival.
type HubReport struct {
	ReceivedAt time.Time `json:"received_at"`
	SentAt     time.Time `json:"sent_at"`
	// IntervalSeconds is the reporting interval the device announced.
	IntervalSeconds int         `json:"interval_seconds"`
	Observation     Observation `json:"observation"`
}

// ClockOffset is the device clock minus the hub clock. It includes the time the
// request spent on the network, so it is only an estimate.
func (r HubReport) ClockOffset() time.Duration { return r.SentAt.Sub(r.ReceivedAt) }

type HubConnection string

const (
	ConnectionFresh     HubConnection = "fresh"
	ConnectionDelayed   HubConnection = "delayed"
	ConnectionMissing   HubConnection = "missing"
	ConnectionNever     HubConnection = "never_reported"
	ConnectionUncertain HubConnection = "uncertain"
	ConnectionRevoked   HubConnection = "revoked"
)

type HubNodeStatus struct {
	Node
	Connection          HubConnection `json:"connection"`
	LastReceivedAt      *time.Time    `json:"last_received_at,omitempty"`
	LastObservedAt      *time.Time    `json:"last_observed_at,omitempty"`
	IntervalSeconds     int           `json:"interval_seconds,omitempty"`
	ClockOffsetSeconds  float64       `json:"clock_offset_seconds"`
	ClockWarning        bool          `json:"clock_warning"`
	Reports             int           `json:"reports"`
	CertificateNotAfter *time.Time    `json:"certificate_not_after,omitempty"`
}

type AuditEntry struct {
	Time    time.Time `json:"time"`
	Action  string    `json:"action"`
	Outcome string    `json:"outcome"`
	// Actor is local:<account> for commands and node:<id> or code:<id> for devices.
	Actor  string `json:"actor"`
	NodeID string `json:"node_id,omitempty"`
	Remote string `json:"remote,omitempty"`
	Reason string `json:"reason,omitempty"`
	Serial string `json:"serial,omitempty"`
	// Repeated counts identical refusals that were not written separately.
	Repeated int `json:"repeated,omitempty"`
}
