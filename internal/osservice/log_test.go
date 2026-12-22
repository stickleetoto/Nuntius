package osservice

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLogStaysBounded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NUNTIUS_HOME", home)
	log := openLog(Agent)
	if log == nil {
		t.Fatal("no log")
	}
	defer log.Close()
	log.max = 1000
	path := filepath.Join(home, "logs", "nuntius-agent.log")
	// launchd has the same file open for the output of a crash.
	manager, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	for i := range 500 {
		if _, err := fmt.Fprintf(log, "line %03d\n", i); err != nil {
			t.Fatal(err)
		}
	}
	fmt.Fprintln(manager, "panic")
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path + ".old")
	if err != nil {
		t.Fatal(err)
	}
	if len(current) > 1010 || len(old) > 1000 || !strings.HasSuffix(string(current), "line 499\npanic\n") || bytes.IndexByte(current, 0) >= 0 {
		t.Fatalf("%d bytes now, %d before:\n%s", len(current), len(old), current)
	}
	// Nothing is missing between the two files.
	lines := strings.Fields(strings.ReplaceAll(string(old)+string(current), "line ", ""))
	for i := 1; i < len(lines)-1; i++ {
		var a, b int
		fmt.Sscan(strings.TrimLeft(lines[i-1], "0"), &a)
		fmt.Sscan(strings.TrimLeft(lines[i], "0"), &b)
		if b != a+1 {
			t.Fatalf("line %d follows %d", b, a)
		}
	}
}

func TestLaunchdServiceWritesItsLog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("launchd only")
	}
	home := t.TempDir()
	t.Setenv("NUNTIUS_HOME", home)
	t.Setenv(supervisorVariable, launchdSupervisor)
	err := Run(context.Background(), Agent, func(_ context.Context, log io.Writer) error {
		fmt.Fprintln(log, "hello")
		return ErrRefused
	})
	if err != nil {
		t.Fatalf("launchd would restart after %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "logs", "nuntius-agent.log"))
	if err != nil || !strings.HasPrefix(string(data), "hello\n") || !strings.Contains(string(data), ErrRefused.Error()) {
		t.Fatalf("%q, %v", data, err)
	}
}
