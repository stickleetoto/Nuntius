package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/hub"
	"nuntius/internal/hubapi"
	"nuntius/internal/storage/hubstore"
)

var ctx = context.Background()

type testHub struct {
	t      *testing.T
	store  *hubstore.Store
	admin  hub.Admin
	enroll string
	report string
	skew   atomic.Int64
}

func startHub(t *testing.T, certificateDays int) *testHub {
	t.Helper()
	h := &testHub{t: t, store: hubstore.New(t.TempDir())}
	now := func() time.Time { return time.Now().Add(time.Duration(h.skew.Load())) }
	h.admin = hub.Admin{Store: h.store, Actor: "tester", Now: now}
	if _, err := h.admin.Init(ctx, nil, certificateDays); err != nil {
		t.Fatal(err)
	}
	server, err := hub.New(ctx, hub.Options{Store: h.store, Listen: "127.0.0.1:0", EnrollListen: "127.0.0.1:0", Now: now,
		Limits: hub.Limits{RequestsPerMinute: 6000, BytesPerMinute: 1 << 30, EnrollPerMinute: 60}})
	if err != nil {
		t.Fatal(err)
	}
	h.enroll, h.report = server.EnrollAddr().String(), server.ReportAddr().String()
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { server.Run(run); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return h
}

// link forwards connections to the hub and can fail in several ways.
type link struct {
	listener net.Listener
	target   string
	cut      atomic.Bool
	// loseAnswers forwards requests but drops everything the hub sends after
	// the handshake.
	loseAnswers atomic.Bool
	// delay holds back everything the hub sends.
	delay atomic.Int64

	mu    sync.Mutex
	conns []net.Conn
}

func newLink(t *testing.T, target string) *link {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &link{listener: listener, target: target}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			if l.cut.Load() {
				conn.Close()
				continue
			}
			hubSide, err := net.Dial("tcp", target)
			if err != nil {
				conn.Close()
				continue
			}
			l.mu.Lock()
			l.conns = append(l.conns, conn, hubSide)
			l.mu.Unlock()
			go func() { io.Copy(hubSide, conn); hubSide.Close() }()
			go func() { l.answers(conn, hubSide); conn.Close() }()
		}
	}()
	t.Cleanup(func() { listener.Close(); l.disconnect() })
	return l
}

func (l *link) answers(device, hubSide net.Conn) {
	buffer := make([]byte, 32<<10)
	total := 0
	for {
		n, err := hubSide.Read(buffer)
		if err != nil {
			return
		}
		// The TLS handshake of the hub is larger than 1000 bytes and arrives first.
		if l.loseAnswers.Load() && total > 1000 {
			return
		}
		total += n
		time.Sleep(time.Duration(l.delay.Load()))
		if _, err := device.Write(buffer[:n]); err != nil {
			return
		}
	}
}

func (l *link) disconnect() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, conn := range l.conns {
		conn.Close()
	}
	l.conns = nil
}

type device struct {
	id    string
	agent *Agent
	link  *link
	log   *bytes.Buffer
}

func (h *testHub) device(alias string) *device {
	h.t.Helper()
	d := &device{id: service.NewID(service.NodeIDPrefix), link: newLink(h.t, h.report), log: &bytes.Buffer{}}
	d.agent = &Agent{Store: NewStore(h.t.TempDir()), Log: d.log, retry: 20 * time.Millisecond, pause: time.Millisecond, Capture: func(context.Context) (model.Observation, error) {
		return service.BuildObservation(d.id, model.NetworkState{CapturedAt: time.Now(), OS: "linux", Arch: "arm64"}, service.LinkFacts{}, model.DetailBasic), nil
	}}
	h.enrollDevice(d, hub.CodeOptions{Alias: alias}, false)
	return d
}

func (h *testHub) enrollDevice(d *device, o hub.CodeOptions, replace bool) {
	h.t.Helper()
	o.Lifetime = time.Minute
	code, _, err := h.admin.CreateCode(ctx, o)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := d.agent.Store.Enroll(ctx, d.id, EnrollOptions{Hub: h.enroll, Code: code, ReportAddress: d.link.listener.Addr().String(), Replace: replace}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *testHub) count(d *device) int {
	h.t.Helper()
	n, err := h.store.ReportCount(d.id)
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out: " + what)
		}
	}
}

// The integration scenario of the v0.7 specification.
func TestThreeDevicesWithRevocationAndOutage(t *testing.T) {
	h := startHub(t, 90)
	steady, revoked, flaky := h.device("steady"), h.device("revoked"), h.device("flaky")
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	results := map[*device]chan error{}
	for _, d := range []*device{steady, revoked, flaky} {
		done := make(chan error, 1)
		results[d] = done
		go func() { done <- d.agent.Run(run, 40*time.Millisecond) }()
	}
	for d := range results {
		waitFor(t, "first reports", func() bool { return h.count(d) >= 2 })
	}

	flaky.link.cut.Store(true)
	flaky.link.disconnect()
	if _, err := h.admin.Revoke(ctx, "revoked"); err != nil {
		t.Fatal(err)
	}
	var refused *RefusedError
	select {
	case err := <-results[revoked]:
		if !errors.As(err, &refused) {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("revoked device keeps running")
	}
	afterRevocation := h.count(revoked)
	waitFor(t, "queue during the outage", func() bool { n, _ := flaky.agent.Store.Queued(); return n >= 5 })
	before := h.count(steady)
	waitFor(t, "other devices continue", func() bool { return h.count(steady) >= before+3 })

	flaky.link.cut.Store(false)
	waitFor(t, "backlog delivered", func() bool { n, _ := flaky.agent.Store.Queued(); return n == 0 })
	cancel()
	for _, d := range []*device{steady, flaky} {
		if err := <-results[d]; err != nil {
			t.Fatal(err)
		}
	}
	if h.count(revoked) != afterRevocation {
		t.Fatal("report stored after revocation")
	}
	reports, err := h.store.Reports(ctx, flaky.id, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, r := range reports {
		if seen[r.Observation.ID] {
			t.Fatal("duplicate", r.Observation.ID)
		}
		seen[r.Observation.ID] = true
		if i > 0 && r.Observation.ObservedAt.After(reports[i-1].Observation.ObservedAt) {
			t.Fatal("history is out of order")
		}
	}
}

func TestLostConfirmationStoresOnce(t *testing.T) {
	h := startHub(t, 90)
	d := h.device("pi")
	d.link.loseAnswers.Store(true)
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err == nil {
		t.Fatal("confirmation was not lost")
	}
	waitFor(t, "hub stored the report", func() bool { return h.count(d) == 1 })
	d.link.loseAnswers.Store(false)
	d.link.disconnect()
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.agent.Store.Queued(); n != 0 || h.count(d) != 2 {
		t.Fatal(n, h.count(d))
	}
}

func TestQueueLimitReportsWhatWasDropped(t *testing.T) {
	d := &device{id: service.NewID("node")}
	s := NewStore(t.TempDir())
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	o := model.Observation{NodeID: d.id}
	if testing.Short() {
		t.Skip("writes the full queue")
	}
	// Fill the directory directly; only the last additions go through enqueue.
	for i := range maxQueued {
		o.ID = service.NewID("obs")
		if err := os.MkdirAll(s.queue().Path, 0o700); err != nil {
			t.Fatal(err)
		}
		name := start.Add(time.Duration(i)*time.Minute).Format("20060102T150405.000000000Z") + "-" + o.ID + ".json"
		if err := os.WriteFile(s.queue().Path+"/"+name, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		o.ID = service.NewID("obs")
		// The clock was set back. New observations must still be kept.
		if err := s.enqueue(ctx, o, start.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	dropped, err := s.Dropped()
	if err != nil || dropped.Count != 3 || !dropped.First.Equal(start) || !dropped.Last.Equal(start.Add(2*time.Minute)) {
		t.Fatal(dropped, err)
	}
	keys, _ := s.pending()
	if len(keys) != maxQueued || keys[len(keys)-1].ID != o.ID {
		t.Fatal(len(keys))
	}
}

func TestObservationWithoutDiskSpaceCountsAsDropped(t *testing.T) {
	s := NewStore(t.TempDir())
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	add := func(minute int) error {
		return s.enqueue(ctx, model.Observation{ID: service.NewID("obs")}, start.Add(time.Duration(minute)*time.Minute))
	}
	// A file in place of the queue folder and a folder in place of the counter
	// fail like a full disk.
	if err := errors.Join(os.MkdirAll(s.path("dropped.json/x"), 0o700), os.WriteFile(s.path("queue"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if add(0) == nil {
		t.Fatal("not stored, but no error")
	}
	if err := os.RemoveAll(s.path("dropped.json")); err != nil {
		t.Fatal(err)
	}
	if add(1) == nil {
		t.Fatal("not stored, but no error")
	}
	if err := os.Remove(s.path("queue")); err != nil {
		t.Fatal(err)
	}
	if err := add(2); err != nil {
		t.Fatal(err)
	}
	dropped, err := s.Dropped()
	if err != nil || dropped.Count != 2 || !dropped.First.Equal(start) || !dropped.Last.Equal(start.Add(time.Minute)) {
		t.Fatal(dropped, err)
	}
	if n, err := s.Queued(); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestQueueLimitInBytes(t *testing.T) {
	s := NewStore(t.TempDir())
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if err := os.MkdirAll(s.queue().Path, 0o700); err != nil {
		t.Fatal(err)
	}
	const large = maxQueueBytes / 4
	for i := range 4 {
		name := start.Add(time.Duration(i)*time.Minute).Format("20060102T150405.000000000Z") + "-" + service.NewID("obs") + ".json"
		if err := os.WriteFile(filepath.Join(s.queue().Path, name), make([]byte, large), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.enqueue(ctx, model.Observation{ID: service.NewID("obs")}, start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	dropped, err := s.Dropped()
	if err != nil || dropped.Count != 1 || !dropped.First.Equal(start) {
		t.Fatal(dropped, err)
	}
	if n, err := s.Queued(); err != nil || n != 4 {
		t.Fatal(n, err)
	}
}

func TestRenewsBeforeExpiry(t *testing.T) {
	h := startHub(t, 3)
	d := h.device("pi")
	var skew atomic.Int64
	d.agent.Now = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	before, _ := d.agent.Store.Credentials()
	// The hub follows the same clock. Two days stay valid for the real TLS clock.
	skew.Store(int64(50 * time.Hour))
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	after, _ := d.agent.Store.Credentials()
	if before.Identity == after.Identity {
		t.Fatal("certificate was not renewed")
	}
	state, _ := h.store.State(ctx)
	if len(state.Nodes[0].Certificates) != 1 {
		t.Fatal("old certificate was not retired")
	}
	skew.Store(int64(30 * 24 * time.Hour))
	var refused *RefusedError
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "expired") {
		t.Fatal(err)
	}
}

// The shortest certificate with the longest interval, always at its upper end.
func TestShortCertificateOutlivesLongInterval(t *testing.T) {
	h := startHub(t, hub.MinCertDays)
	d := h.device("pi")
	d.agent.Now = func() time.Time { return time.Now().Add(time.Duration(h.skew.Load())) }
	const step = hubapi.MaxInterval * 11 / 10
	for i := range 20 {
		h.skew.Store(int64(i) * int64(step))
		if err := d.agent.Once(ctx, hubapi.MaxInterval); err != nil {
			t.Fatal(i, err)
		}
		status, err := d.agent.Store.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if left := status.CertificateNotAfter.Sub(d.agent.Now()); left < 2*step {
			t.Fatal(i, "one missed report would end the enrollment", left)
		}
	}
}

func TestRunningAgentAdoptsNewEnrollment(t *testing.T) {
	h := startHub(t, 90)
	d := h.device("pi")
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	h.enrollDevice(d, hub.CodeOptions{Node: "pi"}, true)
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	if h.count(d) != 2 {
		t.Fatal(h.count(d))
	}
}

func TestLostEnrollmentAnswer(t *testing.T) {
	h := startHub(t, 90)
	l := newLink(t, h.enroll)
	code, _, err := h.admin.CreateCode(ctx, hub.CodeOptions{Alias: "pi", Lifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s, id := NewStore(t.TempDir()), service.NewID("node")
	o := EnrollOptions{Hub: l.listener.Addr().String(), Code: code}
	l.loseAnswers.Store(true)
	if _, err := s.Enroll(ctx, id, o); err == nil || !strings.Contains(err.Error(), "same code again") {
		t.Fatal(err)
	}
	l.loseAnswers.Store(false)
	if _, err := s.Enroll(ctx, id, o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path("enrolling.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the key was left behind", err)
	}
	if state, err := h.store.State(ctx); err != nil || len(state.Nodes) != 1 {
		t.Fatal(state.Nodes, err)
	}
}

func TestLostAnswerWhileReplacingKeepsTheDeviceWorking(t *testing.T) {
	h := startHub(t, 90)
	d := h.device("pi")
	l := newLink(t, h.enroll)
	code, _, err := h.admin.CreateCode(ctx, hub.CodeOptions{Node: "pi", Lifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	o := EnrollOptions{Hub: l.listener.Addr().String(), Code: code, ReportAddress: d.link.listener.Addr().String(), Replace: true}
	l.loseAnswers.Store(true)
	if _, err := d.agent.Store.Enroll(ctx, d.id, o); err == nil {
		t.Fatal("answer was not lost")
	}
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal("old certificate: ", err)
	}
	l.loseAnswers.Store(false)
	if _, err := d.agent.Store.Enroll(ctx, d.id, o); err != nil {
		t.Fatal(err)
	}
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal("new certificate: ", err)
	}
}

func TestReportAddressIsCheckedBeforeTheCodeIsUsed(t *testing.T) {
	h := startHub(t, 90)
	code, _, err := h.admin.CreateCode(ctx, hub.CodeOptions{Lifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s, id := NewStore(t.TempDir()), service.NewID("node")
	_, err = s.Enroll(ctx, id, EnrollOptions{Hub: h.enroll, Code: code, ReportAddress: "hub.example"})
	if err == nil || !strings.Contains(err.Error(), "add hub.example on the hub") {
		t.Fatal(err)
	}
	if state, err := h.store.State(ctx); err != nil || state.Codes[0].UsedAt != nil {
		t.Fatal("the code was used", err)
	}
	c, err := s.Enroll(ctx, id, EnrollOptions{Hub: h.enroll, Code: code, ReportAddress: "localhost"})
	if err != nil || c.Hub != "localhost:"+DefaultReportPort {
		t.Fatal(c.Hub, err)
	}
}

// A full or read-only disk must be noticed before the hub uses the code.
func TestEnrollmentNeedsWritableStorage(t *testing.T) {
	h := startHub(t, 90)
	code, _, err := h.admin.CreateCode(ctx, hub.CodeOptions{Lifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(t.TempDir())
	if err := os.MkdirAll(s.path("enrolling.json/x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enroll(ctx, service.NewID("node"), EnrollOptions{Hub: h.enroll, Code: code}); err == nil {
		t.Fatal("key was not stored")
	}
	if state, err := h.store.State(ctx); err != nil || state.Codes[0].UsedAt != nil {
		t.Fatal("the code was used", err)
	}
}

// A running agent reports with the old certificate while the answer travels.
func TestEnrollmentInTransitDoesNotStopTheAgent(t *testing.T) {
	h := startHub(t, 90)
	d := h.device("pi")
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.agent.Run(run, 10*time.Millisecond) }()
	waitFor(t, "first report", func() bool { return h.count(d) > 0 })
	l := newLink(t, h.enroll)
	l.delay.Store(int64(150 * time.Millisecond))
	code, _, err := h.admin.CreateCode(ctx, hub.CodeOptions{Node: "pi", Lifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.agent.Store.Enroll(ctx, d.id, EnrollOptions{Hub: l.listener.Addr().String(), Code: code, ReportAddress: d.link.listener.Addr().String(), Replace: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "use of the new certificate", func() bool {
		select {
		case err := <-done:
			t.Fatal("agent stopped: ", err)
		default:
		}
		state, _ := h.store.State(ctx)
		return len(state.Nodes) == 1 && len(state.Nodes[0].Certificates) == 1
	})
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEnrollmentTrustsOnlyTheNamedHub(t *testing.T) {
	real, impostor := startHub(t, 90), startHub(t, 90)
	code, _, err := real.admin.CreateCode(ctx, hub.CodeOptions{Lifetime: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(t.TempDir())
	if _, err := s.Enroll(ctx, service.NewID("node"), EnrollOptions{Hub: impostor.enroll, Code: code}); err == nil {
		t.Fatal("impostor accepted")
	}
	if _, err := s.Credentials(); !errors.Is(err, ErrNotEnrolled) {
		t.Fatal(err)
	}
	// The impostor never saw the code, so it still works at the real hub.
	if _, err := s.Enroll(ctx, service.NewID("node"), EnrollOptions{Hub: real.enroll, Code: code}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enroll(ctx, service.NewID("node"), EnrollOptions{Hub: real.enroll, Code: code}); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Fatal(err)
	}
}

// Observations were collected for one hub only.
func TestChangingTheHubClearsTheQueue(t *testing.T) {
	first, second := startHub(t, 90), startHub(t, 90)
	d := first.device("pi")
	d.link.cut.Store(true)
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err == nil {
		t.Fatal("the connection was not cut")
	}
	queued := func() int { n, _ := d.agent.Store.Queued(); return n }
	first.enrollDevice(d, hub.CodeOptions{Node: "pi"}, true)
	if queued() != 1 {
		t.Fatal("queue was cleared for the same hub")
	}
	d.link = newLink(t, second.report)
	second.enrollDevice(d, hub.CodeOptions{Alias: "pi"}, true)
	if queued() != 0 {
		t.Fatal("observations for the first hub are still queued")
	}
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	if first.count(d) != 0 || second.count(d) != 1 {
		t.Fatal(first.count(d), second.count(d))
	}
}

func TestSecondAgentIsRefused(t *testing.T) {
	h := startHub(t, 90)
	d := h.device("pi")
	release, err := d.agent.Store.lockRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	status, err := d.agent.Store.Status(ctx)
	if err != nil || !status.Running {
		t.Fatal(status, err)
	}
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); !errors.Is(err, ErrRunning) {
		t.Fatal(err)
	}
	release()
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	status, err = d.agent.Store.Status(ctx)
	if err != nil || status.Running || status.LastSuccessAt == nil || status.Queued != 0 {
		t.Fatal(status, err)
	}
	text, _ := json.Marshal(status)
	if strings.Contains(string(text), "PRIVATE") {
		t.Fatal("status contains the key")
	}
}

func TestDamagedQueueEntryDoesNotBlock(t *testing.T) {
	h := startHub(t, 90)
	d := h.device("pi")
	o, _ := d.agent.Capture(ctx)
	if err := d.agent.Store.enqueue(ctx, o, time.Now()); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(d.agent.Store.queue().Path)
	if err := os.WriteFile(d.agent.Store.queue().Path+"/"+entries[0].Name(), []byte(`{"cut`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	status, err := d.agent.Store.Status(ctx)
	if err != nil || status.Rejected != 1 || status.Queued != 0 || h.count(d) != 1 {
		t.Fatal(status, err)
	}
}

func TestStartRemovesLeftovers(t *testing.T) {
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		confirm(w, body)
	})
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	leftovers := []string{d.agent.Store.path(".nuntius-0123456789abcdef-1.tmp"), d.agent.Store.path("queue/.nuntius-0123456789abcdef-2.tmp")}
	for _, path := range leftovers {
		if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chtimes(path, old, old)); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.agent.Once(ctx, hubapi.DefaultInterval); err != nil {
		t.Fatal(err)
	}
	for _, path := range leftovers {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Error(path, "is still there", err)
		}
	}
}

func TestDelay(t *testing.T) {
	a := &Agent{retry: minRetry}
	for failures, limit := range map[int]time.Duration{1: minRetry, 3: 4 * minRetry, 500: maxRetry} {
		for range 200 {
			if d := a.delay(failures, errors.New("x")); d < limit/2 || d > limit {
				t.Fatal(failures, d)
			}
		}
	}
	if d := a.delay(1, &HubError{Status: http.StatusTooManyRequests, Code: hubapi.CodeLimited, RetryAfter: time.Minute}); d < time.Minute {
		t.Fatal(d)
	}
	spread := map[time.Duration]bool{}
	for range 200 {
		d := jitter(time.Minute)
		if d < 54*time.Second || d > 66*time.Second+time.Nanosecond {
			t.Fatal(d)
		}
		spread[d.Round(time.Second)] = true
	}
	if len(spread) < 8 {
		t.Fatal("no spread")
	}
}

func TestAddresses(t *testing.T) {
	for given, want := range map[string]string{
		"hub": "hub:8744", "hub:1": "hub:1", "192.0.2.1": "192.0.2.1:8744", "2001:db8::1": "[2001:db8::1]:8744",
		"[2001:db8::1]:5": "[2001:db8::1]:5", "": "", "hub:0": "", "hub:x": "", ":5": "", "https://hub": "",
	} {
		if got, err := withPort(given, DefaultEnrollPort); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q %v", given, got, err)
		}
	}
}

func TestUnreadableEntryIsKept(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs file modes")
	}
	h := startHub(t, 90)
	d := h.device("pi")
	o, _ := d.agent.Capture(ctx)
	if err := d.agent.Store.enqueue(ctx, o, time.Now()); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(d.agent.Store.queue().Path)
	name := d.agent.Store.queue().Path + "/" + entries[0].Name()
	if err := os.Chmod(name, 0); err != nil {
		t.Fatal(err)
	}
	_ = d.agent.Once(ctx, hubapi.DefaultInterval)
	if _, err := os.Stat(name); err != nil {
		t.Fatal("deleted without being sent: ", d.log)
	}
}
