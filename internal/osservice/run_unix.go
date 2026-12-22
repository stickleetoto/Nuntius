//go:build !windows

package osservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// Run runs a service until ctx ends. run gets a log writer only when the
// service manager keeps no bounded log of the standard output.
func Run(ctx context.Context, role string, run func(ctx context.Context, log io.Writer) error) error {
	if os.Getenv(supervisorVariable) != launchdSupervisor {
		return runDirect(ctx, func(ctx context.Context) error { return run(ctx, nil) })
	}
	var log io.Writer
	if file := openLog(role); file != nil {
		defer file.Close()
		log = file
	}
	err := runDirect(ctx, func(ctx context.Context) error { return run(ctx, log) })
	if errors.Is(err, ErrRefused) {
		if log == nil {
			log = os.Stderr
		}
		fmt.Fprintln(log, time.Now().UTC().Format(time.RFC3339), "error:", err)
		return nil
	}
	return err
}
