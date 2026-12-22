package alert

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/daylog"
	"nuntius/internal/storage/filelock"
)

const (
	stateVersion = 1
	// quietSave bounds how much is judged again after a restart. Decisions
	// themselves are always saved at once.
	quietSave = 10 * time.Minute
	// overlap reads measurements again that may have arrived out of order.
	// Trackers skip those they know.
	overlap = time.Hour
	// maxAhead is the largest accepted lead of a measurement over the device
	// clock. Beyond it the clock was set back, and waiting for it to catch up
	// would disable the rules.
	maxAhead   = 5 * time.Minute
	readPage   = 5000
	maxWindows = 100
)

// Manager judges new measurements, keeps the open incidents and delivers
// events. Commands and a running hub can use the same directory.
type Manager struct {
	Dir     string
	History *history.Store
	// Devices lists the enrolled devices.
	Devices func(context.Context) ([]Device, error)
	Sinks   []Sink
	// Units maps each known metric to its unit.
	Units map[string]string
	Now   func() time.Time

	state    *state
	stamp    fileStamp
	savedAt  time.Time
	examined map[string]int64
}

type fileStamp struct {
	modified time.Time
	size     int64
}

type state struct {
	Version  int                    `json:"schema_version"`
	Rules    map[string]appliedRule `json:"rules"`
	Cursors  map[string]time.Time   `json:"cursors"`
	Trackers []*tracker             `json:"trackers"`
	Windows  []Window               `json:"windows"`
	Outbox   []*delivery            `json:"outbox"`
	Failed   []FailedDelivery       `json:"failed_deliveries"`
}

type appliedRule struct {
	Digest string `json:"digest"`
	// Since keeps a new rule from raising alarms about the past.
	Since time.Time `json:"since"`
}

// Window pauses delivery, not judgement.
type Window struct {
	Name    string    `json:"name"`
	Devices []string  `json:"devices"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Note    string    `json:"note,omitempty"`
	// Ended is set once the summary was created.
	Ended bool `json:"ended"`
}

func (w Window) covers(d Device, at time.Time) bool {
	return !at.Before(w.Start) && at.Before(w.End) && Rule{Devices: w.Devices}.covers(d)
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (m *Manager) path(name string) string { return filepath.Join(m.Dir, name) }

// open locks the directory and loads the state if another process changed it.
func (m *Manager) open(ctx context.Context) (release func(), err error) {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	release, err = filelock.Acquire(ctx, m.path("lock"))
	if err != nil {
		return nil, err
	}
	if err := m.load(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (m *Manager) load() error {
	stamp, err := m.stat()
	if err != nil {
		return err
	}
	if m.state != nil && stamp == m.stamp {
		return nil
	}
	loaded := &state{Version: stateVersion}
	if stamp != (fileStamp{}) {
		data, err := os.ReadFile(m.path("state.json"))
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, loaded); err != nil || loaded.Version != stateVersion {
			return fmt.Errorf("%s is damaged or from an unsupported version; restore it from a backup", m.path("state.json"))
		}
	}
	if loaded.Rules == nil {
		loaded.Rules = map[string]appliedRule{}
	}
	if loaded.Cursors == nil {
		loaded.Cursors = map[string]time.Time{}
	}
	m.state, m.stamp, m.savedAt, m.examined = loaded, stamp, m.now(), map[string]int64{}
	return nil
}

func (m *Manager) stat() (fileStamp, error) {
	info, err := os.Stat(m.path("state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return fileStamp{}, nil
	}
	if err != nil {
		return fileStamp{}, err
	}
	return fileStamp{info.ModTime(), info.Size()}, nil
}

// save must succeed before anything it contains becomes visible elsewhere.
// After a failure the state in memory is discarded.
func (m *Manager) save() error {
	data, err := json.Marshal(m.state)
	if err == nil {
		err = atomicfile.Write(m.path("state.json"), data, 0o600)
	}
	if err == nil {
		m.stamp, err = m.stat()
	}
	if err != nil {
		m.state = nil
		return err
	}
	m.savedAt = m.now()
	return nil
}

// Rules returns the applied rules.
func (m *Manager) Rules() ([]Rule, error) {
	data, err := os.ReadFile(m.path("rules.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseRules(data, m.Units)
}

// Apply replaces all rules. The next evaluation closes incidents of rules that
// changed or are gone.
func (m *Manager) Apply(ctx context.Context, data []byte) ([]Rule, error) {
	rules, err := ParseRules(data, m.Units)
	if err != nil {
		return nil, err
	}
	release, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return rules, atomicfile.Write(m.path("rules.json"), data, 0o600)
}

func digest(r Rule) string {
	data, _ := json.Marshal(r) // a parsed rule can always be encoded
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// Evaluate judges all new measurements and delivers what follows from them.
func (m *Manager) Evaluate(ctx context.Context) error {
	release, err := m.open(ctx)
	if err != nil {
		return err
	}
	defer release()
	rules, err := m.Rules()
	if err != nil {
		return err
	}
	devices, err := m.Devices(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	applied := maps.Clone(m.state.Rules)
	events, err := m.judge(ctx, rules, devices, now)
	if err != nil {
		m.state = nil // part of it was already changed
		return err
	}
	events = append(events, m.endWindows(devices, now)...)
	m.enqueue(events, devices, now)
	// Losing the time a rule took effect would exempt later measurements too.
	if len(events) > 0 || !maps.Equal(applied, m.state.Rules) || now.Sub(m.savedAt) >= quietSave {
		if err := m.save(); err != nil {
			return err
		}
	}
	return m.deliver(ctx, now)
}

func (m *Manager) judge(ctx context.Context, rules []Rule, devices []Device, now time.Time) ([]model.AlertEvent, error) {
	s := m.state
	byID := map[string]Device{}
	for _, d := range devices {
		byID[d.ID] = d
	}
	current := map[string]Rule{}
	for _, r := range rules {
		current[r.Name] = r
	}

	var events []model.AlertEvent
	trackers := map[key]*tracker{}
	kept := s.Trackers[:0]
	for _, t := range s.Trackers {
		r, found := current[t.Rule]
		device, enrolled := byID[t.NodeID]
		var reason model.CloseReason
		switch {
		case !found:
			reason = model.CloseRuleRemoved
		case s.Rules[t.Rule].Digest != digest(r):
			reason = model.CloseRuleChanged
		case !enrolled || !r.covers(device):
			reason = model.CloseDeviceRemoved
		default:
			trackers[t.key()] = t
			kept = append(kept, t)
			continue
		}
		if t.Incident != nil {
			events = append(events, t.close(reason, now))
		}
	}
	s.Trackers = kept
	maps.DeleteFunc(s.Rules, func(name string, a appliedRule) bool { return a.Digest != digest(current[name]) })
	for _, r := range rules {
		if _, known := s.Rules[r.Name]; !known {
			s.Rules[r.Name] = appliedRule{Digest: digest(r), Since: now}
		}
	}
	maps.DeleteFunc(s.Cursors, func(id string, _ time.Time) bool { _, enrolled := byID[id]; return !enrolled })
	if len(rules) == 0 {
		return events, nil
	}

	for _, d := range devices {
		found, err := m.judgeDevice(ctx, rules, d, trackers, now)
		if err != nil {
			return nil, err
		}
		events = append(events, found...)
	}
	s.Trackers = slices.SortedFunc(maps.Values(trackers), func(a, b *tracker) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Family, b.Family))
	})
	return events, nil
}

func (m *Manager) judgeDevice(ctx context.Context, rules []Rule, d Device, trackers map[key]*tracker, now time.Time) ([]model.AlertEvent, error) {
	s := m.state
	deviceNow := now.Add(d.ClockOffset)
	cursor, seen := s.Cursors[d.ID]
	if !seen || cursor.After(deviceNow.Add(maxAhead)) {
		cursor = deviceNow
	}
	var own []*tracker
	for _, t := range trackers {
		if t.NodeID == d.ID {
			own = append(own, t)
			if t.LastAt.After(deviceNow.Add(maxAhead)) {
				t.LastAt, t.LastID = deviceNow, ""
			}
		}
	}

	var events []model.AlertEvent
	size, err := m.History.Size(d.ID, history.Measurements)
	if err != nil {
		return nil, err
	}
	if m.examined[d.ID] != size {
		r := daylog.Range{From: cursor.Add(-overlap), To: deviceNow.Add(maxAhead)}
		for next := ""; ; {
			page, err := m.History.Measurements(ctx, history.Filter{Nodes: []string{d.ID}}, r, next, readPage)
			if err != nil {
				return nil, err
			}
			for _, measured := range page.Measurements {
				for _, rule := range rules {
					if !rule.matches(d, measured.Series) || measured.At.Before(s.Rules[rule.Name].Since.Add(d.ClockOffset)) {
						continue
					}
					known := len(trackers)
					t := trackerFor(trackers, rule, measured.Series)
					if len(trackers) > known {
						own = append(own, t)
					}
					if measured.At.After(t.LastAt) {
						events = append(events, t.tick(measured.At)...)
					}
					events = append(events, t.step(rule, measured)...)
				}
				if measured.At.After(cursor) {
					cursor = measured.At
				}
			}
			if next = page.Next; next == "" {
				break
			}
		}
		m.examined[d.ID] = size
	}
	s.Cursors[d.ID] = cursor
	slices.SortFunc(own, func(a, b *tracker) int {
		return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Family, b.Family))
	})
	for _, t := range own {
		events = append(events, t.tick(deviceNow)...)
	}
	return events, nil
}

// Incidents returns the open incidents, the oldest first.
func (m *Manager) Incidents(ctx context.Context) ([]model.Incident, error) {
	release, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return m.openIncidents(func(string) bool { return true }), nil
}

func (m *Manager) openIncidents(of func(nodeID string) bool) []model.Incident {
	out := []model.Incident{}
	for _, t := range m.state.Trackers {
		if t.Incident != nil && of(t.NodeID) {
			out = append(out, *t.Incident)
		}
	}
	slices.SortFunc(out, func(a, b model.Incident) int { return cmp.Or(a.OpenedAt.Compare(b.OpenedAt), cmp.Compare(a.ID, b.ID)) })
	return out
}

// Acknowledge records that someone knows about an open incident. Only good
// measurements close it.
func (m *Manager) Acknowledge(ctx context.Context, id, by, note string) (model.Incident, error) {
	if err := validNote(note); err != nil {
		return model.Incident{}, err
	}
	release, err := m.open(ctx)
	if err != nil {
		return model.Incident{}, err
	}
	defer release()
	for _, t := range m.state.Trackers {
		i := t.Incident
		if i == nil || i.ID != id {
			continue
		}
		if i.AcknowledgedAt != nil {
			return *i, fmt.Errorf("already acknowledged at %s", i.AcknowledgedAt.Format(time.RFC3339))
		}
		now := m.now()
		i.AcknowledgedAt, i.AcknowledgedBy, i.Note = &now, by, note
		devices, err := m.Devices(ctx)
		if err != nil {
			m.state = nil
			return model.Incident{}, err
		}
		m.enqueue([]model.AlertEvent{t.event(model.EventAcknowledged, now)}, devices, now)
		return *i, m.save()
	}
	return model.Incident{}, errors.New("no open incident has this ID")
}
