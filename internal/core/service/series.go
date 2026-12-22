package service

import (
	"cmp"
	"math"
	"slices"
	"time"

	"nuntius/internal/core/model"
)

// CompareSeries compares round trips of two devices over the period in which
// both certainly measured. The common period shrinks by the combined clock
// error at both ends, because a measurement near an edge may lie outside it.
func CompareSeries(a, b model.DeviceSeries) model.SeriesComparison {
	out := model.SeriesComparison{A: model.SeriesSide{NodeID: a.NodeID}, B: model.SeriesSide{NodeID: b.NodeID}}
	refuse := func(reason string) model.SeriesComparison {
		out.Reason = reason
		return out
	}
	if len(a.Points) == 0 || len(b.Points) == 0 {
		return refuse(model.SeriesNoData)
	}
	if a.ClockError == nil || b.ClockError == nil {
		return refuse(model.SeriesClockUnknown)
	}
	if *a.ClockError < 0 || *b.ClockError < 0 || !validPoints(a.Points) || !validPoints(b.Points) {
		return refuse(model.SeriesInvalid)
	}
	out.ClockError = *a.ClockError + *b.ClockError
	pointsA, pointsB := onCommonClock(a), onCommonClock(b)
	from, to := pointsA[0].At, pointsA[len(pointsA)-1].At
	if first := pointsB[0].At; first.After(from) {
		from = first
	}
	if last := pointsB[len(pointsB)-1].At; last.Before(to) {
		to = last
	}
	from, to = from.Add(out.ClockError), to.Add(-out.ClockError)
	if to.Before(from) {
		return refuse(model.SeriesNoOverlap)
	}
	out.From, out.To = &from, &to
	out.A.Used, out.A.Stats = summarizePeriod(pointsA, from, to)
	out.B.Used, out.B.Stats = summarizePeriod(pointsB, from, to)
	medianA, medianB := out.A.Stats.MedianMS.Value, out.B.Stats.MedianMS.Value
	if medianA == nil || medianB == nil {
		return refuse(model.SeriesTooFewSamples)
	}
	out.Comparable = true
	out.Difference = &model.SeriesDifference{MedianMS: *medianB - *medianA, LossPercent: *out.B.Stats.LossPercent.Value - *out.A.Stats.LossPercent.Value}
	switch {
	case *medianA < *medianB:
		out.Difference.Lower = a.NodeID
	case *medianB < *medianA:
		out.Difference.Lower = b.NodeID
	}
	return out
}

func validPoints(points []model.SeriesPoint) bool {
	return !slices.ContainsFunc(points, func(p model.SeriesPoint) bool {
		return p.At.IsZero() || p.RTTMS != nil && (*p.RTTMS < 0 || math.IsNaN(*p.RTTMS) || math.IsInf(*p.RTTMS, 0))
	})
}

func onCommonClock(series model.DeviceSeries) []model.SeriesPoint {
	points := slices.Clone(series.Points)
	for i := range points {
		points[i].At = points[i].At.Add(-series.ClockOffset)
	}
	slices.SortStableFunc(points, func(a, b model.SeriesPoint) int { return cmp.Compare(a.At.UnixNano(), b.At.UnixNano()) })
	return points
}

func summarizePeriod(points []model.SeriesPoint, from, to time.Time) (int, model.QualityStats) {
	var rtts []float64
	lost := 0
	for _, point := range points {
		switch {
		case point.At.Before(from) || point.At.After(to):
		case point.RTTMS == nil:
			lost++
		default:
			rtts = append(rtts, *point.RTTMS)
		}
	}
	return len(rtts) + lost, Summarize(rtts, lost)
}
