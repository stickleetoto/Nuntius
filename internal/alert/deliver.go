package alert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/daylog"
)

const (
	// giveUp ends attempts to deliver an event. The record keeps it.
	giveUp      = 24 * time.Hour
	maxBackoff  = 30 * time.Minute
	maxFailed   = 50
	sinkTimeout = 10 * time.Second
)

// Sink receives events. An event can arrive twice when the hub stops between
// the delivery and the note about it; the event ID stays the same.
type Sink interface {
	Name() string
	Deliver(context.Context, model.AlertEvent) error
}

// delivery is an event that is not yet recorded or not yet delivered.
type delivery struct {
	Event    model.AlertEvent `json:"event"`
	Recorded bool             `json:"recorded"`
	Sinks    []string         `json:"sinks"`
	Attempts int              `json:"attempts"`
	NextAt   time.Time        `json:"next_at"`
	Error    string           `json:"error,omitempty"`
}

type FailedDelivery struct {
	EventID string    `json:"event_id"`
	Sinks   []string  `json:"sinks"`
	Error   string    `json:"error"`
	At      time.Time `json:"at"`
}

func (m *Manager) enqueue(events []model.AlertEvent, devices []Device, now time.Time) {
	for _, e := range events {
		e.RecordedAt = now
		d := &delivery{Event: e, NextAt: now}
		if i := slices.IndexFunc(devices, func(d Device) bool { return d.ID == e.NodeID }); i >= 0 {
			for _, w := range m.state.Windows {
				if w.covers(devices[i], now) {
					d.Event.Window = w.Name
				}
			}
		}
		silent := e.Type != model.EventWindowEnded && d.Event.Window != "" || e.Type == model.EventWindowEnded && len(e.Open) == 0
		if !silent {
			for _, s := range m.Sinks {
				d.Sinks = append(d.Sinks, s.Name())
			}
		}
		m.state.Outbox = append(m.state.Outbox, d)
	}
}

func (m *Manager) log() daylog.Dir { return daylog.Dir{Path: m.path("events")} }

// deliver records events first, then hands them to the sinks. The outbox was
// saved before, so a crash at any point repeats steps instead of losing them.
func (m *Manager) deliver(ctx context.Context, now time.Time) error {
	if len(m.state.Outbox) == 0 {
		return nil
	}
	var entries []daylog.Entry
	for _, d := range m.state.Outbox {
		if !d.Recorded {
			data, err := json.Marshal(d.Event)
			if err != nil {
				return err
			}
			entries = append(entries, daylog.Entry{At: d.Event.RecordedAt, ID: d.Event.ID, Data: data})
		}
	}
	if len(entries) > 0 {
		if _, err := m.log().Append(ctx, entries); err != nil {
			return err
		}
	}
	changed := len(entries) > 0
	kept := m.state.Outbox[:0]
	for _, d := range m.state.Outbox {
		d.Recorded = true
		if len(d.Sinks) > 0 && !now.Before(d.NextAt) {
			m.attempt(ctx, d, now)
			changed = true
		}
		switch {
		case len(d.Sinks) == 0:
		case now.Sub(d.Event.RecordedAt) >= giveUp:
			m.state.Failed = append(m.state.Failed, FailedDelivery{EventID: d.Event.ID, Sinks: d.Sinks, Error: d.Error, At: now})
		default:
			kept = append(kept, d)
		}
	}
	m.state.Outbox = kept
	if extra := len(m.state.Failed) - maxFailed; extra > 0 {
		m.state.Failed = m.state.Failed[extra:]
	}
	if !changed {
		return nil
	}
	return m.save()
}

func (m *Manager) attempt(ctx context.Context, d *delivery, now time.Time) {
	var errs []error
	d.Sinks = slices.DeleteFunc(d.Sinks, func(name string) bool {
		i := slices.IndexFunc(m.Sinks, func(s Sink) bool { return s.Name() == name })
		if i < 0 {
			return true // no longer configured
		}
		limited, cancel := context.WithTimeout(ctx, sinkTimeout)
		defer cancel()
		if err := m.Sinks[i].Deliver(limited, d.Event); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			return false
		}
		return true
	})
	d.Error = ""
	if err := errors.Join(errs...); err != nil {
		d.Error = err.Error()
	}
	d.Attempts++
	d.NextAt = now.Add(min(time.Minute<<min(d.Attempts-1, 10), maxBackoff))
}

// Deliveries returns the number of events still waiting for a sink and the
// latest ones that were given up.
func (m *Manager) Deliveries(ctx context.Context) (waiting int, failed []FailedDelivery, err error) {
	release, err := m.open(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer release()
	return len(m.state.Outbox), slices.Clone(m.state.Failed), nil
}

// EventPage is a part of the record in the order of decisions.
type EventPage struct {
	Events  []model.AlertEvent `json:"events"`
	Damaged int                `json:"damaged_entries,omitempty"`
	Next    string             `json:"next_cursor,omitempty"`
}

func (m *Manager) Events(ctx context.Context, r daylog.Range, cursor string, limit int) (EventPage, error) {
	q := daylog.Query{Range: r, Limit: limit}
	if cursor != "" {
		after, err := daylog.ParseCursor(cursor)
		if err != nil {
			return EventPage{}, err
		}
		q.After = &after
	}
	page, err := daylog.Read(ctx, []daylog.Dir{m.log()}, q)
	if err != nil {
		return EventPage{}, err
	}
	out := EventPage{Events: make([]model.AlertEvent, 0, len(page.Entries)), Damaged: page.Damaged}
	if page.Next != nil {
		out.Next = page.Next.String()
	}
	for _, entry := range page.Entries {
		var e model.AlertEvent
		if err := json.Unmarshal(entry.Data, &e); err != nil {
			out.Damaged++
			continue
		}
		out.Events = append(out.Events, e)
	}
	return out, nil
}

// Output prints one line per event.
type Output struct {
	Writer io.Writer
	JSON   bool
	// DeviceName returns the alias of a device.
	DeviceName func(nodeID string) string
}

func (Output) Name() string { return "output" }

func (o Output) Deliver(_ context.Context, e model.AlertEvent) error {
	if o.JSON {
		return json.NewEncoder(o.Writer).Encode(e)
	}
	_, err := fmt.Fprintln(o.Writer, Describe(e, o.DeviceName))
	return err
}

// File appends events to a file, one JSON object per line. It opens the file
// for each event, so that other tools can rotate it.
type File struct{ Path string }

func (File) Name() string { return "file" }

func (f File) Deliver(_ context.Context, e model.AlertEvent) (err error) {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(f.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if _, err := out.Write(append(data, '\n')); err != nil {
		return err
	}
	return out.Sync()
}

// Describe returns an event as one line of text.
func Describe(e model.AlertEvent, name func(string) string) string {
	subject := e.NodeID
	if name != nil {
		subject = name(e.NodeID)
	}
	subject += " / " + e.Target
	if e.Family != "" {
		subject += " (" + e.Family + ")"
	}
	at := e.At.UTC().Format(time.RFC3339)
	switch e.Type {
	case model.EventOpened:
		return fmt.Sprintf("%s %s %s: %s since %s, now %.4g %s [%s]", at, strings.ToUpper(e.Incident.Severity), subject, e.Rule, e.Incident.OpenedAt.UTC().Format(time.RFC3339), e.Incident.Last, e.Incident.Unit, e.Incident.ID)
	case model.EventClosed:
		if e.Incident.CloseReason != model.CloseRecovered {
			return fmt.Sprintf("%s CLOSED %s: %s without recovery, %s [%s]", at, subject, e.Rule, e.Incident.CloseReason, e.Incident.ID)
		}
		return fmt.Sprintf("%s RECOVERED %s: %s after %s [%s]", at, subject, e.Rule, e.At.Sub(e.Incident.OpenedAt).Round(time.Second), e.Incident.ID)
	case model.EventNoData:
		return fmt.Sprintf("%s NO DATA %s: %s cannot be judged", at, subject, e.Rule)
	case model.EventDataResumed:
		return fmt.Sprintf("%s DATA AGAIN %s: %s is judged again", at, subject, e.Rule)
	case model.EventAcknowledged:
		return fmt.Sprintf("%s ACKNOWLEDGED %s: %s [%s]", at, subject, e.Rule, e.Incident.ID)
	case model.EventWindowEnded:
		return fmt.Sprintf("%s MAINTENANCE %s ended: %d incidents still open", at, e.Window, len(e.Open))
	}
	return fmt.Sprintf("%s %s %s: %s", at, e.Type, subject, e.Rule)
}
