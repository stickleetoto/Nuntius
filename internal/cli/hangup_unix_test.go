//go:build !windows

package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestUpdateSurvivesHangup runs this test binary as a command that loses its
// terminal and the reader of its output.
func TestUpdateSurvivesHangup(t *testing.T) {
	if done := os.Getenv("NUNTIUS_TEST_HANGUP"); done != "" {
		surviveHangup()
		fmt.Println("ready")
		for range 20 {
			time.Sleep(20 * time.Millisecond)
			fmt.Println("message")
		}
		if err := os.WriteFile(done, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	done := filepath.Join(t.TempDir(), "done")
	command := exec.Command(os.Args[0], "-test.run=^TestUpdateSurvivesHangup$")
	command.Env = append(os.Environ(), "NUNTIUS_TEST_HANGUP="+done)
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("got %q, %v", line, err)
	}
	output.Close()
	if err := command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatal(err)
	}
}
