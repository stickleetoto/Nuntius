package service

import (
	"math"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

var base = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

// device measures once per second from start. A negative value is a lost probe.
func measured(id string, start time.Duration, offset, clockError time.Duration, rtts ...float64) model.DeviceSeries {
	out := model.DeviceSeries{NodeID: id, ClockOffset: offset, ClockError: &clockError}
	for i, rtt := range rtts {
		point := model.SeriesPoint{At: base.Add(start + offset + time.Duration(i)*time.Second)}
		if rtt >= 0 {
			point.RTTMS = &rtt
		}
		out.Points = append(out.Points, point)
	}
	return out
}

func flat(value float64, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = value
	}
	return out
}

func TestSeriesUseCommonTimeOnly(t *testing.T) {
	// B is slow only before A started. Its clock runs 40 minutes ahead.
	a := measured("a", 10*time.Second, 0, 0, flat(10, 20)...)
	b := measured("b", 0, 40*time.Minute, 0, append(flat(900, 10), flat(14, 10)...)...)
	got := CompareSeries(a, b)
	if !got.Comparable || got.Difference == nil || *got.Difference.MedianMS != 4 || got.Difference.Lower != "a" {
		t.Fatalf("%+v %+v", got, got.Difference)
	}
	if !got.From.Equal(base.Add(10*time.Second)) || !got.To.Equal(base.Add(19*time.Second)) || got.A.Used != 10 || got.B.Used != 10 {
		t.Fatalf("%s to %s, %d and %d", got.From, got.To, got.A.Used, got.B.Used)
	}
}

func TestClockErrorShrinksCommonTime(t *testing.T) {
	a := measured("a", 0, 0, time.Second, flat(10, 20)...)
	b := measured("b", 0, 0, 2*time.Second, flat(10, 20)...)
	got := CompareSeries(a, b)
	if !got.Comparable || got.ClockError != 3*time.Second || got.A.Used != 14 || got.Difference.Lower != "" {
		t.Fatalf("%+v", got)
	}
	// With a larger error the same data proves no common period any more.
	b = measured("b", 0, 0, 10*time.Second, flat(10, 20)...)
	if got := CompareSeries(a, b); got.Comparable || got.Reason != model.SeriesNoOverlap || got.Difference != nil {
		t.Fatalf("%+v", got)
	}
}

func TestSeriesWithoutBasisHaveNoDifference(t *testing.T) {
	full := measured("a", 0, 0, 0, flat(10, 20)...)
	noClock := measured("b", 0, 0, 0, flat(1, 20)...)
	noClock.ClockError = nil
	gap := measured("b", 0, 0, 0, append(append(flat(1, 1), flat(-1, 18)...), 1)...)
	for reason, b := range map[string]model.DeviceSeries{
		model.SeriesNoOverlap:     measured("b", time.Hour, 0, 0, flat(1, 20)...),
		model.SeriesNoData:        {NodeID: "b"},
		model.SeriesClockUnknown:  noClock,
		model.SeriesTooFewSamples: measured("b", 0, 0, 0, 1, 1),
		model.SeriesInvalid:       measured("b", 0, 0, 0, math.NaN(), 1, 2, math.Inf(1)),
	} {
		for _, got := range []model.SeriesComparison{CompareSeries(full, b), CompareSeries(b, full)} {
			if got.Comparable || got.Difference != nil || got.Reason != reason {
				t.Errorf("%s: %+v", reason, got)
			}
		}
	}
	// Losing nearly every probe is the clearest difference there is.
	if got := CompareSeries(full, gap); !got.Comparable || got.Difference.MedianMS != nil || got.Difference.LossPercent != 90 || got.Difference.Lower != "" {
		t.Errorf("%+v", got)
	}
}

func TestMostlySeparateSeriesAreNotCompared(t *testing.T) {
	start := time.Unix(1_000_000, 0)
	series := func(id string, minutes ...int) model.DeviceSeries {
		none, rtt := time.Duration(0), 1.0
		s := model.DeviceSeries{NodeID: id, ClockError: &none}
		for _, minute := range minutes {
			s.Points = append(s.Points, model.SeriesPoint{At: start.Add(time.Duration(minute) * time.Minute), RTTMS: &rtt})
		}
		return s
	}
	early, late := []int{0, 100}, []int{0, 100}
	for i := 1; i <= 8; i++ {
		early, late = append(early, i), append(late, 90+i)
	}
	if got := CompareSeries(series("a", early...), series("b", late...)); got.Comparable || got.Reason != model.SeriesNoOverlap {
		t.Fatalf("compared the morning of one device with the evening of the other: %+v", got)
	}
	if got := CompareSeries(series("a", early...), series("b", early...)); !got.Comparable {
		t.Fatalf("refused two equal series: %+v", got)
	}
}
