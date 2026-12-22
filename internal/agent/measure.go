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

// measure runs the approved targets one after the other. One that fails does
// not stop the rest, and an unfinished one is not sent.
func (a *Agent) measure(ctx context.Context) error {
	var failed []error
	for _, name := range a.Checks {
		report, err := a.Check(ctx, name)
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
			failed = append(failed, fmt.Errorf("check of %q: %w", name, err))
		}
	}
	return errors.Join(failed...)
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
