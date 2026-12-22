//go:build !windows

package platform

import (
	"errors"

	"nuntius/internal/core/port"
)

// NewNativePathProbe is only adopted on Windows. ADR 0003 has the reasons.
func NewNativePathProbe() (port.PathProbe, error) {
	return nil, errors.New("native ICMP measurement is only available on Windows")
}
