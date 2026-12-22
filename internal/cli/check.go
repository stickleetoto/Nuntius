package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
)

const (
	targetUsage = `usage:
  nuntius target add <name> <host> --checks ping,trace,dns,tcp:443 [-4|-6]
  nuntius target list
  nuntius target remove <name>`
	dnsUsage = `usage:
  nuntius dns
  nuntius dns compare <name> [--resolver IP[:PORT]]... [--type a,aaaa] [--no-system] [--probe-timeout 2s]
  nuntius dns resolver add|remove <IP[:PORT]>
  nuntius dns resolver list`
)

func (a *App) runTarget(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) == 0 {
		return errors.New(targetUsage)
	}
	switch args[0] {
	case "add":
		family, rest, err := takeFamily(args[1:])
		if err != nil {
			return err
		}
		o, err := parseOptions(rest, []string{"--checks"}, nil)
		if err != nil {
			return err
		}
		if len(o.args) != 2 || o.values["--checks"] == "" {
			return errors.New(targetUsage)
		}
		target, err := a.checks.Targets.Add(ctx, model.TargetProfile{Name: o.args[0], Host: o.args[1], Checks: strings.Split(o.values["--checks"], ","), Family: family})
		return a.targetResult(target, err, "Registered", jsonMode)
	case "remove":
		if len(args) != 2 {
			return errors.New(targetUsage)
		}
		target, err := a.checks.Targets.Remove(ctx, args[1])
		return a.targetResult(target, err, "Removed", jsonMode)
	case "list":
		if len(args) != 1 {
			return errors.New(targetUsage)
		}
		targets, err := a.checks.Targets.List(ctx)
		if err != nil {
			return err
		}
		if jsonMode {
			return a.printValue(targets, true)
		}
		if len(targets) == 0 {
			fmt.Fprintln(a.out, "No targets registered. Start with: nuntius target add <name> <host> --checks ping")
		}
		for _, target := range targets {
			fmt.Fprintf(a.out, "%-20s %s\n", target.Name, targetText(target))
		}
		return nil
	}
	return fmt.Errorf("unknown target command %q\n%s", args[0], targetUsage)
}

func (a *App) targetResult(target model.TargetProfile, err error, verb string, jsonMode bool) error {
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(target, true)
	}
	fmt.Fprintf(a.out, "%s %q: %s\n", verb, target.Name, targetText(target))
	return nil
}

func targetText(target model.TargetProfile) string {
	text := target.Host + "  " + strings.Join(target.Checks, ",")
	if target.Family != "" {
		text += "  " + target.Family.Label() + " only"
	}
	return text
}

func (a *App) runCheck(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) != 1 {
		return errors.New("usage: nuntius check <target name>")
	}
	report, err := a.checks.Run(ctx, args[0])
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(report, true)
	}
	fmt.Fprintf(a.out, "Nuntius Check: %s  %s", report.Profile, report.Host)
	if report.ResolvedIP != "" && report.ResolvedIP != report.Host {
		fmt.Fprintf(a.out, " (%s)", report.ResolvedIP)
	}
	fmt.Fprintf(a.out, "\nOverall: %s\n", strings.ToUpper(report.Overall))
	for _, check := range report.Checks {
		fmt.Fprintf(a.out, "\n%-9s %s", strings.ToUpper(string(check.Status)), check.Check)
		if check.Reason != "" {
			fmt.Fprintf(a.out, "  %s", strings.ReplaceAll(check.Reason, "_", " "))
		}
		fmt.Fprintln(a.out)
		switch {
		case check.DNS != nil:
			a.printDNSResults(*check.DNS)
		case check.TCP != nil && check.TCP.Connected:
			fmt.Fprintf(a.out, "  connected in %.2fms\n", check.TCP.DurationMS)
		case check.Ping != nil:
			fmt.Fprintf(a.out, "  sent %d  received %d  loss %s\n", check.Ping.Sent, check.Ping.Received, lossText(*check.Ping))
			a.printStats(check.Ping.Stats)
		case check.Trace != nil:
			for _, hop := range check.Trace.Hops {
				fmt.Fprintln(a.out, hopText(hop))
			}
			a.printTraceNotes(*check.Trace)
		}
	}
	fmt.Fprintf(a.out, "\nDuration: %dms\n", report.DurationMS)
	return nil
}

func (a *App) runDNS(ctx context.Context, args []string, jsonMode bool) error {
	switch args[0] {
	case "compare":
		return a.dnsCompare(ctx, args[1:], jsonMode)
	case "resolver":
		return a.dnsResolver(ctx, args[1:], jsonMode)
	}
	return fmt.Errorf("unknown dns command %q\n%s", args[0], dnsUsage)
}

func (a *App) dnsCompare(ctx context.Context, args []string, jsonMode bool) error {
	var opts service.DNSOptions
	var rest []string
	for i := 0; i < len(args); i++ { // --resolver may be repeated
		name, value, inline := strings.Cut(args[i], "=")
		if name != "--resolver" {
			rest = append(rest, args[i])
			continue
		}
		if !inline && i+1 < len(args) {
			i++
			value = args[i]
		}
		opts.Resolvers = append(opts.Resolvers, strings.Split(value, ",")...)
	}
	o, err := parseOptions(rest, []string{"--type", "--probe-timeout"}, []string{"--no-system"})
	if err != nil {
		return err
	}
	if len(o.args) != 1 {
		return errors.New(dnsUsage)
	}
	opts.SkipSystem = o.flags["--no-system"]
	if opts.Timeout, err = o.duration("--probe-timeout", service.DefaultProbeTimeout, 100*time.Millisecond, 30*time.Second); err != nil {
		return err
	}
	if text := o.values["--type"]; text != "" {
		for _, part := range strings.Split(text, ",") {
			kind := model.DNSRecordType(strings.ToUpper(strings.TrimSpace(part)))
			if kind != model.DNSTypeA && kind != model.DNSTypeAAAA {
				return errors.New("--type must be a, aaaa or a,aaaa")
			}
			opts.Types = append(opts.Types, kind)
		}
	}
	result, err := a.checks.DNS.Compare(ctx, o.args[0], opts)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(result, true)
	}
	fmt.Fprintf(a.out, "Nuntius DNS Compare: %s\n", result.Name)
	a.printDNSResults(result)
	if result.Incomplete {
		fmt.Fprintln(a.out, "Stopped early: the time limit was reached.")
	}
	return nil
}

func (a *App) printDNSResults(result model.DNSComparison) {
	for _, resolver := range result.Resolvers {
		for _, answer := range resolver.Answers {
			detail := strings.Join(answer.Addresses, ", ")
			if answer.Outcome == model.DNSOtherCode && answer.RCode != nil {
				detail = fmt.Sprintf("code %d", *answer.RCode)
			}
			if answer.Transport == "tcp" {
				detail += " (over TCP)"
			}
			line := fmt.Sprintf("  %-28s %-10s %-4s %9.2fms  %-11s %s", resolver.Address, resolver.Source, answer.Type, answer.DurationMS, answer.Outcome, detail)
			fmt.Fprintln(a.out, strings.TrimRight(line, " "))
		}
	}
	for _, warning := range result.Warnings {
		fmt.Fprintln(a.out, "Warning:", warning)
	}
}

func (a *App) dnsResolver(ctx context.Context, args []string, jsonMode bool) error {
	switch {
	case len(args) == 2 && args[0] == "add":
		resolver, err := a.checks.DNS.Approve(ctx, args[1])
		return a.resolverResult(resolver, err, "Approved", jsonMode)
	case len(args) == 2 && args[0] == "remove":
		resolver, err := a.checks.DNS.Withdraw(ctx, args[1])
		return a.resolverResult(resolver, err, "Removed", jsonMode)
	case len(args) == 1 && args[0] == "list":
		resolvers, err := a.checks.DNS.Approved(ctx)
		if err != nil {
			return err
		}
		if jsonMode {
			return a.printValue(resolvers, true)
		}
		if len(resolvers) == 0 {
			fmt.Fprintln(a.out, "No approved resolvers. Only the resolvers of this system are used.")
		}
		for _, resolver := range resolvers {
			fmt.Fprintln(a.out, resolver.Address)
		}
		return nil
	}
	return errors.New(dnsUsage)
}

func (a *App) resolverResult(resolver model.ApprovedResolver, err error, verb string, jsonMode bool) error {
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(resolver, true)
	}
	fmt.Fprintf(a.out, "%s resolver %s\n", verb, resolver.Address)
	return nil
}
