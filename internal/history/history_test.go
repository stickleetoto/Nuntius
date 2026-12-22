package history

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/daylog"
)

var (
	ctx   = context.Background()
	today = daylog.Day(time.Now())
)

func nodeID(n int) string { return fmt.Sprintf("node-%032x", n) }

func measurement(n int, node, target string, at time.Time, values ...float64) model.Measurement {
	return model.Measurement{
		ID:     fmt.Sprintf("msr-%032x", n),
		Series: model.Series{NodeID: node, Target: target, Family: "ipv4", Metric: "echo_rtt", Unit: "ms"},
		At:     at, IntervalSeconds: 300, Attempts: len(values), Values: values,
	}
}

func save(t *testing.T, s *Store, node string, batch ...model.Measurement) {
	t.Helper()
	if _, err := s.AppendMeasurements(ctx, node, batch); err != nil {
		t.Fatal(err)
	}
}

func TestDevicesAreIndependent(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir())
	at := today.Add(time.Hour)
	// The same ID and time from two devices must not collide.
	save(t, s, nodeID(1), measurement(1, nodeID(1), "web", at, 10))
	save(t, s, nodeID(2), measurement(1, nodeID(2), "web", at, 20))
	r := daylog.Range{From: today, To: today.Add(24 * time.Hour)}
	page, err := s.Measurements(ctx, Filter{}, r, "", 10)
	if err != nil || len(page.Measurements) != 2 {
		t.Fatal(page, err)
	}
	page, err = s.Measurements(ctx, Filter{Nodes: []string{nodeID(2)}, Target: "web"}, r, "", 10)
	if err != nil || len(page.Measurements) != 1 || page.Measurements[0].Values[0] != 20 {
		t.Fatal(page, err)
	}
	if page, err = s.Measurements(ctx, Filter{Family: "ipv6"}, r, "", 10); err != nil || len(page.Measurements) != 0 {
		t.Fatal(page, err)
	}
	if _, err := s.AppendMeasurements(ctx, nodeID(1), []model.Measurement{measurement(9, nodeID(2), "web", at, 1)}); err == nil {
		t.Fatal("measurement of another device accepted")
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()
	valid := measurement(1, nodeID(1), "web", today, 1, 2)
	valid.Attempts, valid.Failures = 3, map[string]int{"timeout": 1}
	if err := Validate(valid); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*model.Measurement){
		"count":   func(m *model.Measurement) { m.Attempts = 4 },
		"nan":     func(m *model.Measurement) { m.Values = []float64{1, math.NaN()} },
		"minus":   func(m *model.Measurement) { m.Values = []float64{1, -1} },
		"unit":    func(m *model.Measurement) { m.Unit = "furlong" },
		"family":  func(m *model.Measurement) { m.Family = "ipx" },
		"target":  func(m *model.Measurement) { m.Target = " " },
		"formula": func(m *model.Measurement) { m.Target = "=1+1" },
		"escape":  func(m *model.Measurement) { m.Target = "web\x1b[31m" },
		"code":    func(m *model.Measurement) { m.Failures = map[string]int{"Time out!": 1} },
		"node":    func(m *model.Measurement) { m.NodeID = "../x" },
		"time":    func(m *model.Measurement) { m.At = time.Time{} },
	} {
		m := valid
		change(&m)
		if Validate(m) == nil {
			t.Error(name)
		}
	}
}

func TestSummaryCountsFailuresAndGaps(t *testing.T) {
	t.Parallel()
	var all []model.Measurement
	n := 0
	for minute := 0; minute < 120; minute += 5 {
		if minute >= 60 && minute < 90 {
			continue // the device was offline for half of the second hour
		}
		n++
		m := measurement(n, nodeID(1), "web", today.Add(time.Duration(minute)*time.Minute), 10, 20)
		if minute == 0 {
			m.Attempts, m.Values, m.Failures = 2, nil, map[string]int{"timeout": 2}
		}
		all = append(all, m)
	}
	hours := Summarize(today, all)
	if len(hours) != 2 {
		t.Fatal(len(hours))
	}
	first, second := hours[0], hours[1]
	if first.Attempts != 24 || first.Successes != 22 || first.Failures["timeout"] != 2 || *first.Min != 10 || first.Sum != 330 || first.MissingSeconds != 0 {
		t.Fatalf("%+v", first)
	}
	if second.Attempts != 12 || second.Successes != 12 || second.MissingSeconds != 1800 {
		t.Fatalf("%+v", second)
	}
}

func TestCoverageCrossesMidnight(t *testing.T) {
	t.Parallel()
	m := measurement(1, nodeID(1), "web", today.Add(-10*time.Minute), 1)
	m.IntervalSeconds = 3600
	next := measurement(2, nodeID(1), "web", today.Add(50*time.Minute), 1)
	next.IntervalSeconds = 3600
	hours := Summarize(today, []model.Measurement{m, next})
	if len(hours) != 1 || hours[0].MissingSeconds != 0 || hours[0].Measurements != 1 {
		t.Fatalf("%+v", hours)
	}
}

func TestPercentileFromBuckets(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2))
	var hours []model.Hourly
	var values []float64
	for hour := range 24 {
		var batch []model.Measurement
		for i := range 60 {
			v := math.Exp(random.NormFloat64() + 3)
			values = append(values, v)
			batch = append(batch, measurement(i, nodeID(1), "web", today.Add(time.Duration(hour)*time.Hour+time.Duration(i)*time.Minute), v))
		}
		hours = append(hours, Summarize(today, batch)...)
	}
	slices.Sort(values)
	for _, p := range []float64{1, 50, 95, 99, 100} {
		exact := values[int(math.Ceil(p/100*float64(len(values))))-1]
		got, samples, ok := Percentile(hours, p, 20)
		if !ok || samples != len(values) || math.Abs(got-exact)/exact > 0.05 {
			t.Errorf("p%v: %v, exact %v", p, got, exact)
		}
	}
	if _, samples, ok := Percentile(hours[:1], 95, 100); ok || samples != 60 {
		t.Error("percentile from too few samples")
	}
}

func TestLateReportsUpdateTheSummary(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir())
	at := today.Add(-48 * time.Hour)
	save(t, s, nodeID(1), measurement(1, nodeID(1), "web", at, 10))
	if n, err := s.Rollup(ctx, nodeID(1)); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := s.Rollup(ctx, nodeID(1)); err != nil || n != 0 {
		t.Fatal("unchanged day was rewritten", n, err)
	}
	save(t, s, nodeID(1), measurement(2, nodeID(1), "web", at.Add(time.Minute), 30))
	if n, err := s.Rollup(ctx, nodeID(1)); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	hours, err := s.Hourly(ctx, Filter{}, daylog.Range{From: at, To: at.Add(time.Hour)})
	if err != nil || len(hours) != 1 || hours[0].Sum != 40 {
		t.Fatal(hours, err)
	}
}

// The integration scenario of the v1.1 specification.
func TestThirtyDaysWithRetention(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir())
	if err := s.SetPolicy(Policy{RawDays: 30, SummaryDays: 60, ChangeDays: 60, MaxBytes: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewPCG(3, 4))
	from := today.Add(-30 * 24 * time.Hour)
	type total struct {
		attempts, successes int
		sum                 float64
	}
	want := map[time.Time]total{}
	n := 0
	for device := range 3 {
		var batch []model.Measurement
		for at := from; at.Before(today); at = at.Add(15 * time.Minute) {
			n++
			m := measurement(n, nodeID(device), "web", at)
			day := want[daylog.Day(at)]
			for range 4 {
				m.Attempts++
				day.attempts++
				if random.IntN(20) == 0 {
					if m.Failures == nil {
						m.Failures = map[string]int{}
					}
					m.Failures["timeout"]++
					continue
				}
				v := float64(random.IntN(100000)) / 1000
				m.Values = append(m.Values, v)
				day.successes++
				day.sum += v
			}
			want[daylog.Day(at)] = day
			batch = append(batch, m)
		}
		random.Shuffle(len(batch), func(a, b int) { batch[a], batch[b] = batch[b], batch[a] })
		for part := range slices.Chunk(batch, 500) {
			save(t, s, nodeID(device), part...)
		}
		if _, err := s.Rollup(ctx, nodeID(device)); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		got := map[time.Time]total{}
		hours, err := s.Hourly(ctx, Filter{}, daylog.Range{From: from, To: today})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hours {
			day := got[daylog.Day(h.Hour)]
			got[daylog.Day(h.Hour)] = total{day.attempts + h.Attempts, day.successes + h.Successes, day.sum + h.Sum}
		}
		for day, w := range want {
			g := got[day]
			if g.attempts != w.attempts || g.successes != w.successes || math.Abs(g.sum-w.sum) > 1e-6*w.sum {
				t.Fatalf("%s: %+v, want %+v", day, g, w)
			}
		}
	}
	check()

	// Ten days later the first ten days of raw data are too old.
	later := today.Add(10 * 24 * time.Hour)
	preview, err := s.Expired(ctx, later)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := s.Clean(ctx, later)
	if err != nil || !slices.Equal(preview, removed) {
		t.Fatal("preview and removal differ", len(preview), len(removed), err)
	}
	entries := 0
	for _, r := range removed {
		if r.Kind != Measurements || !r.Day.Before(later.Add(-30*24*time.Hour)) {
			t.Fatalf("%+v", r)
		}
		entries += r.Entries
	}
	if entries != 3*10*96 {
		t.Fatal(entries)
	}
	left := 0
	for cursor := ""; ; {
		page, err := s.Measurements(ctx, Filter{}, daylog.Range{From: from, To: today}, cursor, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.IsSortedFunc(page.Measurements, func(a, b model.Measurement) int { return cmp.Compare(a.At.Unix(), b.At.Unix()) }) {
			t.Fatal("page is not in time order")
		}
		left += len(page.Measurements)
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	if left != 3*20*96 {
		t.Fatal(left)
	}
	check() // summaries outlive the raw data
	if again, err := s.Clean(ctx, later); err != nil || len(again) != 0 {
		t.Fatal(again, err)
	}
	check()
}

func TestExpiredEntriesAreRefused(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir())
	old := measurement(1, nodeID(1), "web", today.Add(-31*24*time.Hour), 1)
	if _, err := s.AppendMeasurements(ctx, nodeID(1), []model.Measurement{old}); !errors.Is(err, ErrExpired) {
		t.Fatal(err)
	}
}

func TestUsageAndPolicy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := New(dir)
	if u, err := s.Usage(ctx); err != nil || u.Bytes != 0 || u.Full || u.Warning {
		t.Fatal(u, err)
	}
	for _, p := range []Policy{{}, {RawDays: 7, SummaryDays: 30, ChangeDays: 30, MaxBytes: 1 << 30}, {RawDays: 30, SummaryDays: 10, ChangeDays: 30, MaxBytes: 1 << 30}, {RawDays: 30, SummaryDays: 30, ChangeDays: 30, MaxBytes: 1}} {
		if s.SetPolicy(p) == nil {
			t.Errorf("%+v", p)
		}
	}
	small := DefaultPolicy
	small.MaxBytes = 16 << 20
	if err := s.SetPolicy(small); err != nil {
		t.Fatal(err)
	}
	save(t, s, nodeID(1), measurement(1, nodeID(1), "web", today, 1))
	if err := os.WriteFile(dir+"/"+nodeID(1)+"/filler", make([]byte, 14<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if u, err := s.Usage(ctx); err != nil || !u.Warning || u.Full {
		t.Fatal(u, err)
	}
	var p Policy
	if stored, err := s.Policy(); err != nil || stored != small {
		t.Fatal(stored, err)
	}
	if err := json.Unmarshal([]byte(`{}`), &p); err != nil {
		t.Fatal(err)
	}
}
