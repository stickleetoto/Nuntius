package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/pkg/version"
)

// ObservationService turns the local network state into an exchangeable summary.
type ObservationService struct {
	Collector port.Collector
	Inspector port.LinkInspector
	Nodes     port.NodeStorage
}

// Capture requires a registered device, so taking an observation never creates
// an identity as a side effect.
func (s ObservationService) Capture(ctx context.Context, detail model.DetailLevel) (model.Observation, error) {
	identity, err := s.Nodes.Identity(ctx)
	if errors.Is(err, port.ErrNoIdentity) {
		return model.Observation{}, errors.New("register this device first: nuntius node add <name>")
	}
	if err != nil {
		return model.Observation{}, err
	}
	state, err := s.Collector.Collect(ctx)
	if err != nil {
		return model.Observation{}, err
	}
	facts := LinkFacts{Kinds: s.Inspector.Kinds(ctx, state.Interfaces)}
	facts.EgressIPv4, facts.EgressIPv6 = s.Inspector.Egress(ctx, state.Interfaces)
	if err := ctx.Err(); err != nil {
		return model.Observation{}, err
	}
	return BuildObservation(identity.ID, state, facts, detail), nil
}

// LinkFacts are platform findings that the portable state does not contain.
type LinkFacts struct {
	Kinds                  map[string]model.LinkKind
	EgressIPv4, EgressIPv6 string
}

// BuildObservation copies an explicit list of fields. New collector fields stay
// out of exports until they are added here.
func BuildObservation(nodeID string, state model.NetworkState, facts LinkFacts, detail model.DetailLevel) model.Observation {
	o := model.Observation{
		Format:      model.ObservationFormat,
		Version:     model.ObservationVersion,
		ID:          NewID(ObservationIDPrefix),
		NodeID:      nodeID,
		ObservedAt:  state.CapturedAt.UTC(),
		ToolVersion: version.Version,
		Source:      model.ObservationSource{OS: state.OS, Arch: state.Arch},
		Detail:      detail,
		Links:       []model.ObservedLink{},
		Missing:     []model.MissingField{},
	}
	if o.ObservedAt.IsZero() {
		o.ObservedAt = time.Now().UTC()
	}

	refs := map[string]string{}
	counts := map[model.LinkKind]int{}
	for _, iface := range state.Interfaces {
		kind := facts.Kinds[iface.Name]
		if kind == "" {
			kind = model.LinkOther
		}
		counts[kind]++
		ref := fmt.Sprintf("%s-%d", kind, counts[kind])
		refs[iface.Name] = ref
		o.Links = append(o.Links, model.ObservedLink{Ref: ref, Kind: kind, Up: hasFlag(iface.Flags, "up"), MTU: max(iface.MTU, 0)})
	}

	unavailable := unavailableCategories(state)
	missing := func(field string, reason model.MissingReason) {
		o.Missing = append(o.Missing, model.MissingField{Field: field, Reason: reason})
	}
	route := func(field, prefix, egress string, failed bool) model.DefaultRoute {
		if failed {
			missing(field, model.MissingCollectorFailed)
			return model.DefaultRoute{Default: model.PresenceUnknown}
		}
		best := bestDefaultRoute(state.Routes, prefix, egress)
		if best == nil {
			return model.DefaultRoute{Default: model.Absent}
		}
		ref := refs[best.Interface]
		if ref == "" {
			missing(field+".link", model.MissingUnresolved)
		}
		return model.DefaultRoute{Default: model.Present, LinkRef: ref}
	}
	o.Routes.IPv4 = route("routes.ipv4", "0.0.0.0/0", facts.EgressIPv4, unavailable["route"] || unavailable["route4"])
	o.Routes.IPv6 = route("routes.ipv6", "::/0", facts.EgressIPv6, unavailable["route"] || unavailable["route6"])

	servers := usableDNSServers(state.DNS.Servers)
	switch {
	case unavailable["dns"]:
		o.DNS.Status = model.DNSUnknown
		missing("dns", model.MissingCollectorFailed)
	case len(servers) == 0:
		o.DNS.Status = model.DNSNone
	default:
		o.DNS = model.ObservedDNS{Status: model.DNSConfigured, ServerCount: len(servers)}
	}

	if detail == model.DetailExtended {
		o.Extended = extendedDetail(state, refs, servers)
	}
	return o
}

func extendedDetail(state model.NetworkState, refs map[string]string, servers []string) *model.ExtendedDetail {
	out := &model.ExtendedDetail{Hostname: state.Hostname, DNSServers: servers}
	for _, iface := range state.Interfaces {
		link := model.ExtendedLink{Ref: refs[iface.Name], Name: iface.Name}
		for _, address := range iface.Addresses {
			link.Addresses = append(link.Addresses, address.CIDR)
		}
		out.Links = append(out.Links, link)
	}
	seen := map[string]bool{}
	for _, route := range state.Routes {
		if (route.Destination == "0.0.0.0/0" || route.Destination == "::/0") && route.Gateway != "" && !seen[route.Gateway] {
			seen[route.Gateway] = true
			out.Gateways = append(out.Gateways, route.Gateway)
		}
	}
	sort.Strings(out.Gateways)
	return out
}

// bestDefaultRoute prefers the interface the OS picks for outgoing traffic.
// Route metrics alone can mislead: Windows adds a per-interface metric that is
// not part of the route entry.
func bestDefaultRoute(routes []model.Route, prefix, egress string) *model.Route {
	var best *model.Route
	for i := range routes {
		route := &routes[i]
		if route.Destination != prefix {
			continue
		}
		if egress != "" && route.Interface == egress {
			return route
		}
		if best == nil || route.Metric < best.Metric {
			best = route
		}
	}
	return best
}

// Windows lists three deprecated site-local resolvers on every interface
// without DNS settings. Counting them would hide a missing configuration.
func usableDNSServers(servers []string) []string {
	out := make([]string, 0, len(servers))
	for _, server := range servers {
		host, _, _ := strings.Cut(server, "%")
		if ip := net.ParseIP(host); ip != nil && ip.To4() == nil && ip[0] == 0xfe && ip[1]&0xc0 == 0xc0 {
			continue
		}
		out = append(out, server)
	}
	return out
}
