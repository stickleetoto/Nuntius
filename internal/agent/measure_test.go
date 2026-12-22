package agent

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/hubapi"
	"nuntius/internal/storage/records"
)

func TestResultsInOrder(t *testing.T) {
	batch := []records.Key{{ID: "obs-1"}, {ID: "msr-1"}, {ID: "obs-2"}, {ID: "msr-2"}}
	stored, duplicate := hubapi.ReportResult{Status: hubapi.Stored}, hubapi.ReportResult{Status: hubapi.Duplicate}
	got, err := resultsInOrder(batch, hubapi.ReportResponse{Results: []hubapi.ReportResult{stored, stored}, MeasurementResults: []hubapi.ReportResult{duplicate, stored}})
	if err != nil || got[0] != stored || got[1] != duplicate || got[2] != stored || got[3] != stored {
		t.Fatal(got, err)
	}
	// An older hub knows nothing about measurements.
	got, err = resultsInOrder(batch, hubapi.ReportResponse{Results: []hubapi.ReportResult{stored, stored}})
	if err != nil || got[0] != stored || got[1].Status != hubapi.Rejected || got[1].Reason != oldHub {
		t.Fatal(got, err)
	}
	for _, bad := range []hubapi.ReportResponse{
		{},
		{Results: []hubapi.ReportResult{stored}},
		{Results: []hubapi.ReportResult{stored, stored}, MeasurementResults: []hubapi.ReportResult{stored}},
		{Results: []hubapi.ReportResult{stored, stored, stored}, MeasurementResults: []hubapi.ReportResult{stored, stored}},
	} {
		if _, err := resultsInOrder(batch, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// Whenever within the exchange the hub read its clock, the true offset lies
// inside the estimate.
func TestEstimateClockContainsTheOffset(t *testing.T) {
	sent, took := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), 400*time.Millisecond
	for _, offset := range []time.Duration{0, time.Hour, -3 * time.Second} {
		for _, after := range []time.Duration{0, 10 * time.Millisecond, took} {
			got := estimateClock(sent, took, sent.Add(after-offset))
			if math.Abs(got.OffsetMS-float64(offset.Milliseconds())) > got.ErrorMS || got.ErrorMS != 200 {
				t.Errorf("offset %s, hub after %s: %+v", offset, after, got)
			}
		}
	}
}

// Slow targets do not hold up observations or reports, a round does not overlap
// the next one, and a round is followed by a pause of the same length.
func TestSlowChecksDoNotHoldUpReports(t *testing.T) {
	var observations, results atomic.Int32
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		var request hubapi.ReportRequest
		json.NewDecoder(r.Body).Decode(&request)
		reply := hubapi.ReportResponse{Protocol: hubapi.Protocol, Results: []hubapi.ReportResult{}}
		for range request.Observations {
			observations.Add(1)
			reply.Results = append(reply.Results, hubapi.ReportResult{Status: hubapi.Stored})
		}
		for range request.Measurements {
			results.Add(1)
			reply.MeasurementResults = append(reply.MeasurementResults, hubapi.ReportResult{Status: hubapi.Stored})
		}
		answer(w, http.StatusOK, reply)
	})
	start := time.Now()
	now := start
	var checks []time.Duration
	d.agent.Checks = []string{"one", "two", "gone"}
	d.agent.Check = func(_ context.Context, name string) (model.CheckReport, error) {
		checks = append(checks, now.Sub(start))
		now = now.Add(80 * time.Second)
		if name == "gone" {
			return model.CheckReport{}, errors.New("no such target")
		}
		return model.CheckReport{Profile: name, Host: "192.0.2.1", StartedAt: now, Checks: []model.ProfileCheck{}}, nil
	}
	var captures []time.Duration
	capture := d.agent.Capture
	d.agent.Capture = func(ctx context.Context) (model.Observation, error) {
		captures = append(captures, now.Sub(start))
		return capture(ctx)
	}
	d.agent.clock = func() time.Time { return now }
	d.agent.sleep = func(_ context.Context, wait time.Duration) error {
		if now = now.Add(wait); now.Sub(start) > 20*time.Minute {
			return context.Canceled
		}
		return nil
	}
	if err := d.agent.Run(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(captures); i++ {
		if gap := captures[i] - captures[i-1]; gap > 2*time.Minute {
			t.Errorf("no observation for %s", gap)
		}
	}
	if len(checks) < 6 || len(checks)%3 != 0 {
		t.Fatal(checks)
	}
	for i := 3; i < len(checks); i += 3 {
		if pause := checks[i] - checks[i-1] - 80*time.Second; pause < 4*time.Minute {
			t.Errorf("only %s between two rounds", pause)
		}
	}
	status, err := d.agent.Store.Status(ctx)
	if err != nil || !strings.Contains(status.LastError, `check of "gone"`) {
		t.Fatalf("%v %+v", err, status)
	}
	if int(observations.Load()) < len(captures)-1 || int(results.Load()) != len(checks)*2/3 {
		t.Fatalf("hub has %d of %d observations and %d results of %d checks", observations.Load(), len(captures), results.Load(), len(checks))
	}
}
