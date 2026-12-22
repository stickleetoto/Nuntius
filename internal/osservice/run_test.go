package osservice

import (
	"context"
	"io"
	"testing"
)

// Windows lets a process ask only once whether it is a service.
func TestRunTwiceInOneProcess(t *testing.T) {
	for range 2 {
		ran := false
		if err := Run(context.Background(), Agent, func(context.Context, io.Writer) error { ran = true; return nil }); err != nil || !ran {
			t.Fatal(ran, err)
		}
	}
}
