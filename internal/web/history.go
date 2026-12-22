package web

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
	"nuntius/internal/storage/daylog"
)

const (
	longestHourly = 93 * 24 * time.Hour
	longestRaw    = 72 * time.Hour

	defaultPoints = 1000
	maxPoints     = 5000

	// A 95th percentile of fewer values is just the largest one.
	samplesForP95 = 20
)

// History is implemented by history.Store.
type History interface {
	Hourly(context.Context, history.Filter, daylog.Range) ([]model.Hourly, error)
	Measurements(ctx context.Context, f history.Filter, r daylog.Range, cursor string, limit int) (history.MeasurementPage, error)
}

var seriesParams = []string{"target", "family", "metric", "unit"}

type series struct {
	Target string  `json:"target"`
	Family *string `json:"family"`
	Metric string  `json:"metric"`
	Unit   string  `json:"unit"`
}

func seriesOf(s model.Series) series {
	return series{Target: s.Target, Family: known(s.Family), Metric: s.Metric, Unit: s.Unit}
}

func unavailable(what string) error {
	return &apiError{http.StatusNotImplemented, "not_available", what + " are not available in this hub"}
}

func (s *Server) historyOf(ctx context.Context, r *http.Request) (string, error) {
	if s.history == nil {
		return "", unavailable("measurements")
	}
	status, err := s.find(ctx, r)
	return status.ID, err
}

// getSeries lists what was measured on a device in a time range.
func (s *Server) getSeries(ctx context.Context, r *http.Request, q query) (any, error) {
	id, err := s.historyOf(ctx, r)
	if err != nil {
		return nil, err
	}
	between, err := q.timeRange(longestHourly)
	if err != nil {
		return nil, err
	}
	hours, err := s.history.Hourly(ctx, history.Filter{Nodes: []string{id}}, between)
	if err != nil {
		return nil, err
	}
	last := map[model.Series]time.Time{}
	for _, h := range hours {
		last[h.Series] = h.Hour
	}
	type entry struct {
		series
		LastHour time.Time `json:"last_hour"`
	}
	out := struct {
		Series []entry `json:"series"`
	}{[]entry{}}
	for _, key := range slices.SortedFunc(maps.Keys(last), func(a, b model.Series) int {
		return cmp.Or(cmp.Compare(a.Target, b.Target), cmp.Compare(a.Metric, b.Metric), cmp.Compare(a.Family, b.Family), cmp.Compare(a.Unit, b.Unit))
	}) {
		out.Series = append(out.Series, entry{seriesOf(key), last[key]})
	}
	return out, nil
}

// oneSeries needs an exact series, so different units never share an answer.
func (q query) oneSeries(id string) (model.Series, history.Filter, error) {
	key := model.Series{NodeID: id, Target: q["target"], Family: q["family"], Metric: q["metric"], Unit: q["unit"]}
	if key.Target == "" || key.Metric == "" || key.Unit == "" {
		return key, history.Filter{}, invalid("target, metric and unit are required")
	}
	return key, history.Filter{Nodes: []string{id}, Target: key.Target, Family: key.Family, Metric: key.Metric}, nil
}

type hourlyPoint struct {
	Hour         time.Time      `json:"hour"`
	Measurements int            `json:"measurements"`
	Attempts     int            `json:"attempts"`
	Successes    int            `json:"successes"`
	Min          *float64       `json:"min"`
	Mean         *float64       `json:"mean"`
	Median       *float64       `json:"median"`
	P95          *float64       `json:"p95"`
	Max          *float64       `json:"max"`
	Failures     map[string]int `json:"failures"`
	// MissingSeconds is the part of the hour without a planned measurement.
	MissingSeconds int `json:"missing_seconds"`
}

func hourlyOf(h model.Hourly) hourlyPoint {
	p := hourlyPoint{
		Hour: h.Hour, Measurements: h.Measurements, Attempts: h.Attempts, Successes: h.Successes,
		Min: h.Min, Max: h.Max, Failures: orEmpty(h.Failures), MissingSeconds: h.MissingSeconds,
	}
	if h.Successes > 0 {
		mean := h.Sum / float64(h.Successes)
		p.Mean = &mean
	}
	one := []model.Hourly{h}
	if v, _, ok := history.Percentile(one, 50, 1); ok {
		p.Median = &v
	}
	if v, _, ok := history.Percentile(one, 95, samplesForP95); ok {
		p.P95 = &v
	}
	return p
}

func orEmpty(m map[string]int) map[string]int {
	if m == nil {
		return map[string]int{}
	}
	return m
}

func (s *Server) getHourly(ctx context.Context, r *http.Request, q query) (any, error) {
	id, err := s.historyOf(ctx, r)
	if err != nil {
		return nil, err
	}
	between, err := q.timeRange(longestHourly)
	if err != nil {
		return nil, err
	}
	key, filter, err := q.oneSeries(id)
	if err != nil {
		return nil, err
	}
	hours, err := s.history.Hourly(ctx, filter, between)
	if err != nil {
		return nil, err
	}
	out := struct {
		Series series        `json:"series"`
		Points []hourlyPoint `json:"points"`
	}{seriesOf(key), []hourlyPoint{}}
	for _, h := range hours {
		if h.Series == key {
			out.Points = append(out.Points, hourlyOf(h))
		}
	}
	return out, nil
}

type rawPoint struct {
	At time.Time `json:"at"`
	// IntervalSeconds is null when the device did not announce one. Then
	// nobody can tell a gap from a long pause.
	IntervalSeconds *int           `json:"interval_seconds"`
	Attempts        int            `json:"attempts"`
	Successes       int            `json:"successes"`
	Min             *float64       `json:"min"`
	Median          *float64       `json:"median"`
	Max             *float64       `json:"max"`
	Failures        map[string]int `json:"failures"`
}

func rawOf(m model.Measurement) rawPoint {
	p := rawPoint{At: m.At, IntervalSeconds: known(m.IntervalSeconds), Attempts: m.Attempts, Successes: len(m.Values), Failures: orEmpty(m.Failures)}
	if n := len(m.Values); n > 0 {
		sorted := slices.Sorted(slices.Values(m.Values))
		median := (sorted[(n-1)/2] + sorted[n/2]) / 2
		p.Min, p.Median, p.Max = &sorted[0], &median, &sorted[n-1]
	}
	return p
}

// getMeasurements returns one page in time order. A page can hold fewer points
// than the limit and still have a successor.
func (s *Server) getMeasurements(ctx context.Context, r *http.Request, q query) (any, error) {
	id, err := s.historyOf(ctx, r)
	if err != nil {
		return nil, err
	}
	between, err := q.timeRange(longestRaw)
	if err != nil {
		return nil, err
	}
	key, filter, err := q.oneSeries(id)
	if err != nil {
		return nil, err
	}
	limit, err := q.limit(defaultPoints, maxPoints)
	if err != nil {
		return nil, err
	}
	if cursor := q["cursor"]; cursor != "" {
		if _, err := daylog.ParseCursor(cursor); err != nil {
			return nil, invalid("the cursor is invalid")
		}
	}
	page, err := s.history.Measurements(ctx, filter, between, q["cursor"], limit)
	if err != nil {
		return nil, err
	}
	out := struct {
		Series  series     `json:"series"`
		Points  []rawPoint `json:"points"`
		Next    *string    `json:"next_cursor"`
		Damaged int        `json:"damaged_entries"`
	}{seriesOf(key), []rawPoint{}, known(page.Next), page.Damaged}
	for _, m := range page.Measurements {
		if m.Series == key {
			out.Points = append(out.Points, rawOf(m))
		}
	}
	return out, nil
}
