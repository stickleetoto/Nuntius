package web

import (
	"context"
	"testing"
	"time"
)

type fakeIncidents struct{ asked IncidentQuery }

func (f *fakeIncidents) Incidents(_ context.Context, q IncidentQuery) (IncidentPage, error) {
	f.asked = q
	if q.Cursor == "bad" {
		return IncidentPage{}, ErrInvalidCursor
	}
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	return IncidentPage{Incidents: []Incident{{ID: "inc-1", DeviceID: nodeID(1), Target: "web", Rule: "loss", State: IncidentOpen, OpenedAt: at, LastSeenAt: at, NoData: true}}, Next: "more"}, nil
}

func TestIncidents(t *testing.T) {
	source := &fakeIncidents{}
	s := newTest(Options{Devices: oneDevice(), Incidents: source})
	out := get(t, s, "/api/v1/incidents?state=ongoing&device="+nodeID(1)+"&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z&limit=7&cursor=c", 200)
	q := source.asked
	if !q.Ongoing || q.Recovered || q.DeviceID != nodeID(1) || q.Limit != 7 || q.Cursor != "c" || q.Range.To.Sub(q.Range.From) != 24*time.Hour {
		t.Fatalf("%+v", q)
	}
	incident := out["incidents"].([]any)[0].(map[string]any)
	if out["next_cursor"] != "more" || incident["recovered_at"] != nil || incident["no_data"] != true || incident["state"] != "open" {
		t.Fatal(out)
	}
}
