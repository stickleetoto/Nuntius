//go:build !windows

package osservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// Run runs a service until ctx ends. run gets a log writer only when the
// process has no usable standard output.
func Run(ctx context.Context, _ string, run func(ctx context.Context, log io.Writer) error) error {
	err := runDirect(ctx, func(ctx context.Context) error { return run(ctx, nil) })
	if errors.Is(err, ErrRefused) && os.Getenv(supervisorVariable) == launchdSupervisor {
		fmt.Fprintln(os.Stderr, "error:", err)
		return nil
	}
	return err
}
