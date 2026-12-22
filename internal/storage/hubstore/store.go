// Package hubstore keeps a hub's authority, enrolled devices, reports and audit
// trail in small files. Commands and a running hub share it through file locks.
package hubstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/pki"
	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/filelock"
	"nuntius/internal/storage/records"
)

const schemaVersion = 1

// MaxReportsPerNode covers one week at the default five-minute interval.
const MaxReportsPerNode = 2016

var ErrNotInitialized = errors.New("no hub here yet: run nuntius hub init")

type Store struct{ dir string }

func New(root string) *Store { return &Store{dir: filepath.Join(root, "hub")} }

// Config holds the names under which devices reach this hub.
type Config struct {
	Version   int       `json:"schema_version"`
	CreatedAt time.Time `json:"created_at"`
	Hosts     []string  `json:"hosts"`
	// CertificateDays is the lifetime of device certificates.
	CertificateDays int `json:"certificate_days"`
	// Listen is nil until the user saves addresses for hub serve.
	Listen *Listen `json:"listen,omitempty"`
}

// Listen holds the addresses of a hub that starts without options, such as a
// service. An empty Enroll closes enrollment.
type Listen struct {
	Reports     string `json:"reports"`
	Enroll      string `json:"enroll,omitempty"`
	AllowRemote bool   `json:"allow_remote"`
}

type State struct {
	Version int                    `json:"schema_version"`
	Nodes   []model.HubNode        `json:"nodes"`
	Codes   []model.EnrollmentCode `json:"enrollment_codes"`
}

// Init creates the authority last. Its presence marks a complete hub.
func (s *Store) Init(ctx context.Context, config Config) (*pki.Authority, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if _, err := os.Lstat(s.path("authority.pem")); err == nil {
		return nil, errors.New("a hub already exists here")
	}
	now := time.Now().UTC()
	authority, err := pki.NewAuthority(now)
	if err != nil {
		return nil, err
	}
	data, err := authority.Encode()
	if err != nil {
		return nil, err
	}
	config.Version, config.CreatedAt = schemaVersion, now
	if err := s.write("config.json", config); err != nil {
		return nil, err
	}
	return authority, atomicfile.Create(s.path("authority.pem"), data, 0o600)
}

func (s *Store) Authority(ctx context.Context) (*pki.Authority, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := atomicfile.Read(s.path("authority.pem"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotInitialized
	}
	if err != nil {
		return nil, err
	}
	authority, err := pki.DecodeAuthority(data)
	if err != nil {
		return nil, s.damaged("authority.pem")
	}
	return authority, nil
}

func (s *Store) Config(ctx context.Context) (Config, error) {
	var config Config
	err := s.read(ctx, "config.json", &config)
	if errors.Is(err, os.ErrNotExist) {
		return config, ErrNotInitialized
	}
	if err == nil && (config.Version != schemaVersion || config.CertificateDays < 1) {
		err = s.damaged("config.json")
	}
	return config, err
}

func (s *Store) UpdateConfig(ctx context.Context, edit func(*Config)) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	config, err := s.Config(ctx)
	if err != nil {
		return err
	}
	edit(&config)
	return s.write("config.json", config)
}

func (s *Store) State(ctx context.Context) (State, error) {
	state := State{Version: schemaVersion}
	err := s.read(ctx, "state.json", &state)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err == nil && state.Version != schemaVersion {
		err = s.damaged("state.json")
	}
	return state, err
}

// Update runs edit under an exclusive lock. Devices and codes share one file,
// so using a code and adding its device is a single atomic change.
func (s *Store) Update(ctx context.Context, edit func(*State) error) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	state, err := s.State(ctx)
	if err != nil {
		return err
	}
	if err := edit(&state); err != nil {
		return err
	}
	return s.write("state.json", state)
}

// SaveReport stores an observation once per device, however often it is sent.
func (s *Store) SaveReport(ctx context.Context, report model.HubReport) (bool, error) {
	dir, err := s.reports(report.Observation.NodeID)
	if err != nil {
		return false, err
	}
	return saveOnce(ctx, dir, records.Key{At: report.ReceivedAt, ID: report.Observation.ID}, report, func(stored model.HubReport) bool {
		return sameJSON(stored.Observation, report.Observation)
	})
}

// saveOnce adds an entry unless the same content was stored before under its ID.
func saveOnce[T any](ctx context.Context, dir records.Dir, added records.Key, value T, same func(T) bool) (bool, error) {
	release, err := filelock.Acquire(ctx, dir.Path+".lock")
	if err != nil {
		return false, err
	}
	defer release()
	keys, err := dir.Keys()
	if err != nil {
		return false, err
	}
	for _, key := range keys {
		if key.ID != added.ID {
			continue
		}
		stored, err := records.Read[T](dir, key)
		if errors.As(err, new(*port.DamagedError)) {
			// The device still has the original, so replace the damaged copy.
			if err := dir.Remove(key); err != nil {
				return false, err
			}
			break
		}
		if err != nil {
			return false, err
		}
		if !same(stored) {
			return false, fmt.Errorf("%s: %w", key.ID, port.ErrConflict)
		}
		return false, nil
	}
	// Retention and "last received" follow this order, so a hub clock that was
	// set back must not make new reports look older than stored ones.
	if len(keys) > 0 && !added.At.After(keys[0].At) {
		added.At = keys[0].At.Add(time.Nanosecond)
	}
	result, err := dir.Add(ctx, added, value)
	return result.Added, err
}

// Reports returns the newest received entries first. A limit of 0 means all.
func (s *Store) Reports(ctx context.Context, nodeID string, limit int) ([]model.HubReport, error) {
	dir, err := s.reports(nodeID)
	if err != nil {
		return nil, err
	}
	return records.Load[model.HubReport](ctx, dir, limit)
}

func (s *Store) ReportCount(nodeID string) (int, error) {
	dir, err := s.reports(nodeID)
	if err != nil {
		return 0, err
	}
	keys, err := dir.Keys()
	return len(keys), err
}

func (s *Store) reports(nodeID string) (records.Dir, error) {
	if !service.ValidID(service.NodeIDPrefix, nodeID) {
		return records.Dir{}, errors.New("invalid node ID")
	}
	return records.Dir{Path: filepath.Join(s.dir, "reports", nodeID), Max: MaxReportsPerNode}, nil
}

// RemoveStale deletes temporary files that a killed hub or command left.
func (s *Store) RemoveStale() {
	atomicfile.RemoveStale(s.dir)
	nodes, _ := os.ReadDir(s.path("reports"))
	for _, node := range nodes {
		if node.IsDir() {
			atomicfile.RemoveStale(filepath.Join(s.path("reports"), node.Name()))
		}
	}
}

func (s *Store) lock(ctx context.Context) (func(), error) {
	return filelock.Acquire(ctx, s.path("hub.lock"))
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) read(ctx context.Context, name string, into any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := atomicfile.Read(s.path(name))
	if err != nil {
		return err
	}
	if json.Unmarshal(data, into) != nil {
		return s.damaged(name)
	}
	return nil
}

func (s *Store) damaged(name string) error {
	return fmt.Errorf("%s is damaged or from an unsupported version; restore it from a backup", s.path(name))
}

func (s *Store) write(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path(name), append(data, '\n'), 0o600)
}

func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}
