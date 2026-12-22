package history

import (
	"bytes"
	"io"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/daylog"
)

func TestExportCanBeReadAgain(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir())
	want := []model.Measurement{
		measurement(1, nodeID(1), "web, \"main\"", today, 0.1+0.2, 1e-9, 0),
		measurement(2, nodeID(1), "서버", today.Add(time.Nanosecond), 12),
	}
	failed := measurement(3, nodeID(1), "web", today.Add(time.Second))
	failed.Attempts, failed.Failures = 3, map[string]int{"timeout": 2, "unreachable": 1}
	want = append(want, failed)
	save(t, s, nodeID(1), want...)
	r := daylog.Range{From: today, To: today.Add(time.Hour)}
	for _, format := range []Format{CSV, NDJSON} {
		var file bytes.Buffer
		if n, damaged, err := s.Export(ctx, &file, Filter{}, r, format); err != nil || n != 3 || damaged != 0 {
			t.Fatal(format, n, damaged, err)
		}
		var got []model.Measurement
		if err := ReadExport(&file, format, func(m model.Measurement) error { got = append(got, m); return nil }); err != nil {
			t.Fatal(format, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s\n%+v\n%+v", format, got, want)
		}
	}
	if err := ReadExport(strings.NewReader("a,b\n"), CSV, nil); err == nil {
		t.Fatal("foreign file accepted")
	}
	if _, _, err := s.Export(ctx, io.Discard, Filter{}, r, "xml"); err == nil {
		t.Fatal("unknown format accepted")
	}
}

func TestExportMemoryStaysBounded(t *testing.T) {
	s := New(t.TempDir())
	const total = 40000
	var batch []model.Measurement
	for n := range total {
		batch = append(batch, measurement(n, nodeID(1), "web", today.Add(time.Duration(n)*time.Second), 1, 2, 3, 4))
	}
	for part := range slices.Chunk(batch, 10000) {
		save(t, s, nodeID(1), part...)
	}
	batch = nil
	runtime.GC()
	var before, during runtime.MemStats
	runtime.ReadMemStats(&before)
	peak := uint64(0)
	n, _, err := s.Export(ctx, writerFunc(func(p []byte) (int, error) {
		runtime.ReadMemStats(&during)
		peak = max(peak, during.HeapInuse)
		return len(p), nil
	}), Filter{}, daylog.Range{From: today, To: today.Add(24 * time.Hour)}, NDJSON)
	if err != nil || n != total {
		t.Fatal(n, err)
	}
	// The whole result takes about 13 MB as text and more when decoded.
	grown := int64(peak) - int64(before.HeapInuse)
	t.Logf("heap grew by %d KiB", grown>>10)
	if grown > 24<<20 {
		t.Fatalf("heap grew by %d MiB", grown>>20)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
