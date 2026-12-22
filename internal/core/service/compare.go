package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const DefaultMaxSkew = 10 * time.Minute

const (
	WarningSkew    = "observation_skew"
	WarningMissing = "missing_data"
	WarningDamaged = "damaged_data"
)

// ComparisonService compares stored observations of two devices without any
// network access.
type ComparisonService struct {
	Nodes        NodeService
	Observations port.ObservationStorage
	Storage      port.ComparisonStorage
}

// Compare picks the most recent pair within maxSkew. Without such a pair it
// uses the two observations closest in time and adds a warning. Damaged
// observations are skipped: the result has a warning and comes with a
// port.DamagedError.
func (s ComparisonService) Compare(ctx context.Context, refA, refB string, maxSkew time.Duration) (model.NodeComparison, error) {
	if maxSkew <= 0 {
		return model.NodeComparison{}, errors.New("allowed time difference must be positive")
	}
	a, err := s.Nodes.Resolve(ctx, refA)
	if err != nil {
		return model.NodeComparison{}, err
	}
	b, err := s.Nodes.Resolve(ctx, refB)
	if err != nil {
		return model.NodeComparison{}, err
	}
	if a.ID == b.ID {
		return model.NodeComparison{}, errors.New("choose two different devices")
	}
	damaged := &port.DamagedError{}
	seriesA, err := s.series(ctx, a, damaged)
	if err != nil {
		return model.NodeComparison{}, err
	}
	seriesB, err := s.series(ctx, b, damaged)
	if err != nil {
		return model.NodeComparison{}, err
	}
	i, j := pickPair(seriesA, seriesB, maxSkew)
	c := CompareObservations(a, b, seriesA[i], seriesB[j], maxSkew)
	if n := len(damaged.Entries); n > 0 {
		c.Warnings = append(c.Warnings, model.ComparisonWarning{Code: WarningDamaged, Message: fmt.Sprintf(
			"Damaged observations skipped: %d. A closer or newer pair may exist.", n)})
		return c, damaged
	}
	return c, nil
}

// series collects damaged entries in damaged unless nothing else is left.
func (s ComparisonService) series(ctx context.Context, node model.Node, damaged *port.DamagedError) ([]model.Observation, error) {
	series, err := s.Observations.Observations(ctx, node.ID, 0)
	if skipped, ok := err.(*port.DamagedError); ok && len(series) > 0 {
		damaged.Entries, err = append(damaged.Entries, skipped.Entries...), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read observations of %q: %w", node.Alias, err)
	}
	if len(series) == 0 {
		return nil, fmt.Errorf("no observations stored for %q", node.Alias)
	}
	return series, nil
}

func (s ComparisonService) Save(ctx context.Context, c model.NodeComparison) error {
	return s.Storage.SaveComparison(ctx, c)
}

// Recent returns the readable comparisons together with a port.DamagedError when
// others were skipped.
func (s ComparisonService) Recent(ctx context.Context, limit int) ([]model.NodeComparison, error) {
	if limit < 1 || limit > MaxHistoryLimit {
		return nil, fmt.Errorf("limit must be between 1 and %d", MaxHistoryLimit)
	}
	return s.Storage.Comparisons(ctx, limit)
}

// pickPair walks both series, sorted newest first, once.
func pickPair(a, b []model.Observation, maxSkew time.Duration) (int, int) {
	bestI, bestJ, best := 0, 0, time.Duration(-1)
	for i, j := 0, 0; i < len(a) && j < len(b); {
		diff := a[i].ObservedAt.Sub(b[j].ObservedAt)
		if best < 0 || diff.Abs() < best {
			bestI, bestJ, best = i, j, diff.Abs()
		}
		if diff.Abs() <= maxSkew {
			// The newer pair wins, but a closer partner for the later
			// observation may follow directly.
			if diff > 0 && i+1 < len(a) && a[i+1].ObservedAt.Sub(b[j].ObservedAt).Abs() < diff {
				i++
				continue
			}
			if diff < 0 && j+1 < len(b) && a[i].ObservedAt.Sub(b[j+1].ObservedAt).Abs() < -diff {
				j++
				continue
			}
			return i, j
		}
		if diff > 0 {
			i++
		} else {
			j++
		}
	}
	return bestI, bestJ
}

// CompareObservations reports a difference only when both sides have a value.
func CompareObservations(nodeA, nodeB model.Node, a, b model.Observation, maxSkew time.Duration) model.NodeComparison {
	skew := a.ObservedAt.Sub(b.ObservedAt).Abs()
	c := model.NodeComparison{
		Version:     1,
		ID:          NewID(ComparisonIDPrefix),
		CreatedAt:   time.Now().UTC(),
		A:           comparisonSide(nodeA, a),
		B:           comparisonSide(nodeB, b),
		SkewSeconds: skew.Seconds(),
		MaxSkew:     maxSkew.Seconds(),
		Warnings:    []model.ComparisonWarning{},
	}
	add := func(field, left, right string) {
		status := model.ComparisonDifferent
		switch {
		case left == "" || right == "":
			status = model.ComparisonUnknown
		case left == right:
			status = model.ComparisonSame
		}
		c.Items = append(c.Items, model.ComparisonItem{Field: field, Status: status, A: left, B: right})
	}
	for _, family := range []struct {
		name string
		a, b model.DefaultRoute
	}{{"ipv4", a.Routes.IPv4, b.Routes.IPv4}, {"ipv6", a.Routes.IPv6, b.Routes.IPv6}} {
		add(family.name+".default_route", known(string(family.a.Default)), known(string(family.b.Default)))
		if family.a.Default == model.Absent && family.b.Default == model.Absent {
			continue
		}
		linkA, linkB := routeLink(a, family.a), routeLink(b, family.b)
		add(family.name+".link_kind", string(linkA.Kind), string(linkB.Kind))
		add(family.name+".mtu", mtuText(linkA), mtuText(linkB))
	}
	add("dns.status", known(string(a.DNS.Status)), known(string(b.DNS.Status)))
	add("dns.server_count", complete(a, "dns.server_count", serverCount(a.DNS)), complete(b, "dns.server_count", serverCount(b.DNS)))
	add("links.up", complete(a, "links", upKinds(a.Links)), complete(b, "links", upKinds(b.Links)))

	if skew > maxSkew {
		c.Warnings = append(c.Warnings, model.ComparisonWarning{Code: WarningSkew, Message: fmt.Sprintf(
			"Observations are %s apart, more than the allowed %s. Differences may come from changes over time.", skew.Round(time.Second), maxSkew)})
	}
	if len(a.Missing)+len(b.Missing) > 0 {
		c.Warnings = append(c.Warnings, model.ComparisonWarning{Code: WarningMissing, Message: "Some values were not collected and are shown as unknown."})
	}
	return c
}

// complete returns "" for unknown when the list behind value was cut. What was
// left out could change the answer.
func complete(o model.Observation, field, value string) string {
	if slices.Contains(o.Missing, model.MissingField{Field: field, Reason: model.MissingTruncated}) {
		return ""
	}
	return value
}

func comparisonSide(node model.Node, o model.Observation) model.ComparisonSide {
	return model.ComparisonSide{NodeID: node.ID, Alias: node.Alias, ObservationID: o.ID, ObservedAt: o.ObservedAt, Missing: o.Missing}
}

func routeLink(o model.Observation, route model.DefaultRoute) model.ObservedLink {
	for _, link := range o.Links {
		if route.LinkRef != "" && link.Ref == route.LinkRef {
			return link
		}
	}
	return model.ObservedLink{}
}

func known(value string) string {
	if value == "unknown" {
		return ""
	}
	return value
}

func mtuText(link model.ObservedLink) string {
	if link.MTU <= 0 {
		return ""
	}
	return strconv.Itoa(link.MTU)
}

func serverCount(dns model.ObservedDNS) string {
	if dns.Status == model.DNSUnknown {
		return ""
	}
	return strconv.Itoa(dns.ServerCount)
}

// upKinds ignores loopback and virtual links, which exist on every host and
// say nothing about connectivity.
func upKinds(links []model.ObservedLink) string {
	var kinds []string
	for _, link := range links {
		if link.Up && link.Kind != model.LinkLoopback && link.Kind != model.LinkVirtual && !slices.Contains(kinds, string(link.Kind)) {
			kinds = append(kinds, string(link.Kind))
		}
	}
	if len(kinds) == 0 {
		return "none"
	}
	slices.Sort(kinds)
	return strings.Join(kinds, ",")
}
