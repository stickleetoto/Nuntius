package history

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/daylog"
)

const (
	// Eight buckets per doubling: a percentile read from a bucket is at most
	// 4.5% away from the measured value.
	bucketsPerDoubling = 8
	lowestBucket       = -80 // about 0.001
	highestBucket      = 320 // about 1.1e12
)

// Bucket returns the histogram bucket of a value.
func Bucket(v float64) int {
	if v <= 0 {
		return lowestBucket
	}
	return min(max(int(math.Floor(math.Log2(v)*bucketsPerDoubling)), lowestBucket), highestBucket)
}

func bucketMiddle(b int) float64 { return math.Exp2((float64(b) + 0.5) / bucketsPerDoubling) }

// Percentile estimates a percentile from hourly summaries. ok is false when
// there are fewer than need values.
func Percentile(hours []model.Hourly, p float64, need int) (value float64, samples int, ok bool) {
	merged := map[int]int{}
	low, high := math.Inf(1), math.Inf(-1)
	for _, h := range hours {
		for b, n := range h.Histogram {
			merged[b] += n
			samples += n
		}
		if h.Min != nil {
			low, high = min(low, *h.Min), max(high, *h.Max)
		}
	}
	if samples == 0 || samples < need {
		return 0, samples, false
	}
	buckets := make([]int, 0, len(merged))
	for b := range merged {
		buckets = append(buckets, b)
	}
	slices.Sort(buckets)
	rank := int(math.Ceil(p / 100 * float64(samples)))
	for _, b := range buckets {
		if rank -= merged[b]; rank <= 0 {
			return min(max(bucketMiddle(b), low), high), samples, true
		}
	}
	return high, samples, true
}

// Summarize builds hourly summaries of one day from measurements in time
// order. Entries of the previous day only matter for coverage across midnight.
func Summarize(day time.Time, measurements []model.Measurement) []model.Hourly {
	type key struct {
		model.Series
		hour time.Time
	}
	hours := map[key]*model.Hourly{}
	covered := map[model.Series]time.Time{}
	seconds := map[key]float64{}
	end := day.Add(24 * time.Hour)
	for _, m := range measurements {
		// Each measurement covers the time until the next planned one.
		from := m.At
		if from.Before(covered[m.Series]) {
			from = covered[m.Series]
		}
		if until := m.At.Add(time.Duration(m.IntervalSeconds) * time.Second); until.After(from) {
			covered[m.Series] = until
			for from.Before(until) {
				next := Hour(from).Add(time.Hour)
				if next.After(until) {
					next = until
				}
				seconds[key{m.Series, Hour(from)}] += next.Sub(from).Seconds()
				from = next
			}
		}
		if m.At.Before(day) || !m.At.Before(end) {
			continue
		}
		k := key{m.Series, Hour(m.At)}
		h := hours[k]
		if h == nil {
			h = &model.Hourly{Series: m.Series, Hour: k.hour, Failures: map[string]int{}, Histogram: map[int]int{}}
			hours[k] = h
		}
		h.Measurements++
		h.Attempts += m.Attempts
		h.Successes += len(m.Values)
		for code, n := range m.Failures {
			h.Failures[code] += n
		}
		for _, v := range m.Values {
			h.Sum += v
			h.Histogram[Bucket(v)]++
			if h.Min == nil || v < *h.Min {
				h.Min = &v
			}
			if h.Max == nil || v > *h.Max {
				h.Max = &v
			}
		}
	}
	out := make([]model.Hourly, 0, len(hours))
	for k, h := range hours {
		h.MissingSeconds = max(3600-int(math.Round(seconds[k])), 0)
		out = append(out, *h)
	}
	slices.SortFunc(out, func(a, b model.Hourly) int {
		return cmp.Or(a.Hour.Compare(b.Hour), strings.Compare(a.Target, b.Target), strings.Compare(a.Family, b.Family), strings.Compare(a.Metric, b.Metric))
	})
	return out
}

// summaryFile remembers how much raw data it was built from. Late reports make
// the raw file grow and the summary stale.
type summaryFile struct {
	Version       int            `json:"schema_version"`
	SourceBytes   int64          `json:"source_bytes"`
	PreviousBytes int64          `json:"previous_day_bytes"`
	Hours         []model.Hourly `json:"hours"`
}

func (s *Store) summaryPath(nodeID string, day time.Time) (string, error) {
	path, err := s.node(nodeID)
	return filepath.Join(path, string(Summaries), day.UTC().Format("20060102")+".json"), err
}

// Rollup brings the summaries of one device up to date. Days whose raw data
// has expired keep the summary they have.
func (s *Store) Rollup(ctx context.Context, nodeID string) (updated int, err error) {
	release, err := s.maintenance(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	return s.rollup(ctx, nodeID)
}

func (s *Store) rollup(ctx context.Context, nodeID string) (updated int, err error) {
	log, err := s.log(nodeID, Measurements)
	if err != nil {
		return 0, err
	}
	release, err := s.lock(ctx, nodeID)
	if err != nil {
		return 0, err
	}
	defer release()
	days, err := log.Days()
	if err != nil {
		return 0, err
	}
	for i, day := range days {
		path, err := s.summaryPath(nodeID, day)
		if err != nil {
			return updated, err
		}
		size, err := log.Size(day)
		if err != nil {
			return updated, err
		}
		before, err := log.Size(day.Add(-24 * time.Hour))
		if err != nil {
			return updated, err
		}
		stored, err := readSummary(path)
		if err == nil && stored.SourceBytes == size && (stored.PreviousBytes == before || i == 0) {
			continue
		}
		var all []daylog.Entry
		for _, d := range []time.Time{day.Add(-24 * time.Hour), day} {
			if _, err := log.ReadDay(ctx, d, func(e daylog.Entry) error {
				e.Data = slices.Clone(e.Data)
				all = append(all, e)
				return nil
			}); err != nil {
				return updated, err
			}
		}
		slices.SortFunc(all, daylog.Compare)
		measurements := make([]model.Measurement, 0, len(all))
		for _, e := range all {
			var m model.Measurement
			if err := json.Unmarshal(e.Data, &m); err != nil {
				return updated, err
			}
			measurements = append(measurements, m)
		}
		data, err := json.Marshal(summaryFile{Version: 1, SourceBytes: size, PreviousBytes: before, Hours: Summarize(day, measurements)})
		if err != nil {
			return updated, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return updated, err
		}
		if err := atomicfile.Write(path, data, 0o600); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

func readSummary(path string) (summaryFile, error) {
	var out summaryFile
	data, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(data, &out)
}

// Hourly returns summaries whose hour starts in the range.
func (s *Store) Hourly(ctx context.Context, f Filter, r daylog.Range) ([]model.Hourly, error) {
	nodes := f.Nodes
	if len(nodes) == 0 {
		var err error
		if nodes, err = s.Nodes(); err != nil {
			return nil, err
		}
	}
	out := []model.Hourly{}
	for _, id := range nodes {
		path, err := s.node(id)
		if err != nil {
			return nil, err
		}
		days, err := summaryDays(filepath.Join(path, string(Summaries)))
		if err != nil {
			return nil, err
		}
		for _, day := range days {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !day.Before(r.To) || !day.Add(24*time.Hour).After(r.From) {
				continue
			}
			file, _ := s.summaryPath(id, day)
			stored, err := readSummary(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue // removed by retention
			}
			if err != nil {
				return nil, err
			}
			for _, h := range stored.Hours {
				if r.Contains(h.Hour) && f.matches(h.Series) {
					out = append(out, h)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b model.Hourly) int { return a.Hour.Compare(b.Hour) })
	return out, nil
}

func summaryDays(dir string) ([]time.Time, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []time.Time
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if day, err := time.Parse("20060102", name); ok && err == nil {
			out = append(out, day)
		}
	}
	return out, nil
}
