// Package history keeps what devices report over months: measurements,
// observations and changes in day files, and hourly summaries.
package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
	"unicode"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/daylog"
	"nuntius/internal/storage/filelock"
)

// Kind is one class of stored entries.
type Kind string

const (
	Measurements Kind = "measurements"
	Observations Kind = "observations"
	Changes      Kind = "changes"
	// Summaries are derived from measurements and can outlive them.
	Summaries Kind = "hourly"
)

const (
	idPrefix     = "msr"
	maxAttempts  = 1000
	maxFailures  = 16
	maxNameRunes = 64
)

var (
	nodePattern  = regexp.MustCompile(`^node-[0-9a-f]{32}$`)
	entryPattern = regexp.MustCompile(`^` + idPrefix + `-[0-9a-f]{32}$`)
	namePattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

	units = []string{"ms", "s", "bytes", "count"}

	ErrFull    = errors.New("history storage has reached its limit")
	ErrExpired = errors.New("entry is older than the retention period")
)

// Store separates devices by directory. A damaged or busy device directory
// does not affect the others.
type Store struct{ dir string }

func New(dir string) *Store { return &Store{dir: dir} }

func (s *Store) node(id string) (string, error) {
	if !nodePattern.MatchString(id) {
		return "", fmt.Errorf("invalid device ID %q", id)
	}
	return filepath.Join(s.dir, id), nil
}

func (s *Store) log(nodeID string, kind Kind) (daylog.Dir, error) {
	path, err := s.node(nodeID)
	return daylog.Dir{Path: filepath.Join(path, string(kind))}, err
}

func (s *Store) lock(ctx context.Context, nodeID string) (func(), error) {
	path, err := s.node(nodeID)
	if err != nil {
		return nil, err
	}
	return filelock.Acquire(ctx, filepath.Join(path, "lock"))
}

// Nodes lists devices with stored data.
func (s *Store) Nodes() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && nodePattern.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Size returns the bytes a device has stored of one kind. It grows with each
// new entry.
func (s *Store) Size(nodeID string, kind Kind) (total int64, err error) {
	log, err := s.log(nodeID, kind)
	if err != nil {
		return 0, err
	}
	days, err := log.Days()
	if err != nil {
		return 0, err
	}
	for _, day := range days {
		size, err := log.Size(day)
		if err != nil {
			return 0, err
		}
		total += size
	}
	return total, nil
}

// Append stores entries of one device. See daylog.Dir.Append for the guarantees.
// It refuses entries that retention would remove at once: they would also
// replace a complete summary with an incomplete one.
func (s *Store) Append(ctx context.Context, nodeID string, kind Kind, entries []daylog.Entry) ([]bool, error) {
	if kind == Summaries {
		return nil, errors.New("summaries are derived and cannot be written")
	}
	policy, err := s.Policy()
	if err != nil {
		return nil, err
	}
	cutoff := policy.cutoff(kind, time.Now())
	for _, e := range entries {
		if e.At.Before(cutoff) {
			return nil, fmt.Errorf("%s: %w", e.ID, ErrExpired)
		}
	}
	log, err := s.log(nodeID, kind)
	if err != nil {
		return nil, err
	}
	release, err := s.lock(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	defer release()
	return log.Append(ctx, entries)
}

func (s *Store) AppendMeasurements(ctx context.Context, nodeID string, batch []model.Measurement) ([]bool, error) {
	entries := make([]daylog.Entry, len(batch))
	for i, m := range batch {
		if m.NodeID != nodeID {
			return nil, fmt.Errorf("%s: measurement belongs to another device", m.ID)
		}
		if err := Validate(m); err != nil {
			return nil, err
		}
		m.At = m.At.UTC()
		data, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		entries[i] = daylog.Entry{At: m.At, ID: m.ID, Data: data}
	}
	return s.Append(ctx, nodeID, Measurements, entries)
}

// Validate rejects measurements that would distort rates or percentiles.
func Validate(m model.Measurement) error {
	problem := ""
	failed := 0
	for code, n := range m.Failures {
		failed += n
		if !namePattern.MatchString(code) || n < 1 || n > maxAttempts {
			problem = "failures are invalid"
		}
	}
	switch {
	case !entryPattern.MatchString(m.ID):
		return errors.New("measurement ID is invalid")
	case !nodePattern.MatchString(m.NodeID):
		problem = "device ID is invalid"
	case !validTarget(m.Target):
		problem = "target name is invalid"
	case m.Family != "" && m.Family != "ipv4" && m.Family != "ipv6":
		problem = "address family is unknown"
	case !namePattern.MatchString(m.Metric):
		problem = "metric is invalid"
	case !slices.Contains(units, m.Unit):
		problem = "unit is unknown"
	case m.At.IsZero():
		problem = "time is missing"
	case m.IntervalSeconds < 0 || m.IntervalSeconds > 7*24*3600:
		problem = "interval is out of range"
	case m.Attempts < 1 || m.Attempts > maxAttempts:
		problem = "attempts are out of range"
	case len(m.Failures) > maxFailures:
		problem = "too many kinds of failures"
	case len(m.Values)+failed != m.Attempts:
		problem = "values and failures do not add up to the attempts"
	}
	for _, v := range m.Values {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			problem = "values must be finite and not negative"
		}
	}
	if problem != "" {
		return fmt.Errorf("%s: %s", m.ID, problem)
	}
	return nil
}

// validTarget requires a letter or digit first. Spreadsheets run cells of an
// exported file as formulas when they start with other characters.
func validTarget(name string) bool {
	runes := []rune(name)
	if len(runes) == 0 || len(runes) > maxNameRunes || !unicode.IsLetter(runes[0]) && !unicode.IsDigit(runes[0]) {
		return false
	}
	return !slices.ContainsFunc(runes, func(r rune) bool { return !unicode.IsPrint(r) })
}

// Filter selects measurements. Empty fields match everything.
type Filter struct {
	Nodes  []string
	Target string
	Family string
	Metric string
}

func (f Filter) matches(s model.Series) bool {
	return (f.Target == "" || f.Target == s.Target) && (f.Family == "" || f.Family == s.Family) && (f.Metric == "" || f.Metric == s.Metric)
}

type MeasurementPage struct {
	Measurements []model.Measurement `json:"measurements"`
	Next         string              `json:"next_cursor,omitempty"`
	Damaged      int                 `json:"damaged_entries,omitempty"`
}

// Measurements returns one page in time order. The same filter must be used
// with a cursor from an earlier page.
func (s *Store) Measurements(ctx context.Context, f Filter, r daylog.Range, cursor string, limit int) (MeasurementPage, error) {
	out := MeasurementPage{Measurements: []model.Measurement{}}
	dirs, err := s.logs(f.Nodes, Measurements)
	if err != nil {
		return out, err
	}
	q := daylog.Query{Range: r, Limit: limit, Keep: func(e daylog.Entry) bool {
		var series model.Series
		return json.Unmarshal(e.Data, &series) == nil && f.matches(series)
	}}
	if cursor != "" {
		after, err := daylog.ParseCursor(cursor)
		if err != nil {
			return out, err
		}
		q.After = &after
	}
	page, err := daylog.Read(ctx, dirs, q)
	if err != nil {
		return out, err
	}
	out.Damaged = page.Damaged
	for _, e := range page.Entries {
		var m model.Measurement
		if err := json.Unmarshal(e.Data, &m); err != nil {
			return out, fmt.Errorf("%s: %w", e.ID, err)
		}
		out.Measurements = append(out.Measurements, m)
	}
	if page.Next != nil {
		out.Next = page.Next.String()
	}
	return out, nil
}

func (s *Store) logs(nodes []string, kind Kind) ([]daylog.Dir, error) {
	if len(nodes) == 0 {
		var err error
		if nodes, err = s.Nodes(); err != nil {
			return nil, err
		}
	}
	dirs := make([]daylog.Dir, 0, len(nodes))
	for _, id := range nodes {
		dir, err := s.log(id, kind)
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

// Hour returns the start of the UTC hour of t.
func Hour(t time.Time) time.Time { return t.UTC().Truncate(time.Hour) }
