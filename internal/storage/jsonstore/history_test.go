package jsonstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func TestHistoryRetentionAndIsolation(t *testing.T) {
	ctx := context.Background()
	s := New(t.TempDir())
	dir := filepath.Join(s.root, "history")
	if b, err := s.Recent(ctx, 1); err != nil || b == nil || len(b) != 0 {
		t.Fatal(b, err)
	}
	if err := s.Record(ctx, model.WatchBatch{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("unexpected write")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "notes.json")
	if err := os.WriteFile(other, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 102; i++ {
		err := s.Record(ctx, model.WatchBatch{ObservedAt: time.Unix(int64(i), 0), Events: []model.WatchEvent{{Category: "dns"}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	names, err := historyFiles(dir)
	if err != nil || len(names) != 100 {
		t.Fatal(len(names), err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
	got, err := New(s.root).Recent(ctx, 2)
	if err != nil || len(got) != 2 || got[0].ObservedAt.Unix() != 101 || got[1].ObservedAt.Unix() != 100 {
		t.Fatal(got, err)
	}
	if snaps, err := s.List(ctx); err != nil || len(snaps) != 0 {
		t.Fatal(snaps, err)
	}
	if err := os.WriteFile(filepath.Join(dir, names[0]), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recent(ctx, 1); err == nil {
		t.Fatal("corrupt batch silently ignored")
	}
}
