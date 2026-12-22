package history

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/backup"
	"nuntius/internal/storage/daylog"
)

func everything(t *testing.T, s *Store) (out []model.Measurement) {
	t.Helper()
	r := daylog.Range{From: today.AddDate(0, 0, -10), To: today.AddDate(0, 0, 2)}
	page, err := s.Measurements(ctx, Filter{}, r, "", 100000)
	if err != nil || page.Damaged != 0 {
		t.Fatal(page.Damaged, err)
	}
	return page.Measurements
}

func TestSnapshotIsOneMomentWhileDevicesReport(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir())
	for device := 1; device <= 3; device++ {
		for n := range 20 {
			save(t, s, nodeID(device), measurement(device*1000+n, nodeID(device), "web", today.AddDate(0, 0, -n%4).Add(time.Duration(n)*time.Minute), float64(n)))
		}
		if _, err := s.Rollup(ctx, nodeID(device)); err != nil {
			t.Fatal(err)
		}
	}
	want := everything(t, s)
	files, release, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Reports after that moment are accepted at once and are not in the backup.
	save(t, s, nodeID(1), measurement(9999, nodeID(1), "web", today, 1))
	archive := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := backup.Create(ctx, archive, files, backup.Manifest{CreatedAt: today}); err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := s.Rollup(ctx, nodeID(1)); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "restored")
	if _, err := backup.Restore(ctx, archive, dir); err != nil {
		t.Fatal(err)
	}
	restored := New(dir)
	if got := everything(t, restored); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored %d of %d", len(got), len(want))
	}
	for device := 1; device <= 3; device++ {
		if n, err := restored.Rollup(ctx, nodeID(device)); n != 0 || err != nil {
			t.Fatal("summaries were not restored", n, err)
		}
	}
	save(t, restored, nodeID(1), measurement(9999, nodeID(1), "web", today, 1))
}
