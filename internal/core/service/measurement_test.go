package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

var measuredFrom = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func checkReport(at time.Time, dnsMS float64) model.CheckReport {
	silent := model.TraceHop{Hop: 2, TimedOut: true}
	return model.CheckReport{Version: 1, Profile: "home nas", Host: "nas.example", Family: model.IPv4, ResolvedIP: "192.0.2.80", StartedAt: at, Checks: []model.ProfileCheck{
		{Check: "dns", Status: model.CheckPass, DNS: &model.DNSComparison{Name: "nas.example", Resolvers: []model.DNSResolverResult{{
			DNSResolver: model.DNSResolver{Address: "192.0.2.53", Source: model.ResolverSystem},
			Answers:     []model.DNSAnswer{{Type: model.DNSTypeA, Outcome: model.DNSAnswered, DurationMS: dnsMS, Addresses: []string{"192.0.2.80"}}},
		}}}},
		{Check: "tcp:443", Status: model.CheckPass, TCP: &model.TCPResult{Address: "192.0.2.80", Port: 443, Connected: true, DurationMS: 4}},
		{Check: "ping", Status: model.CheckDegraded, Reason: model.ReasonPacketLoss, Ping: &model.PingResult{Target: "nas.example", Samples: []model.PingSample{
			{RTT: model.RTT{RTTMS: ptr(2.0)}, Status: model.ProbeReply}, {Status: model.ProbeNoReply},
			{Status: model.ProbeSendFailed, Error: "local detail"},
		}}},
		{Check: "trace", Status: model.CheckPass, Trace: &model.TraceResult{Reached: true, Hops: []model.TraceHop{{Hop: 1, Address: "192.0.2.1"}, silent, {Hop: 3, Address: "192.0.2.80"}}}},
	}}
}

func measuredSeries(t *testing.T, node string, shift time.Duration, dnsMS float64) []model.HubMeasurement {
	t.Helper()
	var out []model.HubMeasurement
	for i := range 6 {
		at := measuredFrom.Add(time.Duration(i) * time.Minute)
		data, err := json.Marshal(BuildMeasurement(node, checkReport(at.Add(shift), dnsMS)))
		if err != nil {
			t.Fatal(err)
		}
		m, err := DecodeMeasurement(data)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, model.HubMeasurement{ReceivedAt: at, Clock: &model.ClockEstimate{OffsetMS: float64(shift.Milliseconds()), ErrorMS: 20}, Measurement: m})
	}
	return out
}

func TestMeasurementLeavesAddressesOut(t *testing.T) {
	data, err := json.Marshal(BuildMeasurement(NewID(NodeIDPrefix), checkReport(measuredFrom, 5)))
	if err != nil {
		t.Fatal(err)
	}
	if text := string(data); strings.Contains(text, "192.0.2") || strings.Contains(text, "local detail") {
		t.Fatal(text)
	}
}

// One device has slow DNS and a clock that is ten minutes fast. Only the DNS
// time may differ, and the silent hop is no failure.
func TestCompareTargetShowsSlowDNS(t *testing.T) {
	a, b := model.Node{ID: NewID(NodeIDPrefix), Alias: "desktop"}, model.Node{ID: NewID(NodeIDPrefix), Alias: "pi"}
	got := CompareTarget("home nas", measuredFrom, a, b, measuredSeries(t, a.ID, 0, 5), measuredSeries(t, b.ID, 10*time.Minute, 105))
	if !got.Comparable || got.Host != "nas.example" || len(got.Metrics) != 3 {
		t.Fatalf("%+v", got)
	}
	for _, metric := range got.Metrics {
		want := 0.0
		if metric.Metric == "dns:A" {
			want = 100
		}
		if metric.Difference == nil || *metric.Difference.MedianMS != want || metric.ClockError != 40*time.Millisecond {
			t.Fatalf("%+v", metric)
		}
	}
	if got.B.Trace == nil || *got.B.Trace != (model.MeasuredTrace{Hops: 3, Silent: 1, Reached: true}) || got.B.Outcomes["trace: pass"] != 6 {
		t.Fatalf("%+v", got.B)
	}
}

func TestCompareTargetRefuses(t *testing.T) {
	a, b := model.Node{ID: NewID(NodeIDPrefix)}, model.Node{ID: NewID(NodeIDPrefix)}
	left := measuredSeries(t, a.ID, 0, 5)
	unknown, other, later := measuredSeries(t, b.ID, 0, 5), measuredSeries(t, b.ID, 0, 5), measuredSeries(t, b.ID, 0, 5)
	for i := range left {
		unknown[i].Clock = nil
		other[i].Measurement.Host = "other.example"
		later[i].Measurement.MeasuredAt = later[i].Measurement.MeasuredAt.Add(time.Hour)
	}
	for reason, right := range map[string][]model.HubMeasurement{
		model.SeriesNoData: nil, model.SeriesClockUnknown: unknown, model.SeriesDifferentHosts: other, model.SeriesNoOverlap: later,
	} {
		got := CompareTarget("home nas", measuredFrom, a, b, left, right)
		if got.Comparable || got.Reason != reason {
			t.Errorf("%s: %+v", reason, got)
		}
		for _, metric := range got.Metrics {
			if metric.Difference != nil {
				t.Errorf("%s: %+v", reason, metric)
			}
		}
	}
}

func TestDecodeMeasurementRefuses(t *testing.T) {
	good, err := json.Marshal(BuildMeasurement(NewID(NodeIDPrefix), checkReport(measuredFrom, 5)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeMeasurement(good); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{`"schema_version":1`, `"schema_version":2`}, {`"msr-`, `"obs-`}, {`"node-`, `"msr-`}, {`"home nas"`, `""`}, {`"home nas"`, `"a\u001b[2J"`},
		{`"nas.example"`, `"http://nas"`}, {`"tcp:443"`, `"tcp:0"`}, {`"tcp:443"`, `"exec"`}, {`"tcp_ms":4`, `"tcp_ms":-1`}, {`"tcp_ms":4`, `"tcp_ms":1e300`},
		{`"packet_loss"`, `"see http://x"`}, {`"answered"`, `"maybe"`}, {`"silent_hops":1`, `"silent_hops":9`}, {`"lost":1`, `"lost":-1`}, {`"target":`, `"extra":1,"target":`},
		{`"source":"system"`, `"source":"192.0.2.53"`},
	} {
		if !strings.Contains(string(good), change[0]) {
			t.Fatalf("%s is not in the measurement", change[0])
		}
		if _, err := DecodeMeasurement([]byte(strings.Replace(string(good), change[0], change[1], 1))); err == nil {
			t.Errorf("accepted %s", change[1])
		}
	}
	if _, err := DecodeMeasurement(append(good, make([]byte, maxMeasurementBytes)...)); err == nil {
		t.Error("accepted a large measurement")
	}
}

func TestDeviceSeriesCountOnlyWhatWasMeasured(t *testing.T) {
	start := time.Unix(1_000_000, 0)
	measure := func(minute int, errorMS float64, checks ...model.MeasuredCheck) model.HubMeasurement {
		return model.HubMeasurement{Clock: &model.ClockEstimate{ErrorMS: errorMS}, Measurement: model.Measurement{MeasuredAt: start.Add(time.Duration(minute) * time.Minute), Checks: checks}}
	}
	dns := func(outcome model.DNSOutcome) model.MeasuredCheck {
		return model.MeasuredCheck{Check: model.TargetCheckDNS, Status: model.CheckPass, DNS: []model.MeasuredDNS{{Type: model.DNSTypeA, Outcome: outcome, Source: model.ResolverSystem, DurationMS: 2000}}}
	}
	tcp := func(status model.CheckStatus, reason string) model.MeasuredCheck {
		return model.MeasuredCheck{Check: "tcp:443", Status: status, Reason: reason}
	}
	_, series := summarizeDevice(model.Node{}, []model.HubMeasurement{
		measure(0, 5, dns(model.DNSAnswered), tcp(model.CheckFail, model.ReasonTimeout)),
		measure(1, 900, dns(model.DNSTimeout), tcp(model.CheckFail, model.ReasonNotResolved)),
		measure(2, 5, dns(model.DNSTimeout), tcp(model.CheckFail, model.ReasonNoFamily)),
	}, false)
	names := series["dns:A"]
	if len(names.Points) != 3 || names.Points[0].RTTMS == nil || names.Points[1].RTTMS != nil {
		t.Fatalf("a timeout has no duration, only a loss: %+v", names.Points)
	}
	if *names.ClockError != 900*time.Millisecond {
		t.Fatalf("the clock error is %v, not the largest one", *names.ClockError)
	}
	if points := series["tcp:443"].Points; len(points) != 1 || points[0].RTTMS != nil {
		t.Fatalf("a name that did not resolve is no lost connection: %+v", points)
	}
}

func repeated(n int, from time.Time, step time.Duration, family model.AddressFamily, checks func(i int) []model.MeasuredCheck) (out []model.HubMeasurement) {
	for i := range n {
		at := from.Add(time.Duration(i) * step)
		out = append(out, model.HubMeasurement{ReceivedAt: at, Clock: &model.ClockEstimate{ErrorMS: 20}, Measurement: model.Measurement{Target: "nas", Host: "nas.example", Family: family, MeasuredAt: at, Checks: checks(i)}})
	}
	return out
}

func dnsResult(outcome model.DNSOutcome, ms float64) func(int) []model.MeasuredCheck {
	return func(int) []model.MeasuredCheck {
		return []model.MeasuredCheck{{Check: "dns", Status: model.CheckPass, DNS: []model.MeasuredDNS{{Source: model.ResolverSystem, Type: model.DNSTypeA, Outcome: outcome, DurationMS: ms}}}}
	}
}

var deviceA, deviceB = model.Node{ID: "node-a", Alias: "desktop"}, model.Node{ID: "node-b", Alias: "pi"}

// A resolver that refuses at once must not look faster than one that answers.
func TestFailedDNSAnswersAreNotRanked(t *testing.T) {
	for _, outcome := range []model.DNSOutcome{model.DNSRefused, model.DNSServFail, model.DNSOtherCode} {
		got := CompareTarget("nas", measuredFrom, deviceA, deviceB, repeated(8, measuredFrom, time.Minute, "", dnsResult(model.DNSAnswered, 20)), repeated(8, measuredFrom, time.Minute, "", dnsResult(outcome, 1)))
		if d := got.Metrics[0].Difference; d != nil && d.Lower == deviceB.ID {
			t.Errorf("%s: the failing device has the lower median (%+.0f ms) and loss %+.0f", outcome, *d.MedianMS, d.LossPercent)
		}
	}
}

// DNS times do not depend on the family that ping used afterwards.
func TestDNSComparedAcrossAddressFamilies(t *testing.T) {
	got := CompareTarget("nas", measuredFrom, deviceA, deviceB, repeated(8, measuredFrom, time.Minute, model.IPv4, dnsResult(model.DNSAnswered, 5)), repeated(8, measuredFrom, time.Minute, model.IPv6, dnsResult(model.DNSAnswered, 105)))
	if len(got.Metrics) == 0 || got.Metrics[0].Difference == nil {
		t.Errorf("no DNS comparison: reason %s", got.Reason)
	}
}

// A measured in the first and last minutes and B only in the middle.
func TestInterleavedBurstsAreNotCompared(t *testing.T) {
	points := func(rtt float64, bursts ...[2]int) (out []model.SeriesPoint) {
		for _, b := range bursts {
			for i := range b[1] {
				out = append(out, model.SeriesPoint{At: measuredFrom.Add(time.Duration(b[0])*time.Minute + time.Duration(i)*time.Second), RTTMS: &rtt})
			}
		}
		return out
	}
	zero := time.Duration(0)
	got := CompareSeries(model.DeviceSeries{NodeID: "a", ClockError: &zero, Points: points(10, [2]int{0, 20}, [2]int{120, 20})},
		model.DeviceSeries{NodeID: "b", ClockError: &zero, Points: points(50, [2]int{0, 1}, [2]int{60, 40}, [2]int{121, 1})})
	if got.Comparable {
		t.Errorf("compared %d and %d samples, although all but one sample of b are about an hour from any sample of a: %+v", got.A.Used, got.B.Used, *got.Difference)
	}
}

// Total loss on one device is the clearest difference there is.
func TestTotalLossIsShown(t *testing.T) {
	ping := func(m model.MeasuredPing) func(int) []model.MeasuredCheck {
		return func(int) []model.MeasuredCheck {
			return []model.MeasuredCheck{{Check: "ping", Status: model.CheckPass, Ping: &m}}
		}
	}
	got := CompareTarget("nas", measuredFrom, deviceA, deviceB, repeated(8, measuredFrom, time.Minute, model.IPv4, ping(model.MeasuredPing{RTTMS: []float64{1, 1, 1, 1}})), repeated(8, measuredFrom, time.Minute, model.IPv4, ping(model.MeasuredPing{RTTMS: []float64{}, Lost: 4})))
	if m := got.Metrics[0]; m.Reason == model.SeriesTooFewSamples {
		t.Errorf("reason %s with %d and %d probes", m.Reason, m.A.Used, m.B.Used)
	}
}

// One result may not hold thousands of values.
func TestMeasurementRefusesRepeatedChecks(t *testing.T) {
	m := BuildMeasurement(NewID(NodeIDPrefix), checkReport(measuredFrom, 5))
	m.Checks = nil
	for range maxTargetChecks {
		m.Checks = append(m.Checks, model.MeasuredCheck{Check: "ping", Status: model.CheckPass, Ping: &model.MeasuredPing{RTTMS: make([]float64, maxMeasuredPings)}})
	}
	data, _ := json.Marshal(m)
	if _, err := DecodeMeasurement(data); err == nil {
		t.Errorf("accepted %d values in %d bytes", maxTargetChecks*maxMeasuredPings, len(data))
	}
}

// What a device builds must always be accepted, or results are lost.
func TestEveryReasonAndOutcomeRoundTrips(t *testing.T) {
	for _, reason := range measuredReasons {
		for _, outcome := range measuredOutcomes {
			r := checkReport(measuredFrom, 5)
			r.Checks[0].Reason, r.Checks[0].DNS.Resolvers[0].Answers[0].Outcome = reason, outcome
			data, _ := json.Marshal(BuildMeasurement(NewID(NodeIDPrefix), r))
			if _, err := DecodeMeasurement(data); err != nil {
				t.Errorf("%s %s: %v", reason, outcome, err)
			}
		}
	}
}

// Times to IPv4 and IPv6 addresses differ for reasons of their own.
func TestAddressFamiliesStayApart(t *testing.T) {
	ping := func(int) []model.MeasuredCheck {
		return []model.MeasuredCheck{{Check: "ping", Status: model.CheckPass, Ping: &model.MeasuredPing{RTTMS: []float64{1, 1}}}}
	}
	both := append(repeated(8, measuredFrom, time.Minute, model.IPv4, ping), repeated(8, measuredFrom, time.Minute, model.IPv6, ping)...)
	got := CompareTarget("nas", measuredFrom, deviceA, deviceB, repeated(8, measuredFrom, time.Minute, model.IPv4, ping), both)
	if len(got.Metrics) != 2 || got.Metrics[0].Metric != "ping (ipv4)" || !got.Metrics[0].Comparable || got.Metrics[1].Metric != "ping (ipv6)" || got.Metrics[1].Reason != model.SeriesNoData {
		t.Fatalf("%+v", got.Metrics)
	}
}

// A result without a known clock could lie outside the common time.
func TestResultsWithoutClockAreLeftOut(t *testing.T) {
	right := repeated(8, measuredFrom, time.Minute, "", dnsResult(model.DNSAnswered, 5))
	right[3].Clock = nil
	got := CompareTarget("nas", measuredFrom, deviceA, deviceB, repeated(8, measuredFrom, time.Minute, "", dnsResult(model.DNSAnswered, 5)), right)
	if len(got.Metrics) != 1 || !got.Metrics[0].Comparable || got.Metrics[0].B.Used != got.Metrics[0].A.Used-1 {
		t.Fatalf("%+v", got.Metrics)
	}
}
