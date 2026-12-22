package filelock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The shared value is a file, as in real use. The race detector does not treat
// an operating system lock as synchronization between goroutines.
func TestAcquireExcludesOtherHolders(t *testing.T) {
	dir := t.TempDir()
	path, counter := filepath.Join(dir, "state.lock"), filepath.Join(dir, "counter")
	if err := os.WriteFile(counter, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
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
			data, err := os.ReadFile(counter)
			if err != nil {
				t.Error(err)
				return
			}
			n, _ := strconv.Atoi(string(data))
			time.Sleep(time.Millisecond)
			if err := os.WriteFile(counter, []byte(strconv.Itoa(n+1)), 0o600); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if data, _ := os.ReadFile(counter); string(data) != "10" {
		t.Fatalf("lost updates: %s", data)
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

func TestAcquireAnyLimitsHolders(t *testing.T) {
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "slot-1.lock"), filepath.Join(dir, "slot-2.lock")}
	first, err := AcquireAny(context.Background(), paths...)
	if err != nil {
		t.Fatal(err)
	}
	second, err := AcquireAny(context.Background(), paths...)
	if err != nil {
		t.Fatal(err)
	}
	defer second()
	short, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := AcquireAny(short, paths...); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a third holder: %v", err)
	}
	first()
	third, err := AcquireAny(context.Background(), paths...)
	if err != nil {
		t.Fatal(err)
	}
	third()
}
