package hub

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
	"nuntius/internal/storage/hubstore"
)

var ctx = context.Background()

type testHub struct {
	t      *testing.T
	store  *hubstore.Store
	admin  Admin
	server *Server
	// skew moves the hub clock.
	skew atomic.Int64
}

func startHub(t *testing.T, limits Limits) *testHub {
	t.Helper()
	h := &testHub{t: t, store: hubstore.New(t.TempDir())}
	now := func() time.Time { return time.Now().Add(time.Duration(h.skew.Load())) }
	h.admin = Admin{Store: h.store, Actor: "tester", Now: now}
	if _, err := h.admin.Init(ctx, nil, DefaultCertDays); err != nil {
		t.Fatal(err)
	}
	server, err := New(ctx, Options{Store: h.store, Listen: "127.0.0.1:0", EnrollListen: "127.0.0.1:0", Limits: limits, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	h.server = server
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- server.Run(run) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return h
}

type testDevice struct {
	id     string
	serial string
	client *http.Client
}

func client(config *tls.Config) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: config}}
}

func post(t *testing.T, c *http.Client, url string, body, into any) (int, string) {
	t.Helper()
	data, ok := body.([]byte)
	if !ok {
		data, _ = json.Marshal(body)
	}
	response, err := c.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(response.Body)
	if response.StatusCode == http.StatusOK {
		if err := json.Unmarshal(text, into); err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, ""
	}
	var failure hubapi.ErrorResponse
	if err := json.Unmarshal(text, &failure); err != nil {
		t.Fatalf("%d %s", response.StatusCode, text)
	}
	return response.StatusCode, failure.Code
}

func (h *testHub) code(o CodeOptions) string {
	h.t.Helper()
	if o.Lifetime == 0 {
		o.Lifetime = DefaultCodeLifetime
	}
	code, _, err := h.admin.CreateCode(ctx, o)
	if err != nil {
		h.t.Fatal(err)
	}
	return code
}

func (h *testHub) enroll(code, id string) (*testDevice, int, string) {
	h.t.Helper()
	key, _ := pki.NewKey()
	return h.enrollKey(code, id, key)
}

func (h *testHub) enrollKey(code, id string, key *ecdsa.PrivateKey) (*testDevice, int, string) {
	h.t.Helper()
	request, _ := pki.NewRequest(key)
	_, fingerprint, err := hubapi.ParseCode(code)
	if err != nil {
		h.t.Fatal(err)
	}
	c := client(pki.PinnedConfig(fingerprint, "127.0.0.1"))
	h.t.Cleanup(c.CloseIdleConnections)
	var response hubapi.EnrollResponse
	status, failure := post(h.t, c, "https://"+h.server.EnrollAddr().String()+hubapi.PathEnroll,
		hubapi.EnrollRequest{Protocol: hubapi.Protocol, Code: code, NodeID: id, OS: "linux", Arch: "arm64", Request: request}, &response)
	if status != http.StatusOK {
		return nil, status, failure
	}
	return h.device(id, response.Certificate, key), status, ""
}

func (h *testHub) device(id, certificate string, key any) *testDevice {
	h.t.Helper()
	chain, err := pki.DecodeCertificates([]byte(certificate))
	if err != nil {
		h.t.Fatal(err)
	}
	authority, _ := h.store.Authority(ctx)
	c := client(&tls.Config{RootCAs: authority.Pool(), ServerName: "localhost", MinVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{chain[0].Raw}, PrivateKey: key}}})
	h.t.Cleanup(c.CloseIdleConnections)
	return &testDevice{id: id, serial: pki.Serial(chain[0]), client: c}
}

func (h *testHub) renew(d *testDevice) *testDevice {
	h.t.Helper()
	key, _ := pki.NewKey()
	request, _ := pki.NewRequest(key)
	var response hubapi.RenewResponse
	if status, code := post(h.t, d.client, "https://"+h.server.ReportAddr().String()+hubapi.PathRenew,
		hubapi.RenewRequest{Protocol: hubapi.Protocol, Request: request}, &response); status != http.StatusOK {
		h.t.Fatal(status, code)
	}
	return h.device(d.id, response.Certificate, key)
}

func observation(t *testing.T, node string) json.RawMessage {
	t.Helper()
	o := service.BuildObservation(node, model.NetworkState{CapturedAt: time.Now(), OS: "linux", Arch: "arm64"}, service.LinkFacts{}, model.DetailBasic)
	data, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (h *testHub) report(d *testDevice, observations ...json.RawMessage) (hubapi.ReportResponse, int, string) {
	h.t.Helper()
	var response hubapi.ReportResponse
	status, code := post(h.t, d.client, "https://"+h.server.ReportAddr().String()+hubapi.PathReport,
		hubapi.ReportRequest{Protocol: hubapi.Protocol, SentAt: time.Now(), IntervalSeconds: 60, Observations: observations}, &response)
	return response, status, code
}

func (h *testHub) mustEnroll(alias string) *testDevice {
	h.t.Helper()
	d, status, code := h.enroll(h.code(CodeOptions{Alias: alias}), service.NewID(service.NodeIDPrefix))
	if d == nil {
		h.t.Fatal(status, code)
	}
	return d
}

func (h *testHub) refusals(reason string) (n int) {
	h.t.Helper()
	entries, err := h.store.Audit(ctx, 1000)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, e := range entries {
		if e.Outcome == OutcomeRefused && e.Reason == reason {
			n++
		}
	}
	return n
}

// waitForRefusals allows for entries that the hub writes after its answer.
func (h *testHub) waitForRefusals(reason string, want int) {
	h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); h.refusals(reason) != want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("%d refusals for %s, want %d", h.refusals(reason), reason, want)
		}
	}
}

func TestCodeWorksOnce(t *testing.T) {
	h := startHub(t, Limits{})
	code := h.code(CodeOptions{Alias: "pi"})
	if d, status, failure := h.enroll(code, service.NewID("node")); d == nil {
		t.Fatal(status, failure)
	}
	if _, status, failure := h.enroll(code, service.NewID("node")); status != http.StatusForbidden || failure != hubapi.CodeRefused {
		t.Fatal(status, failure)
	}
	late := h.code(CodeOptions{Alias: "late"})
	h.skew.Store(int64(DefaultCodeLifetime + time.Second))
	if _, status, _ := h.enroll(late, service.NewID("node")); status != http.StatusForbidden {
		t.Fatal(status)
	}
	if h.refusals("used_code") != 1 || h.refusals("expired_code") != 1 {
		t.Fatal("refusals are missing from the audit trail")
	}
	entries, _ := h.store.Audit(ctx, 1000)
	text, _ := json.Marshal(entries)
	secret, _, _ := hubapi.ParseCode(code)
	if strings.Contains(string(text), secret) {
		t.Fatal("audit trail contains the code")
	}
}

func TestCodeCannotTakeOverDevice(t *testing.T) {
	h := startHub(t, Limits{})
	d := h.mustEnroll("pi")
	if _, status, _ := h.enroll(h.code(CodeOptions{Alias: "other"}), d.id); status != http.StatusForbidden {
		t.Fatal(status)
	}
	again := h.code(CodeOptions{Node: "pi"})
	if _, status, _ := h.enroll(again, service.NewID("node")); status != http.StatusForbidden {
		t.Fatal(status)
	}
	replaced, status, failure := h.enroll(again, d.id)
	if replaced == nil {
		t.Fatal(status, failure)
	}
	if _, status, code := h.report(d, observation(t, d.id)); status != http.StatusOK {
		t.Fatal("the answer may be lost, so the previous certificate must still work", status, code)
	}
	if _, status, code := h.report(replaced, observation(t, d.id)); status != http.StatusOK {
		t.Fatal(status, code)
	}
	if _, status, code := h.report(d, observation(t, d.id)); status != http.StatusForbidden || code != hubapi.CodeRevoked {
		t.Fatal("previous certificate still works", status, code)
	}
}

// A device that did not get the answer asks again with the same code and key.
func TestCodeCanBeRepeatedByTheSameKeyOnly(t *testing.T) {
	limits := Limits{RequestsPerMinute: 600, BytesPerMinute: 1 << 20, EnrollPerMinute: 60}
	start := func(t *testing.T) (*testHub, string, *ecdsa.PrivateKey, *testDevice) {
		h := startHub(t, limits)
		code := h.code(CodeOptions{Alias: "pi"})
		key, _ := pki.NewKey()
		d, status, failure := h.enrollKey(code, service.NewID("node"), key)
		if d == nil {
			t.Fatal(status, failure)
		}
		return h, code, key, d
	}
	refused := func(t *testing.T, h *testHub, code, id string, key *ecdsa.PrivateKey) {
		t.Helper()
		if _, status, failure := h.enrollKey(code, id, key); status != http.StatusForbidden || failure != hubapi.CodeRefused {
			t.Fatal(status, failure)
		}
	}
	t.Run("same key", func(t *testing.T) {
		h, code, key, d := start(t)
		again, status, failure := h.enrollKey(code, d.id, key)
		if again == nil || again.serial != d.serial {
			t.Fatal(again, status, failure)
		}
		if _, status, failure := h.report(again, observation(t, d.id)); status != http.StatusOK {
			t.Fatal(status, failure)
		}
		state, _ := h.store.State(ctx)
		if len(state.Nodes) != 1 || len(state.Nodes[0].Certificates) != 1 {
			t.Fatal(state.Nodes)
		}
		entries, _ := h.store.Audit(ctx, 1)
		if e := entries[0]; e.Action != ActionEnroll || e.Outcome != OutcomeOK || e.Reason != "repeated" || e.Serial != d.serial {
			t.Fatal(e)
		}
	})
	t.Run("others", func(t *testing.T) {
		h, code, key, d := start(t)
		other, _ := pki.NewKey()
		refused(t, h, code, d.id, other)
		refused(t, h, code, service.NewID("node"), key)
		if n := h.refusals("used_code"); n != 2 {
			t.Fatal(n)
		}
	})
	t.Run("expired", func(t *testing.T) {
		h, code, key, d := start(t)
		h.skew.Store(int64(DefaultCodeLifetime))
		refused(t, h, code, d.id, key)
	})
	t.Run("revoked", func(t *testing.T) {
		h, code, key, d := start(t)
		if _, err := h.admin.Revoke(ctx, "pi"); err != nil {
			t.Fatal(err)
		}
		refused(t, h, code, d.id, key)
		if d, status, failure := h.enroll(h.code(CodeOptions{Node: "pi"}), d.id); d == nil {
			t.Fatal(status, failure)
		}
		refused(t, h, code, d.id, key)
	})
	t.Run("renewed", func(t *testing.T) {
		h, code, key, d := start(t)
		if _, status, failure := h.report(h.renew(d), observation(t, d.id)); status != http.StatusOK {
			t.Fatal(status, failure)
		}
		refused(t, h, code, d.id, key)
	})
}

// The device renews while the answer to its new enrollment is on its way.
func TestRenewalKeepsUnusedEnrollment(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 600, BytesPerMinute: 1 << 20, EnrollPerMinute: 60})
	d := h.mustEnroll("pi")
	enrolled, status, failure := h.enroll(h.code(CodeOptions{Node: "pi"}), d.id)
	if enrolled == nil {
		t.Fatal(status, failure)
	}
	h.renew(d)
	renewed := h.renew(d)
	for _, current := range []*testDevice{renewed, enrolled} {
		if _, status, failure := h.report(current, observation(t, d.id)); status != http.StatusOK {
			t.Fatal(status, failure)
		}
	}
	state, _ := h.store.State(ctx)
	if c := state.Nodes[0].Certificates; len(c) != 1 || c[0].Serial != enrolled.serial {
		t.Fatal(c)
	}
}

func TestRevocationCancelsUnusedCodes(t *testing.T) {
	h := startHub(t, Limits{})
	d := h.mustEnroll("pi")
	refused := func(code string) {
		t.Helper()
		if _, status, failure := h.enroll(code, d.id); status != http.StatusForbidden || failure != hubapi.CodeRefused {
			t.Fatal(status, failure)
		}
	}
	revoke := func() error { _, err := h.admin.Revoke(ctx, "pi"); return err }
	before, other := h.code(CodeOptions{Node: "pi"}), h.code(CodeOptions{Alias: "other"})
	if err := revoke(); err != nil {
		t.Fatal(err)
	}
	refused(before)
	// The operator may change their mind after making a code for a return.
	after := h.code(CodeOptions{Node: "pi"})
	if err := revoke(); err != nil {
		t.Fatal(err)
	}
	refused(after)
	if err := revoke(); err == nil {
		t.Fatal("nothing was left to revoke")
	}
	if n := h.refusals("cancelled_code"); n != 1 {
		t.Fatal(n, "refusals in the audit trail")
	}
	if d, status, failure := h.enroll(other, service.NewID("node")); d == nil {
		t.Fatal("a code for another device was cancelled", status, failure)
	}
	if d, status, failure := h.enroll(h.code(CodeOptions{Node: "pi"}), d.id); d == nil {
		t.Fatal(status, failure)
	}
}

func TestValidCodesAreNeverDropped(t *testing.T) {
	h := startHub(t, Limits{})
	first := h.code(CodeOptions{Alias: "first", Lifetime: time.Hour})
	add := func(n int, expires time.Time) {
		if err := h.store.Update(ctx, func(state *hubstore.State) error {
			for range n {
				state.Codes = append(state.Codes, model.EnrollmentCode{ExpiresAt: expires})
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	add(3*keptCodes, time.Now().Add(-time.Minute))
	add(maxCodes-2, time.Now().Add(time.Hour))
	h.code(CodeOptions{Alias: "last"})
	if state, err := h.store.State(ctx); err != nil || len(state.Codes) != keptCodes+maxCodes {
		t.Fatal(len(state.Codes), err)
	}
	if _, _, err := h.admin.CreateCode(ctx, CodeOptions{Lifetime: time.Minute}); err == nil || !strings.Contains(err.Error(), "still valid") {
		t.Fatal(err)
	}
	if d, status, failure := h.enroll(first, service.NewID("node")); d == nil {
		t.Fatal(status, failure)
	}
}

func TestReportResults(t *testing.T) {
	h := startHub(t, Limits{})
	d := h.mustEnroll("pi")
	first := observation(t, d.id)
	detailed, _ := json.Marshal(service.BuildObservation(d.id, model.NetworkState{CapturedAt: time.Now(), OS: "linux", Arch: "arm64"}, service.LinkFacts{}, model.DetailExtended))
	response, status, code := h.report(d, first, first, observation(t, service.NewID("node")), json.RawMessage(`{"schema_version":1}`), detailed)
	if status != http.StatusOK {
		t.Fatal(status, code)
	}
	want := []hubapi.ResultStatus{hubapi.Stored, hubapi.Duplicate, hubapi.Rejected, hubapi.Rejected, hubapi.Rejected}
	for i, r := range response.Results {
		if r.Status != want[i] {
			t.Fatalf("%d: %+v", i, r)
		}
	}
	if len(response.Results) != len(want) || !strings.Contains(response.Results[4].Reason, "basic") {
		t.Fatal(response.Results)
	}
}

func TestRevocationEndsOpenConnection(t *testing.T) {
	h := startHub(t, Limits{})
	d := h.mustEnroll("pi")
	if _, status, code := h.report(d, observation(t, d.id)); status != http.StatusOK {
		t.Fatal(status, code)
	}
	if _, err := h.admin.Revoke(ctx, "pi"); err != nil {
		t.Fatal(err)
	}
	if _, status, code := h.report(d, observation(t, d.id)); status != http.StatusForbidden || code != hubapi.CodeRevoked {
		t.Fatal(status, code)
	}
	nodes, err := Status(ctx, h.store, time.Now())
	if err != nil || nodes[0].Connection != model.ConnectionRevoked || nodes[0].Reports != 1 {
		t.Fatal(nodes, err)
	}
}

func TestRenewalKeepsOldCertificateUntilNewOneIsUsed(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 600, BytesPerMinute: 1 << 20, EnrollPerMinute: 10})
	d := h.mustEnroll("pi")
	lost := h.renew(d)
	if _, status, _ := h.report(d, observation(t, d.id)); status != http.StatusOK {
		t.Fatal("a lost renewal locked the device out")
	}
	renewed := h.renew(d)
	if _, status, _ := h.report(lost, observation(t, d.id)); status != http.StatusForbidden {
		t.Fatal("abandoned renewal still works")
	}
	if _, status, _ := h.report(renewed, observation(t, d.id)); status != http.StatusOK {
		t.Fatal(status)
	}
	if _, status, _ := h.report(d, observation(t, d.id)); status != http.StatusForbidden {
		t.Fatal("replaced certificate still works")
	}
	entries, err := h.store.Audit(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := slices.ContainsFunc(entries, func(e model.AuditEntry) bool {
		return e.Action == ActionRenew && e.Outcome == OutcomeOK && e.Actor == "node:"+d.id && e.Serial == renewed.serial && e.Remote == "127.0.0.1"
	})
	if !found {
		t.Fatal("renewal is missing from the audit trail", entries)
	}
}

func TestReportPortNeedsHubCertificate(t *testing.T) {
	h := startHub(t, Limits{})
	authority, _ := h.store.Authority(ctx)
	foreign, _ := pki.NewAuthority(time.Now())
	stranger, err := foreign.IssueServer([]string{"x"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for reason, certificate := range map[string]*tls.Certificate{"no_certificate": {}, "unknown_authority": &stranger} {
		conn, err := tls.Dial("tcp", h.server.ReportAddr().String(), &tls.Config{RootCAs: authority.Pool(), ServerName: "localhost",
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return certificate, nil }})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		// The refusal must come from the handshake, before any request.
		if _, err := conn.Read(make([]byte, 1)); err == nil || !strings.Contains(err.Error(), "remote error: tls:") {
			t.Fatal(reason, err)
		}
		h.waitForRefusals(reason, 1)
	}
}

func TestExpiredCertificateIsRefused(t *testing.T) {
	h := startHub(t, Limits{})
	d := h.mustEnroll("pi")
	lifetime := DefaultCertDays * 24 * time.Hour
	h.skew.Store(int64(lifetime - time.Hour))
	if _, status, code := h.report(d, observation(t, d.id)); status != http.StatusOK {
		t.Fatal(status, code)
	}
	h.skew.Store(int64(lifetime + time.Minute))
	if _, status, code := h.report(d, observation(t, d.id)); status != http.StatusForbidden || code != hubapi.CodeExpired {
		t.Fatal("on the open connection: ", status, code)
	}
	if _, err := h.dial(d); err == nil {
		t.Fatal("on a new connection")
	}
	h.waitForRefusals("certificate_expired", 2)
}

// The hub makes a new certificate at every start.
func TestHubCertificateRenewsItself(t *testing.T) {
	h := startHub(t, Limits{})
	serial := func(at time.Duration) string {
		h.skew.Store(int64(at))
		c, err := h.server.certificate(nil)
		if err != nil {
			t.Fatal(err)
		}
		if left := c.Leaf.NotAfter.Sub(h.server.now()); left < pki.ServerLifetime/3-time.Minute {
			t.Fatal("too old", left)
		}
		return pki.Serial(c.Leaf)
	}
	first := serial(0)
	if serial(pki.ServerLifetime/2) != first {
		t.Fatal("renewed too early")
	}
	if serial(pki.ServerLifetime*2/3+time.Hour) == first {
		t.Fatal("not renewed")
	}
}

func TestSlowDeviceClockIsAccepted(t *testing.T) {
	h := startHub(t, Limits{})
	d := h.mustEnroll("pi")
	d.client.Transport.(*http.Transport).TLSClientConfig.Time = func() time.Time { return time.Now().Add(-10 * time.Hour) }
	if _, status, code := h.report(d, observation(t, d.id)); status != http.StatusOK {
		t.Fatal(status, code)
	}
}

func TestLimitsArePerDevice(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 6, BytesPerMinute: 1 << 20, EnrollPerMinute: 10})
	noisy, quiet := h.mustEnroll("noisy"), h.mustEnroll("quiet")
	limited := false
	for range 5 {
		_, status, _ := h.report(noisy, observation(t, noisy.id))
		limited = limited || status == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("no limit")
	}
	if _, status, code := h.report(quiet, observation(t, quiet.id)); status != http.StatusOK {
		t.Fatal(status, code)
	}
	if h.refusals(hubapi.CodeLimited) != 1 {
		t.Fatal("repeated refusals were not grouped")
	}
}

func TestEnrollmentLimits(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 60, BytesPerMinute: 1 << 20, EnrollPerMinute: 2})
	enroll := func(source string) int {
		r := httptest.NewRequest(http.MethodPost, hubapi.PathEnroll, strings.NewReader("{"))
		r.RemoteAddr = source
		w := httptest.NewRecorder()
		h.server.handleEnroll(w, r)
		return w.Code
	}
	const tries = 5 // the budget refills a little between requests
	last := 0
	for range tries {
		last = enroll("192.0.2.1:1000")
	}
	if last != http.StatusTooManyRequests {
		t.Fatal("no limit per source", last)
	}
	if got := enroll("192.0.2.2:1000"); got != http.StatusBadRequest {
		t.Fatal("one source used up the limit of another", got)
	}
	for i := range tries {
		last = enroll(fmt.Sprintf("[2001:db8::%d]:1000", i+1))
	}
	if last != http.StatusTooManyRequests {
		t.Fatal("no limit per IPv6 network", last)
	}
	for i := range 2 * enrollSources {
		last = enroll(fmt.Sprintf("198.51.100.%d:1000", i+1))
	}
	if last != http.StatusTooManyRequests {
		t.Fatal("no limit for all sources", last)
	}
}

func TestByteLimit(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 6000, BytesPerMinute: 1000, EnrollPerMinute: 10})
	noisy, quiet := h.mustEnroll("noisy"), h.mustEnroll("quiet")
	url := "https://" + h.server.ReportAddr().String() + hubapi.PathReport
	if status, _ := post(t, noisy.client, url, bytes.Repeat([]byte(" "), 5000), nil); status != http.StatusBadRequest {
		t.Fatal(status)
	}
	if _, status, code := h.report(noisy, observation(t, noisy.id)); status != http.StatusTooManyRequests {
		t.Fatal("rejected bytes were not counted", status, code)
	}
	if _, status, code := h.report(quiet, observation(t, quiet.id)); status != http.StatusOK {
		t.Fatal(status, code)
	}
}

func TestListenerLimitsConnections(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	limited := newLimitListener(inner, 2)
	accepted := make(chan net.Conn, 10)
	go func() {
		for {
			conn, err := limited.Accept()
			if err != nil {
				close(accepted)
				return
			}
			accepted <- conn
		}
	}()
	for range 3 {
		conn, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
	}
	first := <-accepted
	<-accepted
	select {
	case <-accepted:
		t.Fatal("no limit")
	case <-time.After(50 * time.Millisecond):
	}
	first.Close()
	first.Close() // must not free a second slot
	<-accepted
	if n := len(limited.(*limitListener).slots); n != 2 {
		t.Fatal(n, "slots in use")
	}
	limited.Close()
	if _, open := <-accepted; open {
		t.Fatal("accepted after closing")
	}
}

func TestLimitedAnswerClosesTheConnection(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 1, BytesPerMinute: 1 << 20, EnrollPerMinute: 10})
	d := h.mustEnroll("pi")
	for range 2 {
		h.report(d, observation(t, d.id))
	}
	response, err := d.client.Post("https://"+h.server.ReportAddr().String()+hubapi.PathReport, "application/json", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusTooManyRequests || !response.Close || response.Header.Get("Retry-After") == "" {
		t.Fatal(response.Status, response.Close, response.Header)
	}
}

// dial opens a connection and waits until the hub answered the handshake.
func (h *testHub) dial(d *testDevice) (*tls.Conn, error) {
	h.t.Helper()
	conn, err := tls.Dial("tcp", h.server.ReportAddr().String(), d.client.Transport.(*http.Transport).TLSClientConfig)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { conn.Close() })
	// In TLS 1.3 the client learns only from the first answer whether the
	// server accepted its certificate.
	if _, err := conn.Write([]byte("GET / HTTP/1.1\r\nHost: hub\r\n\r\n")); err != nil {
		return conn, err
	}
	_, err = conn.Read(make([]byte, 1))
	return conn, err
}

func TestConnectionsArePerDevice(t *testing.T) {
	h := startHub(t, Limits{})
	noisy, quiet := h.mustEnroll("noisy"), h.mustEnroll("quiet")
	var open []*tls.Conn
	for range maxDeviceConnections {
		conn, err := h.dial(noisy)
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, conn)
	}
	for range 3 {
		if _, err := h.dial(noisy); err == nil {
			t.Fatal("no limit")
		}
	}
	if _, status, code := h.report(quiet, observation(t, quiet.id)); status != http.StatusOK {
		t.Fatal(status, code)
	}
	if h.refusals("too_many_connections") != 1 {
		t.Fatal("refusal is missing from the audit trail")
	}
	open[0].Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := h.dial(noisy); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a closed connection still counts")
		}
	}
}

func TestRepeatedRefusalsAreCounted(t *testing.T) {
	store := hubstore.New(t.TempDir())
	a := &auditor{store: store, log: t.Logf, groups: map[string]*refusals{}}
	start := time.Now()
	refuse := func(n int, at time.Duration) {
		for range n {
			a.refuse(model.AuditEntry{Time: start.Add(at), Action: ActionReport, NodeID: "node-1", Reason: hubapi.CodeRevoked})
		}
	}
	// written returns the number of entries and of the refusals they stand for.
	written := func() (entries, total int) {
		t.Helper()
		list, err := store.Audit(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			total += 1 + e.Repeated
		}
		return len(list), total
	}
	expect := func(what string, entries, total int) {
		t.Helper()
		if e, n := written(); e != entries || n != total {
			t.Fatalf("%s: %d entries for %d refusals, want %d for %d", what, e, n, entries, total)
		}
	}
	refuse(5, 0)
	expect("at once", 1, 1)
	a.flush(start.Add(30*time.Second), false)
	expect("too early", 1, 1)
	a.flush(start.Add(time.Minute), false)
	expect("after a minute", 2, 5)
	refuse(3, 90*time.Second)
	a.flush(start.Add(2*time.Minute), false)
	expect("the wait grows", 2, 5)
	a.flush(start.Add(3*time.Minute), false)
	expect("after two more minutes", 3, 8)
	refuse(2, 4*time.Minute)
	a.refuse(model.AuditEntry{Time: start, Action: ActionReport, NodeID: "node-2", Reason: hubapi.CodeRevoked})
	expect("another device", 4, 9)
	a.flush(start.Add(4*time.Minute), true)
	expect("shutdown", 5, 11)

	a.flush(start.Add(20*time.Minute), false)
	if len(a.groups) != 0 {
		t.Fatal("quiet groups stay in memory")
	}
}

func TestShutdownWritesRepeatedRefusals(t *testing.T) {
	store := hubstore.New(t.TempDir())
	if _, err := (Admin{Store: store}).Init(ctx, nil, DefaultCertDays); err != nil {
		t.Fatal(err)
	}
	server, err := New(ctx, Options{Store: store, Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		server.audit.refuse(model.AuditEntry{Time: time.Now(), Action: ActionReport, Reason: hubapi.CodeRevoked})
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := server.Run(stopped); err != nil {
		t.Fatal(err)
	}
	if entries, err := store.Audit(ctx, 1); err != nil || entries[0].Repeated != 1 {
		t.Fatal(entries, err)
	}
}

func TestBadRequests(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 600, BytesPerMinute: 64 << 20, EnrollPerMinute: 60})
	d := h.mustEnroll("pi")
	url := "https://" + h.server.ReportAddr().String() + hubapi.PathReport
	for name, c := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"not json":     {"{", 400, hubapi.CodeInvalid},
		"wrong type":   {`{"protocol":1,"observations":3}`, 400, hubapi.CodeInvalid},
		"new protocol": {`{"protocol":2}`, 400, hubapi.CodeProtocol},
		"empty":        {`{"protocol":1}`, 400, hubapi.CodeInvalid},
		"too large":    {strings.Repeat(" ", hubapi.MaxReportBytes+1), 413, hubapi.CodeInvalid},
	} {
		if status, code := post(t, d.client, url, []byte(c.body), nil); status != c.status || code != c.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}
}

func TestIncompleteUploadCanBeRetried(t *testing.T) {
	h := startHub(t, Limits{})
	d := h.mustEnroll("pi")
	conn, err := tls.Dial("tcp", h.server.ReportAddr().String(), d.client.Transport.(*http.Transport).TLSClientConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: hub\r\nContent-Length: 100\r\n\r\n{\"protocol\":1,", hubapi.PathReport)
	conn.CloseWrite()
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var failure hubapi.ErrorResponse
	if err := json.NewDecoder(response.Body).Decode(&failure); err != nil || response.StatusCode != http.StatusRequestTimeout || failure.Code != hubapi.CodeIncomplete || !response.Close {
		t.Fatal(response.Status, failure, err)
	}
}

func TestMalformedEnrollmentIsAudited(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 60, BytesPerMinute: 1 << 20, EnrollPerMinute: 60})
	authority, _ := h.store.Authority(ctx)
	c := client(pki.PinnedConfig(pki.Fingerprint(authority.Certificate), "127.0.0.1"))
	t.Cleanup(c.CloseIdleConnections)
	id := service.NewID("node")
	for i, body := range []string{
		"{", `{"protocol":1,"node_id":"../x","os":"linux","arch":"arm64"}`,
		`{"protocol":1,"node_id":"` + id + `","os":"\u001b[2J","arch":"arm64"}`,
		`{"protocol":1,"node_id":"` + id + `","os":"linux","arch":"arm64","certificate_request":"AAAA"}`,
	} {
		if status, code := post(t, c, "https://"+h.server.EnrollAddr().String()+hubapi.PathEnroll, []byte(body), nil); status != http.StatusBadRequest {
			t.Fatal(body, status, code)
		}
		h.server.audit.flush(time.Now(), true)
		if n := h.refusals(hubapi.CodeInvalid); n != i+1 {
			t.Fatal(body, "is missing from the audit trail")
		}
	}
}

func TestHostChangeIsAudited(t *testing.T) {
	h := startHub(t, Limits{})
	if _, err := h.admin.SetHosts(ctx, []string{"Hub.Test.", "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	entries, err := h.store.Audit(ctx, 1)
	if err != nil || entries[0].Action != ActionHosts || entries[0].Actor != "local:tester" || entries[0].Reason != "hosts:hub.test,192.0.2.1" {
		t.Fatal(entries, err)
	}
	if config, err := h.store.Config(ctx); err != nil || len(config.Hosts) != 2 {
		t.Fatal(config, err)
	}
}

func TestRemoteListeningIsExplicit(t *testing.T) {
	for _, c := range []struct {
		address string
		remote  bool
		hosts   []string
		ok      bool
	}{
		{"127.0.0.1:1", false, nil, true},
		{"[::1]:1", false, nil, true},
		{"0.0.0.0:1", false, []string{"hub.test"}, false},
		{":1", false, []string{"hub.test"}, false},
		{"0.0.0.0:1", true, nil, false},
		{"0.0.0.0:1", true, []string{"localhost"}, false},
		{"0.0.0.0:1", true, []string{"hub.test"}, true},
		{"127.0.0.1", false, nil, false},
	} {
		if err := checkListen(c.address, c.remote, c.hosts); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	store := hubstore.New(t.TempDir())
	if _, err := (Admin{Store: store}).Init(ctx, []string{"hub.test"}, DefaultCertDays); err != nil {
		t.Fatal(err)
	}
	for _, o := range []Options{{Listen: "0.0.0.0:0", EnrollListen: "127.0.0.1:0"}, {Listen: "127.0.0.1:0", EnrollListen: "0.0.0.0:0"}} {
		o.Store = store
		if _, err := New(ctx, o); err == nil || !strings.Contains(err.Error(), "--allow-remote") {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

func TestDamagedStateStopsTheStart(t *testing.T) {
	root := t.TempDir()
	store := hubstore.New(root)
	if _, err := (Admin{Store: store}).Init(ctx, nil, DefaultCertDays); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hub", "state.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, Options{Store: store, Listen: "127.0.0.1:0"}); err == nil || !strings.Contains(err.Error(), "state.json") {
		t.Fatal(err)
	}
}

func TestStartRemovesLeftovers(t *testing.T) {
	root := t.TempDir()
	store := hubstore.New(root)
	if _, err := (Admin{Store: store}).Init(ctx, nil, DefaultCertDays); err != nil {
		t.Fatal(err)
	}
	reports := filepath.Join(root, "hub", "reports", service.NewID("node"))
	if err := os.MkdirAll(reports, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	leftovers := []string{filepath.Join(root, "hub", ".nuntius-0123456789abcdef-1.tmp"), filepath.Join(reports, ".nuntius-0123456789abcdef-2.tmp")}
	for _, path := range leftovers {
		if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chtimes(path, old, old)); err != nil {
			t.Fatal(err)
		}
	}
	server, err := New(ctx, Options{Store: store, Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	server.report.Close()
	for _, path := range leftovers {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Error(path, "is still there", err)
		}
	}
}

func TestStatusUsesOnlyTheHubClock(t *testing.T) {
	h := startHub(t, Limits{})
	for alias, offset := range map[string]time.Duration{"right": time.Minute, "fast": 48 * time.Hour, "slow": -48 * time.Hour} {
		d := h.mustEnroll(alias)
		o := service.BuildObservation(d.id, model.NetworkState{CapturedAt: time.Now().Add(offset), OS: "linux", Arch: "arm64"}, service.LinkFacts{}, model.DetailBasic)
		raw, _ := json.Marshal(o)
		if status, code := post(t, d.client, "https://"+h.server.ReportAddr().String()+hubapi.PathReport, hubapi.ReportRequest{
			Protocol: hubapi.Protocol, SentAt: time.Now().Add(offset), IntervalSeconds: 300, Observations: []json.RawMessage{raw}}, &hubapi.ReportResponse{}); status != http.StatusOK {
			t.Fatal(status, code)
		}
	}
	for later, want := range map[time.Duration]model.HubConnection{0: model.ConnectionFresh, time.Hour: model.ConnectionMissing} {
		nodes, err := Status(ctx, h.store, time.Now().Add(later))
		if err != nil || len(nodes) != 3 {
			t.Fatal(nodes, err)
		}
		for _, n := range nodes {
			if n.Connection != want || n.ClockWarning != (n.Alias != "right") {
				t.Errorf("after %s: %s is %s, clock warning %v, offset %.0f s", later, n.Alias, n.Connection, n.ClockWarning, n.ClockOffsetSeconds)
			}
			if n.Alias == "slow" && n.ClockOffsetSeconds > -47*3600 {
				t.Error("offset has the wrong sign or size", n.ClockOffsetSeconds)
			}
		}
	}
}

func TestClassify(t *testing.T) {
	now := time.Now()
	for age, want := range map[time.Duration]model.HubConnection{
		-time.Hour: model.ConnectionUncertain, 0: model.ConnectionFresh, 10 * time.Minute: model.ConnectionFresh,
		15 * time.Minute: model.ConnectionDelayed, 40 * time.Minute: model.ConnectionMissing,
	} {
		if got := Classify(now.Add(-age), 5*time.Minute, now); got != want {
			t.Errorf("%s: %s", age, got)
		}
	}
}

// A name is optional with a group too, but a group must be valid.
func TestCodeWithGroupOnly(t *testing.T) {
	h := startHub(t, Limits{})
	if _, status, _ := h.enroll(h.code(CodeOptions{Group: "home"}), service.NewID(service.NodeIDPrefix)); status != http.StatusOK {
		t.Fatal(status)
	}
	state, err := h.store.State(ctx)
	if err != nil || len(state.Nodes) != 1 || state.Nodes[0].Group != "home" || !strings.HasPrefix(state.Nodes[0].Alias, "device-") {
		t.Fatalf("%v %+v", err, state.Nodes)
	}
	if _, _, err := (Admin{Store: h.store}).CreateCode(ctx, CodeOptions{Group: "a\nb", Lifetime: time.Hour}); err == nil {
		t.Error("a group with a line break was accepted")
	}
}
