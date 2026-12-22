package service

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const maxAliasRunes = 64

// NodeService manages the local registry of devices.
type NodeService struct {
	Storage      port.NodeStorage
	Observations port.ObservationStorage
	Now          func() time.Time
}

func (s NodeService) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// AddLocal registers this device and creates its permanent ID on first use.
func (s NodeService) AddLocal(ctx context.Context, alias, group string) (model.Node, error) {
	if err := ValidateLabels(alias, group); err != nil {
		return model.Node{}, err
	}
	// Refuse a taken alias before creating an ID, so a failed first
	// registration leaves nothing behind.
	nodes, err := s.Storage.Nodes(ctx)
	if err != nil {
		return model.Node{}, err
	}
	if err := aliasFree(nodes, alias, ""); err != nil {
		return model.Node{}, err
	}
	identity, err := s.Storage.EnsureIdentity(ctx)
	if err != nil {
		return model.Node{}, err
	}
	return s.Add(ctx, model.Node{ID: identity.ID, Alias: alias, Group: group, OS: runtime.GOOS, Arch: runtime.GOARCH})
}

// Add registers a device by ID. It never changes an existing entry.
func (s NodeService) Add(ctx context.Context, node model.Node) (model.Node, error) {
	node, added, err := s.getOrAdd(ctx, node)
	if err == nil && !added {
		return model.Node{}, fmt.Errorf("device is already registered as %q (use node rename to change its name)", node.Alias)
	}
	return node, err
}

// getOrAdd returns the registered entry when the ID is known already. Both
// steps share one lock, so parallel imports of a new device do not collide.
func (s NodeService) getOrAdd(ctx context.Context, node model.Node) (out model.Node, added bool, err error) {
	node.Alias, node.Group = strings.TrimSpace(node.Alias), strings.TrimSpace(node.Group)
	if !ValidID(NodeIDPrefix, node.ID) {
		return model.Node{}, false, errors.New("node ID must look like node- followed by 32 hexadecimal digits")
	}
	if err := ValidateLabels(node.Alias, node.Group); err != nil {
		return model.Node{}, false, err
	}
	node.RegisteredAt = s.now()
	err = s.Storage.UpdateNodes(ctx, func(nodes []model.Node) ([]model.Node, error) {
		for _, existing := range nodes {
			if existing.ID == node.ID {
				out, added = existing, false
				return nodes, nil
			}
		}
		if err := aliasFree(nodes, node.Alias, ""); err != nil {
			return nil, err
		}
		out, added = node, true
		return append(nodes, node), nil
	})
	if err != nil {
		return model.Node{}, false, err
	}
	return out, added, nil
}

func (s NodeService) Rename(ctx context.Context, ref, alias string) (model.Node, error) {
	alias = strings.TrimSpace(alias)
	if err := validAlias(alias); err != nil {
		return model.Node{}, err
	}
	return s.edit(ctx, ref, func(nodes []model.Node, node *model.Node) error {
		if err := aliasFree(nodes, alias, node.ID); err != nil {
			return err
		}
		node.Alias = alias
		return nil
	})
}

// SetGroup assigns a group. An empty group removes the assignment.
func (s NodeService) SetGroup(ctx context.Context, ref, group string) (model.Node, error) {
	group = strings.TrimSpace(group)
	if err := validGroup(group); err != nil {
		return model.Node{}, err
	}
	return s.edit(ctx, ref, func(_ []model.Node, node *model.Node) error {
		node.Group = group
		return nil
	})
}

func (s NodeService) setPlatform(ctx context.Context, id string, source model.ObservationSource) (model.Node, error) {
	return s.edit(ctx, id, func(_ []model.Node, node *model.Node) error {
		node.OS, node.Arch = source.OS, source.Arch
		return nil
	})
}

func (s NodeService) edit(ctx context.Context, ref string, change func([]model.Node, *model.Node) error) (model.Node, error) {
	var updated model.Node
	err := s.Storage.UpdateNodes(ctx, func(nodes []model.Node) ([]model.Node, error) {
		i, err := findNode(nodes, ref)
		if err != nil {
			return nil, err
		}
		if err := change(nodes, &nodes[i]); err != nil {
			return nil, err
		}
		updated = nodes[i]
		return nodes, nil
	})
	return updated, err
}

// Resolve accepts a registered ID or alias. Anything else is refused, which
// keeps callers from turning a reference into a file path.
func (s NodeService) Resolve(ctx context.Context, ref string) (model.Node, error) {
	nodes, err := s.Storage.Nodes(ctx)
	if err != nil {
		return model.Node{}, err
	}
	i, err := findNode(nodes, ref)
	if err != nil {
		return model.Node{}, err
	}
	return nodes[i], nil
}

// Latest returns the newest stored observation of a registered device without
// the fields that need consent. With a port.DamagedError it is the newest
// readable one.
func (s NodeService) Latest(ctx context.Context, ref string) (model.Node, *model.Observation, error) {
	node, err := s.Resolve(ctx, ref)
	if err != nil {
		return model.Node{}, nil, err
	}
	latest, err := s.Observations.Observations(ctx, node.ID, 1)
	if len(latest) == 0 {
		return node, nil, err
	}
	latest[0].Detail, latest[0].Extended = model.DetailBasic, nil
	return node, &latest[0], err
}

// PlanForget describes what Forget would delete, so the user can confirm it.
func (s NodeService) PlanForget(ctx context.Context, ref, observationID string) (model.ForgetResult, error) {
	node, err := s.Resolve(ctx, ref)
	if err != nil {
		return model.ForgetResult{}, err
	}
	identity, err := s.Storage.Identity(ctx)
	if err != nil && !errors.Is(err, port.ErrNoIdentity) {
		return model.ForgetResult{}, err
	}
	keys, err := s.Observations.ObservationIndex(ctx, node.ID)
	if err != nil {
		return model.ForgetResult{}, err
	}
	plan := model.ForgetResult{NodeID: node.ID, Alias: node.Alias, Observations: len(keys), Registration: node.ID != identity.ID}
	if observationID != "" {
		if !slices.ContainsFunc(keys, func(key model.ObservationKey) bool { return key.ID == observationID }) {
			return model.ForgetResult{}, fmt.Errorf("observation %q of %q: %w", observationID, node.Alias, port.ErrNotFound)
		}
		plan.Observations, plan.Registration = 1, false
	}
	return plan, nil
}

// Forget deletes stored observations first. If it is interrupted, the device
// is still listed and the command can be repeated.
func (s NodeService) Forget(ctx context.Context, plan model.ForgetResult, observationID string) (model.ForgetResult, error) {
	var err error
	if plan.Observations, err = s.Observations.DeleteObservations(ctx, plan.NodeID, observationID); err != nil || !plan.Registration {
		return plan, err
	}
	return plan, s.Storage.UpdateNodes(ctx, func(nodes []model.Node) ([]model.Node, error) {
		return slices.DeleteFunc(nodes, func(node model.Node) bool { return node.ID == plan.NodeID }), nil
	})
}

// List returns registered devices ordered by group and alias.
func (s NodeService) List(ctx context.Context) ([]model.NodeSummary, error) {
	nodes, err := s.Storage.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	identity, err := s.Storage.Identity(ctx)
	if err != nil && !errors.Is(err, port.ErrNoIdentity) {
		return nil, err
	}
	out := make([]model.NodeSummary, 0, len(nodes))
	for _, node := range nodes {
		item := model.NodeSummary{Node: node, Local: node.ID == identity.ID}
		if s.Observations != nil {
			keys, err := s.Observations.ObservationIndex(ctx, node.ID)
			if err != nil {
				return nil, err
			}
			item.Observations = len(keys)
			if len(keys) > 0 {
				last := keys[0].ObservedAt
				item.LastObservedAt = &last
			}
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return strings.ToLower(out[i].Alias) < strings.ToLower(out[j].Alias)
	})
	return out, nil
}

func findNode(nodes []model.Node, ref string) (int, error) {
	ref = strings.TrimSpace(ref)
	for i, node := range nodes {
		if node.ID == ref || sameAlias(node.Alias, ref) {
			return i, nil
		}
	}
	return 0, fmt.Errorf("device %q is not registered: %w", ref, port.ErrNotFound)
}

func aliasFree(nodes []model.Node, alias, except string) error {
	for _, node := range nodes {
		if node.ID != except && sameAlias(node.Alias, strings.TrimSpace(alias)) {
			return fmt.Errorf("name %q is already used by another device", node.Alias)
		}
	}
	return nil
}

// ValidateLabels checks a device name and an optional group.
func ValidateLabels(alias, group string) error {
	if err := validAlias(strings.TrimSpace(alias)); err != nil {
		return err
	}
	return validGroup(strings.TrimSpace(group))
}

func validAlias(alias string) error {
	if alias == "" {
		return errors.New("device name is required")
	}
	// An alias that looks like an ID could hide which device is meant.
	if strings.HasPrefix(strings.ToLower(alias), NodeIDPrefix+"-") {
		return errors.New("device name must not start with node-")
	}
	if strings.HasPrefix(alias, "-") {
		return errors.New("device name must not start with - because it would read as an option")
	}
	return validLabel("device name", alias)
}

func validGroup(group string) error {
	if group == "" {
		return nil
	}
	return validLabel("group", group)
}

func validLabel(what, value string) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxAliasRunes {
		return fmt.Errorf("%s must be at most %d characters", what, maxAliasRunes)
	}
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-()", r) {
			return fmt.Errorf("%s may contain letters, digits, spaces and ._-() only", what)
		}
	}
	return nil
}

func sameAlias(a, b string) bool { return strings.EqualFold(composeHangul(a), composeHangul(b)) }

// composeHangul joins conjoining jamo into syllables with the arithmetic from
// the Unicode standard, section 3.12. macOS often passes Korean text in the
// decomposed form, which looks the same but compares as different.
func composeHangul(s string) string {
	const (
		firstSyllable, lastSyllable        = 0xAC00, 0xD7A3
		firstLead, firstVowel, beforeTrail = 0x1100, 0x1161, 0x11A7
		leadCount, vowelCount, trailCount  = 19, 21, 28
	)
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if n := len(out); n > 0 {
			last := out[n-1]
			lead, vowel, trail := last-firstLead, r-firstVowel, r-beforeTrail
			if lead >= 0 && lead < leadCount && vowel >= 0 && vowel < vowelCount {
				out[n-1] = firstSyllable + (lead*vowelCount+vowel)*trailCount
				continue
			}
			open := last >= firstSyllable && last <= lastSyllable && (last-firstSyllable)%trailCount == 0
			if open && trail > 0 && trail < trailCount {
				out[n-1] = last + trail
				continue
			}
		}
		out = append(out, r)
	}
	return string(out)
}
