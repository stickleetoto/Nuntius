// Command fake stands in for a Nuntius release in the update tests.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"nuntius/internal/osservice"
)

// Set with -ldflags -X. mode is healthy, no-service or dead.
var version, mode = "0.0.0", "healthy"

func main() {
	if mode == "dead" {
		os.Exit(1)
	}
	switch strings.Join(os.Args[1:], " ") {
	case "version --json":
		fmt.Printf("{\"version\": %q}\n", version)
	case "agent run":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := osservice.Run(ctx, osservice.Agent, report); err != nil {
			os.Exit(1)
		}
	default:
		os.Exit(2)
	}
}

// report leaves one line per start, like the first report of a real agent.
func report(ctx context.Context, _ io.Writer) error {
	if mode == "no-service" {
		return errors.New("cannot start")
	}
	// An agent may write only to its own folders.
	dir := filepath.Join(os.Getenv("NUNTIUS_HOME"), "agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, "reports"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	fmt.Fprintln(file, "report from", version)
	file.Close()
	<-ctx.Done()
	return ctx.Err()
}
