package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
	"nuntius/internal/storage/records"
)

// MaxChecks limits the targets one agent measures at each interval.
const MaxChecks = 8

const oldHub = "this hub is older than v0.8 and cannot store measurements"

// checkTimeout includes the wait while other programs hold every check slot.
const checkTimeout = 2 * service.DefaultProfileTime

// runningCheck measures one target beside the loop, so that a slow or waiting
// check does not hold up observations and reports.
type runningCheck struct {
	name     string
	done     chan struct{}
	finished context.Context // ends with the check or with the agent
	report   model.CheckReport
	err      error
}

func (a *Agent) startCheck(ctx context.Context, name string) *runningCheck {
	finished, finish := context.WithCancel(ctx)
	check := &runningCheck{name: name, done: make(chan struct{}), finished: finished}
	go func() {
		defer finish()
		defer close(check.done)
		limited, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		check.report, check.err = a.Check(limited, name)
	}()
	return check
}

func (c *runningCheck) over() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// save waits for the check and queues its result. An unfinished one is not
// sent.
func (a *Agent) save(ctx context.Context, check *runningCheck) error {
	<-check.done
	name, report, err := check.name, check.report, check.err
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		var credentials Credentials
		if credentials, err = a.Store.Credentials(); err == nil {
			m := service.BuildMeasurement(credentials.NodeID, report)
			err = a.Store.enqueueEntry(ctx, m.ID, m, a.Now())
		}
	}
	if err != nil {
		return fmt.Errorf("check of %q: %w", name, err)
	}
	return nil
}

// checkRound is one pass over all targets.
type checkRound struct {
	next    int
	failed  []error
	last    error // of the last complete round
	started time.Time
	pause   time.Time
}

// start begins a round unless the last one is still running or ended recently.
func (r *checkRound) start(now time.Time, checks int) {
	if r.next == checks && !now.Before(r.pause) {
		*r = checkRound{started: now, last: r.last}
	}
}

func (r *checkRound) add(err error) {
	r.next++
	if err != nil {
		r.failed = append(r.failed, err)
	}
}

// finish keeps slow targets from being measured without a break: the pause is
// at least as long as the round was.
func (r *checkRound) finish(now time.Time) {
	r.pause, r.last = now.Add(now.Sub(r.started)), errors.Join(r.failed...)
}

func isMeasurement(key records.Key) bool {
	return strings.HasPrefix(key.ID, service.MeasurementIDPrefix+"-")
}

// resultsInOrder joins the two lists of an answer in the order of the batch.
func resultsInOrder(batch []records.Key, answer hubapi.ReportResponse) ([]hubapi.ReportResult, error) {
	observations, measurements := answer.Results, answer.MeasurementResults
	sent := 0
	for _, key := range batch {
		if isMeasurement(key) {
			sent++
		}
	}
	if len(measurements) == 0 {
		for range sent {
			measurements = append(measurements, hubapi.ReportResult{Status: hubapi.Rejected, Reason: oldHub})
		}
	}
	if len(measurements) != sent || len(observations) != len(batch)-sent {
		return nil, fmt.Errorf("hub confirmed %d of %d entries", len(answer.Results)+len(answer.MeasurementResults), len(batch))
	}
	out := make([]hubapi.ReportResult, len(batch))
	for i, key := range batch {
		from := &observations
		if isMeasurement(key) {
			from = &measurements
		}
		out[i], *from = (*from)[0], (*from)[1:]
	}
	return out, nil
}

// estimateClock bounds how far this clock runs ahead of the hub. The hub read
// its clock at some moment between sent and sent+took. The duration comes from
// the monotonic clock, so setting the clock meanwhile does not matter.
func estimateClock(sent time.Time, took time.Duration, received time.Time) model.ClockEstimate {
	low := sent.Sub(received)
	return model.ClockEstimate{
		OffsetMS: float64(low+took/2) / float64(time.Millisecond),
		ErrorMS:  float64(took-took/2) / float64(time.Millisecond),
	}
}
