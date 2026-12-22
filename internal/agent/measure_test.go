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
	"nuntius/internal/core/service"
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

// The loop sends a finished round without an observation. A v0.7 hub counts
// only observations and refuses that report as a whole.
func TestOldHubIsNamedForMeasurementsAlone(t *testing.T) {
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		var request hubapi.ReportRequest
		json.NewDecoder(r.Body).Decode(&request)
		if len(request.Observations) == 0 {
			answer(w, http.StatusBadRequest, hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: hubapi.CodeInvalid, Message: "a report needs sent_at and 1 to 20 observations"})
			return
		}
		t.Error("unexpected observation")
	})
	m := service.BuildMeasurement(d.id, model.CheckReport{Profile: "nas", Host: "127.0.0.1", StartedAt: time.Now()})
	if err := d.agent.Store.enqueueEntry(ctx, m.ID, m, time.Now()); err != nil {
		t.Fatal(err)
	}
	release, err := d.agent.prepare(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := d.agent.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	d.agent.finish(nil)
	status, err := d.agent.Store.Status(ctx)
	if err != nil || status.Rejected != 1 || status.LastRejection != oldHub {
		t.Errorf("%v %d rejected, reason %q", err, status.Rejected, status.LastRejection)
	}
}

// All check slots can be busy with other programs. Observing and reporting must
// go on meanwhile, or the hub shows a healthy device as offline.
func TestBlockedCheckDoesNotStopReports(t *testing.T) {
	var reports atomic.Int32
	d := fakeHub(t, 24*time.Hour, func(w http.ResponseWriter, r *http.Request) {
		var request hubapi.ReportRequest
		json.NewDecoder(r.Body).Decode(&request)
		reply := hubapi.ReportResponse{Protocol: hubapi.Protocol, Results: []hubapi.ReportResult{}}
		for range request.Observations {
			reports.Add(1)
			reply.Results = append(reply.Results, hubapi.ReportResult{Status: hubapi.Stored})
		}
		answer(w, http.StatusOK, reply)
	})
	d.agent.Checks = []string{"nas"}
	d.agent.Check = func(ctx context.Context, _ string) (model.CheckReport, error) {
		<-ctx.Done() // as CheckService.Run while it waits for a slot
		return model.CheckReport{}, ctx.Err()
	}
	limited, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := d.agent.Run(limited, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if n := reports.Load(); n < 5 {
		t.Errorf("%d reports in 4 s at an interval of 200 ms", n)
	}
}

// Slow targets do not hold up observations or reports, checks do not overlap,
// and a round is followed by a pause of the same length.
func TestSlowChecksDoNotHoldUpReports(t *testing.T) {
	const length, interval, total = 250 * time.Millisecond, 100 * time.Millisecond, 4 * time.Second
	var observations, results, running atomic.Int32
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
	var starts, ends []time.Time // written by one check at a time
	d.agent.Checks = []string{"one", "two", "gone"}
	d.agent.Check = func(ctx context.Context, name string) (model.CheckReport, error) {
		if running.Add(1) != 1 {
			t.Error("two checks at the same time")
		}
		defer running.Add(-1)
		starts = append(starts, time.Now())
		err := sleep(ctx, length)
		if err != nil {
			return model.CheckReport{}, err
		}
		ends = append(ends, time.Now())
		if name == "gone" {
			return model.CheckReport{}, errors.New("no such target")
		}
		return model.CheckReport{Profile: name, Host: "192.0.2.1", StartedAt: time.Now(), Checks: []model.ProfileCheck{}}, nil
	}
	limited, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	if err := d.agent.Run(limited, interval); err != nil {
		t.Fatal(err)
	}
	if running.Load() != 0 {
		t.Error("the agent ended before its check")
	}
	if n := int(observations.Load()); n < int(total/interval)/3 {
		t.Errorf("only %d observations reached the hub", n)
	}
	if len(ends) < 6 {
		t.Fatalf("only %d checks", len(ends))
	}
	for i := 3; i < len(starts); i += 3 {
		if pause := starts[i].Sub(ends[i-1]); pause < 3*length {
			t.Errorf("only %s between two rounds", pause)
		}
	}
	if n := int(results.Load()); n < 4 {
		t.Errorf("only %d results reached the hub", n)
	}
	status, err := d.agent.Store.Status(ctx)
	if err != nil || !strings.Contains(status.LastError, `check of "gone"`) {
		t.Fatalf("%v %+v", err, status)
	}
}
