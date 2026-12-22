package hub

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/hubapi"
	"nuntius/internal/storage/hubstore"
)

const (
	statusGrace    = time.Minute
	clockTolerance = 2 * time.Minute
)

// Classify uses only the hub's receive times. A device clock that runs ahead
// cannot keep a silent device looking healthy.
func Classify(last time.Time, interval time.Duration, now time.Time) model.HubConnection {
	interval = min(max(interval, hubapi.MinInterval), hubapi.MaxInterval)
	age := now.Sub(last)
	switch {
	case age < -statusGrace:
		// The hub clock itself was set back since the last report.
		return model.ConnectionUncertain
	case age <= 2*interval+statusGrace:
		return model.ConnectionFresh
	case age <= 6*interval+statusGrace:
		return model.ConnectionDelayed
	}
	return model.ConnectionMissing
}

// Status lists every enrolled device, those needing attention first.
func Status(ctx context.Context, store *hubstore.Store, now time.Time) ([]model.HubNodeStatus, error) {
	if _, err := store.Config(ctx); err != nil {
		return nil, err
	}
	state, err := store.State(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.HubNodeStatus, 0, len(state.Nodes))
	for _, node := range state.Nodes {
		status := model.HubNodeStatus{Node: node.Node, Connection: model.ConnectionNever}
		latest, err := store.Reports(ctx, node.ID, 1)
		// The newest readable report still tells when the device was heard.
		if err != nil && !errors.As(err, new(*port.DamagedError)) {
			return nil, err
		}
		if status.Reports, err = store.ReportCount(node.ID); err != nil {
			return nil, err
		}
		if len(latest) > 0 {
			r := latest[0]
			status.LastReceivedAt, status.LastObservedAt = &r.ReceivedAt, &r.Observation.ObservedAt
			status.IntervalSeconds = r.IntervalSeconds
			status.ClockOffsetSeconds = r.ClockOffset().Seconds()
			status.ClockWarning = r.ClockOffset().Abs() > clockTolerance
			status.Connection = Classify(r.ReceivedAt, time.Duration(r.IntervalSeconds)*time.Second, now)
		}
		for i := range node.Certificates {
			if end := &node.Certificates[i].NotAfter; status.CertificateNotAfter == nil || end.After(*status.CertificateNotAfter) {
				status.CertificateNotAfter = end
			}
		}
		if node.State == model.HubNodeRevoked {
			status.Connection = model.ConnectionRevoked
		}
		out = append(out, status)
	}
	rank := map[model.HubConnection]int{
		model.ConnectionMissing: 0, model.ConnectionUncertain: 1, model.ConnectionDelayed: 2,
		model.ConnectionNever: 3, model.ConnectionFresh: 4, model.ConnectionRevoked: 5,
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := rank[out[i].Connection], rank[out[j].Connection]; a != b {
			return a < b
		}
		return strings.ToLower(out[i].Alias) < strings.ToLower(out[j].Alias)
	})
	return out, nil
}
