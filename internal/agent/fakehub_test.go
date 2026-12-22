package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
)

// fakeHub enrolls a device at a server that answers as a test wants, including
// answers that a real hub never gives.
func fakeHub(t *testing.T, lifetime time.Duration, handler http.HandlerFunc) *device {
	t.Helper()
	authority, err := pki.NewAuthority(time.Now())
	if err != nil {
		t.Fatal(err)
	}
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
func confirm(w http.ResponseWriter, body []byte) int {
	var request hubapi.ReportRequest
	json.Unmarshal(body, &request)
	results := make([]hubapi.ReportResult, len(request.Observations))
	for i := range results {
		results[i].Status = hubapi.Stored
	}
	answer(w, http.StatusOK, hubapi.ReportResponse{Protocol: hubapi.Protocol, Results: results})
	return len(results)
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
			err := d.agent.Once(ctx)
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
	bad, confirmed := "", 0
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), bad) {
			answer(w, http.StatusBadRequest, hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: hubapi.CodeInvalid})
			return
		}
		confirmed += confirm(w, body)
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
	if err := d.agent.Once(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := d.agent.Store.Status(ctx)
	if err != nil || status.Queued != 0 || status.Rejected != 1 || confirmed != 5 {
		t.Fatal(status, confirmed, err)
	}
}
