package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"nuntius/internal/agent"
	"nuntius/internal/core/model"
	"nuntius/internal/hubapi"
	"nuntius/internal/osservice"
	"nuntius/pkg/version"
)

const agentUsage = `usage:
  nuntius agent enroll <hub> [--report-address ADDR] [--replace]
  nuntius agent run [--interval 5m] [--once] [--check TARGET[,TARGET]]
  nuntius agent configure [--interval 5m] [--check TARGET[,TARGET]]
  nuntius agent status`

func (a *App) runAgent(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) == 0 {
		return errors.New(agentUsage)
	}
	commands := map[string]func(context.Context, []string, bool) error{
		"enroll": a.agentEnroll, "run": a.agentRun, "configure": a.agentConfigure, "status": a.agentStatus,
	}
	run, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown agent command %q\n%s", args[0], agentUsage)
	}
	return run(ctx, args[1:], jsonMode)
}

func (a *App) agentEnroll(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--report-address"}, []string{"--replace"})
	if err != nil {
		return err
	}
	if len(o.args) != 1 {
		return errors.New("usage: nuntius agent enroll <hub> [--report-address ADDR] [--replace]")
	}
	// The code is not an option, so it cannot end up in the shell history.
	fmt.Fprintf(a.err, `This device will regularly send basic observations to %s:
  platform, link types and MTU, whether IPv4 and IPv6 routes and DNS exist.
They contain no addresses, host names, Wi-Fi names, ports or processes.
Enrollment code from the hub: `, o.args[0])
	code, err := a.readLine(ctx)
	if err != nil {
		return err
	}
	identity, err := a.nodes.Storage.EnsureIdentity(ctx)
	if err != nil {
		return err
	}
	credentials, err := a.agent.Enroll(ctx, identity.ID, agent.EnrollOptions{
		Hub: o.args[0], Code: code, ReportAddress: o.values["--report-address"], Replace: o.flags["--replace"], Version: version.Version,
	})
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(map[string]any{"hub": credentials.Hub, "node_id": credentials.NodeID, "alias": credentials.Alias}, true)
	}
	fmt.Fprintf(a.out, "Enrolled as %q at %s. Nothing is sent until you start: nuntius agent run\n", credentials.Alias, credentials.Hub)
	return nil
}

func (a *App) agentRun(ctx context.Context, args []string, _ bool) error {
	o, err := parseOptions(args, []string{"--interval", "--check"}, []string{"--once"})
	if err != nil {
		return err
	}
	if len(o.args) != 0 {
		return errors.New(agentUsage)
	}
	var settings agent.Settings
	if len(o.values) == 0 {
		// A saved target that is gone only makes its own check fail. An error
		// here would let a service manager restart the agent forever.
		if settings, err = a.agent.Settings(); err != nil {
			return err
		}
	} else if settings, err = a.agentSettings(ctx, o); err != nil {
		return err
	}
	if len(settings.Checks) > 0 {
		fmt.Fprintf(a.err, "The hub also gets the name, host and results of these targets: %s\n", strings.Join(settings.Checks, ", "))
	}
	// The log is chosen late, because a Windows service has no error output.
	runner := func() *agent.Agent {
		return &agent.Agent{Store: a.agent, Log: a.err, Checks: settings.Checks, Check: a.checks.Run, Capture: func(ctx context.Context) (model.Observation, error) {
			return a.observations.Capture(ctx, model.DetailBasic)
		}}
	}
	if o.flags["--once"] {
		return refusal(runner().Once(ctx, settings.Interval()))
	}
	return a.runRole(ctx, osservice.Agent, func(ctx context.Context) error { return refusal(runner().Run(ctx, settings.Interval())) })
}

// refusal marks an error that a restart cannot solve.
func refusal(err error) error {
	if errors.As(err, new(*agent.RefusedError)) {
		return refusedError{err}
	}
	return err
}

type refusedError struct{ error }

func (e refusedError) Unwrap() []error { return []error{e.error, osservice.ErrRefused} }

func (a *App) agentSettings(ctx context.Context, o options) (agent.Settings, error) {
	interval, err := o.duration("--interval", hubapi.DefaultInterval, hubapi.MinInterval, hubapi.MaxInterval)
	if err != nil {
		return agent.Settings{}, err
	}
	checks, err := a.approvedChecks(ctx, o.values["--check"])
	return agent.Settings{IntervalSeconds: int(interval / time.Second), Checks: checks}, err
}

func (a *App) agentConfigure(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--interval", "--check"}, nil)
	if err != nil {
		return err
	}
	if len(o.args) != 0 {
		return errors.New("usage: nuntius agent configure [--interval 5m] [--check TARGET[,TARGET]]")
	}
	if _, err := a.agent.Credentials(); err != nil {
		return err
	}
	var settings agent.Settings
	if len(args) == 0 {
		settings, err = a.agent.Settings()
	} else if settings, err = a.agentSettings(ctx, o); err == nil {
		err = a.agent.SaveSettings(ctx, settings)
	}
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(settings, true)
	}
	targets := "none"
	if len(settings.Checks) > 0 {
		targets = strings.Join(settings.Checks, ", ")
	}
	fmt.Fprintf(a.out, "Without options, agent run and the agent service use:\n  interval           %s\n  targets sent too   %s\n", settings.Interval(), targets)
	if len(args) > 0 {
		fmt.Fprintln(a.out, "Restart a running agent to use this.")
	}
	return nil
}

// approvedChecks refuses a name that is not registered before anything runs.
// A target that is removed later only makes its own check fail.
func (a *App) approvedChecks(ctx context.Context, list string) ([]string, error) {
	names := []string{}
	if list == "" {
		return names, nil
	}
	for _, name := range strings.Split(list, ",") {
		target, err := a.checks.Targets.Get(ctx, name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(names, target.Name) {
			names = append(names, target.Name)
		}
	}
	if len(names) > agent.MaxChecks {
		return nil, fmt.Errorf("an agent checks at most %d targets", agent.MaxChecks)
	}
	return names, nil
}

func (a *App) agentStatus(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) != 0 {
		return errors.New("usage: nuntius agent status [--json]")
	}
	s, err := a.agent.Status(ctx)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(s, true)
	}
	state := "not running"
	if s.Running {
		state = "running, every " + (time.Duration(s.IntervalSeconds) * time.Second).String()
	}
	fmt.Fprintf(a.out, "%q at %s: %s\n", s.Alias, s.Hub, state)
	if len(s.Checks) > 0 {
		fmt.Fprintf(a.out, "Checked targets: %s\n", strings.Join(s.Checks, ", "))
	}
	last := "never"
	if s.LastSuccessAt != nil {
		last = s.LastSuccessAt.Local().Format(time.RFC3339)
	}
	fmt.Fprintf(a.out, "Last confirmed report: %s\nWaiting to be sent: %d\n", last, s.Queued)
	if s.Dropped.Count > 0 {
		fmt.Fprintf(a.out, "Dropped because the queue or disk was full: %d, collected from %s to %s\n",
			s.Dropped.Count, s.Dropped.First.Local().Format(time.RFC3339), s.Dropped.Last.Local().Format(time.RFC3339))
	}
	if s.Rejected > 0 {
		fmt.Fprintf(a.out, "Rejected by the hub: %d (last reason: %s)\n", s.Rejected, s.LastRejection)
	}
	fmt.Fprintf(a.out, "Certificate valid until %s\n", s.CertificateNotAfter.Local().Format(time.RFC3339))
	if s.LastError != "" {
		fmt.Fprintf(a.out, "Last problem: %s\n", s.LastError)
	}
	return nil
}
