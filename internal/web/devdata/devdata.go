// Package devdata writes simulated devices into a real hub store. Only tests
// and the development server use it; the nuntius program does not contain it.
package devdata

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"path/filepath"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/history"
	"nuntius/internal/hub"
	"nuntius/internal/storage/daylog"
	"nuntius/internal/storage/hubstore"
)

// Devices with a fixed role. All later ones are healthy.
const (
	Silent = iota
	Late
	NeverSeen
	WrongClock
	Removed
	Incomplete
	SetBackClock
	Slow
	Lossy
	WithGaps
	roles
)

var names = [roles]string{"garage-pi", "desk-pc", "spare-pi", "attic-pi", "old-laptop", "hall-tablet", "test-vm", "kitchen-pi", "nas", "workshop-pi"}

const interval = 5 * time.Minute

type Data struct {
	Hub     *hubstore.Store
	History *history.Store
	Start   time.Time
	Now     time.Time
	Devices int
}

func ID(n int) string { return fmt.Sprintf("node-%032x", n+1) }

func Name(n int) string {
	if n < roles {
		return names[n]
	}
	return fmt.Sprintf("sensor-%02d", n-roles+1)
}

func group(n int) string { return []string{"home", "home", "lab", "office", ""}[n%5] }

// Open names the stores below a Nuntius directory without writing anything.
func Open(root string, devices, days int, now time.Time) *Data {
	return &Data{
		Hub: hubstore.New(root), History: history.New(filepath.Join(root, "hub", "history")), Devices: devices,
		Now: now.UTC(), Start: daylog.Day(now).Add(-time.Duration(days-1) * 24 * time.Hour),
	}
}

// Fill creates the hub, its devices, one report each and their measurements.
func (d *Data) Fill(ctx context.Context) error {
	if _, err := (hub.Admin{Store: d.Hub, Actor: "simulation"}).Init(ctx, nil, hub.DefaultCertDays); err != nil {
		return err
	}
	err := d.Hub.Update(ctx, func(s *hubstore.State) error {
		for n := range d.Devices {
			node := model.HubNode{
				Node:         model.Node{ID: ID(n), Alias: Name(n), Group: group(n), OS: []string{"linux", "windows", "darwin"}[n%3], Arch: []string{"arm64", "amd64"}[n%2], RegisteredAt: d.Start},
				State:        model.HubNodeActive,
				Certificates: []model.IssuedCertificate{{Serial: fmt.Sprint(n), IssuedAt: d.Start, NotAfter: d.Now.Add(60 * 24 * time.Hour)}},
			}
			switch n {
			case Removed:
				node.State, node.RevokedAt = model.HubNodeRevoked, &d.Now
			case Silent:
				node.Certificates[0].NotAfter = d.Now.Add(-2 * time.Hour)
			}
			s.Nodes = append(s.Nodes, node)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for n := range d.Devices {
		if n == NeverSeen {
			continue
		}
		if err := d.Report(ctx, n, d.lastReport(n)); err != nil {
			return err
		}
		if err := d.measure(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

func (d *Data) lastReport(n int) time.Time {
	switch n {
	case Silent:
		return d.Now.Add(-27 * time.Hour)
	case Late:
		return d.Now.Add(-18 * time.Minute)
	case Removed:
		return d.Now.Add(-9 * 24 * time.Hour)
	case SetBackClock:
		return d.Now.Add(20 * time.Minute)
	}
	return d.Now.Add(-time.Duration(n%4) * time.Minute)
}

// Report stores one observation of a device as the hub would.
func (d *Data) Report(ctx context.Context, n int, at time.Time) error {
	o := model.Observation{
		Format: model.ObservationFormat, Version: model.ObservationVersion, ID: service.NewID(service.ObservationIDPrefix), NodeID: ID(n), ObservedAt: at,
		ToolVersion: "1.3.0-simulated", Source: model.ObservationSource{OS: "linux", Arch: "arm64"}, Detail: model.DetailBasic,
		Links: []model.ObservedLink{
			{Ref: "loopback-1", Kind: model.LinkLoopback, Up: true, MTU: 65536},
			{Ref: "ethernet-1", Kind: model.LinkEthernet, Up: true, MTU: 1500},
			{Ref: "wifi-1", Kind: model.LinkWiFi, Up: n%2 == 0, MTU: 1500},
			{Ref: "tunnel-1", Kind: model.LinkTunnel, Up: true, MTU: 1280},
		},
		Routes: model.ObservedRoutes{IPv4: model.DefaultRoute{Default: model.Present, LinkRef: "ethernet-1"}, IPv6: model.DefaultRoute{Default: model.Absent}},
		DNS:    model.ObservedDNS{Status: model.DNSConfigured, ServerCount: 2}, Missing: []model.MissingField{},
	}
	if n == Incomplete {
		o.Links[1].MTU = 0
		o.Routes.IPv4.LinkRef, o.Routes.IPv6.Default, o.DNS = "", model.PresenceUnknown, model.ObservedDNS{Status: model.DNSUnknown}
		o.Missing = []model.MissingField{
			{Field: "routes.ipv4.link", Reason: model.MissingUnresolved},
			{Field: "routes.ipv6", Reason: model.MissingCollectorFailed},
			{Field: "dns", Reason: model.MissingCollectorFailed},
		}
	}
	sent := at
	if n == WrongClock {
		sent = at.Add(-14 * time.Minute)
	}
	_, err := d.Hub.SaveReport(ctx, model.HubReport{ReceivedAt: at, SentAt: sent, IntervalSeconds: int(interval / time.Second), Observation: o})
	return err
}

// absent reports whether a device was off at a time.
func (d *Data) absent(n int, at time.Time) bool {
	ago := d.Now.Sub(at)
	return n == WithGaps && (ago > 9*time.Hour && ago < 13*time.Hour || ago > 10*24*time.Hour && ago < 11*24*time.Hour)
}

func (d *Data) measure(ctx context.Context, n int) error {
	random := rand.New(rand.NewPCG(uint64(n), 1))
	targets := []string{"gateway"}
	if n < roles {
		targets = append(targets, "web")
	}
	until := d.Now
	if last := d.lastReport(n); last.Before(until) {
		until = last
	}
	var batch []model.Measurement
	id := 0
	for t, target := range targets {
		base := float64(4+n%7) + float64(t)*18
		for at := d.Start.Add(time.Duration(n) * time.Second); at.Before(until); at = at.Add(interval) {
			id++
			if d.absent(n, at) {
				continue
			}
			ago := d.Now.Sub(at)
			level, loss := base*(1+0.25*math.Sin(float64(at.Hour())/24*2*math.Pi)), 0.002
			switch {
			case n == Slow && t == 1 && ago < 3*time.Hour:
				level *= 6
			case n == Lossy && t == 0 && ago > 50*time.Hour && ago < 53*time.Hour:
				loss = 0.35
			case n == Lossy && t == 0 && ago > 5*time.Hour && ago < 7*time.Hour:
				loss = 1
			}
			m := model.Measurement{
				ID: fmt.Sprintf("msr-%032x", id), Series: model.Series{NodeID: ID(n), Target: target, Family: "ipv4", Metric: "echo_rtt", Unit: "ms"},
				At: at, IntervalSeconds: int(interval / time.Second), Attempts: 4, Values: []float64{},
			}
			for range m.Attempts {
				if random.Float64() >= loss {
					m.Values = append(m.Values, math.Round(level*(0.9+random.ExpFloat64()*0.12)*100)/100)
				}
			}
			if failed := m.Attempts - len(m.Values); failed > 0 {
				m.Failures = map[string]int{"timeout": failed}
			}
			batch = append(batch, m)
		}
	}
	if len(batch) == 0 {
		return nil
	}
	if _, err := d.History.AppendMeasurements(ctx, ID(n), batch); err != nil {
		return err
	}
	_, err := d.History.Rollup(ctx, ID(n))
	return err
}
