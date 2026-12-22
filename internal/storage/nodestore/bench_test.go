package nodestore

import (
	"testing"
	"time"

	"nuntius/internal/core/service"
)

func BenchmarkSaveObservation(b *testing.B) {
	s, node := New(b.TempDir()), service.NewID("node")
	base := time.Unix(1e9, 0).UTC()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		o := observation(node, 0)
		o.ObservedAt = base.Add(time.Duration(i) * time.Second)
		if _, _, err := s.SaveObservation(ctx, o); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkIndexFullNode(b *testing.B) {
	s, node := New(b.TempDir()), service.NewID("node")
	for i := range MaxObservationsPerNode {
		if _, _, err := s.SaveObservation(ctx, observation(node, int64(i))); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if keys, err := s.ObservationIndex(ctx, node); err != nil || len(keys) != MaxObservationsPerNode {
			b.Fatal(len(keys), err)
		}
	}
}
