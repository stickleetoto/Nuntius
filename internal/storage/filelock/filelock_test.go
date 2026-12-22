package filelock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAcquireExcludesOtherHolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	counter, wg := 0, sync.WaitGroup{}
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := Acquire(context.Background(), path)
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			seen := counter
			time.Sleep(time.Millisecond)
			counter = seen + 1
		}()
	}
	wg.Wait()
	if counter != 10 {
		t.Fatalf("lost updates: %d", counter)
	}
}

func TestAcquireStopsWithContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	release, err := Acquire(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

// TestLockIsReleasedWhenHolderDies runs this test binary as the holder.
func TestLockIsReleasedWhenHolderDies(t *testing.T) {
	if path := os.Getenv("NUNTIUS_TEST_LOCK"); path != "" {
		if _, err := Acquire(context.Background(), path); err != nil {
			os.Exit(3)
		}
		os.Stdout.WriteString("held\n")
		time.Sleep(time.Minute)
		return
	}
	path := filepath.Join(t.TempDir(), "state.lock")
	holder := exec.Command(os.Args[0], "-test.run=^TestLockIsReleasedWhenHolderDies$")
	holder.Env = append(os.Environ(), "NUNTIUS_TEST_LOCK="+path)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	n, _ := out.Read(buf)
	if !strings.HasPrefix(string(buf[:n]), "held") {
		t.Fatalf("holder said %q", buf[:n])
	}
	short, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := Acquire(short, path); err == nil {
		t.Fatal("lock was not shared between processes")
	}
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	holder.Wait()
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	release, err := Acquire(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
