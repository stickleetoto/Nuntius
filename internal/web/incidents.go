package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"nuntius/internal/storage/daylog"
)

type IncidentState string

const (
	IncidentOpen         IncidentState = "open"
	IncidentAcknowledged IncidentState = "acknowledged"
	IncidentRecovered    IncidentState = "recovered"
)

type Incident struct {
	ID       string        `json:"incident_id"`
	DeviceID string        `json:"device_id"`
	Target   string        `json:"target"`
	Rule     string        `json:"rule"`
	State    IncidentState `json:"state"`
	OpenedAt time.Time     `json:"opened_at"`
	// LastSeenAt is the latest measurement that still showed the problem.
	LastSeenAt  time.Time  `json:"last_seen_at"`
	RecoveredAt *time.Time `json:"recovered_at"`
	// NoData means that measurements stopped, so nobody knows whether the
	// problem still exists.
	NoData bool `json:"no_data"`
}

// IncidentQuery selects incidents. Empty fields match everything.
type IncidentQuery struct {
	DeviceID string
	// Ongoing includes open and acknowledged incidents.
	Ongoing, Recovered bool
	// Range matches incidents that were active at some time within it.
	Range  daylog.Range
	Cursor string
	Limit  int
}

type IncidentPage struct {
	Incidents []Incident
	Next      string
}

var ErrInvalidCursor = errors.New("cursor is invalid")

// Incidents returns the newest first. A wrong cursor gives ErrInvalidCursor.
type Incidents interface {
	Incidents(context.Context, IncidentQuery) (IncidentPage, error)
}

func (s *Server) getIncidents(ctx context.Context, _ *http.Request, q query) (any, error) {
	if s.incidents == nil {
		return nil, unavailable("incidents")
	}
	limit, err := q.limit(100, 500)
	if err != nil {
		return nil, err
	}
	iq := IncidentQuery{DeviceID: q["device"], Cursor: q["cursor"], Limit: limit}
	switch q["state"] {
	case "":
		iq.Ongoing, iq.Recovered = true, true
	case "ongoing":
		iq.Ongoing = true
	case "recovered":
		iq.Recovered = true
	default:
		return nil, invalid("state must be ongoing or recovered")
	}
	if q["from"] != "" || q["to"] != "" {
		if iq.Range, err = q.timeRange(longestHourly); err != nil {
			return nil, err
		}
	}
	page, err := s.incidents.Incidents(ctx, iq)
	if errors.Is(err, ErrInvalidCursor) {
		return nil, invalid("the cursor is invalid")
	}
	if err != nil {
		return nil, err
	}
	return struct {
		Incidents []Incident `json:"incidents"`
		Next      *string    `json:"next_cursor"`
	}{append([]Incident{}, page.Incidents...), known(page.Next)}, nil
}
