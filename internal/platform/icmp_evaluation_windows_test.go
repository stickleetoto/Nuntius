package platform

import (
	"errors"
	"net/netip"
	"time"
)

func evaluationEcho(address netip.Addr, timeout time.Duration) error {
	if sample := nativeEcho(address, timeout); !sample.Success {
		return errors.New(sampleErrors[sample.Status])
	}
	return nil
}
