package model

import "time"

// NodeIdentity is the random, permanent ID of this installation. It carries no
// hardware or account information.
type NodeIdentity struct {
	Version   int       `json:"schema_version"`
	ID        string    `json:"node_id"`
	CreatedAt time.Time `json:"created_at"`
}

// Node is one registered device. Only ID is permanent.
type Node struct {
	ID           string    `json:"node_id"`
	Alias        string    `json:"alias"`
	Group        string    `json:"group,omitempty"`
	OS           string    `json:"os,omitempty"`
	Arch         string    `json:"arch,omitempty"`
	RegisteredAt time.Time `json:"registered_at"`
}

// ForgetResult says what node forget will delete or has deleted.
type ForgetResult struct {
	NodeID       string `json:"node_id"`
	Alias        string `json:"alias"`
	Observations int    `json:"observations"`
	// Registration is false for this device, whose ID and name always stay, and
	// when only one observation is deleted.
	Registration bool `json:"registration"`
}

// NodeSummary adds what is known locally about a registered device.
type NodeSummary struct {
	Node
	Local          bool       `json:"local"`
	Observations   int        `json:"observations"`
	LastObservedAt *time.Time `json:"last_observed_at,omitempty"`
}
