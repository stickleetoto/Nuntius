package service

import "nuntius/internal/core/model"

// CompareTraces aligns both hop sequences on their common addresses before it
// compares positions, so one additional hop does not shift everything after it.
func CompareTraces(oldTrace, newTrace model.TraceResult) model.TraceComparison {
	c := model.TraceComparison{
		ReachedChanged: oldTrace.Reached != newTrace.Reached,
		OldReached:     oldTrace.Reached,
		NewReached:     newTrace.Reached,
	}
	shift, i, j := 0, 0, 0
	for _, anchor := range commonHops(oldTrace.Hops, newTrace.Hops) {
		compareSection(&c, oldTrace, newTrace, oldTrace.Hops[i:anchor[0]], newTrace.Hops[j:anchor[1]], shift)
		shift = newTrace.Hops[anchor[1]].Hop - oldTrace.Hops[anchor[0]].Hop
		i, j = anchor[0]+1, anchor[1]+1
	}
	compareSection(&c, oldTrace, newTrace, oldTrace.Hops[i:], newTrace.Hops[j:], shift)
	return c
}

// compareSection handles the hops between two common ones. Hops at the same
// distance after applying shift are pairs; the rest was added or removed.
func compareSection(c *model.TraceComparison, oldTrace, newTrace model.TraceResult, before, after []model.TraceHop, shift int) {
	for len(before) > 0 || len(after) > 0 {
		switch {
		case len(after) == 0 || len(before) > 0 && before[0].Hop+shift < after[0].Hop:
			hop := before[0]
			before = before[1:]
			if hop.Address == "" {
				c.UnknownHops = append(c.UnknownHops, model.TraceHopUnknown{BeforeHop: hop.Hop, Reason: model.HopUnresponsiveBefore})
			} else if endedBefore(newTrace, hop.Hop+shift) {
				c.UnknownHops = append(c.UnknownHops, model.TraceHopUnknown{BeforeHop: hop.Hop, BeforeAddress: hop.Address, Reason: model.HopNotTracedAfter})
			} else {
				c.RemovedHops = append(c.RemovedHops, hop)
			}
		case len(before) == 0 || after[0].Hop < before[0].Hop+shift:
			hop := after[0]
			after = after[1:]
			if hop.Address == "" {
				c.UnknownHops = append(c.UnknownHops, model.TraceHopUnknown{AfterHop: hop.Hop, Reason: model.HopUnresponsiveAfter})
			} else if endedBefore(oldTrace, hop.Hop-shift) {
				c.UnknownHops = append(c.UnknownHops, model.TraceHopUnknown{AfterHop: hop.Hop, AfterAddress: hop.Address, Reason: model.HopNotTracedBefore})
			} else {
				c.AddedHops = append(c.AddedHops, hop)
			}
		default:
			comparePair(c, before[0], after[0])
			before, after = before[1:], after[1:]
		}
	}
}

func comparePair(c *model.TraceComparison, before, after model.TraceHop) {
	if before.Address != "" && after.Address != "" {
		change := model.TraceHopAddressChange{Hop: before.Hop, BeforeAddress: before.Address, AfterAddress: after.Address}
		if after.Hop != before.Hop {
			change.AfterHop = after.Hop
		}
		c.AddressChanges = append(c.AddressChanges, change)
		return
	}
	reason := model.HopUnresponsiveBoth
	if before.Address != "" {
		reason = model.HopUnresponsiveAfter
	} else if after.Address != "" {
		reason = model.HopUnresponsiveBefore
	}
	c.UnknownHops = append(c.UnknownHops, model.TraceHopUnknown{BeforeHop: before.Hop, AfterHop: after.Hop, BeforeAddress: before.Address, AfterAddress: after.Address, Reason: reason})
}

// endedBefore reports whether trace stopped short of a hop number for a reason
// other than arriving at the target.
func endedBefore(trace model.TraceResult, hop int) bool {
	return !trace.Reached && (len(trace.Hops) == 0 || trace.Hops[len(trace.Hops)-1].Hop < hop)
}

// commonHops returns index pairs of a longest common subsequence of addresses.
// Hops without an address never match.
func commonHops(a, b []model.TraceHop) [][2]int {
	length := make([][]int, len(a)+1)
	for i := range length {
		length[i] = make([]int, len(b)+1)
	}
	same := func(i, j int) bool { return a[i].Address != "" && a[i].Address == b[j].Address }
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if same(i, j) {
				length[i][j] = length[i+1][j+1] + 1
			} else {
				length[i][j] = max(length[i+1][j], length[i][j+1])
			}
		}
	}
	var pairs [][2]int
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case same(i, j):
			pairs = append(pairs, [2]int{i, j})
			i, j = i+1, j+1
		case length[i+1][j] >= length[i][j+1]:
			i++
		default:
			j++
		}
	}
	return pairs
}
