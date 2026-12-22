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
	traceUsage = `usage:
  nuntius trace <host> [-4|-6] [--max-hops 20] [--probe-timeout 2s] [--save [--name NAME]]
  nuntius trace diff <id|name> <id|name>`
	tracesUsage = `usage:
  nuntius traces [--limit 10]
  nuntius traces show <id|name>
  nuntius traces remove <id|name>`
)

func (a *App) runTrace(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) > 0 && args[0] == "diff" {
		if len(args) != 3 {
			return errors.New("usage: nuntius trace diff <id|name> <id|name>")
		}
		diff, err := a.traces.Diff(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		return a.printTraceDiff(diff, jsonMode)
	}
	save, name, args, err := takeSave(args)
	if err != nil {
		return err
	}
	target, opts, err := parsePathArgs(args, true)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, traceUsage)
	}
	if err := a.traces.CheckName(ctx, name); err != nil {
		return err
	}
	result, err := a.pathFor(opts).Trace(ctx, target, opts.MaxHops, opts.ProbeTimeout)
	if err != nil {
		return err
	}
	if !save {
		return a.printTrace(result, jsonMode)
	}
	// The trace may have used up the command timeout. Storing it is quick.
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	saved, err := a.traces.Save(storeCtx, result, name)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(saved, true)
	}
	if err := a.printTrace(result, false); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "Saved as %s\n", traceLabel(saved.Name, saved.ID))
	return nil
}

// takeSave removes --save and --name from args.
func takeSave(args []string) (save bool, name string, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		option, value, inline := strings.Cut(args[i], "=")
		switch {
		case args[i] == "--save":
			save = true
		case option != "--name":
			rest = append(rest, args[i])
		default:
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if name = strings.TrimSpace(value); name == "" {
				return false, "", nil, errors.New("--name requires a value")
			}
		}
	}
	if name != "" && !save {
		return false, "", nil, errors.New("--name works only with --save")
	}
	return save, name, rest, nil
}

func traceLabel(name, id string) string {
	if name == "" {
		return id
	}
	return fmt.Sprintf("%q (%s)", name, id)
}

func (a *App) runTraces(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) > 0 && (args[0] == "show" || args[0] == "remove") {
		if len(args) != 2 {
			return errors.New(tracesUsage)
		}
		if args[0] == "remove" {
			removed, err := a.traces.Remove(ctx, args[1])
			if err != nil {
				return err
			}
			if jsonMode {
				return a.printValue(map[string]string{"removed": removed.ID}, true)
			}
			fmt.Fprintf(a.out, "Removed %s\n", traceLabel(removed.Name, removed.ID))
			return nil
		}
		saved, err := a.traces.Get(ctx, args[1])
		if err != nil {
			return err
		}
		if jsonMode {
			return a.printValue(saved, true)
		}
		fmt.Fprintf(a.out, "Saved trace %s from %s\n", traceLabel(saved.Name, saved.ID), saved.Trace.StartedAt.Local().Format(time.RFC3339))
		return a.printTrace(saved.Trace, false)
	}
	o, err := parseOptions(args, []string{"--limit"}, nil)
	if err != nil {
		return err
	}
	limit, err := o.integer("--limit", service.DefaultHistoryLimit, 1, service.MaxHistoryLimit)
	if err != nil {
		return err
	}
	if len(o.args) != 0 {
		return errors.New(tracesUsage)
	}
	items, err := a.traces.List(ctx, limit)
	if err := a.reportDamaged(err); err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(items, true)
	}
	if len(items) == 0 {
		fmt.Fprintln(a.out, "No saved traces. Create one with: nuntius trace <host> --save")
	}
	for _, t := range items {
		fmt.Fprintf(a.out, "%s  %s -> %s (%s, %s)  hops %d  reached=%t\n    %s\n", t.StartedAt.Local().Format(time.RFC3339), t.Target, t.ResolvedIP, t.Family.Label(), t.Tool, t.HopCount, t.Reached, traceLabel(t.Name, t.ID))
	}
	return nil
}

func (a *App) printTraceDiff(d model.TraceDiff, jsonMode bool) error {
	if jsonMode {
		return a.printValue(d, true)
	}
	for _, side := range []struct {
		mark string
		t    model.TraceSummary
	}{{"-", d.From}, {"+", d.To}} {
		fmt.Fprintf(a.out, "%s %s  %s -> %s  hops %d  reached=%t\n", side.mark, traceLabel(side.t.Name, side.t.ID), side.t.Target, side.t.ResolvedIP, side.t.HopCount, side.t.Reached)
	}
	if len(d.RemovedHops)+len(d.AddedHops)+len(d.AddressChanges) == 0 {
		fmt.Fprintln(a.out, "\nNo route change between hops that answered.")
	} else {
		fmt.Fprintln(a.out, "\nRoute changes")
	}
	for _, hop := range d.RemovedHops {
		fmt.Fprintf(a.out, "  - hop %-2d %s\n", hop.Hop, hop.Address)
	}
	for _, hop := range d.AddedHops {
		fmt.Fprintf(a.out, "  + hop %-2d %s\n", hop.Hop, hop.Address)
	}
	for _, change := range d.AddressChanges {
		fmt.Fprintf(a.out, "  ~ hop %-2d %s -> %s\n", change.Hop, change.BeforeAddress, change.AfterAddress)
	}
	if len(d.UnknownHops) > 0 {
		fmt.Fprintln(a.out, "\nNot comparable")
	}
	for _, hop := range d.UnknownHops {
		fmt.Fprintf(a.out, "  ? %s: %s\n", unknownHopPosition(hop), strings.ReplaceAll(hop.Reason, "_", " "))
	}
	for _, note := range d.Notes {
		fmt.Fprintln(a.out, "Note:", note)
	}
	return nil
}

func unknownHopPosition(hop model.TraceHopUnknown) string {
	side := func(number int, address string) string {
		if number == 0 {
			return "-"
		}
		if address == "" {
			address = "*"
		}
		return fmt.Sprintf("hop %d %s", number, address)
	}
	return side(hop.BeforeHop, hop.BeforeAddress) + " | " + side(hop.AfterHop, hop.AfterAddress)
}
