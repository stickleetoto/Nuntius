package service

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

type channelSlots chan struct{}

func (c channelSlots) AcquireSlot(ctx context.Context) (func(), error) {
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestBudgetLimitsConcurrentMeasurements(t *testing.T) {
	var running, peak atomic.Int32
	enter := func() {
		now := running.Add(1)
		for old := peak.Load(); now > old && !peak.CompareAndSwap(old, now); old = peak.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		running.Add(-1)
	}
	budget := Budget{Slots: make(channelSlots, 2)}
	var wg sync.WaitGroup
	for i := range 9 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := PathService{Budget: budget, Probe: &fakePathProbe{onPing: enter, onTrace: enter}}
			var err error
			switch i % 3 {
			case 0:
				_, err = s.Ping(context.Background(), "192.0.2.1", 1, time.Second)
			case 1:
				_, err = s.Trace(context.Background(), "192.0.2.1", 1, time.Second)
			default: // must take one slot, not one per part
				_, err = s.Inspect(context.Background(), "192.0.2.1", 1, 1, time.Second)
			}
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if peak.Load() != 2 {
		t.Fatalf("%d measurements ran at once, want 2", peak.Load())
	}
}

func TestBudgetEndsMeasurement(t *testing.T) {
	probe := &fakePathProbe{ping: model.PingResult{Sent: 1, Received: 1}}
	s := PathService{Budget: Budget{MaxTime: 20 * time.Millisecond}, Probe: probe}
	probe.onPing = func() { time.Sleep(60 * time.Millisecond) }
	// As in v0.5, the finished ping stays in the report.
	got, err := s.Inspect(context.Background(), "192.0.2.1", 1, 1, time.Second)
	if err != nil || got.Ping == nil || got.Overall != "degraded" || len(got.Warnings) != 1 || probe.traceCalls != 0 {
		t.Fatalf("%v %+v, %d traces after the limit", err, got, probe.traceCalls)
	}
	probe.pingErr = context.DeadlineExceeded
	if _, err := s.Inspect(context.Background(), "192.0.2.1", 1, 1, time.Second); !errors.Is(err, context.DeadlineExceeded) || probe.traceCalls != 0 {
		t.Fatalf("%v, %d traces after the limit", err, probe.traceCalls)
	}
}

type deadlineProbe struct {
	fakePathProbe
	left time.Duration
}

func (p *deadlineProbe) Ping(ctx context.Context, address netip.Addr, count int, timeout time.Duration) (model.PingResult, error) {
	deadline, _ := ctx.Deadline()
	p.left = time.Until(deadline)
	return p.fakePathProbe.Ping(ctx, address, count, timeout)
}

func TestMeasurementsAlwaysHaveATimeLimit(t *testing.T) {
	probe := &deadlineProbe{}
	within := func(limit time.Duration) {
		t.Helper()
		if probe.left <= limit-time.Minute/2 || probe.left > limit {
			t.Errorf("the probe has %s, want about %s", probe.left, limit)
		}
	}
	for _, budget := range []Budget{{}, {MaxTime: time.Hour}} {
		PathService{Probe: probe, Budget: budget}.Ping(context.Background(), "192.0.2.1", 1, time.Second)
		within(10 * time.Minute)
	}
	s := newCheckService(&memoryChecks{targets: []model.TargetProfile{{Name: "web", Host: "192.0.2.1", Checks: []string{"ping"}}}}, nil, nil)
	s.Path.Probe = probe
	s.Run(context.Background(), "web")
	within(90 * time.Second)
}

type noSlots struct{}

func (noSlots) AcquireSlot(context.Context) (func(), error) { return nil, port.ErrNoSlots }

func TestReadOnlyHomeStillMeasures(t *testing.T) {
	var warned error
	probe := &fakePathProbe{}
	s := PathService{Probe: probe, Budget: Budget{Slots: noSlots{}, Warn: func(err error) { warned = err }}}
	if _, err := s.Ping(context.Background(), "192.0.2.1", 1, time.Second); err != nil || probe.pingCalls != 1 || !errors.Is(warned, port.ErrNoSlots) {
		t.Fatalf("%v, %d pings, warning %v", err, probe.pingCalls, warned)
	}
}

func TestBudgetStopsWaitingWithContext(t *testing.T) {
	slots := make(channelSlots, 1)
	slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	probe := &fakePathProbe{}
	if _, err := (PathService{Budget: Budget{Slots: slots}, Probe: probe}).Ping(ctx, "192.0.2.1", 1, time.Second); !errors.Is(err, context.DeadlineExceeded) || probe.pingCalls != 0 {
		t.Fatalf("%v, %d pings", err, probe.pingCalls)
	}
}
