package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
	"nuntius/internal/storage/daylog"
)

var ctx = context.Background()

// world is a hub whose clock and measurements the test controls. History
// refuses old data, so this clock starts near the real time.
type world struct {
	t       *testing.T
	dir     string
	start   time.Time
	now     time.Time
	minute  int
	devices []Device
	sink    *memorySink
	manager *Manager
	history *history.Store
}

type memorySink struct {
	events []model.AlertEvent
	broken bool
}

func (*memorySink) Name() string { return "memory" }

func (s *memorySink) Deliver(_ context.Context, e model.AlertEvent) error {
	if s.broken {
		return errors.New("disk full")
	}
	s.events = append(s.events, e)
	return nil
}

func newWorld(t *testing.T, rules ...Rule) *world {
	t.Helper()
	w := &world{t: t, dir: t.TempDir(), start: time.Now().UTC().Truncate(time.Minute).Add(-24 * time.Hour), devices: []Device{device}, sink: &memorySink{}}
	w.now = w.start
	w.history = history.New(filepath.Join(w.dir, "history"))
	w.restart()
	w.apply(rules...)
	w.evaluate()
	return w
}

// restart forgets everything that is not on disk.
func (w *world) restart() {
	w.manager = &Manager{Dir: filepath.Join(w.dir, "alerts"), History: w.history, Units: units, Sinks: []Sink{w.sink},
		Devices: func(context.Context) ([]Device, error) { return w.devices, nil }, Now: func() time.Time { return w.now }}
}

func (w *world) apply(rules ...Rule) {
	w.t.Helper()
	data, err := json.Marshal(ruleFile{Version: 1, Rules: rules})
	if err == nil {
		_, err = w.manager.Apply(ctx, data)
	}
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) evaluate() {
	w.t.Helper()
	if err := w.manager.Evaluate(ctx); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) report(at time.Time, c rune) {
	w.t.Helper()
	lost := 10
	if c != 'x' {
		lost = int(c - '0')
	}
	w.minute++
	m := model.Measurement{ID: fmt.Sprintf("msr-%032x", w.minute), Series: model.Series{NodeID: node, Target: "gateway", Family: "ipv4", Metric: "echo_rtt", Unit: "ms"},
		At: at, IntervalSeconds: 60, Attempts: 10, Values: slices.Repeat([]float64{5}, 10-lost)}
	if lost > 0 {
		m.Failures = map[string]int{"timeout": lost}
	}
	if _, err := w.history.AppendMeasurements(ctx, node, []model.Measurement{m}); err != nil {
		w.t.Fatal(err)
	}
}

// play reports and evaluates once per minute.
func (w *world) play(pattern string, each func()) {
	w.t.Helper()
	for _, c := range pattern {
		w.now = w.now.Add(time.Minute)
		if c != '.' {
			w.report(w.now, c)
		}
		if each != nil {
			each()
		}
		w.evaluate()
	}
}

func (w *world) delivered() string { return w.text(w.sink.events) }

func (w *world) text(events []model.AlertEvent) string {
	var out []string
	for _, e := range events {
		out = append(out, fmt.Sprintf("%s@%d", e.Type, int(e.At.Sub(w.start).Minutes())))
	}
	return strings.Join(out, " ")
}

func (w *world) recorded() []model.AlertEvent {
	w.t.Helper()
	page, err := w.manager.Events(ctx, daylog.Range{From: w.start.Add(-time.Hour), To: w.now.Add(48 * time.Hour)}, "", 1000)
	if err != nil || page.Damaged != 0 || page.Next != "" {
		w.t.Fatal(page, err)
	}
	return page.Events
}

func (w *world) expect(want string) {
	w.t.Helper()
	if got := w.delivered(); got != want {
		w.t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

const (
	scenario     = "000x000xxxxxxx.......xx00000"
	scenarioWant = "opened@10 no_data@15 data_resumed@22 closed@25"
)

func TestScenarioIsTheSameWithRestartsAndInSimulation(t *testing.T) {
	t.Parallel()
	steady := newWorld(t, lossRule())
	steady.play(scenario, nil)
	steady.expect(scenarioWant)
	if got := steady.text(steady.recorded()); got != scenarioWant {
		t.Fatal(got)
	}

	restarted := newWorld(t, lossRule())
	restarted.play(scenario, restarted.restart)
	restarted.expect(scenarioWant)

	page, err := steady.history.Measurements(ctx, history.Filter{}, daylog.Range{From: steady.start, To: steady.now.Add(time.Hour)}, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got := steady.text(Simulate([]Rule{lossRule()}, steady.devices, page.Measurements, steady.now)); got != scenarioWant {
		t.Fatal(got)
	}
	if got := steady.text(steady.recorded()); got != scenarioWant {
		t.Fatal("simulation changed the record", got)
	}
}

func TestCrashDuringDeliveryRepeatsNothingRecorded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lossRule())
	w.sink.broken = true
	w.play("xxx", nil)
	// The state on disk still has the event in its outbox, as after a crash.
	outbox, err := os.ReadFile(filepath.Join(w.dir, "alerts", "state.json"))
	if err != nil || !bytes.Contains(outbox, []byte(`"opened"`)) {
		t.Fatal(string(outbox), err)
	}
	if got := w.text(w.recorded()); got != "opened@3" {
		t.Fatal("a failed delivery must not hide the decision", got)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "alerts", "state.json"), bytes.ReplaceAll(outbox, []byte(`"recorded":true`), []byte(`"recorded":false`)), 0o600); err != nil {
		t.Fatal(err)
	}
	w.restart()
	w.sink.broken = false
	w.play("xxx", nil)
	w.expect("opened@3")
	if got := w.text(w.recorded()); got != "opened@3" {
		t.Fatal("recorded twice", got)
	}
	w.play("xxx", w.restart)
	w.expect("opened@3")
}

func TestDeliveryIsGivenUpButStaysOnRecord(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lossRule())
	w.sink.broken = true
	w.play("xxx", nil)
	w.now = w.now.Add(25 * time.Hour)
	w.evaluate()
	waiting, failed, err := w.manager.Deliveries(ctx)
	if err != nil || waiting != 1 || len(failed) != 1 || !strings.Contains(failed[0].Error, "disk full") {
		t.Fatal(waiting, failed, err)
	}
	if got := w.text(w.recorded()); got != "opened@3 no_data@4" {
		t.Fatal(got)
	}
}

func TestMaintenanceWindowPausesDeliveryOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lossRule())
	if err := w.manager.AddWindow(ctx, Window{Name: "router", Devices: []string{"pi"}, Start: w.start.Add(2 * time.Minute), End: w.start.Add(11 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	w.play("0xxxx00xxxxx", w.restart)
	if len(w.sink.events) != 1 || w.sink.events[0].Type != model.EventWindowEnded || len(w.sink.events[0].Open) != 1 {
		t.Fatal(w.delivered())
	}
	if got := w.text(w.recorded()); got != "opened@4 closed@7 opened@10 maintenance_ended@11" {
		t.Fatal(got)
	}
	for _, e := range w.recorded()[:2] {
		if e.Window != "router" {
			t.Fatal(e)
		}
	}
	w.play("00", nil)
	w.expect("maintenance_ended@11 closed@14")

	if err := w.manager.AddWindow(ctx, Window{Name: "router", Devices: []string{Any}, Start: w.now, End: w.now.Add(time.Hour)}); err != nil {
		t.Fatal("name of an ended window cannot be used again", err)
	}
	if err := w.manager.EndWindow(ctx, "router"); err != nil {
		t.Fatal(err)
	}
	w.play("0", nil)
	w.expect("maintenance_ended@11 closed@14") // nothing was open, so nothing to say
}

func TestAcknowledgedIncidentStaysOpenUntilItRecovers(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lossRule())
	w.play("xxx", nil)
	open, err := w.manager.Incidents(ctx)
	if err != nil || len(open) != 1 {
		t.Fatal(open, err)
	}
	if _, err := w.manager.Acknowledge(ctx, open[0].ID, "local:tester", "two\nlines"); err == nil {
		t.Fatal("note with a line break accepted")
	}
	if _, err := w.manager.Acknowledge(ctx, open[0].ID, "local:tester", "replacing the cable"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.manager.Acknowledge(ctx, open[0].ID, "local:other", ""); err == nil {
		t.Fatal("second acknowledgement accepted")
	}
	w.restart()
	w.play("xxx", nil)
	if open, err = w.manager.Incidents(ctx); err != nil || len(open) != 1 || open[0].Note != "replacing the cable" || open[0].Bad != 6 {
		t.Fatal(open, err)
	}
	w.play("00", nil)
	w.expect("opened@3 acknowledged@3 closed@8")
	if last := w.sink.events[2].Incident; last.AcknowledgedBy != "local:tester" {
		t.Fatal(last)
	}
}

func TestLateReportsAreJudgedInOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lossRule())
	w.play("00......", nil) // offline, measurements are queued on the device
	w.expect("no_data@3")
	for i, c := range "xxxx00" {
		w.report(w.start.Add(time.Duration(i+3)*time.Minute), c)
	}
	w.evaluate()
	w.expect("no_data@3 data_resumed@3 opened@5 closed@8")
}

func TestClockThatWasSetBackDoesNotDisableRules(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lossRule())
	w.devices[0].ClockOffset = 3 * time.Hour
	w.apply(lossRule())
	for range 3 {
		w.now = w.now.Add(time.Minute)
		w.report(w.now.Add(3*time.Hour), '0')
		w.evaluate()
	}
	w.devices[0].ClockOffset = 0
	w.play("0xxx", nil)
	if !strings.Contains(w.delivered(), "opened@7") {
		t.Fatal(w.delivered())
	}
}

func TestChangedRulesAndDevicesCloseIncidents(t *testing.T) {
	t.Parallel()
	reasons := func(w *world) (out []model.CloseReason) {
		for _, e := range w.sink.events {
			if e.Type == model.EventClosed {
				out = append(out, e.Incident.CloseReason)
			}
		}
		return out
	}
	w := newWorld(t, lossRule())
	w.play("xxx", nil)
	w.apply(lossRule()) // unchanged
	w.play("x", nil)
	if got := reasons(w); len(got) != 0 {
		t.Fatal(got)
	}
	changed := lossRule()
	changed.Severity = "warning"
	w.apply(changed)
	w.play("xxx", nil)
	w.apply()
	w.play("x", nil)
	w.apply(changed)
	w.play("xxx", nil)
	w.devices = nil
	w.play("x", nil)
	if got := reasons(w); !slices.Equal(got, []model.CloseReason{model.CloseRuleChanged, model.CloseRuleRemoved, model.CloseDeviceRemoved}) {
		t.Fatal(got, w.delivered())
	}
	if err := func() error { _, err := w.manager.Apply(ctx, []byte("{}")); return err }(); err == nil {
		t.Fatal("invalid rules applied")
	}
	if rules, err := w.manager.Rules(); err != nil || len(rules) != 1 {
		t.Fatal("a rejected file replaced the rules", rules, err)
	}
}

func TestNewRuleDoesNotJudgeThePast(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.play("xxxxx", nil)
	w.apply(lossRule())
	w.evaluate()
	w.play("00", nil)
	w.expect("")
}

func TestLocalOutputs(t *testing.T) {
	t.Parallel()
	w := newWorld(t, lossRule())
	path := filepath.Join(w.dir, "events.ndjson")
	var text bytes.Buffer
	w.manager.Sinks = []Sink{File{Path: path}, Output{Writer: &text, DeviceName: func(string) string { return "pi" }}}
	w.play(scenario, nil)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var events []model.AlertEvent
	for decoder := json.NewDecoder(bytes.NewReader(data)); decoder.More(); {
		var e model.AlertEvent
		if err := decoder.Decode(&e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	if got := w.text(events); got != scenarioWant {
		t.Fatal(got)
	}
	lines := strings.Split(strings.TrimSpace(text.String()), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], "CRITICAL pi / gateway (ipv4): gateway-loss since") || !strings.Contains(lines[3], "RECOVERED pi / gateway (ipv4): gateway-loss after 17m0s") {
		t.Fatal(text.String())
	}
}
