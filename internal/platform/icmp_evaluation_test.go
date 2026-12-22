//go:build windows || linux || darwin

package platform

import (
	"context"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"
)

// TestICMPEvaluation produces the numbers in ADR 0003. It is off by default,
// because it measures instead of checking:
//
//	NUNTIUS_ICMP_TARGET=127.0.0.1 go test ./internal/platform -run TestICMPEvaluation -v
//
// The target is left out of the output.
func TestICMPEvaluation(t *testing.T) {
	target := os.Getenv("NUNTIUS_ICMP_TARGET")
	if target == "" {
		t.Skip("NUNTIUS_ICMP_TARGET is not set")
	}
	address, err := netip.ParseAddr(target)
	if err != nil {
		t.Fatal("NUNTIUS_ICMP_TARGET is not an IP address")
	}
	const count = 20
	ctx, timeout := context.Background(), 2*time.Second
	command := NewPathProbe()
	command.Ping(ctx, address, 1, timeout) // fill caches first

	var commandCost, commandRTT, nativeCost []float64
	below, commandLost, nativeLost := 0, 0, 0
	var nativeErr error
	for range count { // alternate, so both see the same conditions
		started := time.Now()
		result, err := command.Ping(ctx, address, 1, timeout)
		commandCost = append(commandCost, milliseconds(started))
		if err != nil {
			t.Fatal("the ping command could not run")
		}
		if sample := result.Samples[0]; sample.Success {
			commandRTT = append(commandRTT, *sample.RTTMS)
			if sample.RTTBelowMS > 0 {
				below++
			}
		} else {
			commandLost++
		}
		started = time.Now()
		if err := evaluationEcho(address, timeout); err != nil {
			nativeErr = err
			nativeLost++
		} else {
			nativeCost = append(nativeCost, milliseconds(started))
		}
	}
	report := func(name string, values []float64) {
		if len(values) == 0 {
			t.Logf("%-32s no values", name)
			return
		}
		slices.Sort(values)
		t.Logf("%-32s n=%d min=%.3f median=%.3f p95=%.3f max=%.3f ms", name, len(values), values[0], values[len(values)/2], values[len(values)*95/100], values[len(values)-1])
	}
	report("command: time per probe", commandCost)
	report("command: reported RTT", commandRTT)
	report("native: time per probe", nativeCost)
	t.Logf("command: %d lost, %d reported as a bound; native: %d lost", commandLost, below, nativeLost)
	if nativeErr != nil && address.IsLoopback() {
		t.Logf("native error: %v", nativeErr)
	}
}

func milliseconds(started time.Time) float64 {
	return float64(time.Since(started).Nanoseconds()) / 1e6
}
