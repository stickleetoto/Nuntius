package devdata

import (
	"context"
	"slices"
	"strconv"
	"time"

	"nuntius/internal/web"
)

// Incidents stands in for the rules of v1.2. It matches the simulated values.
type Incidents struct{ all []web.Incident }

func (d *Data) Incidents() Incidents {
	ago := func(t time.Duration) time.Time { return d.Now.Add(-t).Truncate(time.Second) }
	var out Incidents
	add := func(n int, target, rule string, state web.IncidentState, from, to time.Duration, noData bool) {
		i := web.Incident{
			ID: "incident-" + strconv.Itoa(len(out.all)+1), DeviceID: ID(n), Target: target, Rule: rule, State: state,
			OpenedAt: ago(from), LastSeenAt: ago(to), NoData: noData,
		}
		if state == web.IncidentRecovered {
			i.RecoveredAt = &i.LastSeenAt
		}
		out.all = append(out.all, i)
	}
	add(Slow, "web", "latency-high", web.IncidentOpen, 170*time.Minute, 2*time.Minute, false)
	add(Lossy, "gateway", "loss-high", web.IncidentRecovered, 7*time.Hour, 5*time.Hour, false)
	add(Silent, "gateway", "loss-high", web.IncidentAcknowledged, 28*time.Hour, 27*time.Hour, true)
	add(Lossy, "gateway", "loss-high", web.IncidentRecovered, 53*time.Hour, 50*time.Hour, false)
	return out
}

func (s Incidents) Incidents(_ context.Context, q web.IncidentQuery) (web.IncidentPage, error) {
	var found []web.Incident
	for _, i := range s.all {
		recovered := i.State == web.IncidentRecovered
		end := i.LastSeenAt
		outside := !q.Range.To.IsZero() && (!i.OpenedAt.Before(q.Range.To) || recovered && end.Before(q.Range.From))
		if q.DeviceID != "" && q.DeviceID != i.DeviceID || recovered && !q.Recovered || !recovered && !q.Ongoing || outside {
			continue
		}
		found = append(found, i)
	}
	start := 0
	if q.Cursor != "" {
		var err error
		if start, err = strconv.Atoi(q.Cursor); err != nil || start < 0 || start > len(found) {
			return web.IncidentPage{}, web.ErrInvalidCursor
		}
	}
	page := web.IncidentPage{Incidents: slices.Clone(found[start:min(start+q.Limit, len(found))])}
	if end := start + q.Limit; end < len(found) {
		page.Next = strconv.Itoa(end)
	}
	return page, nil
}
