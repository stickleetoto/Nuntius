package hub

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
)

func measurement(t *testing.T, node string, at time.Time, dnsMS float64) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(service.BuildMeasurement(node, model.CheckReport{Profile: "nas", Host: "nas.example", StartedAt: at, Checks: []model.ProfileCheck{{
		Check: "dns", Status: model.CheckPass, DNS: &model.DNSComparison{Resolvers: []model.DNSResolverResult{{
			DNSResolver: model.DNSResolver{Address: "192.0.2.53", Source: model.ResolverSystem},
			Answers:     []model.DNSAnswer{{Type: model.DNSTypeA, Outcome: model.DNSAnswered, DurationMS: dnsMS}},
		}}},
	}}}))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (h *testHub) measure(d *testDevice, sent time.Time, clock *model.ClockEstimate, measurements ...json.RawMessage) (hubapi.ReportResponse, int) {
	h.t.Helper()
	var response hubapi.ReportResponse
	status, _ := post(h.t, d.client, "https://"+h.server.ReportAddr().String()+hubapi.PathReport,
		hubapi.ReportRequest{Protocol: hubapi.Protocol, SentAt: sent, IntervalSeconds: 300, Measurements: measurements, Clock: clock}, &response)
	return response, status
}

// The clock of the second device is an hour fast, and only its DNS is slow.
func TestCompareDevicesWithDifferentClocks(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 600, BytesPerMinute: 1 << 20, EnrollPerMinute: 60})
	for i, name := range []string{"desktop", "pi"} {
		id := service.NewID(service.NodeIDPrefix)
		d, status, _ := h.enroll(h.code(CodeOptions{Alias: name}), id)
		if status != http.StatusOK {
			t.Fatal(status)
		}
		skew := time.Duration(i) * time.Hour
		var batch []json.RawMessage
		start := time.Now().Add(-10 * time.Minute)
		for n := range 6 {
			batch = append(batch, measurement(t, id, start.Add(time.Duration(n)*time.Minute+skew), 5+float64(i)*100))
		}
		clock := &model.ClockEstimate{OffsetMS: float64(skew.Milliseconds()), ErrorMS: 50}
		for _, want := range []hubapi.ResultStatus{hubapi.Stored, hubapi.Duplicate} {
			response, status := h.measure(d, time.Now().Add(skew), clock, batch...)
			if status != http.StatusOK || len(response.MeasurementResults) != 6 || len(response.Results) != 0 {
				t.Fatalf("%d %+v", status, response)
			}
			for _, result := range response.MeasurementResults {
				if result.Status != want {
					t.Fatalf("%+v", result)
				}
			}
		}
	}
	got, err := Compare(ctx, h.store, "desktop", "pi", "NAS", time.Now().Add(-time.Hour))
	// The first and last points lie within the clock error of the edges.
	if err != nil || !got.Comparable || *got.Metrics[0].Difference.MedianMS != 100 || got.Metrics[0].A.Used != 4 {
		t.Fatalf("%v %+v", err, got)
	}
	for _, args := range [][3]string{{"desktop", "desktop", "nas"}, {"desktop", "other", "nas"}, {"desktop", "pi", "router"}} {
		if _, err := Compare(ctx, h.store, args[0], args[1], args[2], time.Time{}); err == nil {
			t.Error(args)
		}
	}
}

// The period of a comparison counts from the time of the measurement, also for
// results that waited in the queue. An estimate from before the clock was set
// is not stored.
func TestCompareUsesTheTimeOfTheMeasurement(t *testing.T) {
	h := startHub(t, Limits{RequestsPerMinute: 600, BytesPerMinute: 1 << 20, EnrollPerMinute: 60})
	for i, name := range []string{"desktop", "pi"} {
		id := service.NewID(service.NodeIDPrefix)
		d, _, _ := h.enroll(h.code(CodeOptions{Alias: name}), id)
		var old []json.RawMessage
		for n := range 6 {
			old = append(old, measurement(t, id, time.Now().Add(time.Duration(n-120)*time.Minute), 5))
		}
		h.measure(d, time.Now(), &model.ClockEstimate{ErrorMS: 50}, old...)
		if i == 1 {
			continue
		}
		h.measure(d, time.Now(), &model.ClockEstimate{OffsetMS: 3_600_000, ErrorMS: 50}, measurement(t, id, time.Now().Add(-time.Second), 5))
		stored, err := h.store.Measurements(ctx, id, 1)
		if err != nil || len(stored) != 1 || stored[0].Clock != nil {
			t.Errorf("%v %+v", err, stored)
		}
	}
	for since, want := range map[time.Duration]bool{3 * time.Hour: true, time.Hour: false} {
		if got, err := Compare(ctx, h.store, "desktop", "pi", "nas", time.Now().Add(-since)); err != nil || got.Comparable != want {
			t.Errorf("since %s: %v %+v", since, err, got)
		}
	}
}

func TestMeasurementsOfOthersAreRejected(t *testing.T) {
	h := startHub(t, Limits{})
	id := service.NewID(service.NodeIDPrefix)
	d, _, _ := h.enroll(h.code(CodeOptions{Alias: "desktop"}), id)
	good := measurement(t, id, time.Now(), 5)
	var changed model.Measurement
	if err := json.Unmarshal(good, &changed); err != nil {
		t.Fatal(err)
	}
	changed.Target = "changed"
	conflict, _ := json.Marshal(changed)
	response, status := h.measure(d, time.Now(), nil, good, measurement(t, service.NewID(service.NodeIDPrefix), time.Now(), 5), json.RawMessage(`{}`), conflict)
	if status != http.StatusOK || len(response.MeasurementResults) != 4 {
		t.Fatalf("%d %+v", status, response)
	}
	for i, want := range []hubapi.ResultStatus{hubapi.Stored, hubapi.Rejected, hubapi.Rejected, hubapi.Rejected} {
		if response.MeasurementResults[i].Status != want {
			t.Errorf("%d: %+v", i, response.MeasurementResults[i])
		}
	}
	if stored, err := h.store.Measurements(ctx, id, 0); err != nil || len(stored) != 1 || stored[0].Clock != nil {
		t.Fatalf("%v %+v", err, stored)
	}
}

func TestPlausibleClock(t *testing.T) {
	second := float64(1000)
	for _, tt := range []struct {
		name     string
		claimed  *model.ClockEstimate
		apparent time.Duration
		ok       bool
	}{
		{"none", nil, 0, false},
		{"exact", &model.ClockEstimate{OffsetMS: 5 * second, ErrorMS: 100}, 5 * time.Second, true},
		{"slow request", &model.ClockEstimate{OffsetMS: 5 * second, ErrorMS: 100}, time.Second, true},
		{"drift of 20 ppm over a day", &model.ClockEstimate{ErrorMS: 2}, 1700 * time.Millisecond, true},
		{"clock was set back by 30 s", &model.ClockEstimate{OffsetMS: 30 * second, ErrorMS: 2}, -5 * time.Millisecond, false},
		{"clock was set back", &model.ClockEstimate{OffsetMS: 5 * second, ErrorMS: 100}, -time.Hour, false},
		{"clock was set forward", &model.ClockEstimate{OffsetMS: 5 * second, ErrorMS: 100}, time.Hour, false},
		{"negative error", &model.ClockEstimate{ErrorMS: -1}, 0, false},
		{"useless error", &model.ClockEstimate{ErrorMS: 60 * second}, 0, false},
	} {
		got := plausibleClock(tt.claimed, tt.apparent)
		if (got != nil) != tt.ok {
			t.Errorf("%s: %+v", tt.name, got)
		}
		// The error always covers what this request shows.
		if got != nil && math.Abs(got.OffsetMS-float64(tt.apparent.Milliseconds())) > got.ErrorMS {
			t.Errorf("%s: %+v does not cover %s", tt.name, got, tt.apparent)
		}
	}
}

// A device measured while its clock was an hour fast, then the clock was
// corrected. After the first batch the new offset no longer fits those results:
// they would have been measured after they arrived.
func TestResultFromTheFutureGetsNoClock(t *testing.T) {
	h := startHub(t, Limits{})
	id := service.NewID(service.NodeIDPrefix)
	d, _, _ := h.enroll(h.code(CodeOptions{Alias: "pi"}), id)
	if _, status := h.measure(d, time.Now(), &model.ClockEstimate{ErrorMS: 50}, measurement(t, id, time.Now().Add(50*time.Minute), 5)); status != http.StatusOK {
		t.Fatal(status)
	}
	stored, err := h.store.Measurements(ctx, id, 0)
	if err != nil || len(stored) != 1 {
		t.Fatal(err, len(stored))
	}
	if stored[0].Clock != nil {
		t.Errorf("placed %s after its arrival", stored[0].Measurement.MeasuredAt.Sub(stored[0].ReceivedAt).Round(time.Minute))
	}
}
