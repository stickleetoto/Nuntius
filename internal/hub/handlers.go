package hub

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
	"nuntius/internal/storage/hubstore"
)

// device is the sender of a request whose certificate is valid and current.
type device struct {
	node   model.HubNode
	serial string
	remote string
}

// authorize runs for every request, so a revocation also ends open connections.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, action string) (device, bool) {
	certificate := r.TLS.PeerCertificates[0]
	d := device{serial: pki.Serial(certificate), remote: remoteHost(r.RemoteAddr)}
	id, ok := pki.NodeID(certificate)
	if !ok {
		replyError(w, http.StatusForbidden, hubapi.CodeUnknownNode, "certificate names no device")
		return d, false
	}
	if wait := s.requests.take(id, 1, s.now()); wait > 0 {
		s.audit.refuse(model.AuditEntry{Time: s.now(), Action: action, Actor: "node:" + id, NodeID: id, Remote: d.remote, Reason: hubapi.CodeLimited})
		replyLimited(w, wait)
		return d, false
	}
	state, err := s.store.State(r.Context())
	if err != nil {
		s.unavailable(w, err)
		return d, false
	}
	refuse := func(code, message string) (device, bool) {
		s.audit.refuse(model.AuditEntry{Time: s.now(), Action: action, Actor: "node:" + id, NodeID: id, Remote: d.remote, Reason: code, Serial: d.serial})
		replyError(w, http.StatusForbidden, code, message)
		return d, false
	}
	i := slices.IndexFunc(state.Nodes, func(n model.HubNode) bool { return n.ID == id })
	if i < 0 {
		return refuse(hubapi.CodeUnknownNode, "this device is not enrolled")
	}
	d.node = state.Nodes[i]
	if d.node.State != model.HubNodeActive {
		return refuse(hubapi.CodeRevoked, "this device was revoked")
	}
	current := slices.IndexFunc(d.node.Certificates, func(c model.IssuedCertificate) bool { return c.Serial == d.serial })
	if current < 0 {
		return refuse(hubapi.CodeRevoked, "this certificate was replaced")
	}
	if current > 0 {
		// First use of a renewed certificate retires the previous one.
		if err := s.retireBefore(r.Context(), id, d.serial); err != nil {
			s.unavailable(w, err)
			return d, false
		}
	}
	return d, true
}

func (s *Server) retireBefore(ctx context.Context, id, serial string) error {
	return s.store.Update(ctx, func(state *hubstore.State) error {
		node, err := FindNode(state.Nodes, id)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(node.Certificates, func(c model.IssuedCertificate) bool { return c.Serial == serial }); i > 0 {
			node.Certificates = node.Certificates[i:]
		}
		return nil
	})
}

// unavailable hides storage details from devices, which should simply retry.
func (s *Server) unavailable(w http.ResponseWriter, err error) {
	if !errors.Is(err, context.Canceled) {
		s.log("storage error: %v", err)
	}
	replyError(w, http.StatusServiceUnavailable, hubapi.CodeUnavailable, "hub storage is unavailable")
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	received := s.now()
	d, ok := s.authorize(w, r, ActionReport)
	if !ok {
		return
	}
	if wait := s.bytes.take(d.node.ID, 0, received); wait > 0 {
		s.audit.refuse(model.AuditEntry{Time: received, Action: ActionReport, Actor: "node:" + d.node.ID, NodeID: d.node.ID, Remote: d.remote, Reason: hubapi.CodeLimited})
		replyLimited(w, wait)
		return
	}
	var request hubapi.ReportRequest
	size, ok := readRequest(w, r, hubapi.MaxReportBytes, &request)
	s.bytes.take(d.node.ID, float64(size), received)
	if !ok {
		return
	}
	if n := len(request.Observations) + len(request.Measurements); n < 1 || n > hubapi.MaxBatch || request.SentAt.IsZero() {
		replyError(w, http.StatusBadRequest, hubapi.CodeInvalid, fmt.Sprintf("a report needs sent_at and 1 to %d observations and measurements", hubapi.MaxBatch))
		return
	}
	interval := min(max(time.Duration(request.IntervalSeconds)*time.Second, hubapi.MinInterval), hubapi.MaxInterval)
	response := hubapi.ReportResponse{Protocol: hubapi.Protocol, ReceivedAt: received}
	for _, raw := range request.Observations {
		observation, err := service.DecodeObservation(raw)
		switch {
		case err != nil:
		case observation.NodeID != d.node.ID:
			err = errors.New("observation belongs to another device")
		case observation.Detail != model.DetailBasic:
			err = errors.New("a hub accepts basic observations only")
		}
		if err != nil {
			response.Results = append(response.Results, hubapi.ReportResult{Status: hubapi.Rejected, Reason: err.Error()})
			continue
		}
		stored, err := s.store.SaveReport(r.Context(), model.HubReport{
			ReceivedAt: received, SentAt: request.SentAt.UTC(), IntervalSeconds: int(interval / time.Second), Observation: observation,
		})
		result, err := saveResult(stored, err)
		if err != nil {
			// Entries stored so far count as duplicates when the device retries.
			s.unavailable(w, err)
			return
		}
		response.Results = append(response.Results, result)
	}
	clock := plausibleClock(request.Clock, request.SentAt.Sub(received))
	for _, raw := range request.Measurements {
		measurement, err := service.DecodeMeasurement(raw)
		if err == nil && measurement.NodeID != d.node.ID {
			err = errors.New("measurement belongs to another device")
		}
		if err != nil {
			response.MeasurementResults = append(response.MeasurementResults, hubapi.ReportResult{Status: hubapi.Rejected, Reason: err.Error()})
			continue
		}
		stored, err := s.store.SaveMeasurement(r.Context(), model.HubMeasurement{ReceivedAt: received, Clock: clock, Measurement: measurement})
		result, err := saveResult(stored, err)
		if err != nil {
			s.unavailable(w, err)
			return
		}
		response.MeasurementResults = append(response.MeasurementResults, result)
	}
	reply(w, http.StatusOK, response)
}

func saveResult(stored bool, err error) (hubapi.ReportResult, error) {
	switch {
	case errors.Is(err, port.ErrConflict):
		return hubapi.ReportResult{Status: hubapi.Rejected, Reason: "the ID is already used"}, nil
	case stored:
		return hubapi.ReportResult{Status: hubapi.Stored}, err
	}
	return hubapi.ReportResult{Status: hubapi.Duplicate}, err
}

// maxTransit is longer than a device waits for an answer.
const maxTransit = 40 * time.Second

// plausibleClock drops an estimate that does not fit this request, for example
// because the device clock was set since it was made. The apparent offset is
// the true one minus the time the request needed.
func plausibleClock(claimed *model.ClockEstimate, apparent time.Duration) *model.ClockEstimate {
	if claimed == nil || claimed.ErrorMS < 0 || claimed.ErrorMS > float64(maxTransit/time.Millisecond) {
		return nil
	}
	seen := float64(apparent) / float64(time.Millisecond)
	if claimed.OffsetMS+claimed.ErrorMS < seen || claimed.OffsetMS-claimed.ErrorMS > seen+float64(maxTransit/time.Millisecond) {
		return nil
	}
	return claimed
}

func (s *Server) handleRenew(w http.ResponseWriter, r *http.Request) {
	d, ok := s.authorize(w, r, ActionRenew)
	if !ok {
		return
	}
	var request hubapi.RenewRequest
	if _, ok := readRequest(w, r, hubapi.MaxEnrollBytes, &request); !ok {
		return
	}
	certificate, err := s.issue(request.Request, d.node.ID)
	if err != nil {
		replyError(w, http.StatusBadRequest, hubapi.CodeInvalid, err.Error())
		return
	}
	err = s.store.Update(r.Context(), func(state *hubstore.State) error {
		node, err := FindNode(state.Nodes, d.node.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(node.Certificates, func(c model.IssuedCertificate) bool { return c.Serial == d.serial })
		if node.State != model.HubNodeActive || i < 0 {
			return errRevokedMeanwhile
		}
		// The device may lose this response, so its current certificate stays
		// valid until the new one is used. An unused earlier renewal is dropped.
		node.Certificates = []model.IssuedCertificate{node.Certificates[i], issued(certificate, s.now())}
		return nil
	})
	if errors.Is(err, errRevokedMeanwhile) {
		replyError(w, http.StatusForbidden, hubapi.CodeRevoked, "this device was revoked")
		return
	}
	if err != nil {
		s.unavailable(w, err)
		return
	}
	s.audit.write(model.AuditEntry{Time: s.now(), Action: ActionRenew, Outcome: OutcomeOK, Actor: "node:" + d.node.ID, NodeID: d.node.ID, Remote: d.remote, Serial: pki.Serial(certificate)})
	text, _ := pki.EncodePEM(nil, certificate)
	reply(w, http.StatusOK, hubapi.RenewResponse{Protocol: hubapi.Protocol, Certificate: string(text)})
}

var errRevokedMeanwhile = errors.New("device was revoked")

func issued(c *x509.Certificate, now time.Time) model.IssuedCertificate {
	return model.IssuedCertificate{Serial: pki.Serial(c), IssuedAt: now, NotAfter: c.NotAfter.UTC()}
}

func (s *Server) issue(request []byte, nodeID string) (*x509.Certificate, error) {
	parsed, err := x509.ParseCertificateRequest(request)
	if err != nil {
		return nil, errors.New("certificate request is invalid")
	}
	lifetime := time.Duration(s.config.CertificateDays) * 24 * time.Hour
	return s.authority.IssueNode(parsed, nodeID, s.now(), lifetime)
}

var platformPattern = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

// refusal is an enrollment problem that is safe to describe to the device.
type refusal struct{ reason, message string }

func (r refusal) Error() string { return r.message }

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	remote := remoteHost(r.RemoteAddr)
	if wait := s.enrollments.take("", 1, s.now()); wait > 0 {
		s.audit.refuse(model.AuditEntry{Time: s.now(), Action: ActionEnroll, Actor: "unknown", Remote: remote, Reason: hubapi.CodeLimited})
		replyLimited(w, wait)
		return
	}
	var request hubapi.EnrollRequest
	if _, ok := readRequest(w, r, hubapi.MaxEnrollBytes, &request); !ok {
		return
	}
	if !service.ValidID(service.NodeIDPrefix, request.NodeID) || !platformPattern.MatchString(request.OS) || !platformPattern.MatchString(request.Arch) {
		replyError(w, http.StatusBadRequest, hubapi.CodeInvalid, "device ID or platform is invalid")
		return
	}
	certificate, err := s.issue(request.Request, request.NodeID)
	if err != nil {
		replyError(w, http.StatusBadRequest, hubapi.CodeInvalid, err.Error())
		return
	}
	entry := model.AuditEntry{Time: s.now(), Action: ActionEnroll, Actor: "unknown", NodeID: request.NodeID, Remote: remote}
	var node model.HubNode
	err = s.store.Update(r.Context(), func(state *hubstore.State) error {
		code, err := findCode(state.Codes, request.Code, s.now())
		if code != nil {
			entry.Actor = "code:" + code.ID
		}
		if err != nil {
			return err
		}
		if node, err = admit(state, code, request, issued(certificate, s.now()), s.now()); err != nil {
			return err
		}
		used := s.now()
		code.UsedAt = &used
		return nil
	})
	var refused refusal
	if errors.As(err, &refused) {
		entry.Reason = refused.reason
		s.audit.refuse(entry)
		replyError(w, http.StatusForbidden, hubapi.CodeRefused, refused.message)
		return
	}
	if err != nil {
		s.unavailable(w, err)
		return
	}
	entry.Outcome, entry.Serial = OutcomeOK, pki.Serial(certificate)
	s.audit.write(entry)
	s.log("enrolled %q (%s)", node.Alias, node.ID)
	device, _ := pki.EncodePEM(nil, certificate)
	authority, _ := pki.EncodePEM(nil, s.authority.Certificate)
	reply(w, http.StatusOK, hubapi.EnrollResponse{
		Protocol: hubapi.Protocol, Certificate: string(device), Authority: string(authority),
		ReportPort: s.report.Addr().(*net.TCPAddr).Port, Alias: node.Alias,
	})
}

// findCode answers unknown, used and expired codes with the same message. Only
// the audit trail tells them apart. Looking up a digest leaks no timing about
// the secret, which has 160 random bits.
func findCode(codes []model.EnrollmentCode, text string, now time.Time) (*model.EnrollmentCode, error) {
	const message = "the enrollment code is not valid; it may have expired or been used"
	secret, _, err := hubapi.ParseCode(text)
	if err != nil {
		return nil, refusal{"unknown_code", message}
	}
	digest := codeDigest(secret)
	for i := range codes {
		code := &codes[i]
		if code.Digest != digest {
			continue
		}
		switch {
		case code.UsedAt != nil:
			return code, refusal{"used_code", message}
		case !now.Before(code.ExpiresAt) || now.Before(code.CreatedAt.Add(-time.Minute)):
			return code, refusal{"expired_code", message}
		}
		return code, nil
	}
	return nil, refusal{"unknown_code", message}
}

// admit adds a device, or replaces the certificates of the one the code names.
func admit(state *hubstore.State, code *model.EnrollmentCode, request hubapi.EnrollRequest, certificate model.IssuedCertificate, now time.Time) (model.HubNode, error) {
	existing, _ := FindNode(state.Nodes, request.NodeID)
	if code.NodeID != "" {
		if code.NodeID != request.NodeID || existing == nil {
			return model.HubNode{}, refusal{"other_device", "the enrollment code is for another device"}
		}
		existing.State, existing.RevokedAt = model.HubNodeActive, nil
		existing.OS, existing.Arch = request.OS, request.Arch
		existing.Certificates = []model.IssuedCertificate{certificate}
		return *existing, nil
	}
	if existing != nil {
		// Otherwise any code could take over the name and history of a device.
		return model.HubNode{}, refusal{"already_enrolled", "this device is already known; ask for a code made with --node"}
	}
	alias := code.Alias
	if alias == "" {
		alias = "device-" + service.ShortID(request.NodeID)
	}
	if err := aliasAvailable(state.Nodes, alias); err != nil {
		return model.HubNode{}, refusal{"name_taken", "the name chosen for this code is already in use"}
	}
	node := model.HubNode{
		Node:         model.Node{ID: request.NodeID, Alias: alias, Group: code.Group, OS: request.OS, Arch: request.Arch, RegisteredAt: now},
		State:        model.HubNodeActive,
		Certificates: []model.IssuedCertificate{certificate},
	}
	state.Nodes = append(state.Nodes, node)
	return node, nil
}
