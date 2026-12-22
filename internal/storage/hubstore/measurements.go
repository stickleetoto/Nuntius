package hubstore

import (
	"context"
	"errors"
	"path/filepath"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/records"
)

// MaxMeasurementsPerNode is shared by all targets of a device.
const MaxMeasurementsPerNode = 4032

// SaveMeasurement stores a measurement once per device.
func (s *Store) SaveMeasurement(ctx context.Context, m model.HubMeasurement) (bool, error) {
	dir, err := s.measurements(m.Measurement.NodeID)
	if err != nil {
		return false, err
	}
	return saveOnce(ctx, dir, records.Key{At: m.ReceivedAt, ID: m.Measurement.ID}, m, func(stored model.HubMeasurement) bool {
		return sameJSON(stored.Measurement, m.Measurement)
	})
}

// Measurements returns the newest received entries first. A limit of 0 means
// all. A port.DamagedError accompanies the readable ones.
func (s *Store) Measurements(ctx context.Context, nodeID string, limit int) ([]model.HubMeasurement, error) {
	dir, err := s.measurements(nodeID)
	if err != nil {
		return nil, err
	}
	return records.Load[model.HubMeasurement](ctx, dir, limit)
}

func (s *Store) measurements(nodeID string) (records.Dir, error) {
	if !service.ValidID(service.NodeIDPrefix, nodeID) {
		return records.Dir{}, errors.New("invalid node ID")
	}
	return records.Dir{Path: filepath.Join(s.dir, "measurements", nodeID), Max: MaxMeasurementsPerNode}, nil
}
