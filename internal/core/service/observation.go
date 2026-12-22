package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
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

	unavailable := unavailableCategories(state)
	missing := func(field string, reason model.MissingReason) {
		o.Missing = append(o.Missing, model.MissingField{Field: field, Reason: reason})
	}
	truncated := func(field string) {
		entry := model.MissingField{Field: field, Reason: model.MissingTruncated}
		if !slices.Contains(o.Missing, entry) {
			o.Missing = append(o.Missing, entry)
		}
	}
	if len(state.Interfaces) > maxObservedItems {
		ipv4, _ := defaultInterface(state.Routes, "0.0.0.0/0", facts.EgressIPv4)
		ipv6, _ := defaultInterface(state.Routes, "::/0", facts.EgressIPv6)
		state.Interfaces = capInterfaces(state.Interfaces, ipv4, ipv6)
		truncated("links")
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

	route := func(field, prefix, egress string, failed bool) model.DefaultRoute {
		link, found := defaultInterface(state.Routes, prefix, egress)
		if failed && egress == "" {
			missing(field, model.MissingCollectorFailed)
			return model.DefaultRoute{Default: model.PresenceUnknown}
		}
		if !found {
			return model.DefaultRoute{Default: model.Absent}
		}
		ref := refs[link]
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
		o.DNS = model.ObservedDNS{Status: model.DNSConfigured, ServerCount: min(len(servers), maxObservedServers)}
		if len(servers) > maxObservedServers {
			truncated("dns.server_count")
		}
	}

	if detail == model.DetailExtended {
		o.Extended = extendedDetail(state, refs, servers)
		fitDetail(&o, truncated)
	}
	return o
}

// capInterfaces keeps the first interfaces that fit in the exchange format and
// always those used by a default route.
func capInterfaces(all []model.NetworkInterface, keep ...string) []model.NetworkInterface {
	room := maxObservedItems
	for _, iface := range all {
		if slices.Contains(keep, iface.Name) {
			room--
		}
	}
	out := make([]model.NetworkInterface, 0, maxObservedItems)
	for _, iface := range all {
		kept := slices.Contains(keep, iface.Name)
		if !kept && room > 0 {
			kept = true
			room--
		}
		if kept && len(out) < maxObservedItems {
			out = append(out, iface)
		}
	}
	return out
}

func extendedDetail(state model.NetworkState, refs map[string]string, servers []string) *model.ExtendedDetail {
	out := &model.ExtendedDetail{Hostname: hideMAC(state.Hostname)}
	for _, server := range servers {
		out.DNSServers = append(out.DNSServers, hideMAC(server))
	}
	for _, iface := range state.Interfaces {
		link := model.ExtendedLink{Ref: refs[iface.Name], Name: hideMAC(iface.Name)}
		for _, address := range iface.Addresses {
			link.Addresses = append(link.Addresses, hideMAC(address.CIDR))
		}
		out.Links = append(out.Links, link)
	}
	seen := map[string]bool{}
	for _, route := range state.Routes {
		gateway := hideMAC(route.Gateway)
		if (route.Destination == "0.0.0.0/0" || route.Destination == "::/0") && gateway != "" && !seen[gateway] {
			seen[gateway] = true
			out.Gateways = append(out.Gateways, gateway)
		}
	}
	sort.Strings(out.Gateways)
	return out
}

// fitDetail shortens the optional detail to what readers accept. Everything
// outside it is far smaller than the file limit.
func fitDetail(o *model.Observation, truncated func(string)) {
	e := o.Extended
	text := func(field string, value *string) {
		if !plainText(*value) {
			*value = toPlainText(*value)
			truncated(field)
		}
	}
	list := func(field string, values *[]string, limit int) {
		if len(*values) > limit {
			*values = (*values)[:limit:limit]
			truncated(field)
		}
		if len(*values) == 0 {
			*values = nil
		}
		for i := range *values {
			text(field, &(*values)[i])
		}
	}
	addresses := func(limit int) func() {
		return func() {
			for i := range e.Links {
				list("extended.links.addresses", &e.Links[i].Addresses, limit)
			}
		}
	}
	text("extended.hostname", &e.Hostname)
	for i := range e.Links {
		text("extended.links.name", &e.Links[i].Name)
	}
	addresses(maxObservedItems)()
	list("extended.dns_servers", &e.DNSServers, maxObservedItems)
	list("extended.default_gateways", &e.Gateways, maxObservedItems)

	for _, reduce := range []func(){
		addresses(64), addresses(16), addresses(4), addresses(0),
		func() { e.Links = nil; truncated("extended.links") },
		func() { list("extended.dns_servers", &e.DNSServers, 0) },
		func() { list("extended.default_gateways", &e.Gateways, 0) },
	} {
		if data, err := marshalObservation(*o); err != nil || len(data) <= MaxObservationBytes {
			return
		}
		reduce()
	}
}

var macText = regexp.MustCompile(`(?i)[0-9a-f]{12,}|([0-9a-f]{1,2}:){5}[0-9a-f]{1,2}|([0-9a-f]{2}[._-]){5}[0-9a-f]{2}|([0-9a-f]{4}\.){2}[0-9a-f]{4}`)

// hideMAC removes hardware addresses from a name or address. Linux names USB
// adapters after theirs, and an EUI-64 address holds it around the bytes ff:fe,
// so only the network part of such an address is kept.
func hideMAC(text string) string {
	bare := text
	if i := strings.IndexAny(text, "%/"); i >= 0 {
		bare = text[:i]
	}
	ip, err := netip.ParseAddr(bare)
	if err != nil {
		return macText.ReplaceAllString(text, "(hidden)")
	}
	if raw := ip.As16(); ip.Is6() && raw[11] == 0xff && raw[12] == 0xfe {
		network, _ := ip.Prefix(64)
		return network.String()
	}
	return bare + macText.ReplaceAllString(text[len(bare):], "(hidden)")
}

// defaultInterface prefers the interface the OS picks for outgoing traffic.
// The route table alone can mislead: Windows adds a per-interface metric, and
// VPNs use two half routes or a policy rule instead of a default route.
func defaultInterface(routes []model.Route, prefix, egress string) (name string, found bool) {
	if egress != "" {
		return egress, true
	}
	var best *model.Route
	for i := range routes {
		if routes[i].Destination == prefix && (best == nil || routes[i].Metric < best.Metric) {
			best = &routes[i]
		}
	}
	if best == nil {
		return "", false
	}
	return best.Interface, true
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
