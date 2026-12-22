package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
	"nuntius/internal/hub"
	"nuntius/internal/pki"
	"nuntius/internal/web"
)

const hubUsage = `usage:
  nuntius hub init [--host NAME[,NAME]] [--certificate-days 90]
  nuntius hub hosts [NAME[,NAME]]
  nuntius hub code [NAME] [--group G] [--ttl 10m] | --node DEVICE [--ttl 10m]
  nuntius hub serve [--listen ADDR] [--enroll-listen ADDR | --no-enroll] [--allow-remote] [--web [ADDR]]
  nuntius hub nodes
  nuntius hub revoke <device> [--yes]
  nuntius hub audit [--limit 20]`

func (a *App) runHub(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) == 0 {
		return errors.New(hubUsage)
	}
	commands := map[string]func(context.Context, []string, bool) error{
		"init": a.hubInit, "hosts": a.hubHosts, "code": a.hubCode, "serve": a.hubServe,
		"nodes": a.hubNodes, "revoke": a.hubRevoke, "audit": a.hubAudit,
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
	days, err := o.integer("--certificate-days", hub.DefaultCertDays, 1, 825)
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

// webAddress lets --web stand alone and fills in the default address.
func webAddress(args []string) []string {
	i := slices.Index(args, "--web")
	if i < 0 || i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
		return args
	}
	args = slices.Clone(args)
	args[i] += "=" + web.DefaultListen
	return args
}

// dashboard returns nil unless it was asked for.
func (a *App) dashboard(address string) (*web.Server, error) {
	if address == "" {
		return nil, nil
	}
	return web.New(web.Options{
		Listen: address, Devices: web.HubDevices{Store: a.hub}, Log: a.err,
		History: web.NewHubHistory(history.New(filepath.Join(a.root, "hub", "history"))),
	})
}

func (a *App) hubServe(ctx context.Context, args []string, _ bool) error {
	o, err := parseOptions(webAddress(args), []string{"--listen", "--enroll-listen", "--web"}, []string{"--no-enroll", "--allow-remote"})
	if err != nil {
		return err
	}
	if len(o.args) != 0 || o.flags["--no-enroll"] && o.values["--enroll-listen"] != "" {
		return errors.New("usage: nuntius hub serve [--listen ADDR] [--enroll-listen ADDR | --no-enroll] [--allow-remote] [--web [ADDR]]")
	}
	options := hub.Options{Store: a.hub, Listen: hub.DefaultListen, EnrollListen: hub.DefaultEnrollListen, AllowRemote: o.flags["--allow-remote"], Log: a.err}
	if value := o.values["--listen"]; value != "" {
		options.Listen = value
	}
	if value := o.values["--enroll-listen"]; value != "" {
		options.EnrollListen = value
	}
	if o.flags["--no-enroll"] {
		options.EnrollListen = ""
	}
	server, err := hub.New(ctx, options)
	if err != nil {
		return err
	}
	authority, err := a.hub.Authority(ctx)
	if err != nil {
		return err
	}
	dashboard, err := a.dashboard(o.values["--web"])
	if err != nil {
		return err
	}
	enroll := "closed"
	if address := server.EnrollAddr(); address != nil {
		enroll = address.String()
	}
	fmt.Fprintf(a.err, "Hub %s\n  reports     %s%s\n  enrollment  %s\n",
		pki.Fingerprint(authority.Certificate), server.ReportAddr(), reachable(server.ReportAddr()), enroll)
	if dashboard != nil {
		fmt.Fprintf(a.err, "  dashboard   http://%s (this machine only)\n", dashboard.Addr())
	}
	fmt.Fprintln(a.err, "Ctrl+C stops it.")
	if dashboard == nil {
		return server.Run(ctx)
	}
	// Neither part keeps running without the other.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 2)
	for _, run := range []func(context.Context) error{server.Run, dashboard.Run} {
		go func() { done <- run(ctx) }()
	}
	err = <-done
	stop()
	return errors.Join(err, <-done)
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
		fmt.Fprintf(a.err, "%q can no longer report until it enrolls again. Its stored reports stay.\nType yes to continue: ", node.Alias)
		if err := a.confirm(ctx, errors.New("cancelled; the device can still report")); err != nil {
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
