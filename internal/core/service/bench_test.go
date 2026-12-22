package service

import (
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func BenchmarkBuildObservation(b *testing.B) {
	state, facts, id := sampleState(), LinkFacts{Kinds: sampleKinds}, NewID("node")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		BuildObservation(id, state, facts, model.DetailBasic)
	}
}

func BenchmarkDecodeObservation(b *testing.B) {
	data, _ := encodedSample(b, model.DetailBasic)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := DecodeObservation(data); err != nil {
			b.Fatal(err)
		}
	}
}

// The worst case for pairing: two full histories that never come close.
func BenchmarkPickPair(b *testing.B) {
	first, second := make([]model.Observation, 1000), make([]model.Observation, 1000)
	base := time.Unix(1e9, 0)
	for i := range first {
		first[i].ObservedAt = base.Add(-time.Duration(i) * time.Hour)
		second[i].ObservedAt = base.Add(-time.Duration(i)*time.Hour - 30*time.Minute)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		pickPair(first, second, time.Minute)
	}
}
