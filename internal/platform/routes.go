package platform

import (
	"context"
	"fmt"
	"nuntius/internal/core/model"
	"strconv"
	"strings"
)

func defaultPrefix(ipv6 bool) string {
	if ipv6 {
		return "::/0"
	}
	return "0.0.0.0/0"
}

func dualStackRoutes(ctx context.Context, read func(context.Context, bool) ([]model.Route, error)) ([]model.Route, []string) {
	var routes []model.Route
	var warnings []string
	for _, v6 := range []bool{false, true} {
		family, err := read(ctx, v6)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("routes: %s: %v", defaultPrefix(v6), err))
			continue
		}
		routes = append(routes, family...)
	}
	return normalizeRoutes(routes), warnings
}

func parseIPRoutes(out string, ipv6 bool) []model.Route {
	var routes []model.Route
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		switch fields[0] {
		case "blackhole", "unreachable", "prohibit", "throw":
			continue
		}
		r := model.Route{Raw: line}
		if len(fields) > 0 {
			r.Destination = fields[0]
			if r.Destination == "default" {
				r.Destination = defaultPrefix(ipv6)
			}
		}
		for i := 1; i < len(fields); i++ {
			switch fields[i] {
			case "via":
				if i+1 < len(fields) {
					r.Gateway = fields[i+1]
					i++
				}
			case "dev":
				if i+1 < len(fields) {
					r.Interface = fields[i+1]
					i++
				}
			case "metric":
				if i+1 < len(fields) {
					r.Metric, _ = strconv.Atoi(fields[i+1])
					i++
				}
			}
		}
		routes = append(routes, r)
	}
	return routes
}

// netstat layouts can include Refs/Use or an optional trailing Expire.
func parseNetstatRoutes(out string, ipv6 bool) []model.Route {
	var routes []model.Route
	column := -1
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		if fields[0] == "Destination" {
			column = -1
			for i, name := range fields {
				if name == "Netif" || name == "Netif." {
					column = i
					break
				}
			}
			continue
		}
		if column < 0 || column >= len(fields) || strings.ContainsAny(fields[2], "RB") {
			continue
		}
		dst := fields[0]
		if dst == "default" {
			dst = defaultPrefix(ipv6)
		}
		if ipv6 {
			host, prefix, ok := strings.Cut(dst, "/")
			host, _, _ = strings.Cut(host, "%")
			dst = host
			if ok {
				dst += "/" + prefix
			}
		}
		routes = append(routes, model.Route{Destination: dst, Gateway: fields[1], Interface: fields[column], Raw: strings.TrimSpace(line)})
	}
	return routes
}
