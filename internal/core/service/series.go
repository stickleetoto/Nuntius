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
	if *a.ClockError > maxClockError || *b.ClockError > maxClockError {
		return refuse(model.SeriesClockUnknown)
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
	if to.Before(from) || !measuredTogether(pointsA, pointsB, from, to) {
		return refuse(model.SeriesNoOverlap)
	}
	out.From, out.To = &from, &to
	out.A.Used, out.A.Stats = summarizePeriod(pointsA, from, to)
	out.B.Used, out.B.Stats = summarizePeriod(pointsB, from, to)
	medianA, medianB := out.A.Stats.MedianMS.Value, out.B.Stats.MedianMS.Value
	if out.A.Used < MinMedianSamples || out.B.Used < MinMedianSamples {
		return refuse(model.SeriesTooFewSamples)
	}
	out.Comparable = true
	out.Difference = &model.SeriesDifference{LossPercent: *out.B.Stats.LossPercent.Value - *out.A.Stats.LossPercent.Value}
	if medianA == nil || medianB == nil {
		return out // one side lost nearly everything, so only the loss counts
	}
	median := *medianB - *medianA
	out.Difference.MedianMS = &median
	switch {
	case *medianA < *medianB:
		out.Difference.Lower = a.NodeID
	case *medianB < *medianA:
		out.Difference.Lower = b.NodeID
	}
	return out
}

// maxClockError is far above anything useful and keeps the sum in range.
const maxClockError = 24 * time.Hour

// measuredTogether is false when one device made more than half of its
// measurements while the other one made almost none. It compares how both
// series progress over the period (the Kolmogorov-Smirnov distance), and how
// many measurements have one of the other device nearby.
func measuredTogether(a, b []model.SeriesPoint, from, to time.Time) bool {
	a, b = within(a, from, to), within(b, from, to)
	near := to.Sub(from) / 4
	if !mostlyNear(a, b, near) || !mostlyNear(b, a, near) {
		return false
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		at := a[i].At
		if b[j].At.Before(at) {
			at = b[j].At
		}
		for i < len(a) && !a[i].At.After(at) {
			i++
		}
		for j < len(b) && !b[j].At.After(at) {
			j++
		}
		if math.Abs(float64(i)/float64(len(a))-float64(j)/float64(len(b))) > 0.5 {
			return false
		}
	}
	return true
}

// mostlyNear reports whether at least half of the points have one of others
// within distance. Both lists are in order.
func mostlyNear(points, others []model.SeriesPoint, distance time.Duration) bool {
	near, j := 0, 0
	for _, point := range points {
		for j < len(others) && others[j].At.Before(point.At.Add(-distance)) {
			j++
		}
		if j < len(others) && !others[j].At.After(point.At.Add(distance)) {
			near++
		}
	}
	return 2*near >= len(points)
}

func within(points []model.SeriesPoint, from, to time.Time) (out []model.SeriesPoint) {
	for _, point := range points {
		if !point.At.Before(from) && !point.At.After(to) {
			out = append(out, point)
		}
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
	for _, point := range within(points, from, to) {
		if point.RTTMS == nil {
			lost++
		} else {
			rtts = append(rtts, *point.RTTMS)
		}
	}
	return len(rtts) + lost, Summarize(rtts, lost)
}
