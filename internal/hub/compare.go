package hub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/hubstore"
)

// Compare compares the stored measurements of one target from two devices. A
// port.DamagedError accompanies a result that had to skip files.
func Compare(ctx context.Context, store *hubstore.Store, a, b, target string, since time.Time) (model.TargetComparison, error) {
	none := model.TargetComparison{}
	if _, err := store.Config(ctx); err != nil {
		return none, err
	}
	state, err := store.State(ctx)
	if err != nil {
		return none, err
	}
	nodeA, err := FindNode(state.Nodes, a)
	if err != nil {
		return none, err
	}
	nodeB, err := FindNode(state.Nodes, b)
	if err != nil {
		return none, err
	}
	if nodeA.ID == nodeB.ID {
		return none, errors.New("choose two different devices")
	}
	damaged := &port.DamagedError{}
	known := []string{}
	load := func(node *model.HubNode) ([]model.HubMeasurement, error) {
		all, err := store.Measurements(ctx, node.ID, 0)
		var skipped *port.DamagedError
		if errors.As(err, &skipped) {
			damaged.Entries = append(damaged.Entries, skipped.Entries...)
		} else if err != nil {
			return nil, err
		}
		var out []model.HubMeasurement
		for _, m := range all {
			name := m.Measurement.Target
			if !slices.Contains(known, name) {
				known = append(known, name)
			}
			if strings.EqualFold(name, target) && !service.MeasuredAt(m).Before(since) {
				out = append(out, m)
			}
		}
		return out, nil
	}
	measuredA, err := load(nodeA)
	if err != nil {
		return none, err
	}
	measuredB, err := load(nodeB)
	if err != nil {
		return none, err
	}
	i := slices.IndexFunc(known, func(name string) bool { return strings.EqualFold(name, target) })
	if i < 0 {
		hint := "none"
		if slices.Sort(known); len(known) > 0 {
			hint = strings.Join(known, ", ")
		}
		return none, fmt.Errorf("neither device sent results of target %q (known targets: %s)", target, hint)
	}
	result := service.CompareTarget(known[i], since, nodeA.Node, nodeB.Node, measuredA, measuredB)
	if len(damaged.Entries) > 0 {
		return result, damaged
	}
	return result, nil
}
