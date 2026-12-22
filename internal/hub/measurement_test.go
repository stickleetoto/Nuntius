package hub

import (
	"encoding/json"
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
		{"slow request", &model.ClockEstimate{OffsetMS: 5 * second, ErrorMS: 100}, -10 * time.Second, true},
		{"clock was set back", &model.ClockEstimate{OffsetMS: 5 * second, ErrorMS: 100}, -time.Hour, false},
		{"clock was set forward", &model.ClockEstimate{OffsetMS: 5 * second, ErrorMS: 100}, time.Hour, false},
		{"negative error", &model.ClockEstimate{ErrorMS: -1}, 0, false},
		{"useless error", &model.ClockEstimate{ErrorMS: 60 * second}, 0, false},
	} {
		if got := plausibleClock(tt.claimed, tt.apparent); (got != nil) != tt.ok {
			t.Errorf("%s: %+v", tt.name, got)
		}
	}
}
