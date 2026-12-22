package mcptoken

import (
	"errors"
	"slices"
	"strings"

	"nuntius/internal/core/model"
)

// All grants every device, including future ones. It must be written out, so
// that an empty scope cannot grant everything by mistake.
const All = "*"

// Scope names what a token may see. A device is covered by its ID or by the
// group it is in at the time of the request.
type Scope struct {
	Devices []string `json:"devices"`
	Groups  []string `json:"groups"`
}

func (s Scope) Covers(n model.Node) bool {
	return slices.Contains(s.Devices, All) || slices.Contains(s.Devices, n.ID) || n.Group != "" && slices.Contains(s.Groups, n.Group)
}

func (s Scope) validate() error {
	blank := func(text string) bool { return strings.TrimSpace(text) == "" }
	switch {
	case len(s.Devices)+len(s.Groups) == 0:
		return errors.New("name at least one device or group, or \"*\" as device for all")
	case slices.ContainsFunc(s.Devices, blank) || slices.ContainsFunc(s.Groups, blank):
		return errors.New("device and group names must not be empty")
	case slices.Contains(s.Groups, All):
		return errors.New("use \"*\" as device, not as group, to allow all devices")
	case slices.Contains(s.Devices, All) && len(s.Devices)+len(s.Groups) > 1:
		return errors.New("\"*\" already covers all devices; do not combine it")
	}
	return nil
}
