package service

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const maxResolvers = 8

// Windows lists these deprecated addresses on interfaces without an IPv6 DNS
// server. Nothing answers there.
var siteLocalPrefix = netip.MustParsePrefix("fec0::/10")

// DNSService compares how resolvers answer the same question.
type DNSService struct {
	Client    port.DNSClient
	Storage   port.ResolverStorage
	Collector port.Collector // supplies the system resolvers
	Budget    Budget
}

type DNSOptions struct {
	// Resolvers replaces the approved ones for this run.
	Resolvers  []string
	SkipSystem bool
	Types      []model.DNSRecordType // both when empty
	Timeout    time.Duration
}

// Compare queries the resolvers one after the other, so that they do not
// compete for bandwidth. It only contacts resolvers that the caller named, the
// user approved, or the system already uses.
func (s DNSService) Compare(ctx context.Context, name string, opts DNSOptions) (model.DNSComparison, error) {
	ctx, leave, err := s.Budget.enter(ctx)
	if err != nil {
		return model.DNSComparison{}, err
	}
	defer leave()
	return s.compare(ctx, name, opts)
}

func (s DNSService) compare(ctx context.Context, name string, opts DNSOptions) (model.DNSComparison, error) {
	started := time.Now()
	out := model.DNSComparison{Name: strings.TrimSpace(name), StartedAt: started.UTC(), Types: opts.Types, Resolvers: []model.DNSResolverResult{}}
	if address, err := ValidateHost(out.Name); err != nil || address.IsValid() {
		return out, errors.New("dns compare needs a host name")
	}
	if len(out.Types) == 0 {
		out.Types = []model.DNSRecordType{model.DNSTypeA, model.DNSTypeAAAA}
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultProbeTimeout
	}
	resolvers, servers, err := s.choose(ctx, opts, &out)
	if err != nil {
		return out, err
	}
	for i, resolver := range resolvers {
		result := model.DNSResolverResult{DNSResolver: resolver, Answers: []model.DNSAnswer{}}
		for _, kind := range out.Types {
			answer, err := s.Client.Query(ctx, servers[i], out.Name, kind, opts.Timeout)
			if err != nil {
				out.DurationMS = time.Since(started).Milliseconds()
				out.Incomplete = true
				if len(result.Answers) > 0 {
					out.Resolvers = append(out.Resolvers, result)
				}
				if errors.Is(ctx.Err(), context.DeadlineExceeded) && len(out.Resolvers) > 0 {
					return out, nil
				}
				return out, err
			}
			result.Answers = append(result.Answers, answer)
		}
		out.Resolvers = append(out.Resolvers, result)
	}
	out.DurationMS = time.Since(started).Milliseconds()
	return out, nil
}

func (s DNSService) choose(ctx context.Context, opts DNSOptions, out *model.DNSComparison) ([]model.DNSResolver, []netip.AddrPort, error) {
	var resolvers []model.DNSResolver
	var servers []netip.AddrPort
	add := func(text, source string) error {
		server, err := ParseResolver(text)
		if err != nil {
			return err
		}
		if !slices.Contains(servers, server) {
			servers = append(servers, server)
			resolvers = append(resolvers, model.DNSResolver{Address: resolverText(server), Source: source})
		}
		return nil
	}
	for _, text := range opts.Resolvers {
		if err := add(text, model.ResolverRequested); err != nil {
			return nil, nil, err
		}
	}
	if !opts.SkipSystem {
		state, err := s.Collector.Collect(ctx)
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err != nil || len(state.DNS.Servers) == 0 {
			out.Warnings = append(out.Warnings, "The resolvers of this system could not be read.")
		}
		for _, text := range state.DNS.Servers {
			if address, err := netip.ParseAddr(text); err != nil || siteLocalPrefix.Contains(address.WithZone("")) {
				continue
			}
			_ = add(text, model.ResolverSystem) // the system may list unusable entries
		}
	}
	if len(opts.Resolvers) == 0 {
		approved, err := s.Storage.Resolvers(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, resolver := range approved {
			if err := add(resolver.Address, model.ResolverApproved); err != nil {
				return nil, nil, fmt.Errorf("stored resolver: %w", err)
			}
		}
	}
	if len(servers) == 0 {
		return nil, nil, errors.New("there is no resolver to ask; name one or approve one with dns resolver add")
	}
	if len(servers) > maxResolvers {
		out.Warnings = append(out.Warnings, fmt.Sprintf("Only the first %d of %d resolvers were asked.", maxResolvers, len(servers)))
		resolvers, servers = resolvers[:maxResolvers], servers[:maxResolvers]
	}
	return resolvers, servers, nil
}

// ParseResolver accepts an IP address with an optional port.
func ParseResolver(text string) (netip.AddrPort, error) {
	text = strings.TrimSpace(text)
	server, err := netip.ParseAddrPort(text)
	if err != nil {
		address, addressErr := netip.ParseAddr(strings.Trim(text, "[]"))
		if addressErr != nil {
			return netip.AddrPort{}, fmt.Errorf("resolver %q must be an IP address with an optional port", text)
		}
		server = netip.AddrPortFrom(address, 53)
	}
	address := server.Addr().Unmap()
	if server.Port() == 0 || address.IsUnspecified() || address.IsMulticast() || address == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return netip.AddrPort{}, fmt.Errorf("%s cannot be used as a resolver", text)
	}
	return netip.AddrPortFrom(address, server.Port()), nil
}

func resolverText(server netip.AddrPort) string {
	if server.Port() == 53 {
		return server.Addr().String()
	}
	return server.String()
}

func (s DNSService) Approved(ctx context.Context) ([]model.ApprovedResolver, error) {
	return s.Storage.Resolvers(ctx)
}

func (s DNSService) Approve(ctx context.Context, text string) (model.ApprovedResolver, error) {
	server, err := ParseResolver(text)
	if err != nil {
		return model.ApprovedResolver{}, err
	}
	resolver := model.ApprovedResolver{Address: resolverText(server), AddedAt: time.Now().UTC()}
	return resolver, s.Storage.UpdateResolvers(ctx, func(resolvers []model.ApprovedResolver) ([]model.ApprovedResolver, error) {
		if slices.ContainsFunc(resolvers, func(r model.ApprovedResolver) bool { return r.Address == resolver.Address }) {
			return nil, fmt.Errorf("resolver %s is already approved", resolver.Address)
		}
		if len(resolvers) >= maxResolvers {
			return nil, fmt.Errorf("at most %d resolvers can be approved", maxResolvers)
		}
		return append(resolvers, resolver), nil
	})
}

func (s DNSService) Withdraw(ctx context.Context, text string) (model.ApprovedResolver, error) {
	server, err := ParseResolver(text)
	if err != nil {
		return model.ApprovedResolver{}, err
	}
	var removed model.ApprovedResolver
	err = s.Storage.UpdateResolvers(ctx, func(resolvers []model.ApprovedResolver) ([]model.ApprovedResolver, error) {
		i := slices.IndexFunc(resolvers, func(r model.ApprovedResolver) bool { return r.Address == resolverText(server) })
		if i < 0 {
			return nil, fmt.Errorf("resolver %s is not approved: %w", resolverText(server), port.ErrNotFound)
		}
		removed = resolvers[i]
		return slices.Delete(resolvers, i, i+1), nil
	})
	return removed, err
}
