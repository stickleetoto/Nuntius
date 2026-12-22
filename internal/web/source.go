package web

import (
	"context"
	"sync"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
	"nuntius/internal/hub"
	"nuntius/internal/storage/daylog"
	"nuntius/internal/storage/hubstore"
)

// HubDevices reads the store of a hub on this machine.
type HubDevices struct{ Store *hubstore.Store }

func (h HubDevices) Devices(ctx context.Context) ([]model.HubNodeStatus, error) {
	return hub.Status(ctx, h.Store, time.Now())
}

func (h HubDevices) LatestReport(ctx context.Context, nodeID string) (*model.HubReport, error) {
	reports, err := h.Store.Reports(ctx, nodeID, 1)
	if err != nil || len(reports) == 0 {
		return nil, err
	}
	return &reports[0], nil
}

// rollupEvery limits how old the summary of the current hour can be.
const rollupEvery = time.Minute

// HubHistory brings summaries up to date before it reads them. Otherwise the
// latest hours would look like a gap.
type HubHistory struct {
	*history.Store
	mu     sync.Mutex
	rolled map[string]time.Time
}

func NewHubHistory(store *history.Store) *HubHistory {
	return &HubHistory{Store: store, rolled: map[string]time.Time{}}
}

func (h *HubHistory) Hourly(ctx context.Context, f history.Filter, r daylog.Range) ([]model.Hourly, error) {
	for _, id := range f.Nodes {
		h.mu.Lock()
		due := time.Since(h.rolled[id]) >= rollupEvery
		if due {
			h.rolled[id] = time.Now()
		}
		h.mu.Unlock()
		if !due {
			continue
		}
		if _, err := h.Store.Rollup(ctx, id); err != nil {
			h.mu.Lock()
			delete(h.rolled, id)
			h.mu.Unlock()
			return nil, err
		}
	}
	return h.Store.Hourly(ctx, f, r)
}
