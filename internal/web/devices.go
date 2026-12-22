package web

import (
	"context"
	"net/http"
	"slices"
	"time"

	"nuntius/internal/core/model"
	"nuntius/pkg/version"
)

// Devices reads what the hub knows about enrolled devices.
type Devices interface {
	Devices(context.Context) ([]model.HubNodeStatus, error)
	// LatestReport returns nil when the device never reported.
	LatestReport(ctx context.Context, nodeID string) (*model.HubReport, error)
}

type hubInfo struct {
	APIVersion  int    `json:"api_version"`
	ToolVersion string `json:"tool_version"`
	// Features tells a client what this hub can answer at all.
	Features struct {
		History   bool `json:"history"`
		Incidents bool `json:"incidents"`
	} `json:"features"`
}

func (s *Server) getHub(context.Context, *http.Request, query) (any, error) {
	out := hubInfo{APIVersion: 1, ToolVersion: version.Version}
	out.Features.History, out.Features.Incidents = s.history != nil, s.incidents != nil
	return out, nil
}

// device uses null for everything the hub does not know. A client cannot
// mistake null for zero or for a healthy state.
type device struct {
	ID                  string              `json:"device_id"`
	Alias               string              `json:"alias"`
	Group               *string             `json:"group"`
	OS                  *string             `json:"os"`
	Arch                *string             `json:"arch"`
	RegisteredAt        time.Time           `json:"registered_at"`
	Connection          model.HubConnection `json:"connection"`
	LastReceivedAt      *time.Time          `json:"last_received_at"`
	LastObservedAt      *time.Time          `json:"last_observed_at"`
	IntervalSeconds     *int                `json:"interval_seconds"`
	ClockOffsetSeconds  *float64            `json:"clock_offset_seconds"`
	ClockWarning        bool                `json:"clock_warning"`
	Reports             int                 `json:"reports"`
	CertificateNotAfter *time.Time          `json:"certificate_not_after"`
}

// known returns nil for the zero value.
func known[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func deviceOf(n model.HubNodeStatus) device {
	d := device{
		ID: n.ID, Alias: n.Alias, Group: known(n.Group), OS: known(n.OS), Arch: known(n.Arch), RegisteredAt: n.RegisteredAt,
		Connection: n.Connection, LastReceivedAt: n.LastReceivedAt, LastObservedAt: n.LastObservedAt, IntervalSeconds: known(n.IntervalSeconds),
		ClockWarning: n.ClockWarning, Reports: n.Reports, CertificateNotAfter: n.CertificateNotAfter,
	}
	if n.LastReceivedAt != nil {
		d.ClockOffsetSeconds = &n.ClockOffsetSeconds
	}
	return d
}

// getDevices has no paging: the hub keeps all devices in one small file.
func (s *Server) getDevices(ctx context.Context, _ *http.Request, _ query) (any, error) {
	status, err := s.statusOf(ctx)
	if err != nil {
		return nil, err
	}
	out := struct {
		Devices []device `json:"devices"`
	}{make([]device, len(status))}
	for i, n := range status {
		out.Devices[i] = deviceOf(n)
	}
	return out, nil
}

// find also guards the measurement endpoints: only enrolled devices exist.
func (s *Server) find(ctx context.Context, r *http.Request) (model.HubNodeStatus, error) {
	status, err := s.statusOf(ctx)
	if err != nil {
		return model.HubNodeStatus{}, err
	}
	id := r.PathValue("id")
	i := slices.IndexFunc(status, func(n model.HubNodeStatus) bool { return n.ID == id })
	if i < 0 {
		return model.HubNodeStatus{}, &apiError{http.StatusNotFound, "unknown_device", "no such device is enrolled"}
	}
	return status[i], nil
}

type report struct {
	ReceivedAt  time.Time `json:"received_at"`
	ObservedAt  time.Time `json:"observed_at"`
	ToolVersion string    `json:"tool_version"`
	Links       []link    `json:"links"`
	Routes      struct {
		IPv4 route `json:"ipv4"`
		IPv6 route `json:"ipv6"`
	} `json:"routes"`
	DNS struct {
		Status      model.DNSStatus `json:"status"`
		ServerCount *int            `json:"server_count"`
	} `json:"dns"`
	Missing []model.MissingField `json:"missing"`
}

type link struct {
	Ref  string         `json:"ref"`
	Kind model.LinkKind `json:"kind"`
	Up   bool           `json:"up"`
	MTU  *int           `json:"mtu"`
}

type route struct {
	Default model.Presence `json:"default"`
	Link    *string        `json:"link"`
}

func routeOf(r model.DefaultRoute) route { return route{r.Default, known(r.LinkRef)} }

func reportOf(r model.HubReport) *report {
	o := r.Observation
	out := &report{
		ReceivedAt: r.ReceivedAt, ObservedAt: o.ObservedAt, ToolVersion: o.ToolVersion,
		Links: make([]link, len(o.Links)), Missing: append([]model.MissingField{}, o.Missing...),
	}
	for i, l := range o.Links {
		out.Links[i] = link{Ref: l.Ref, Kind: l.Kind, Up: l.Up, MTU: known(l.MTU)}
	}
	out.Routes.IPv4, out.Routes.IPv6 = routeOf(o.Routes.IPv4), routeOf(o.Routes.IPv6)
	out.DNS.Status = o.DNS.Status
	if o.DNS.Status != model.DNSUnknown {
		out.DNS.ServerCount = &o.DNS.ServerCount
	}
	return out
}

func (s *Server) getDevice(ctx context.Context, r *http.Request, _ query) (any, error) {
	status, err := s.find(ctx, r)
	if err != nil {
		return nil, err
	}
	latest, err := s.devices.LatestReport(ctx, status.ID)
	if err != nil {
		return nil, err
	}
	out := struct {
		Device device  `json:"device"`
		Report *report `json:"report"`
	}{Device: deviceOf(status)}
	if latest != nil {
		out.Report = reportOf(*latest)
	}
	return out, nil
}
