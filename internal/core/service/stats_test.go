package service

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func series(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = float64((i*7)%n + 1) // 1..n out of order when n and 7 share no factor
	}
	return out
}

func TestSummarizeValues(t *testing.T) {
	s := Summarize(series(20), 5)
	for name, tc := range map[string]struct {
		got  model.Statistic
		want float64
		n    int
	}{
		"loss":   {s.LossPercent, 20, 25},
		"median": {s.MedianMS, 10.5, 20},
		"p95":    {s.P95MS, 19, 20},
	} {
		if tc.got.Value == nil || math.Abs(*tc.got.Value-tc.want) > 1e-9 || tc.got.Samples != tc.n || tc.got.Reason != "" {
			t.Errorf("%s: %+v", name, tc.got)
		}
	}
	if j := Summarize([]float64{10, 14, 12}, 0).JitterMS; *j.Value != 3 || j.Samples != 3 {
		t.Errorf("jitter: %+v", j)
	}
	if m := Summarize([]float64{9, 1, 5}, 0).MedianMS; *m.Value != 5 {
		t.Errorf("median: %+v", m)
	}
}

func TestSummarizeExplainsMissingValues(t *testing.T) {
	for _, tc := range []struct {
		rtts                      []float64
		lost                      int
		loss, jitter, median, p95 bool
	}{
		{nil, 0, false, false, false, false},
		{nil, 4, true, false, false, false},
		{series(1), 0, true, false, false, false},
		{series(2), 0, true, true, false, false},
		{series(3), 0, true, true, true, false},
		{series(19), 9, true, true, true, false},
		{series(20), 0, true, true, true, true},
	} {
		s := Summarize(tc.rtts, tc.lost)
		for name, pair := range map[string]struct {
			got  model.Statistic
			want bool
		}{"loss": {s.LossPercent, tc.loss}, "jitter": {s.JitterMS, tc.jitter}, "median": {s.MedianMS, tc.median}, "p95": {s.P95MS, tc.p95}} {
			if (pair.got.Value != nil) != pair.want || (pair.got.Reason == "") != pair.want {
				t.Errorf("%d samples, %d lost, %s: %+v", len(tc.rtts), tc.lost, name, pair.got)
			}
		}
	}
	if s := Summarize(series(19), 0); !strings.Contains(s.P95MS.Reason, "20") || s.P95MS.Samples != 19 {
		t.Errorf("%+v", s.P95MS)
	}
}

func TestPingResultCarriesStats(t *testing.T) {
	below, one := 0.5, 1.5
	probe := &fakePathProbe{ping: model.PingResult{Samples: []model.PingSample{
		{Success: true, Status: model.ProbeReply, RTT: model.RTT{RTTMS: &below, RTTBelowMS: 1}},
		{Success: true, Status: model.ProbeReply, RTT: model.RTT{RTTMS: &one}},
		{Status: model.ProbeNoReply}, {Status: model.ProbeICMPError}, {Status: model.ProbeUnparsed},
	}}}
	got, err := PathService{Probe: probe}.Ping(context.Background(), "192.0.2.1", 5, time.Second)
	if err != nil || got.Stats == nil {
		t.Fatalf("%v %+v", err, got)
	}
	if s := got.Stats; *s.LossPercent.Value != 50 || s.LossPercent.Samples != 4 || *s.JitterMS.Value != 1 || s.BelowResolution != 1 || s.MedianMS.Value != nil || s.MedianMS.Samples != 2 {
		t.Fatalf("%+v", s)
	}
}
