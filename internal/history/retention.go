package history

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/daylog"
)

// Policy is set by the operator of the hub.
type Policy struct {
	Version int `json:"schema_version"`
	// Days to keep complete days. Observations follow RawDays.
	RawDays     int `json:"raw_days"`
	SummaryDays int `json:"summary_days"`
	ChangeDays  int `json:"change_days"`
	// MaxBytes stops new data. Existing data is only removed by age.
	MaxBytes int64 `json:"max_bytes"`
}

var DefaultPolicy = Policy{Version: 1, RawDays: 30, SummaryDays: 400, ChangeDays: 400, MaxBytes: 2 << 30}

// warnShare is the share of MaxBytes that triggers a warning.
const warnShare = 0.8

func (p Policy) Validate() error {
	for name, days := range map[string]int{"raw_days": p.RawDays, "summary_days": p.SummaryDays, "change_days": p.ChangeDays} {
		// Devices can deliver a week late.
		if days < 8 || days > 3650 {
			return fmt.Errorf("%s must be between 8 and 3650", name)
		}
	}
	if p.SummaryDays < p.RawDays {
		return errors.New("summary_days must not be less than raw_days")
	}
	if p.MaxBytes < 16<<20 {
		return errors.New("max_bytes must be at least 16 MiB")
	}
	return nil
}

func (p Policy) days(kind Kind) int {
	switch kind {
	case Summaries:
		return p.SummaryDays
	case Changes:
		return p.ChangeDays
	}
	return p.RawDays
}

// cutoff is the first day that is kept.
func (p Policy) cutoff(kind Kind, now time.Time) time.Time {
	return daylog.Day(now).Add(-time.Duration(p.days(kind)) * 24 * time.Hour)
}

func (s *Store) Policy() (Policy, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, "policy.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultPolicy, nil
	}
	if err != nil {
		return Policy{}, err
	}
	var p Policy
	if err := json.Unmarshal(data, &p); err != nil {
		return p, fmt.Errorf("retention policy: %w", err)
	}
	if p.Version != 1 {
		return p, fmt.Errorf("retention policy has unsupported version %d", p.Version)
	}
	return p, p.Validate()
}

func (s *Store) SetPolicy(p Policy) error {
	p.Version = 1
	if err := p.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.dir, "policy.json"), append(data, '\n'), 0o600)
}

// Usage is the space taken by all devices.
type Usage struct {
	Bytes    int64 `json:"bytes"`
	MaxBytes int64 `json:"max_bytes"`
	Warning  bool  `json:"warning"`
	Full     bool  `json:"full"`
}

func (s *Store) Usage(ctx context.Context) (Usage, error) {
	p, err := s.Policy()
	if err != nil {
		return Usage{}, err
	}
	out := Usage{MaxBytes: p.MaxBytes}
	err = filepath.WalkDir(s.dir, func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // removed meanwhile, or nothing stored yet
		}
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				out.Bytes += info.Size()
			}
		}
		return ctx.Err()
	})
	out.Warning = float64(out.Bytes) >= warnShare*float64(p.MaxBytes)
	out.Full = out.Bytes >= p.MaxBytes
	return out, err
}

// Removal is one expired day of one device.
type Removal struct {
	NodeID  string    `json:"node_id"`
	Kind    Kind      `json:"kind"`
	Day     time.Time `json:"day"`
	Entries int       `json:"entries"`
	Bytes   int64     `json:"bytes"`
}

// Expired lists what Clean would remove at the same time.
func (s *Store) Expired(ctx context.Context, now time.Time) ([]Removal, error) {
	return s.expired(ctx, now, false)
}

// Clean removes expired days. Append refuses entries that old, so nothing can
// arrive between a preview and the removal.
func (s *Store) Clean(ctx context.Context, now time.Time) ([]Removal, error) {
	release, err := s.maintenance(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.expired(ctx, now, true)
}

func (s *Store) expired(ctx context.Context, now time.Time, remove bool) ([]Removal, error) {
	policy, err := s.Policy()
	if err != nil {
		return nil, err
	}
	nodes, err := s.Nodes()
	if err != nil {
		return nil, err
	}
	out := []Removal{}
	for _, id := range nodes {
		if remove {
			// Raw data must not disappear before it is summarized.
			if _, err := s.rollup(ctx, id); err != nil {
				return out, err
			}
		}
		found, err := s.expiredOf(ctx, id, policy, now, remove)
		out = append(out, found...)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *Store) expiredOf(ctx context.Context, nodeID string, policy Policy, now time.Time, remove bool) ([]Removal, error) {
	release, err := s.lock(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	defer release()
	var out []Removal
	for _, kind := range []Kind{Measurements, Observations, Changes} {
		log, err := s.log(nodeID, kind)
		if err != nil {
			return out, err
		}
		days, err := log.Days()
		if err != nil {
			return out, err
		}
		for _, day := range days {
			if !day.Before(policy.cutoff(kind, now)) {
				continue
			}
			r := Removal{NodeID: nodeID, Kind: kind, Day: day}
			if _, err := log.ReadDay(ctx, day, func(daylog.Entry) error { r.Entries++; return nil }); err != nil {
				return out, err
			}
			if r.Bytes, err = log.Size(day); err != nil {
				return out, err
			}
			if remove {
				if err := log.RemoveDay(day); err != nil {
					return out, err
				}
			}
			out = append(out, r)
		}
	}
	path, err := s.node(nodeID)
	if err != nil {
		return out, err
	}
	days, err := summaryDays(filepath.Join(path, string(Summaries)))
	if err != nil {
		return out, err
	}
	for _, day := range days {
		if !day.Before(policy.cutoff(Summaries, now)) {
			continue
		}
		file, _ := s.summaryPath(nodeID, day)
		r := Removal{NodeID: nodeID, Kind: Summaries, Day: day}
		if stored, err := readSummary(file); err == nil {
			r.Entries = len(stored.Hours)
		}
		if info, err := os.Stat(file); err == nil {
			r.Bytes = info.Size()
		}
		if remove {
			if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return out, err
			}
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b Removal) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), a.Day.Compare(b.Day)) })
	return out, nil
}
