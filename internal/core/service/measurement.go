package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
)

const (
	MeasurementVersion  = 1
	MeasurementIDPrefix = "msr"

	maxMeasurementBytes = 32 << 10

	// What one check can produce at most.
	maxMeasuredDNS   = maxResolvers * 2
	maxMeasuredPings = DefaultPingCount
)

// BuildMeasurement copies the fields that may leave the device. New fields of a
// CheckReport therefore stay local until they are added here.
func BuildMeasurement(nodeID string, report model.CheckReport) model.Measurement {
	out := model.Measurement{
		Version: MeasurementVersion, ID: NewID(MeasurementIDPrefix), NodeID: nodeID,
		Target: report.Profile, Host: report.Host, Family: report.Family, MeasuredAt: report.StartedAt.UTC(), Checks: []model.MeasuredCheck{},
	}
	for _, check := range report.Checks {
		measured := model.MeasuredCheck{Check: check.Check, Status: check.Status, Reason: check.Reason}
		if check.DNS != nil {
			for _, resolver := range check.DNS.Resolvers {
				for _, answer := range resolver.Answers {
					measured.DNS = append(measured.DNS, model.MeasuredDNS{Source: resolver.Source, Type: answer.Type, Outcome: answer.Outcome, DurationMS: answer.DurationMS})
				}
			}
		}
		if check.TCP != nil && check.TCP.Connected {
			measured.TCPMS = &check.TCP.DurationMS
		}
		if check.Ping != nil {
			measured.Ping = &model.MeasuredPing{RTTMS: []float64{}}
			for _, sample := range check.Ping.Samples {
				switch {
				case sample.RTTMS != nil:
					measured.Ping.RTTMS = append(measured.Ping.RTTMS, *sample.RTTMS)
				case sample.Status == model.ProbeNoReply || sample.Status == model.ProbeICMPError:
					measured.Ping.Lost++
				}
			}
		}
		if check.Trace != nil {
			measured.Trace = &model.MeasuredTrace{Hops: len(check.Trace.Hops), Reached: check.Trace.Reached}
			for _, hop := range check.Trace.Hops {
				if hop.Address == "" {
					measured.Trace.Silent++
				}
			}
		}
		out.Checks = append(out.Checks, measured)
	}
	return out
}

// DecodeMeasurement checks everything a device sent, because the hub shows and
// computes with these values.
func DecodeMeasurement(data []byte) (model.Measurement, error) {
	var m model.Measurement
	if len(data) > maxMeasurementBytes {
		return m, errors.New("measurement is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&m); err != nil {
		return m, errors.New("measurement is not valid")
	}
	switch {
	case m.Version != MeasurementVersion:
		return m, fmt.Errorf("measurement version %d is not supported", m.Version)
	case !ValidID(MeasurementIDPrefix, m.ID) || !ValidID(NodeIDPrefix, m.NodeID):
		return m, errors.New("measurement has an invalid ID")
	case m.MeasuredAt.IsZero() || m.MeasuredAt.Year() > 9999:
		return m, errors.New("measurement has no valid time")
	case m.Family != "" && m.Family != model.IPv4 && m.Family != model.IPv6:
		return m, errors.New("measurement has an unknown address family")
	case len(m.Checks) == 0 || len(m.Checks) > maxTargetChecks:
		return m, errors.New("measurement has too few or too many checks")
	}
	if err := validLabel("target", m.Target); err != nil {
		return m, err
	}
	if m.Target == "" {
		return m, errors.New("measurement names no target")
	}
	if _, err := ValidateHost(m.Host); err != nil {
		return m, errors.New("measurement has an invalid host")
	}
	for i, check := range m.Checks {
		if err := validMeasuredCheck(check); err != nil {
			return m, err
		}
		if slices.ContainsFunc(m.Checks[:i], func(earlier model.MeasuredCheck) bool { return earlier.Check == check.Check }) {
			return m, errors.New("measurement repeats a check")
		}
	}
	return m, nil
}

var (
	measuredStatuses = []model.CheckStatus{model.CheckPass, model.CheckFail, model.CheckSkipped, model.CheckDegraded}
	measuredOutcomes = []model.DNSOutcome{model.DNSAnswered, model.DNSEmpty, model.DNSNoName, model.DNSServFail, model.DNSRefused, model.DNSOtherCode, model.DNSTimeout, model.DNSUnreachable, model.DNSTruncated, model.DNSMalformed}
	measuredReasons  = []string{"", model.ReasonNoReply, model.ReasonPacketLoss, model.ReasonUnparsed, model.ReasonNotReached, model.ReasonRefused, model.ReasonTimeout, model.ReasonUnreachable, model.ReasonResolversVary, model.ReasonPartialAnswer, model.ReasonNoAnswer, model.ReasonBadAddress, model.ReasonNotResolved, model.ReasonNoFamily, model.ReasonTimeLimit, model.ReasonCancelled, model.ReasonProbeFailed}
)

func validMeasuredCheck(c model.MeasuredCheck) error {
	if normalized, err := normalizeChecks([]string{c.Check}); err != nil || normalized[0] != c.Check {
		return errors.New("measurement has an unknown check")
	}
	if !slices.Contains(measuredStatuses, c.Status) || !slices.Contains(measuredReasons, c.Reason) {
		return errors.New("measurement has an unknown status or reason")
	}
	values := []float64{}
	for _, answer := range c.DNS {
		if answer.Type != model.DNSTypeA && answer.Type != model.DNSTypeAAAA || !slices.Contains(measuredOutcomes, answer.Outcome) || answer.Source != model.ResolverSystem && answer.Source != model.ResolverApproved {
			return errors.New("measurement has an unknown DNS result")
		}
		values = append(values, answer.DurationMS)
	}
	if c.TCPMS != nil {
		values = append(values, *c.TCPMS)
	}
	if c.Ping != nil {
		values = append(values, c.Ping.RTTMS...)
		if c.Ping.Lost < 0 || c.Ping.Lost > maxMeasuredPings || len(c.Ping.RTTMS)+c.Ping.Lost > maxMeasuredPings {
			return errors.New("measurement has an invalid count")
		}
	}
	if t := c.Trace; t != nil && (t.Hops < 0 || t.Hops > 255 || t.Silent < 0 || t.Silent > t.Hops) {
		return errors.New("measurement has an invalid count")
	}
	if len(c.DNS) > maxMeasuredDNS || slices.ContainsFunc(values, func(v float64) bool { return v < 0 || math.IsNaN(v) || v > float64(time.Hour/time.Millisecond) }) {
		return errors.New("measurement has invalid times")
	}
	return nil
}

// CompareTarget compares stored measurements of one target from two devices.
// Each metric uses only the time in which both devices measured.
func CompareTarget(target string, since time.Time, a, b model.Node, measuredA, measuredB []model.HubMeasurement) model.TargetComparison {
	out := model.TargetComparison{Target: target, Since: since.UTC(), Metrics: []model.DeviceMetric{}}
	families := map[model.AddressFamily]bool{}
	hosts := map[string]bool{}
	for _, m := range slices.Concat(measuredA, measuredB) {
		out.Host = m.Measurement.Host
		hosts[strings.ToLower(out.Host)] = true
		if m.Measurement.Family != "" { // empty when the name did not resolve
			families[m.Measurement.Family] = true
		}
	}
	var seriesA, seriesB map[string]model.DeviceSeries
	out.A, seriesA = summarizeDevice(a, measuredA, len(families) > 1)
	out.B, seriesB = summarizeDevice(b, measuredB, len(families) > 1)
	switch {
	case len(measuredA) == 0 || len(measuredB) == 0:
		out.Host, out.Reason = "", model.SeriesNoData
		return out
	case len(hosts) > 1:
		out.Host, out.Reason = "", model.SeriesDifferentHosts
		return out
	}
	names := []string{}
	for name := range seriesA {
		names = append(names, name)
	}
	for name := range seriesB {
		if _, both := seriesA[name]; !both {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		left, right := seriesA[name], seriesB[name]
		left.NodeID, right.NodeID = a.ID, b.ID
		metric := model.DeviceMetric{Metric: name, SeriesComparison: CompareSeries(left, right)}
		out.Comparable = out.Comparable || metric.Comparable
		out.Metrics = append(out.Metrics, metric)
	}
	if !out.Comparable {
		out.Reason = model.SeriesNoData
		if len(out.Metrics) > 0 {
			out.Reason = out.Metrics[0].Reason
		}
	}
	return out
}

// summarizeDevice moves every point to the clock of the hub with the offset
// known at its delivery. The largest error covers the whole series. Points
// without a known offset cannot be placed in time, so they are left out as long
// as others exist. With byFamily, times to IPv4 and IPv6 addresses stay apart.
func summarizeDevice(node model.Node, measured []model.HubMeasurement, byFamily bool) (model.DeviceTargetSide, map[string]model.DeviceSeries) {
	side := model.DeviceTargetSide{NodeID: node.ID, Alias: node.Alias, Measurements: len(measured), Outcomes: map[string]int{}}
	series := map[string]model.DeviceSeries{}
	placed := slices.ContainsFunc(measured, func(m model.HubMeasurement) bool { return m.Clock != nil })
	var newest time.Time
	for _, m := range measured {
		at := m.Measurement.MeasuredAt
		var clockError *time.Duration
		if m.Clock != nil {
			at = MeasuredAt(m)
			e := milliseconds(m.Clock.ErrorMS)
			clockError = &e
		}
		add := func(metric string, value *float64) {
			if m.Clock == nil && placed {
				return
			}
			s := series[metric]
			s.Points = append(s.Points, model.SeriesPoint{At: at, RTTMS: value})
			if clockError != nil && (s.ClockError == nil || *clockError > *s.ClockError) {
				s.ClockError = clockError
			}
			series[metric] = s
		}
		connection := func(metric string) string {
			if byFamily && m.Measurement.Family != "" {
				metric += " (" + string(m.Measurement.Family) + ")"
			}
			return metric
		}
		for _, check := range m.Measurement.Checks {
			outcome := check.Check + ": " + string(check.Status)
			if check.Reason != "" {
				outcome += " (" + check.Reason + ")"
			}
			side.Outcomes[outcome]++
			for _, answer := range check.DNS {
				// A quick refusal must not look faster than an answer.
				var value *float64
				switch answer.Outcome {
				case model.DNSAnswered, model.DNSEmpty, model.DNSNoName:
					value = &answer.DurationMS
				}
				metric := "dns:" + string(answer.Type)
				if answer.Source != model.ResolverSystem {
					metric += " (" + answer.Source + ")"
				}
				add(metric, value)
			}
			if strings.HasPrefix(check.Check, model.TargetCheckTCPPrefix) && check.Status != model.CheckSkipped && check.Reason != model.ReasonNotResolved && check.Reason != model.ReasonNoFamily && check.Reason != model.ReasonBadAddress {
				add(connection(check.Check), check.TCPMS)
			}
			if check.Ping != nil {
				for _, rtt := range check.Ping.RTTMS {
					add(connection(model.TargetCheckPing), &rtt)
				}
				for range check.Ping.Lost {
					add(connection(model.TargetCheckPing), nil)
				}
			}
			if check.Trace != nil && m.Measurement.MeasuredAt.After(newest) {
				newest, side.Trace = m.Measurement.MeasuredAt, check.Trace
			}
		}
	}
	return side, series
}

// MeasuredAt returns the time of a result on the clock of the hub, or its
// arrival when the offset is unknown.
func MeasuredAt(m model.HubMeasurement) time.Time {
	if m.Clock == nil {
		return m.ReceivedAt
	}
	return m.Measurement.MeasuredAt.Add(-milliseconds(m.Clock.OffsetMS))
}

func milliseconds(value float64) time.Duration {
	return time.Duration(value * float64(time.Millisecond))
}
