package platform

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMain lets this test binary act as a probe command that starts a child of
// its own. Each process holds a connection to the test, which ends when the
// process dies.
func TestMain(m *testing.M) {
	switch os.Getenv("NUNTIUS_TEST_PROCESS") {
	case "runner":
		os.Setenv("NUNTIUS_TEST_PROCESS", "parent")
		runTree(context.Background(), os.Args[0])
		os.Exit(6)
	case "parent":
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "NUNTIUS_TEST_PROCESS=child")
		child.Stdout = os.Stdout // keeps the output pipe open, as a real tool might
		if child.Start() != nil {
			os.Exit(3)
		}
		hold("parent")
	case "child":
		hold("child")
	}
	os.Exit(m.Run())
}

func hold(name string) {
	conn, err := net.Dial("tcp", os.Getenv("NUNTIUS_TEST_ADDRESS"))
	if err != nil {
		os.Exit(4)
	}
	io.WriteString(conn, name+"\n")
	time.Sleep(time.Minute)
	os.Exit(5)
}

// startHeldTree runs the parent and child above and returns once both report in.
func startHeldTree(t *testing.T, ctx context.Context) (conns []net.Conn, done chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	t.Setenv("NUNTIUS_TEST_PROCESS", "parent")
	t.Setenv("NUNTIUS_TEST_ADDRESS", listener.Addr().String())
	done = make(chan error, 1)
	go func() {
		_, err := runTree(ctx, os.Args[0])
		done <- err
	}()
	return acceptTree(t, listener), done
}

func acceptTree(t *testing.T, listener net.Listener) (conns []net.Conn) {
	t.Helper()
	names := ""
	for range 2 {
		listener.(*net.TCPListener).SetDeadline(time.Now().Add(30 * time.Second))
		conn, err := listener.Accept()
		if err != nil {
			t.Fatalf("processes did not start: %v", err)
		}
		t.Cleanup(func() { conn.Close() })
		line, _ := bufio.NewReader(conn).ReadString('\n')
		names += line
		conns = append(conns, conn)
	}
	if !strings.Contains(names, "parent") || !strings.Contains(names, "child") {
		t.Fatalf("connected: %q", names)
	}
	return conns
}

func wantEnded(t *testing.T, conns []net.Conn) {
	t.Helper()
	for _, conn := range conns {
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("a process survived: %v", err)
		}
	}
}

// Windows ends the job with the process that owns it. Unix has no equivalent
// for a whole group, see ARCHITECTURE.md.
func TestCrashLeavesNoProcess(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows job objects end with their owner")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	runner := exec.Command(os.Args[0])
	runner.Env = append(os.Environ(), "NUNTIUS_TEST_PROCESS=runner", "NUNTIUS_TEST_ADDRESS="+listener.Addr().String())
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	conns := acceptTree(t, listener)
	runner.Process.Kill()
	runner.Wait()
	wantEnded(t, conns)
}

func TestCancelledCommandLeavesNoProcess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conns, done := startHeldTree(t, ctx)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a killed command reported success")
		}
	case <-time.After(killGrace + 5*time.Second):
		t.Fatal("runTree did not return after cancellation")
	}
	wantEnded(t, conns)
}

func TestRunTreeRefusesAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runTree(ctx, os.Args[0]); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCappedBufferKeepsAccepting(t *testing.T) {
	var b cappedBuffer
	chunk := make([]byte, maxProbeOutput/2+1)
	for range 3 {
		if n, err := b.Write(chunk); n != len(chunk) || err != nil {
			t.Fatal(n, err)
		}
	}
	if b.Len() != maxProbeOutput {
		t.Fatal(b.Len())
	}
}
