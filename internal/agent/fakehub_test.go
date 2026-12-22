package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
)

func newAuthority(t *testing.T) *pki.Authority {
	t.Helper()
	authority, err := pki.NewAuthority(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return authority
}

// fakeHub enrolls a device at a server that answers as a test wants, including
// answers that a real hub never gives.
func fakeHub(t *testing.T, lifetime time.Duration, handler http.HandlerFunc) *device {
	t.Helper()
	authority := newAuthority(t)
	certificate, err := authority.IssueServer([]string{"127.0.0.1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: authority.Pool()}
	server.StartTLS()
	t.Cleanup(server.Close)

	d := &device{id: service.NewID(service.NodeIDPrefix), log: &bytes.Buffer{}}
	d.agent = &Agent{Store: NewStore(t.TempDir()), Log: d.log, retry: time.Millisecond, pause: time.Millisecond, Capture: d.capture}
	key, _ := pki.NewKey()
	der, _ := pki.NewRequest(key)
	request, _ := x509.ParseCertificateRequest(der)
	issued, err := authority.IssueNode(request, d.id, time.Now(), lifetime)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := newIdentity(key, issued)
	if err != nil {
		t.Fatal(err)
	}
	trusted, _ := pki.EncodePEM(nil, authority.Certificate)
	if err := d.agent.Store.write("credentials.json", Credentials{
		Hub: server.Listener.Addr().String(), NodeID: d.id, Alias: "pi", Identity: identity, Authority: string(trusted),
	}); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *device) capture(context.Context) (model.Observation, error) {
	return service.BuildObservation(d.id, model.NetworkState{CapturedAt: time.Now(), OS: "linux", Arch: "arm64"}, service.LinkFacts{}, model.DetailBasic), nil
}

func answer(w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// confirm answers a report like a hub that stores everything.
func confirm(w http.ResponseWriter, body []byte) int32 {
	var request hubapi.ReportRequest
	json.Unmarshal(body, &request)
	results := make([]hubapi.ReportResult, len(request.Observations))
	for i := range results {
		results[i].Status = hubapi.Stored
	}
	answer(w, http.StatusOK, hubapi.ReportResponse{Protocol: hubapi.Protocol, Results: results})
	return int32(len(results))
}

func TestOnlyExplicitRejectionsAreFinal(t *testing.T) {
	failure := func(code string) any {
		return hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: code, Message: "x"}
	}
	results := func(status hubapi.ResultStatus) any {
		return hubapi.ReportResponse{Protocol: hubapi.Protocol, Results: []hubapi.ReportResult{{Status: status, Reason: "x"}}}
	}
	for _, c := range []struct {
		status int
		body   any
		kept   bool
	}{
		{200, results(hubapi.Rejected), false},
		{400, failure(hubapi.CodeInvalid), false},
		{413, failure(hubapi.CodeInvalid), false},
		{200, results("postponed"), true},
		{200, hubapi.ReportResponse{Protocol: hubapi.Protocol}, true},
		{200, "text", true},
		{400, failure("something_new"), true},
		{400, failure(hubapi.CodeProtocol), true},
		{400, "text", true},
		{404, "text", true},
		{408, failure(hubapi.CodeIncomplete), true},
		{408, failure(hubapi.CodeInvalid), true},
		{429, failure(hubapi.CodeLimited), true},
		{500, failure(hubapi.CodeInvalid), true},
		{502, "text", true},
		{503, failure(hubapi.CodeUnavailable), true},
	} {
		t.Run(fmt.Sprint(c.status, c.body), func(t *testing.T) {
			d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, _ *http.Request) { answer(w, c.status, c.body) })
			err := d.agent.Once(ctx, hubapi.DefaultInterval)
			status, statusErr := d.agent.Store.Status(ctx)
			if statusErr != nil {
				t.Fatal(statusErr)
			}
			if kept := status.Queued == 1; kept != c.kept || (status.Rejected == 0) != c.kept || (err != nil) != c.kept {
				t.Fatalf("%v, error %v, status %+v", d.log, err, status)
			}
		})
	}
}

// The hub refuses the whole request without saying which entry is wrong.
func TestOneBadEntryDoesNotBlockTheOthers(t *testing.T) {
	bad := ""
	var confirmed atomic.Int32
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), bad) {
			answer(w, http.StatusBadRequest, hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: hubapi.CodeInvalid})
			return
		}
		confirmed.Add(confirm(w, body))
	})
	for i := range 5 {
		o, _ := d.capture(ctx)
		if i == 2 {
			bad = o.ID
		}
		if err := d.agent.Store.enqueue(ctx, o, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	status, err := d.agent.Store.Status(ctx)
	if err != nil || status.Queued != 0 || status.Rejected != 1 || confirmed.Load() != 5 {
		t.Fatal(status, confirmed.Load(), err)
	}
}

// simulate runs the agent on a clock that jumps over every wait. It returns
// the times of all observations since the start.
func (d *device) simulate(t *testing.T, interval, length time.Duration) []time.Duration {
	t.Helper()
	start := time.Now()
	now, captures := start, []time.Duration{}
	capture := d.agent.Capture
	d.agent.Capture = func(ctx context.Context) (model.Observation, error) {
		captures = append(captures, now.Sub(start))
		return capture(ctx)
	}
	defer func() { d.agent.Capture = capture }()
	d.agent.clock = func() time.Time { return now }
	d.agent.sleep = func(_ context.Context, wait time.Duration) error {
		if now = now.Add(wait); now.Sub(start) > length {
			return context.Canceled
		}
		return nil
	}
	if err := d.agent.Run(ctx, interval); err != nil {
		t.Fatal(err)
	}
	return captures
}

func TestReportsSpreadOut(t *testing.T) {
	d := fakeHub(t, 24*time.Hour, nil)
	d.agent.Capture = func(context.Context) (model.Observation, error) {
		return model.Observation{}, errors.New("nothing to send")
	}
	const interval = 5 * time.Minute
	starts, gaps := map[time.Duration]bool{}, map[time.Duration]bool{}
	for range 30 {
		times := d.simulate(t, interval, 2*interval)
		if times[0] < 0 || times[0] > maxStartDelay {
			t.Fatal("start", times[0])
		}
		gap := times[1] - times[0]
		if gap < interval*9/10 || gap > interval*11/10 {
			t.Fatal("gap", gap)
		}
		starts[times[0].Round(time.Second)], gaps[gap.Round(time.Second)] = true, true
	}
	if len(starts) < 10 || len(gaps) < 10 {
		t.Fatal("no spread", starts, gaps)
	}
}

func TestObservesWhileBacklogIsSent(t *testing.T) {
	var d *device
	var requests, confirmed, stale atomic.Int32
	d = fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		if saved, err := d.agent.Store.report(); requests.Add(1) > 1 && (err != nil || saved.LastSuccessAt == nil) {
			stale.Add(1)
		}
		body, _ := io.ReadAll(r.Body)
		confirmed.Add(confirm(w, body))
	})
	d.agent.pause = 10 * time.Second
	for range 100 {
		o, _ := d.capture(ctx)
		if err := d.agent.Store.enqueue(ctx, o, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	captures := d.simulate(t, 30*time.Second, 90*time.Second)
	if len(captures) < 2 || captures[1]-captures[0] > 33*time.Second {
		t.Fatal("no observation while the backlog was sent", captures)
	}
	if stale.Load() != 0 {
		t.Fatal("status was not saved between batches")
	}
	if n, err := d.agent.Store.Queued(); err != nil || n != 0 || int(confirmed.Load()) != 100+len(captures) {
		t.Fatal(n, confirmed.Load(), err)
	}
}

func TestStatusKeepsTheProblemDuringBackoff(t *testing.T) {
	var requests atomic.Int32
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		answer(w, http.StatusServiceUnavailable, hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: hubapi.CodeUnavailable, Message: "busy"})
	})
	d.agent.retry = minRetry
	captures := d.simulate(t, 30*time.Second, 20*time.Minute)
	if n := int(requests.Load()); len(captures) < 30 || n < 4 || n > 12 {
		t.Fatal(len(captures), "observations", n, "requests")
	}
	status, err := d.agent.Store.Status(ctx)
	if err != nil || !strings.Contains(status.LastError, "busy") || status.Queued != len(captures) {
		t.Fatal(status, err)
	}
	if strings.Contains(d.log.String(), "again") {
		t.Fatal(d.log)
	}
}

func TestFailedRenewalStillReports(t *testing.T) {
	var renewals, confirmed atomic.Int32
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == hubapi.PathRenew {
			renewals.Add(1)
			answer(w, http.StatusServiceUnavailable, hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: hubapi.CodeUnavailable, Message: "busy"})
			return
		}
		confirmed.Add(confirm(w, body))
	})
	d.agent.Now = func() time.Time { return time.Now().Add(20 * time.Hour) }
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	if renewals.Load() != 1 || confirmed.Load() != 1 || !strings.Contains(d.log.String(), "renewal") {
		t.Fatal(renewals.Load(), confirmed.Load(), d.log)
	}
}

func TestAgentTalksOnlyToItsHub(t *testing.T) {
	var requests atomic.Int32
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		body, _ := io.ReadAll(r.Body)
		confirm(w, body)
	})
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatal(err)
	}
	if n := requests.Load(); n != 1 {
		t.Fatal("redirect followed")
	}
	// The standard library never uses a proxy for loopback addresses, so only
	// the setting can be checked.
	if d.agent.client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("proxy settings are used")
	}
}

func TestHubTextIsSanitized(t *testing.T) {
	const hostile = "\x1b[2Jred\nline"
	for _, c := range []struct {
		status int
		body   any
	}{
		{http.StatusServiceUnavailable, hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: "x" + hostile, Message: hostile + strings.Repeat("y", 1000)}},
		{http.StatusOK, hubapi.ReportResponse{Protocol: hubapi.Protocol, Results: []hubapi.ReportResult{{Status: hubapi.Rejected, Reason: hostile + strings.Repeat("y", 1000)}}}},
		{http.StatusOK, hubapi.ReportResponse{Protocol: hubapi.Protocol, Results: []hubapi.ReportResult{{Status: hostile}}}},
	} {
		d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, _ *http.Request) { answer(w, c.status, c.body) })
		_ = d.agent.Once(ctx, hubapi.DefaultInterval)
		status, err := d.agent.Store.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		text := status.LastError + status.LastRejection
		if !strings.Contains(text, "red") || strings.ContainsAny(text, "\x1b\n") || len(text) > 600 || strings.Contains(d.log.String(), "\x1b") {
			t.Errorf("%q", text)
		}
	}
}

// Nothing is stored unless the certificate fits this device, key and hub.
func TestEnrollmentChecksTheAnswer(t *testing.T) {
	hub, foreign := newAuthority(t), newAuthority(t)
	id := service.NewID(service.NodeIDPrefix)
	otherKey, _ := pki.NewKey()
	otherRequest, _ := pki.NewRequest(otherKey)
	for name, c := range map[string]struct {
		signer, sent *pki.Authority
		node         string
		request      []byte
		want         string
	}{
		"valid":           {hub, hub, id, nil, ""},
		"other signer":    {foreign, hub, id, nil, "verification"},
		"other authority": {foreign, foreign, id, nil, "different authority"},
		"other device":    {hub, hub, service.NewID(service.NodeIDPrefix), nil, "another device"},
		"other key":       {hub, hub, id, otherRequest, "another key"},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request hubapi.EnrollRequest
				json.NewDecoder(r.Body).Decode(&request)
				if c.request != nil {
					request.Request = c.request
				}
				parsed, _ := x509.ParseCertificateRequest(request.Request)
				certificate, _ := c.signer.IssueNode(parsed, c.node, time.Now(), time.Hour)
				device, _ := pki.EncodePEM(nil, certificate)
				authority, _ := pki.EncodePEM(nil, c.sent.Certificate)
				answer(w, http.StatusOK, hubapi.EnrollResponse{Protocol: hubapi.Protocol, Certificate: string(device), Authority: string(authority), ReportPort: 1})
			}))
			certificate, err := hub.IssueServer([]string{"127.0.0.1"}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			server.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
			server.StartTLS()
			defer server.Close()
			s := NewStore(t.TempDir())
			code := hubapi.FormatCode(strings.Repeat("a", 27), pki.Fingerprint(hub.Certificate))
			_, err = s.Enroll(ctx, id, EnrollOptions{Hub: server.Listener.Addr().String(), Code: code})
			_, stored := s.Credentials()
			if c.want == "" {
				if err != nil || stored != nil {
					t.Fatal(err, stored)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) || !errors.Is(stored, ErrNotEnrolled) {
				t.Fatal(err, stored)
			}
		})
	}
}
