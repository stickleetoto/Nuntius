package agent

import (
	"math"
	"testing"
	"time"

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
