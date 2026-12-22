package service

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const (
	maxTargets      = 100
	maxTargetChecks = 16
)

var hostLabel = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?$`)

// TargetService manages the hosts that the user approved for measurements.
type TargetService struct{ Storage port.TargetStorage }

func (s TargetService) Add(ctx context.Context, target model.TargetProfile) (model.TargetProfile, error) {
	target.Name, target.Host = strings.TrimSpace(target.Name), strings.TrimSpace(target.Host)
	target, err := normalizeTarget(target)
	if err != nil {
		return model.TargetProfile{}, err
	}
	target.AddedAt = time.Now().UTC()
	err = s.Storage.UpdateTargets(ctx, func(targets []model.TargetProfile) ([]model.TargetProfile, error) {
		if _, err := findTarget(targets, target.Name); err == nil {
			return nil, fmt.Errorf("target %q already exists (remove it first to change it)", target.Name)
		}
		if len(targets) >= maxTargets {
			return nil, fmt.Errorf("at most %d targets can be registered", maxTargets)
		}
		return append(targets, target), nil
	})
	return target, err
}

func (s TargetService) List(ctx context.Context) ([]model.TargetProfile, error) {
	targets, err := s.Storage.Targets(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(targets, func(a, b model.TargetProfile) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return targets, nil
}

// Get accepts only the name of a registered target, never a host. The profile
// is validated again, because the file could have been edited by hand.
func (s TargetService) Get(ctx context.Context, name string) (model.TargetProfile, error) {
	targets, err := s.Storage.Targets(ctx)
	if err != nil {
		return model.TargetProfile{}, err
	}
	i, err := findTarget(targets, name)
	if err != nil {
		return model.TargetProfile{}, err
	}
	target, err := normalizeTarget(targets[i])
	if err != nil {
		return model.TargetProfile{}, fmt.Errorf("stored target %q is invalid: %w", name, err)
	}
	return target, nil
}

func (s TargetService) Remove(ctx context.Context, name string) (model.TargetProfile, error) {
	var removed model.TargetProfile
	err := s.Storage.UpdateTargets(ctx, func(targets []model.TargetProfile) ([]model.TargetProfile, error) {
		i, err := findTarget(targets, name)
		if err != nil {
			return nil, err
		}
		removed = targets[i]
		return slices.Delete(targets, i, i+1), nil
	})
	return removed, err
}

func findTarget(targets []model.TargetProfile, name string) (int, error) {
	name = strings.TrimSpace(name)
	i := slices.IndexFunc(targets, func(t model.TargetProfile) bool { return strings.EqualFold(t.Name, name) })
	if i < 0 {
		return 0, fmt.Errorf("target %q is not registered: %w", name, port.ErrNotFound)
	}
	return i, nil
}

func normalizeTarget(target model.TargetProfile) (model.TargetProfile, error) {
	if target.Name == "" {
		return target, errors.New("target name is required")
	}
	if err := validLabel("target name", target.Name); err != nil {
		return target, err
	}
	if _, err := ParseFamily(string(target.Family)); err != nil {
		return target, err
	}
	address, err := ValidateHost(target.Host)
	if err != nil {
		return target, err
	}
	if address.IsValid() && target.Family != "" && FamilyOf(address) != target.Family {
		return target, fmt.Errorf("%s is not an %s address", target.Host, target.Family.Label())
	}
	target.Checks, err = normalizeChecks(target.Checks)
	if err != nil {
		return target, err
	}
	if address.IsValid() && slices.Contains(target.Checks, model.TargetCheckDNS) {
		return target, errors.New("the dns check needs a host name, not an IP address")
	}
	return target, nil
}

// ValidateHost accepts a host name or a unicast IP address. The address is only
// valid for the latter.
func ValidateHost(host string) (netip.Addr, error) {
	if address, err := netip.ParseAddr(host); err == nil {
		address = address.Unmap()
		if address.Zone() != "" || !singleHost(address) {
			return netip.Addr{}, fmt.Errorf("%s cannot be used as a target", host)
		}
		return address, nil
	}
	name := strings.TrimSuffix(host, ".")
	if name == "" || len(name) > 253 {
		return netip.Addr{}, errors.New("host must be a name or IP address without scheme, port or path")
	}
	for _, label := range strings.Split(name, ".") {
		if !hostLabel.MatchString(label) {
			return netip.Addr{}, errors.New("host must be a name or IP address without scheme, port or path")
		}
	}
	return netip.Addr{}, nil
}

// singleHost is false for addresses that stand for no or many devices.
func singleHost(address netip.Addr) bool {
	return !address.IsUnspecified() && !address.IsMulticast() && address != netip.AddrFrom4([4]byte{255, 255, 255, 255})
}

// normalizeChecks removes repeats and puts quick checks first, so a slow trace
// cannot use up the time of the others.
func normalizeChecks(checks []string) ([]string, error) {
	var out []string
	for _, check := range checks {
		check = strings.ToLower(strings.TrimSpace(check))
		if checkRank(check) < 0 {
			return nil, fmt.Errorf("unknown check %q (use ping, trace, dns or tcp:PORT)", check)
		}
		if !slices.Contains(out, check) {
			out = append(out, check)
		}
	}
	if len(out) == 0 || len(out) > maxTargetChecks {
		return nil, fmt.Errorf("a target needs between 1 and %d checks", maxTargetChecks)
	}
	slices.SortStableFunc(out, func(a, b string) int { return checkRank(a) - checkRank(b) })
	return out, nil
}

// checkRank is the running order, or -1 for an unknown check.
func checkRank(check string) int {
	switch check {
	case model.TargetCheckDNS:
		return 0
	case model.TargetCheckPing:
		return 2
	case model.TargetCheckTrace:
		return 3
	}
	if checkPort(check) > 0 {
		return 1
	}
	return -1
}

// checkPort returns the port of a TCP check and 0 for anything else.
func checkPort(check string) int {
	text, ok := strings.CutPrefix(check, model.TargetCheckTCPPrefix)
	port, err := strconv.Atoi(text)
	if !ok || err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != text {
		return 0
	}
	return port
}
