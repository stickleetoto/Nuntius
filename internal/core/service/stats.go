package service

import (
	"fmt"
	"math"
	"slices"

	"nuntius/internal/core/model"
)

// Fewer samples than these give no useful value. The 95th percentile of fewer
// than 20 samples is simply the maximum.
const (
	MinLossSamples   = 1
	MinJitterSamples = 2
	MinMedianSamples = 3
	MinP95Samples    = 20
)

// Summarize describes round trips in the order they were measured. lost is the
// number of probes without a reply; probes with an unknown outcome belong in
// neither argument.
func Summarize(rtts []float64, lost int) model.QualityStats {
	stats := model.QualityStats{
		LossPercent: statistic(len(rtts)+lost, MinLossSamples, func() float64 { return float64(lost) * 100 / float64(len(rtts)+lost) }),
		JitterMS:    statistic(len(rtts), MinJitterSamples, func() float64 { return meanChange(rtts) }),
	}
	sorted := slices.Sorted(slices.Values(rtts))
	stats.MedianMS = statistic(len(rtts), MinMedianSamples, func() float64 {
		middle := len(sorted) / 2
		if len(sorted)%2 == 1 {
			return sorted[middle]
		}
		return (sorted[middle-1] + sorted[middle]) / 2
	})
	stats.P95MS = statistic(len(rtts), MinP95Samples, func() float64 {
		return sorted[int(math.Ceil(0.95*float64(len(sorted))))-1] // nearest rank
	})
	return stats
}

func statistic(samples, minimum int, value func() float64) model.Statistic {
	if samples < minimum {
		return model.Statistic{Samples: samples, Reason: fmt.Sprintf("needs at least %d valid samples", minimum)}
	}
	v := value()
	return model.Statistic{Value: &v, Samples: samples}
}

func meanChange(values []float64) float64 {
	var sum float64
	for i := 1; i < len(values); i++ {
		sum += math.Abs(values[i] - values[i-1])
	}
	return sum / float64(len(values)-1)
}

func pingStats(samples []model.PingSample) *model.QualityStats {
	var rtts []float64
	lost, below := 0, 0
	for _, sample := range samples {
		switch {
		case sample.Success && sample.RTTMS != nil:
			rtts = append(rtts, *sample.RTTMS)
			if sample.RTTBelowMS > 0 {
				below++
			}
		case sample.Status != model.ProbeUnparsed:
			lost++
		}
	}
	stats := Summarize(rtts, lost)
	stats.BelowResolution = below
	return &stats
}
