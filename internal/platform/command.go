package platform

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"time"
)

const (
	// maxProbeOutput is far above what ping and traceroute print. The parsers
	// become slow on very long lines.
	maxProbeOutput = 64 << 10
	// killGrace bounds the wait for output pipes after a tree was killed.
	killGrace = 2 * time.Second
)

// runTree runs a command and returns its combined output. When ctx ends, the
// command and everything it started are killed before runTree returns.
func runTree(ctx context.Context, name string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	// Windows tools ignore this. Elsewhere it keeps their output in English.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = killGrace
	out := &cappedBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	finish, err := startTree(cmd)
	if err != nil {
		return nil, err
	}
	err = cmd.Wait()
	finish()
	return out.Bytes(), err
}

// cappedBuffer drops output beyond the limit instead of blocking the command.
type cappedBuffer struct{ bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxProbeOutput - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
