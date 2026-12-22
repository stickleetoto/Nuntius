package atomicfile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func onlyFile(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("expected only %s, got %v (%v)", name, entries, err)
	}
}

func TestWriteReplacesWithoutLeftovers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	for _, want := range []string{"first", "second"} {
		if err := Write(path, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Fatalf("got %q", got)
		}
	}
	onlyFile(t, dir, "state.json")
}

func TestFailedWriteKeepsPreviousFile(t *testing.T) {
	dir := t.TempDir()
	// A directory cannot be replaced by a file, so publishing must fail late.
	path := filepath.Join(dir, "state.json")
	if err := os.MkdirAll(filepath.Join(path, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("new"), 0o600); err == nil {
		t.Fatal("expected an error")
	}
	onlyFile(t, dir, "state.json")
	if _, err := os.Stat(filepath.Join(path, "keep")); err != nil {
		t.Fatal(err)
	}
}

func TestCreateHasOneWinner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.json")
	const writers = 8
	errs := make([]error, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Create(path, []byte{byte('a' + i)}, 0o600)
		}()
	}
	wg.Wait()
	winner := -1
	for i, err := range errs {
		if err == nil {
			if winner >= 0 {
				t.Fatal("two writers succeeded")
			}
			winner = i
		} else if !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
	}
	if got, _ := os.ReadFile(path); winner < 0 || got[0] != byte('a'+winner) {
		t.Fatalf("winner %d, contents %q", winner, got)
	}
	onlyFile(t, dir, "out.json")
}

// On Windows an open reader blocks a rename, and a rename in progress blocks
// readers. Neither may surface as an error.
func TestReadersAndWritersDoNotDisturbEachOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	contents := bytes.Repeat([]byte("x"), 64<<10)
	if err := Write(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				if got, err := Read(path); err != nil || len(got) != len(contents) {
					t.Errorf("read %d bytes: %v", len(got), err)
					return
				}
				time.Sleep(time.Millisecond)
			}
		}()
	}
	for i := range 200 {
		if err := Write(path, contents, 0o600); err != nil {
			t.Errorf("write %d: %v", i, err)
			break
		}
	}
	close(done)
	wg.Wait()
}

func TestRemoveWaitsForReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := Write(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { f.Close() })
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestLongestFileNameWorks(t *testing.T) {
	dir := t.TempDir()
	for _, publish := range []func(string, []byte, os.FileMode) error{Write, Create} {
		name := strings.Repeat("n", 250) + ".json"
		if err := publish(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		onlyFile(t, dir, name)
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStaleTemporaryFilesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	old := time.Now().Add(-2 * time.Hour)
	put := func(name string, at time.Time) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
		return file
	}
	exists := func(file string) bool { _, err := os.Lstat(file); return err == nil }

	stale, fresh := put(tempPrefix(path)+"123.tmp", old), put(tempPrefix(path)+"456.tmp", time.Now())
	foreign := put(tempPrefix(other)+"123.tmp", old)
	lookalike := put(tempPrefix(path)+"notes.tmp", old)
	if err := Write(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if exists(stale) || !exists(fresh) || !exists(foreign) || !exists(lookalike) {
		t.Fatal("Write must remove only old temporary files of its own target")
	}
	RemoveStale(dir)
	if exists(foreign) || !exists(fresh) || !exists(lookalike) || !exists(path) {
		t.Fatal("RemoveStale must remove only old temporary files")
	}
}
