package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

// ErrNoFamilyAddress means the target exists only in the other address family.
var ErrNoFamilyAddress = errors.New("address family not available")

// ParseFamily accepts ipv4, ipv6 or an empty string for no preference.
func ParseFamily(text string) (model.AddressFamily, error) {
	switch family := model.AddressFamily(text); family {
	case "", model.IPv4, model.IPv6:
		return family, nil
	}
	return "", errors.New("address family must be ipv4 or ipv6")
}

func FamilyOf(address netip.Addr) model.AddressFamily {
	if address.Is4() {
		return model.IPv4
	}
	return model.IPv6
}

// ResolveAddress picks the address to measure. With a family it never falls
// back to the other one, because that would silently measure a different path.
func ResolveAddress(ctx context.Context, resolver port.Resolver, target string, family model.AddressFamily) (netip.Addr, error) {
	host := strings.TrimSpace(target)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return netip.Addr{}, errors.New("target is required")
	}
	missing := func() error {
		return fmt.Errorf("%w: %s has no %s address", ErrNoFamilyAddress, host, family.Label())
	}
	if address, err := netip.ParseAddr(host); err == nil {
		address = address.Unmap()
		if family != "" && FamilyOf(address) != family {
			return netip.Addr{}, missing()
		}
		return address, nil
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	network := map[model.AddressFamily]string{"": "ip", model.IPv4: "ip4", model.IPv6: "ip6"}[family]
	addresses, err := resolver.LookupNetIP(ctx, network, host)
	if err != nil {
		var dns *net.DNSError
		if family != "" && (errors.As(err, &dns) && dns.IsNotFound || errors.As(err, new(*net.AddrError))) {
			return netip.Addr{}, missing()
		}
		return netip.Addr{}, err
	}
	for _, address := range addresses {
		if address = address.Unmap(); family == "" || FamilyOf(address) == family {
			return address, nil
		}
	}
	if family != "" {
		return netip.Addr{}, missing()
	}
	return netip.Addr{}, fmt.Errorf("%s has no address", host)
}
