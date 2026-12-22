package alert

import (
	"cmp"
	"slices"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
)

// Device is a possible subject of rules.
type Device struct {
	ID    string
	Alias string
	// ClockOffset is how far the device clock is ahead of the hub.
	ClockOffset time.Duration
}

// key identifies one problem: the same rule, device and target can have only
// one open incident.
type key struct{ rule, node, target, family string }

// tracker is what the engine remembers between measurements.
type tracker struct {
	Rule   string `json:"rule"`
	NodeID string `json:"node_id"`
	Target string `json:"target"`
	Family string `json:"family,omitempty"`

	LastAt          time.Time `json:"last_at"`
	LastID          string    `json:"last_id"`
	IntervalSeconds int       `json:"interval_seconds"`

	// Bad and Good count measurements in a row.
	Bad      int       `json:"bad,omitempty"`
	BadSince time.Time `json:"bad_since"`
	Worst    float64   `json:"worst,omitempty"`
	Good     int       `json:"good,omitempty"`
	// Recent holds bad measurements for count and within.
	Recent      []reading       `json:"recent,omitempty"`
	NoDataSince *time.Time      `json:"no_data_since,omitempty"`
	Incident    *model.Incident `json:"incident,omitempty"`
}

type reading struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

func (t *tracker) key() key { return key{t.Rule, t.NodeID, t.Target, t.Family} }

// overdue is the silence after which data counts as missing. Two measurements
// may be lost or late without an event.
func (t *tracker) overdue() time.Duration {
	return 3*time.Duration(t.IntervalSeconds)*time.Second + 30*time.Second
}

func (t *tracker) event(kind model.AlertEventType, at time.Time) model.AlertEvent {
	e := model.AlertEvent{ID: service.NewID("evt"), Type: kind, At: at, Rule: t.Rule, NodeID: t.NodeID, Target: t.Target, Family: t.Family}
	if t.Incident != nil {
		copied := *t.Incident
		e.Incident = &copied
	}
	return e
}

// tick notices missing data at the given device time.
func (t *tracker) tick(now time.Time) []model.AlertEvent {
	if t.NoDataSince != nil || t.LastAt.IsZero() || now.Sub(t.LastAt) <= t.overdue() {
		return nil
	}
	since := t.LastAt.Add(time.Duration(t.IntervalSeconds) * time.Second)
	t.setNoData(&since)
	return []model.AlertEvent{t.event(model.EventNoData, since)}
}

func (t *tracker) setNoData(since *time.Time) {
	t.NoDataSince = since
	if t.Incident != nil {
		t.Incident.NoDataSince = since
	}
}

// step judges the next measurement. It ignores measurements that are not newer
// than the last one, so repeating a range has no effect.
func (t *tracker) step(r Rule, m model.Measurement) (events []model.AlertEvent) {
	if c := m.At.Compare(t.LastAt); c < 0 || c == 0 && m.ID <= t.LastID {
		return nil
	}
	if !t.LastAt.IsZero() && m.At.Sub(t.LastAt) > t.overdue() {
		// Measurements on both sides of a gap are not in a row.
		t.Bad, t.Good = 0, 0
	}
	t.LastAt, t.LastID, t.IntervalSeconds = m.At, m.ID, m.IntervalSeconds
	if t.NoDataSince != nil {
		t.setNoData(nil)
		events = append(events, t.event(model.EventDataResumed, m.At))
	}

	value, result := r.judge(m)
	if result != bad {
		t.Bad = 0
		if result == neither {
			t.Good = 0
			return events
		}
		t.Good++
		if t.Incident != nil && t.Good >= r.RecoverAfter && m.At.Sub(t.Incident.LastBadAt) >= time.Duration(r.Within) {
			events = append(events, t.close(model.CloseRecovered, m.At))
		}
		return events
	}

	if t.Good, t.Bad = 0, t.Bad+1; t.Bad == 1 {
		t.BadSince, t.Worst = m.At, value
	}
	t.Worst = r.worse(t.Worst, value)
	if i := t.Incident; i != nil {
		i.LastBadAt, i.Last, i.Bad = m.At, value, i.Bad+1
		i.Worst = r.worse(i.Worst, value)
		return events
	}
	incident, met := t.condition(r, reading{m.At, value})
	if !met {
		return events
	}
	incident.DetectedAt, incident.LastBadAt, incident.Last = m.At, m.At, value
	t.Incident = &incident
	return append(events, t.event(model.EventOpened, m.At))
}

// condition returns the new incident when the rule is met.
func (t *tracker) condition(r Rule, now reading) (model.Incident, bool) {
	i := model.Incident{ID: service.NewID("inc"), Rule: r.Name, Severity: r.Severity, NodeID: t.NodeID, Target: t.Target, Family: t.Family,
		Unit: r.Unit, OpenedAt: t.BadSince, Bad: t.Bad, Worst: t.Worst}
	switch {
	case r.Consecutive > 0:
		return i, t.Bad >= r.Consecutive
	case r.For > 0:
		return i, now.At.Sub(t.BadSince) >= time.Duration(r.For)
	}
	t.Recent = append(slices.DeleteFunc(t.Recent, func(old reading) bool { return now.At.Sub(old.At) > time.Duration(r.Within) }), now)
	i.OpenedAt, i.Bad = t.Recent[0].At, len(t.Recent)
	for _, old := range t.Recent {
		i.Worst = r.worse(i.Worst, old.Value)
	}
	return i, len(t.Recent) >= r.Count
}

func (r Rule) worse(a, b float64) float64 {
	if r.Above != nil {
		return max(a, b)
	}
	return min(a, b)
}

func (t *tracker) close(reason model.CloseReason, at time.Time) model.AlertEvent {
	t.Incident.ClosedAt, t.Incident.CloseReason, t.Incident.NoDataSince = &at, reason, nil
	e := t.event(model.EventClosed, at)
	t.Incident, t.Recent, t.Bad, t.Good = nil, nil, 0, 0
	return e
}

// Simulate applies rules to past measurements in time order. It returns what
// would have happened until the given time and changes nothing.
func Simulate(rules []Rule, devices []Device, measurements []model.Measurement, until time.Time) []model.AlertEvent {
	trackers := map[key]*tracker{}
	var events []model.AlertEvent
	for _, m := range measurements {
		for _, r := range rules {
			i := slices.IndexFunc(devices, func(d Device) bool { return d.ID == m.NodeID })
			if i < 0 || !r.matches(devices[i], m.Series) {
				continue
			}
			t := trackerFor(trackers, r, m.Series)
			events = append(events, t.tick(m.At)...)
			events = append(events, t.step(r, m)...)
		}
	}
	for _, t := range trackers {
		events = append(events, t.tick(until)...)
	}
	slices.SortStableFunc(events, func(a, b model.AlertEvent) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Family, b.Family))
	})
	return events
}

func trackerFor(all map[key]*tracker, r Rule, s model.Series) *tracker {
	k := key{r.Name, s.NodeID, s.Target, s.Family}
	if all[k] == nil {
		all[k] = &tracker{Rule: r.Name, NodeID: s.NodeID, Target: s.Target, Family: s.Family}
	}
	return all[k]
}
