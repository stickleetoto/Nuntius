//go:build !windows

package cli

import (
	"context"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

// Opening a named pipe without a writer blocks and ignores the context.
func TestImportRefusesNamedPipe(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	pipe := filepath.Join(t.TempDir(), "pipe.json")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip(err)
	}
	for _, path := range []string{pipe, filepath.Dir(pipe)} {
		done := make(chan error, 1)
		go func() { done <- d.Run(context.Background(), []string{"node", "import", path}) }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(d.err.String(), "not a regular file") {
				t.Fatal(err, d.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("import blocked")
		}
	}
}
