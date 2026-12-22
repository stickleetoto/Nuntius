package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os/user"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/hub"
	"nuntius/internal/osservice"
	"nuntius/internal/pki"
	"nuntius/internal/storage/hubstore"
)

const hubUsage = `usage:
  nuntius hub init [--host NAME[,NAME]] [--certificate-days 90]
  nuntius hub hosts [NAME[,NAME]]
  nuntius hub code [NAME] [--group G] [--ttl 10m] | --node DEVICE [--ttl 10m]
  nuntius hub serve [--listen ADDR] [--enroll-listen ADDR | --no-enroll] [--allow-remote]
  nuntius hub configure [the same options, for a hub that starts without any]
  nuntius hub nodes
  nuntius hub compare <device> <device> <target> [--since 24h]
  nuntius hub revoke <device> [--yes]
  nuntius hub audit [--limit 20]`

func (a *App) runHub(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) == 0 {
		return errors.New(hubUsage)
	}
	commands := map[string]func(context.Context, []string, bool) error{
		"init": a.hubInit, "hosts": a.hubHosts, "code": a.hubCode, "serve": a.hubServe, "configure": a.hubConfigure,
		"nodes": a.hubNodes, "compare": a.hubCompare, "revoke": a.hubRevoke, "audit": a.hubAudit,
	}
	run, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown hub command %q\n%s", args[0], hubUsage)
	}
	return run(ctx, args[1:], jsonMode)
}

func (a *App) hubAdmin() hub.Admin {
	actor := "unknown"
	if u, err := user.Current(); err == nil {
		actor = u.Username
	}
	return hub.Admin{Store: a.hub, Actor: actor}
}

func splitHosts(value string) []string { return strings.Split(value, ",") }

func (a *App) hubInit(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--host", "--certificate-days"}, nil)
	if err != nil {
		return err
	}
	if len(o.args) != 0 {
		return errors.New("usage: nuntius hub init [--host NAME[,NAME]] [--certificate-days 90]")
	}
	days, err := o.integer("--certificate-days", hub.DefaultCertDays, hub.MinCertDays, 825)
	if err != nil {
		return err
	}
	fingerprint, err := a.hubAdmin().Init(ctx, splitHosts(o.values["--host"]), days)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(map[string]any{"fingerprint": fingerprint, "certificate_days": days}, true)
	}
	fmt.Fprintf(a.out, "Hub created. Fingerprint %s\nIts private key is stored only on this machine. Nothing is listening yet.\nNext: nuntius hub serve\n", fingerprint)
	return nil
}

func (a *App) hubHosts(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) > 1 {
		return errors.New("usage: nuntius hub hosts [NAME[,NAME]]")
	}
	config, err := a.hub.Config(ctx)
	if err != nil {
		return err
	}
	hosts := config.Hosts
	if len(args) == 1 {
		if hosts, err = a.hubAdmin().SetHosts(ctx, splitHosts(args[0])); err != nil {
			return err
		}
	}
	if jsonMode {
		return a.printValue(map[string]any{"hosts": hosts}, true)
	}
	fmt.Fprintf(a.out, "Devices can reach this hub as: %s\n", strings.Join(append([]string{"localhost"}, hosts...), ", "))
	if len(args) == 1 {
		fmt.Fprintln(a.out, "Restart a running hub to use the new names.")
	}
	return nil
}

func (a *App) hubCode(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--group", "--ttl", "--node"}, nil)
	if err != nil {
		return err
	}
	if len(o.args) > 1 {
		return errors.New("usage: nuntius hub code [NAME] [--group G] [--ttl 10m] | --node DEVICE [--ttl 10m]")
	}
	lifetime, err := o.duration("--ttl", hub.DefaultCodeLifetime, time.Minute, hub.MaxCodeLifetime)
	if err != nil {
		return err
	}
	options := hub.CodeOptions{Lifetime: lifetime, Group: o.values["--group"], Node: o.values["--node"]}
	if len(o.args) == 1 {
		options.Alias = o.args[0]
	}
	code, stored, err := a.hubAdmin().CreateCode(ctx, options)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(map[string]any{"code": code, "code_id": stored.ID, "expires_at": stored.ExpiresAt}, true)
	}
	fmt.Fprintf(a.out, "%s\n", code)
	fmt.Fprintf(a.err, "Works once, until %s. Enter it on the device after: nuntius agent enroll <hub>\n", stored.ExpiresAt.Local().Format(time.TimeOnly))
	return nil
}

// listenOptions returns nil when args contains no option at all.
func listenOptions(command string, args []string) (*hubstore.Listen, error) {
	o, err := parseOptions(args, []string{"--listen", "--enroll-listen"}, []string{"--no-enroll", "--allow-remote"})
	if err != nil {
		return nil, err
	}
	if len(o.args) != 0 || o.flags["--no-enroll"] && o.values["--enroll-listen"] != "" {
		return nil, fmt.Errorf("usage: nuntius hub %s [--listen ADDR] [--enroll-listen ADDR | --no-enroll] [--allow-remote]", command)
	}
	if len(args) == 0 {
		return nil, nil
	}
	listen := defaultListen()
	listen.AllowRemote = o.flags["--allow-remote"]
	if value := o.values["--listen"]; value != "" {
		listen.Reports = value
	}
	if value := o.values["--enroll-listen"]; value != "" {
		listen.Enroll = value
	}
	if o.flags["--no-enroll"] {
		listen.Enroll = ""
	}
	return &listen, nil
}

func defaultListen() hubstore.Listen {
	return hubstore.Listen{Reports: hub.DefaultListen, Enroll: hub.DefaultEnrollListen}
}

func (a *App) hubConfigure(ctx context.Context, args []string, jsonMode bool) error {
	listen, err := listenOptions("configure", args)
	if err != nil {
		return err
	}
	if listen != nil {
		if err := a.hubAdmin().Configure(ctx, *listen); err != nil {
			return err
		}
	} else if listen, err = a.savedListen(ctx); err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(listen, true)
	}
	enroll := "closed"
	if listen.Enroll != "" {
		enroll = listen.Enroll
	}
	fmt.Fprintf(a.out, "Without options, hub serve and the hub service use:\n  reports     %s\n  enrollment  %s\n  other machines may connect: %t\n", listen.Reports, enroll, listen.AllowRemote)
	if len(args) > 0 {
		fmt.Fprintln(a.out, "Restart a running hub to use the new addresses.")
	}
	return nil
}

func (a *App) savedListen(ctx context.Context) (*hubstore.Listen, error) {
	config, err := a.hub.Config(ctx)
	if err != nil || config.Listen != nil {
		return config.Listen, err
	}
	listen := defaultListen()
	return &listen, nil
}

func (a *App) hubServe(ctx context.Context, args []string, _ bool) error {
	listen, err := listenOptions("serve", args)
	if err != nil {
		return err
	}
	return a.runRole(ctx, osservice.Hub, func(ctx context.Context) error { return a.serveHub(ctx, listen) })
}

func (a *App) serveHub(ctx context.Context, listen *hubstore.Listen) error {
	if listen == nil {
		var err error
		if listen, err = a.savedListen(ctx); err != nil {
			return err
		}
	}
	server, err := hub.New(ctx, hub.Options{Store: a.hub, Listen: listen.Reports, EnrollListen: listen.Enroll, AllowRemote: listen.AllowRemote, Log: a.err})
	if err != nil {
		return err
	}
	authority, err := a.hub.Authority(ctx)
	if err != nil {
		return err
	}
	enroll := "closed"
	if address := server.EnrollAddr(); address != nil {
		enroll = address.String()
	}
	fmt.Fprintf(a.err, "Hub %s\n  reports     %s%s\n  enrollment  %s\nCtrl+C stops it.\n",
		pki.Fingerprint(authority.Certificate), server.ReportAddr(), reachable(server.ReportAddr()), enroll)
	return server.Run(ctx)
}

func reachable(address net.Addr) string {
	if tcp, ok := address.(*net.TCPAddr); ok && tcp.IP.IsLoopback() {
		return " (this machine only)"
	}
	return " (other machines can connect)"
}

func (a *App) hubNodes(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) != 0 {
		return errors.New("usage: nuntius hub nodes [--json]")
	}
	nodes, err := hub.Status(ctx, a.hub, time.Now())
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(nodes, true)
	}
	if len(nodes) == 0 {
		fmt.Fprintln(a.out, "No devices enrolled. Create a code with: nuntius hub code <name>")
		return nil
	}
	for _, n := range nodes {
		group, last := n.Group, "never reported"
		if group == "" {
			group = "-"
		}
		if n.LastReceivedAt != nil {
			last = "last report " + n.LastReceivedAt.Local().Format(time.RFC3339)
		}
		fmt.Fprintf(a.out, "%-14s %-24s %-12s %-16s %s\n", n.Connection, n.Alias, group, n.OS+"/"+n.Arch, last)
		if n.ClockWarning {
			fmt.Fprintf(a.out, "               its clock differs from this hub by about %s\n", time.Duration(n.ClockOffsetSeconds*float64(time.Second)).Round(time.Second))
		}
		if n.CertificateNotAfter != nil && n.Connection != model.ConnectionRevoked && time.Now().After(*n.CertificateNotAfter) {
			fmt.Fprintf(a.out, "               its certificate expired; enroll it again with: nuntius hub code --node %q\n", n.Alias)
		}
	}
	return nil
}

func (a *App) hubCompare(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--since"}, nil)
	if err != nil {
		return err
	}
	if len(o.args) != 3 {
		return errors.New("usage: nuntius hub compare <device> <device> <target> [--since 24h] [--json]")
	}
	period, err := o.duration("--since", 24*time.Hour, time.Minute, 366*24*time.Hour)
	if err != nil {
		return err
	}
	result, err := hub.Compare(ctx, a.hub, o.args[0], o.args[1], o.args[2], time.Now().Add(-period))
	if err := a.reportDamaged(err); err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(result, true)
	}
	a.printTargetComparison(result)
	return nil
}

var seriesReasons = map[string]string{
	model.SeriesNoData:         "at least one device sent no results in this period",
	model.SeriesClockUnknown:   "the clock difference to the hub is not known yet",
	model.SeriesNoOverlap:      "the devices did not measure at the same time",
	model.SeriesTooFewSamples:  "too few results from the time in which both measured",
	model.SeriesDifferentHosts: "the target name stands for different hosts",
	model.SeriesInvalid:        "the stored results are not valid",
}

func (a *App) printTargetComparison(c model.TargetComparison) {
	fmt.Fprintf(a.out, "%s %s, results since %s\n", c.Target, c.Host, c.Since.Local().Format(time.RFC3339))
	if !c.Comparable {
		fmt.Fprintf(a.out, "No comparison: %s.\n", seriesReasons[c.Reason])
	}
	if len(c.Metrics) > 0 {
		fmt.Fprintf(a.out, "\n%-20s %-26s %-26s %s\n", "median", c.A.Alias, c.B.Alias, "difference")
	}
	for _, m := range c.Metrics {
		if m.Difference == nil {
			fmt.Fprintf(a.out, "%-20s no comparison: %s\n", m.Metric, seriesReasons[m.Reason])
			continue
		}
		side := func(s model.SeriesSide) string {
			median := "no median"
			if value := s.Stats.MedianMS.Value; value != nil {
				median = fmt.Sprintf("%.1f ms", *value)
			}
			return fmt.Sprintf("%s, %.0f%% lost (%d)", median, *s.Stats.LossPercent.Value, s.Used)
		}
		difference := fmt.Sprintf("%+.0f points of loss", m.Difference.LossPercent)
		if value := m.Difference.MedianMS; value != nil {
			difference = fmt.Sprintf("%+.1f ms", *value)
		}
		fmt.Fprintf(a.out, "%-20s %-26s %-26s %s\n", m.Metric, side(m.A), side(m.B), difference)
	}
	for _, side := range []model.DeviceTargetSide{c.A, c.B} {
		fmt.Fprintf(a.out, "\n%s: %d results\n", side.Alias, side.Measurements)
		for _, outcome := range slices.Sorted(maps.Keys(side.Outcomes)) {
			fmt.Fprintf(a.out, "  %5d  %s\n", side.Outcomes[outcome], strings.ReplaceAll(outcome, "_", " "))
		}
		if t := side.Trace; t != nil {
			fmt.Fprintf(a.out, "  newest route: %d hops, target answered: %t", t.Hops, t.Reached)
			if t.Silent > 0 {
				fmt.Fprintf(a.out, "; no answer from %d of them, which does not show a broken connection", t.Silent)
			}
			fmt.Fprintln(a.out)
		}
	}
}

func (a *App) hubRevoke(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, nil, []string{"--yes"})
	if err != nil {
		return err
	}
	if len(o.args) != 1 {
		return errors.New("usage: nuntius hub revoke <device> [--yes]")
	}
	state, err := a.hub.State(ctx)
	if err != nil {
		return err
	}
	node, err := hub.FindNode(state.Nodes, o.args[0])
	if err != nil {
		return err
	}
	if !o.flags["--yes"] {
		question := fmt.Sprintf("%q can no longer report until it enrolls again. Its stored reports stay.\nType yes to continue: ", node.Alias)
		if err := a.confirm(ctx, question, errors.New("cancelled; the device can still report")); err != nil {
			return err
		}
	}
	revoked, err := a.hubAdmin().Revoke(ctx, node.ID)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(revoked, true)
	}
	fmt.Fprintf(a.out, "Revoked %q\n", revoked.Alias)
	return nil
}

func (a *App) hubAudit(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--limit"}, nil)
	if err != nil {
		return err
	}
	limit, err := o.integer("--limit", 20, 1, 10000)
	if err != nil {
		return err
	}
	if len(o.args) != 0 {
		return errors.New("usage: nuntius hub audit [--limit 20]")
	}
	entries, err := a.hub.Audit(ctx, limit)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(entries, true)
	}
	for _, e := range entries {
		fmt.Fprintf(a.out, "%s  %-12s %-8s by %s", e.Time.Local().Format(time.RFC3339), e.Action, e.Outcome, e.Actor)
		if e.NodeID != "" && e.Actor != "node:"+e.NodeID {
			fmt.Fprintf(a.out, "  device %s", e.NodeID)
		}
		if e.Remote != "" {
			fmt.Fprintf(a.out, "  from %s", e.Remote)
		}
		if e.Reason != "" {
			fmt.Fprintf(a.out, "  %s", e.Reason)
		}
		if e.Repeated > 0 {
			fmt.Fprintf(a.out, "  (%d more like this)", e.Repeated)
		}
		fmt.Fprintln(a.out)
	}
	return nil
}
