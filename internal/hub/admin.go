// Package hub receives observations from enrolled devices.
package hub

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
	"nuntius/internal/storage/hubstore"
)

const (
	DefaultCodeLifetime = 10 * time.Minute
	MaxCodeLifetime     = 24 * time.Hour
	DefaultCertDays     = 90
	// MinCertDays leaves two attempts to renew, in the last third of the
	// lifetime, to a device with the longest interval.
	MinCertDays = 7

	// keptCodes limits how many finished codes stay for reference, maxCodes how
	// many others may exist at a time.
	keptCodes = 100
	maxCodes  = 1000
)

// Audit actions and outcomes.
const (
	ActionInit      = "hub_init"
	ActionHosts     = "hub_hosts"
	ActionConfigure = "hub_configure"
	ActionCode      = "code_create"
	ActionConnect   = "connect"
	ActionEnroll    = "enroll"
	ActionRenew     = "renew"
	ActionRevoke    = "revoke"
	ActionReport    = "report"

	OutcomeOK      = "ok"
	OutcomeRefused = "refused"
)

// Admin performs hub changes requested by the local operator.
type Admin struct {
	Store *hubstore.Store
	// Actor names the operator in the audit trail.
	Actor string
	Now   func() time.Time
}

func (a Admin) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func (a Admin) Init(ctx context.Context, hosts []string, certificateDays int) (string, error) {
	hosts, err := NormalizeHosts(hosts)
	if err != nil {
		return "", err
	}
	authority, err := a.Store.Init(ctx, hubstore.Config{Hosts: hosts, CertificateDays: certificateDays})
	if err != nil {
		return "", err
	}
	return pki.Fingerprint(authority.Certificate), a.audit(ctx, model.AuditEntry{Action: ActionInit})
}

// SetHosts replaces the names in the hub's certificate. A running hub picks
// them up when it restarts.
func (a Admin) SetHosts(ctx context.Context, hosts []string) ([]string, error) {
	hosts, err := NormalizeHosts(hosts)
	if err != nil {
		return nil, err
	}
	if err := a.Store.UpdateConfig(ctx, func(c *hubstore.Config) { c.Hosts = hosts }); err != nil {
		return nil, err
	}
	return hosts, a.audit(ctx, model.AuditEntry{Action: ActionHosts, Reason: "hosts:" + strings.Join(hosts, ",")})
}

// Configure saves the addresses for a hub that starts without options.
func (a Admin) Configure(ctx context.Context, listen hubstore.Listen) error {
	config, err := a.Store.Config(ctx)
	if err != nil {
		return err
	}
	for _, address := range []string{listen.Reports, listen.Enroll} {
		if address != "" {
			if err := checkListen(address, listen.AllowRemote, config.Hosts); err != nil {
				return err
			}
		}
	}
	if err := a.Store.UpdateConfig(ctx, func(c *hubstore.Config) { c.Listen = &listen }); err != nil {
		return err
	}
	return a.audit(ctx, model.AuditEntry{Action: ActionConfigure})
}

// NormalizeHosts accepts host names and IP addresses without ports.
func NormalizeHosts(hosts []string) ([]string, error) {
	out := []string{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host == "" {
			continue
		}
		if ip := net.ParseIP(host); ip != nil {
			host = ip.String()
		} else if !validHostName(host) {
			return nil, fmt.Errorf("%q is not a host name or IP address", host)
		}
		if !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out, nil
}

func validHostName(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

type CodeOptions struct {
	Alias, Group string
	Lifetime     time.Duration
	// Node allows an existing or revoked device to enroll again.
	Node string
}

// CreateCode returns the full code once. Only its digest is stored.
func (a Admin) CreateCode(ctx context.Context, o CodeOptions) (string, model.EnrollmentCode, error) {
	none := model.EnrollmentCode{}
	if o.Lifetime < time.Minute || o.Lifetime > MaxCodeLifetime {
		return "", none, fmt.Errorf("code lifetime must be between 1m and %s", MaxCodeLifetime)
	}
	if o.Node != "" && (o.Alias != "" || o.Group != "") {
		return "", none, errors.New("a code for an existing device keeps its name and group")
	}
	// Without a name the device gets one when it enrolls.
	if err := service.ValidateLabels(cmp.Or(o.Alias, "unnamed"), o.Group); err != nil {
		return "", none, err
	}
	authority, err := a.Store.Authority(ctx)
	if err != nil {
		return "", none, err
	}
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", none, err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	now := a.now()
	digest := codeDigest(secret)
	code := model.EnrollmentCode{
		ID: digest[:8], Digest: digest, CreatedAt: now, ExpiresAt: now.Add(o.Lifetime),
		Alias: strings.TrimSpace(o.Alias), Group: strings.TrimSpace(o.Group),
	}
	err = a.Store.Update(ctx, func(state *hubstore.State) error {
		if o.Node != "" {
			node, err := FindNode(state.Nodes, o.Node)
			if err != nil {
				return err
			}
			code.NodeID = node.ID
		} else if code.Alias != "" {
			if err := aliasAvailable(state.Nodes, code.Alias); err != nil {
				return err
			}
		}
		var valid int
		if state.Codes, valid = pruneCodes(state.Codes, now); valid >= maxCodes {
			return fmt.Errorf("%d codes are still valid; wait until some expire", valid)
		}
		state.Codes = append(state.Codes, code)
		return nil
	})
	if err != nil {
		return "", none, err
	}
	err = a.audit(ctx, model.AuditEntry{Action: ActionCode, NodeID: code.NodeID, Reason: "code:" + code.ID})
	return hubapi.FormatCode(secret, pki.Fingerprint(authority.Certificate)), code, err
}

// pruneCodes drops the oldest finished codes and counts the valid ones. Those
// are never dropped, because their devices could not tell why they are refused.
func pruneCodes(codes []model.EnrollmentCode, now time.Time) (kept []model.EnrollmentCode, valid int) {
	finished := func(c model.EnrollmentCode) bool { return c.CancelledAt != nil || !now.Before(c.ExpiresAt) }
	for _, c := range codes {
		if !finished(c) {
			valid++
		}
	}
	extra := len(codes) - valid - keptCodes
	for i := range codes {
		if finished(codes[i]) {
			codes[i].Certificate = nil
		}
	}
	kept = slices.DeleteFunc(codes, func(c model.EnrollmentCode) bool {
		if extra <= 0 || !finished(c) {
			return false
		}
		extra--
		return true
	})
	return kept, valid
}

func codeDigest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// Revoke takes effect with the device's next request. It also cancels unused
// codes that would let the device return. Reports stay stored.
func (a Admin) Revoke(ctx context.Context, ref string) (model.HubNode, error) {
	var revoked model.HubNode
	now := a.now()
	err := a.Store.Update(ctx, func(state *hubstore.State) error {
		node, err := FindNode(state.Nodes, ref)
		if err != nil {
			return err
		}
		cancelled := false
		for i := range state.Codes {
			if c := &state.Codes[i]; c.NodeID == node.ID && c.UsedAt == nil && c.CancelledAt == nil && now.Before(c.ExpiresAt) {
				c.CancelledAt, cancelled = &now, true
			}
		}
		if node.State != model.HubNodeRevoked {
			node.State, node.RevokedAt, node.Certificates = model.HubNodeRevoked, &now, []model.IssuedCertificate{}
		} else if !cancelled {
			return fmt.Errorf("%q is already revoked", node.Alias)
		}
		revoked = *node
		return nil
	})
	if err != nil {
		return revoked, err
	}
	return revoked, a.audit(ctx, model.AuditEntry{Action: ActionRevoke, NodeID: revoked.ID})
}

func (a Admin) audit(ctx context.Context, entry model.AuditEntry) error {
	entry.Time, entry.Outcome, entry.Actor = a.now(), OutcomeOK, "local:"+a.Actor
	if err := a.Store.AppendAudit(ctx, entry); err != nil {
		return fmt.Errorf("the change was made but not recorded in the audit trail: %w", err)
	}
	return nil
}

// FindNode returns a pointer into nodes for an ID or name.
func FindNode(nodes []model.HubNode, ref string) (*model.HubNode, error) {
	ref = strings.TrimSpace(ref)
	for i := range nodes {
		if nodes[i].ID == ref || strings.EqualFold(nodes[i].Alias, ref) {
			return &nodes[i], nil
		}
	}
	return nil, fmt.Errorf("device %q is not enrolled at this hub: %w", ref, port.ErrNotFound)
}

func aliasAvailable(nodes []model.HubNode, alias string) error {
	if _, err := FindNode(nodes, alias); err == nil {
		return fmt.Errorf("name %q is already used by another device", alias)
	}
	return nil
}
