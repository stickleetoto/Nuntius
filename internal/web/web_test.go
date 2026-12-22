package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
)

func nodeID(n int) string { return fmt.Sprintf("node-%032x", n) }

type fakeDevices struct {
	status  []model.HubNodeStatus
	reports map[string]*model.HubReport
	err     error
	calls   int
}

func (f *fakeDevices) Devices(context.Context) ([]model.HubNodeStatus, error) {
	f.calls++
	return f.status, f.err
}

func (f *fakeDevices) LatestReport(_ context.Context, id string) (*model.HubReport, error) {
	return f.reports[id], f.err
}

func newTest(o Options) *Server {
	s := newHandler(o)
	s.reuse = 0
	return s
}

func oneDevice() *fakeDevices {
	return &fakeDevices{status: []model.HubNodeStatus{{Node: model.Node{ID: nodeID(1), Alias: "pi"}, Connection: model.ConnectionNever}}}
}

func request(t *testing.T, s http.Handler, method, target string, change func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	r.Host = "127.0.0.1:8745"
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func get(t *testing.T, s http.Handler, target string, wantStatus int) map[string]any {
	t.Helper()
	w := request(t, s, http.MethodGet, target, nil)
	if w.Code != wantStatus {
		t.Fatalf("%s: %d %s", target, w.Code, w.Body)
	}
	out := map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v", target, err)
	}
	return out
}

func TestListensOnLoopbackOnly(t *testing.T) {
	for address, ok := range map[string]bool{
		"127.0.0.1:0": true, "[::1]:0": true, "localhost:0": true, DefaultListen: true,
		"0.0.0.0:8745": false, ":8745": false, "[::]:8745": false, "192.0.2.1:8745": false, "hub.example:8745": false, "127.0.0.1": false, "127.0.0.1:x": false,
	} {
		if err := checkListen(address); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestHostHeader(t *testing.T) {
	s := newTest(Options{Devices: oneDevice()})
	for host, want := range map[string]int{
		"127.0.0.1:8745": 200, "localhost:8745": 200, "[::1]:8745": 200, "[::1]": 200, "localhost": 200, "localhost:9000": 200,
		"attacker.example:8745": 403, "127.0.0.1.attacker.example": 403, "192.0.2.1:8745": 403, "localhost.attacker.example": 403, "": 403, "0.0.0.0:8745": 403,
	} {
		for _, path := range []string{"/", "/api/v1/devices"} {
			if w := request(t, s, "GET", path, func(r *http.Request) { r.Host = host }); w.Code != want {
				t.Errorf("%q %s: %d", host, path, w.Code)
			}
		}
	}
}

func TestOtherPagesAreRefused(t *testing.T) {
	devices := oneDevice()
	s := newTest(Options{Devices: devices})
	for _, c := range []struct {
		site, mode, path string
		want             int
	}{
		{"same-origin", "cors", "/api/v1/devices", 200},
		{"none", "navigate", "/", 200},
		{"cross-site", "navigate", "/", 200},
		{"cross-site", "no-cors", "/app.js", 403},
		{"cross-site", "navigate", "/api/v1/devices", 403},
		{"same-site", "cors", "/api/v1/devices", 403},
	} {
		w := request(t, s, "GET", c.path, func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", c.site)
			r.Header.Set("Sec-Fetch-Mode", c.mode)
			r.Header.Set("Origin", "http://attacker.example")
		})
		if w.Code != c.want {
			t.Errorf("%+v: %d", c, w.Code)
		}
		for name := range w.Header() {
			if strings.HasPrefix(name, "Access-Control-") || name == "Set-Cookie" {
				t.Errorf("%+v: unexpected header %s", c, name)
			}
		}
	}
	if devices.calls != 1 {
		t.Fatalf("refused requests read the store: %d", devices.calls)
	}
}

func TestReadOnly(t *testing.T) {
	s := newTest(Options{Devices: oneDevice()})
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE"} {
		for _, path := range []string{"/", "/api/v1/devices", "/nothing"} {
			if w := request(t, s, method, path, nil); w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("%s %s: %d", method, path, w.Code)
			}
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	s := newTest(Options{Devices: oneDevice()})
	for _, path := range []string{"/", "/api/v1/devices", "/nothing"} {
		h := request(t, s, "GET", path, nil).Header()
		policy := h.Get("Content-Security-Policy")
		if !strings.Contains(policy, "default-src 'none'") || strings.Contains(policy, "unsafe") || strings.Contains(policy, "http") {
			t.Errorf("%s: %q", path, policy)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: %v", path, h)
		}
	}
}

func TestParameters(t *testing.T) {
	s := newTest(Options{Devices: oneDevice(), History: history.New(t.TempDir()), Incidents: &fakeIncidents{}})
	base := "/api/v1/devices/" + nodeID(1)
	day := "from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z"
	series := "&target=web&metric=echo_rtt&unit=ms"
	for target, want := range map[string]int{
		"/api/v1/devices":                                           200,
		"/api/v1/devices?stat=missing":                              400,
		"/api/v1/devices?%zz":                                       400,
		"/api/v1/nothing":                                           404,
		"/api/v2/devices":                                           404,
		"/api/v1/devices/" + nodeID(2):                              404,
		"/api/v1/devices/..%2F..%2Fsecret":                          404,
		base + "/series?" + day:                                     200,
		base + "/series":                                            400,
		base + "/series?from=x&to=y":                                400,
		base + "/series?" + day + "&from=1":                         400,
		base + "/hourly?" + day:                                     400,
		base + "/hourly?" + day + series:                            200,
		base + "/hourly?" + day + "&target=":                        400,
		base + "/measurements?" + day + series + "&limit=5000":      200,
		base + "/measurements?" + day + series + "&limit=5001":      400,
		base + "/measurements?" + day + series + "&limit=0":         400,
		base + "/measurements?" + day + series + "&cursor=nonsense": 400,
		base + "/hourly?from=2026-01-02T00:00:00Z&to=2026-01-02T00:00:00Z" + series:       400,
		base + "/hourly?from=2026-01-01T00:00:00Z&to=2026-04-04T00:00:00Z" + series:       200,
		base + "/hourly?from=2026-01-01T00:00:00Z&to=2026-04-04T00:00:01Z" + series:       400,
		base + "/measurements?from=2026-01-01T00:00:00Z&to=2026-01-04T00:00:00Z" + series: 200,
		base + "/measurements?from=2026-01-01T00:00:00Z&to=2026-01-04T00:00:01Z" + series: 400,
		"/api/v1/incidents":                           200,
		"/api/v1/incidents?state=open":                400,
		"/api/v1/incidents?limit=501":                 400,
		"/api/v1/incidents?cursor=bad":                400,
		"/api/v1/incidents?from=2026-01-01":           400,
		"/api/v1/incidents?from=2026-01-01T00:00:00Z": 400,
	} {
		if w := request(t, s, "GET", target, nil); w.Code != want {
			t.Errorf("%s: %d %s", target, w.Code, w.Body)
		}
	}
}

func TestUnknownIsNull(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	devices := oneDevice()
	devices.reports = map[string]*model.HubReport{nodeID(1): {ReceivedAt: at, Observation: model.Observation{
		Links:   []model.ObservedLink{{Ref: "ethernet-1", Kind: model.LinkEthernet, Up: true}, {Ref: "wifi-1", Kind: model.LinkWiFi, MTU: 1500}},
		Routes:  model.ObservedRoutes{IPv4: model.DefaultRoute{Default: model.Present}, IPv6: model.DefaultRoute{Default: model.PresenceUnknown}},
		DNS:     model.ObservedDNS{Status: model.DNSUnknown},
		Missing: []model.MissingField{{Field: "dns", Reason: model.MissingCollectorFailed}},
	}}}
	s := newTest(Options{Devices: devices})
	out := get(t, s, "/api/v1/devices/"+nodeID(1), 200)
	d := out["device"].(map[string]any)
	for _, name := range []string{"group", "os", "arch", "last_received_at", "interval_seconds", "clock_offset_seconds", "certificate_not_after"} {
		if v, present := d[name]; !present || v != nil {
			t.Errorf("%s = %v, present %v", name, v, present)
		}
	}
	r := out["report"].(map[string]any)
	links := r["links"].([]any)
	if links[0].(map[string]any)["mtu"] != nil || links[1].(map[string]any)["mtu"] != 1500.0 {
		t.Error(links)
	}
	if r["dns"].(map[string]any)["server_count"] != nil || r["routes"].(map[string]any)["ipv4"].(map[string]any)["link"] != nil {
		t.Error(r)
	}
	devices.reports = nil
	if out := get(t, s, "/api/v1/devices/"+nodeID(1), 200); out["report"] != nil {
		t.Error("a device without reports has one")
	}
}

func TestOptionalSources(t *testing.T) {
	s := newTest(Options{Devices: oneDevice()})
	if f := get(t, s, "/api/v1/hub", 200)["features"].(map[string]any); f["history"] != false || f["incidents"] != false {
		t.Fatal(f)
	}
	for _, path := range []string{"/api/v1/incidents", "/api/v1/devices/" + nodeID(1) + "/series"} {
		if out := get(t, s, path, 501); out["code"] != "not_available" {
			t.Fatal(out)
		}
	}
}

func TestUnchangedAnswerHasNoBody(t *testing.T) {
	devices := oneDevice()
	s := newTest(Options{Devices: devices})
	first := request(t, s, "GET", "/api/v1/devices", nil)
	tag := first.Header().Get("ETag")
	again := func() *httptest.ResponseRecorder {
		return request(t, s, "GET", "/api/v1/devices", func(r *http.Request) { r.Header.Set("If-None-Match", `"other", `+tag) })
	}
	if w := again(); w.Code != 304 || w.Body.Len() != 0 || tag == "" {
		t.Fatal(w.Code, tag)
	}
	devices.status[0].Connection = model.ConnectionMissing
	if w := again(); w.Code != 200 || w.Header().Get("ETag") == tag {
		t.Fatal("a change was not noticed")
	}
	if first.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("answers must not stay on disk")
	}
}

func TestStorageErrorsStayPrivate(t *testing.T) {
	var logged bytes.Buffer
	devices := oneDevice()
	devices.err = errors.New("open /private/path: denied")
	s := newTest(Options{Devices: devices, Log: &logged})
	w := request(t, s, "GET", "/api/v1/devices", nil)
	if w.Code != 503 || strings.Contains(w.Body.String(), "private") || !strings.Contains(logged.String(), "/private/path") {
		t.Fatal(w.Code, w.Body, logged.String())
	}
}

func TestStatusIsShared(t *testing.T) {
	devices := oneDevice()
	s := newHandler(Options{Devices: devices})
	for range 3 {
		get(t, s, "/api/v1/devices", 200)
	}
	if devices.calls != 1 {
		t.Fatal(devices.calls)
	}
}

func TestRunStops(t *testing.T) {
	s, err := New(Options{Listen: "127.0.0.1:0", Devices: oneDevice()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	response, err := http.Get("http://" + s.Addr().String() + "/api/v1/devices")
	if err != nil || response.StatusCode != 200 {
		t.Fatal(response, err)
	}
	response.Body.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
