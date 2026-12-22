package records

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nuntius/internal/core/port"
)

var ctx = context.Background()

func key(at int64) Key {
	return Key{At: time.Unix(at, 0).UTC(), ID: fmt.Sprintf("obs-%032x", at)}
}

func TestRetentionKeepsNewest(t *testing.T) {
	d := Dir{Path: filepath.Join(t.TempDir(), "r"), Max: 3}
	for _, at := range []int64{30, 10, 20} {
		if result, err := d.Add(ctx, key(at), at); err != nil || !result.Added || len(result.Removed) != 0 {
			t.Fatal(result, err)
		}
	}
	if err := os.WriteFile(filepath.Join(d.Path, "notes.json"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := d.Add(ctx, key(40), int64(40))
	if err != nil || len(result.Removed) != 1 || result.Removed[0] != key(10) {
		t.Fatal(result, err)
	}
	if got, err := Load[int64](ctx, d, 0); err != nil || fmt.Sprint(got) != "[40 30 20]" {
		t.Fatal(got, err)
	}
	if _, err := d.Add(ctx, key(5), 5); err == nil {
		t.Fatal("accepted an entry that retention would remove at once")
	}
	if _, err := os.Stat(filepath.Join(d.Path, "notes.json")); err != nil {
		t.Fatal("retention removed an unrelated file")
	}
}

func TestDuplicateAndConflict(t *testing.T) {
	d := Dir{Path: t.TempDir(), Max: 3}
	for i, want := range []bool{true, false} {
		if result, err := d.Add(ctx, key(1), "a"); err != nil || result.Added != want {
			t.Fatal(i, result, err)
		}
	}
	if _, err := d.Add(ctx, key(1), "b"); !errors.Is(err, port.ErrConflict) {
		t.Fatal(err)
	}
	if d.Size(key(1)) == 0 || d.Size(key(2)) != 0 {
		t.Fatal("wrong sizes")
	}
	if err := d.Remove(key(1)); err != nil {
		t.Fatal(err)
	}
	if err := d.Remove(key(1)); err != nil {
		t.Fatal(err)
	}
}
