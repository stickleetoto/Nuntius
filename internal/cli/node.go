package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/nodestore"
)

const nodeUsage = `usage:
  nuntius node add <name> [--group G] [--id node-...]
  nuntius node rename <device> <new-name>
  nuntius node group <device> <group> | --clear
  nuntius node list
  nuntius node observe
  nuntius node export [--out FILE] [--force] [--detail [--yes]]
  nuntius node import <file|directory>... [--name NAME]
  nuntius node compare <device> <device> [--max-skew 10m] [--save]
  nuntius node comparisons [--limit 10]
  nuntius node forget <device> [--observation obs-...] [--yes]`

func (a *App) runNode(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) == 0 {
		return errors.New(nodeUsage)
	}
	commands := map[string]func(context.Context, []string, bool) error{
		"add": a.nodeAdd, "rename": a.nodeRename, "group": a.nodeGroup, "list": a.nodeList,
		"observe": a.nodeObserve, "export": a.nodeExport, "import": a.nodeImport,
		"compare": a.nodeCompare, "comparisons": a.nodeComparisons, "forget": a.nodeForget,
	}
	run, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown node command %q\n%s", args[0], nodeUsage)
	}
	return run(ctx, args[1:], jsonMode)
}

func (a *App) nodeAdd(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--group", "--id"}, nil)
	if err != nil {
		return err
	}
	if len(o.args) != 1 {
		return errors.New("usage: nuntius node add <name> [--group G] [--id node-...]")
	}
	var node model.Node
	if id := o.values["--id"]; id != "" {
		node, err = a.nodes.Add(ctx, model.Node{ID: id, Alias: o.args[0], Group: o.values["--group"]})
	} else {
		node, err = a.nodes.AddLocal(ctx, o.args[0], o.values["--group"])
	}
	return a.nodeResult(node, err, "Registered", jsonMode)
}

func (a *App) nodeRename(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) != 2 {
		return errors.New("usage: nuntius node rename <device> <new-name>")
	}
	node, err := a.nodes.Rename(ctx, args[0], args[1])
	return a.nodeResult(node, err, "Renamed", jsonMode)
}

func (a *App) nodeGroup(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, nil, []string{"--clear"})
	if err != nil {
		return err
	}
	if clear := o.flags["--clear"]; clear && len(o.args) == 1 {
		o.args = append(o.args, "")
	} else if clear || len(o.args) != 2 || strings.TrimSpace(o.args[1]) == "" {
		return errors.New("usage: nuntius node group <device> <group> | --clear")
	}
	node, err := a.nodes.SetGroup(ctx, o.args[0], o.args[1])
	return a.nodeResult(node, err, "Updated", jsonMode)
}

func (a *App) nodeResult(node model.Node, err error, verb string, jsonMode bool) error {
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(node, true)
	}
	fmt.Fprintf(a.out, "%s %q", verb, node.Alias)
	if node.Group != "" {
		fmt.Fprintf(a.out, " in group %q", node.Group)
	}
	fmt.Fprintf(a.out, "\nID %s\n", node.ID)
	return nil
}

func (a *App) nodeList(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) != 0 {
		return errors.New("usage: nuntius node list [--json]")
	}
	nodes, err := a.nodes.List(ctx)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(nodes, true)
	}
	if len(nodes) == 0 {
		fmt.Fprintln(a.out, "No devices registered. Start with: nuntius node add <name>")
		return nil
	}
	for _, node := range nodes {
		group, platform, last := node.Group, "unknown platform", "no observations"
		if group == "" {
			group = "-"
		}
		if node.OS != "" {
			platform = node.OS + "/" + node.Arch
		}
		if node.LastObservedAt != nil {
			last = fmt.Sprintf("%d observations, last %s", node.Observations, node.LastObservedAt.Local().Format(time.RFC3339))
		}
		marker := " "
		if node.Local {
			marker = "*"
		}
		fmt.Fprintf(a.out, "%s %-24s %-12s %-16s %s\n    %s\n", marker, node.Alias, group, platform, last, node.ID)
	}
	fmt.Fprintln(a.out, "* this device")
	return nil
}

func (a *App) nodeObserve(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) != 0 {
		return errors.New("usage: nuntius node observe [--json]")
	}
	o, err := a.observations.Capture(ctx, model.DetailBasic)
	if err != nil {
		return err
	}
	stored, err := a.imports.Import(ctx, o, "")
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(o, true)
	}
	fmt.Fprintf(a.out, "Stored observation %s\n", o.ID)
	a.printRetention(stored)
	a.printMissing(o.Missing)
	return nil
}

func (a *App) nodeExport(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--out"}, []string{"--force", "--detail", "--yes"})
	if err != nil {
		return err
	}
	if len(o.args) != 0 || o.flags["--yes"] && !o.flags["--detail"] {
		return errors.New("usage: nuntius node export [--out FILE] [--force] [--detail [--yes]]")
	}
	path := o.values["--out"]
	if path == "" {
		// Fixed before capture so the consent prompt can show it.
		name := fmt.Sprintf("nuntius-%s-%s.json", time.Now().UTC().Format("20060102T150405Z"), service.ShortID(service.NewID(service.ObservationIDPrefix)))
		path = filepath.Join(a.root, "exports", name)
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil && !o.flags["--force"] {
		return fmt.Errorf("%s already exists (use --force to replace it)", path)
	}
	detail := model.DetailBasic
	if o.flags["--detail"] {
		detail = model.DetailExtended
		fmt.Fprintf(a.err, detailNotice, path)
		if !o.flags["--yes"] {
			if err := a.confirm(ctx, "Type yes to continue: ", errDeclined); err != nil {
				return err
			}
		}
	}
	observation, err := a.observations.Capture(ctx, detail)
	if err != nil {
		return err
	}
	data, err := service.EncodeObservation(observation)
	if err != nil {
		return err
	}
	if o.values["--out"] == "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		atomicfile.RemoveStale(filepath.Dir(path))
	}
	publish := atomicfile.Create
	if o.flags["--force"] {
		publish = atomicfile.Write
	}
	if err := publish(path, data, 0o600); err != nil {
		return fmt.Errorf("write export: %w", err)
	}
	if jsonMode {
		return a.printValue(map[string]any{"file": path, "observation_id": observation.ID, "detail": detail, "missing": observation.Missing}, true)
	}
	fmt.Fprintf(a.out, "Exported %s observation to %s\n", detail, path)
	a.printMissing(observation.Missing)
	return nil
}

const detailNotice = `A detailed export adds these fields to the file:
  - host name
  - interface names and their IP addresses
  - default gateway addresses
  - DNS server addresses
It does not add MAC addresses, Wi-Fi names, ports, connections or processes.
Names and IPv6 addresses that contain a MAC address are shortened.
File: %s
Anyone who receives the file can read these values.
`

var errDeclined = errors.New("cancelled; nothing was changed")

// confirm runs before anything is collected or deleted. Only an explicit yes
// counts, so closed or redirected input declines.
func (a *App) confirm(ctx context.Context, question string, declined error) error {
	fmt.Fprint(a.err, question)
	line, err := a.readLine(ctx)
	if err == nil && !strings.EqualFold(line, "yes") {
		err = declined
	}
	return err
}

// readLine returns an empty line for closed input.
func (a *App) readLine(ctx context.Context) (string, error) {
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(a.in).ReadString('\n')
		answer <- line
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(a.err)
		return "", ctx.Err()
	case line := <-answer:
		return strings.TrimSpace(line), nil
	}
}

func (a *App) printMissing(missing []model.MissingField) {
	for _, m := range missing {
		fmt.Fprintf(a.out, "Not collected: %s (%s)\n", m.Field, m.Reason)
	}
}

type importFailure struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

func (a *App) nodeImport(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--name"}, nil)
	if err != nil {
		return err
	}
	if len(o.args) == 0 {
		return errors.New("usage: nuntius node import <file|directory>... [--name NAME]")
	}
	files, err := importFiles(o.args)
	if err != nil {
		return err
	}
	name := o.values["--name"]
	if name != "" && len(files) != 1 {
		return errors.New("--name works with exactly one file")
	}
	imported, failed := []service.ImportResult{}, []importFailure{}
	for _, file := range files {
		if ctx.Err() != nil {
			break
		}
		result, err := a.importFile(ctx, file, name)
		if err != nil && ctx.Err() != nil {
			break
		}
		if err != nil {
			failed = append(failed, importFailure{File: file, Error: err.Error()})
			continue
		}
		imported = append(imported, result)
	}
	remaining := len(files) - len(imported) - len(failed)
	if jsonMode {
		if err := a.printValue(map[string]any{"imported": imported, "failed": failed, "not_processed": remaining}, true); err != nil {
			return err
		}
	} else {
		for _, r := range imported {
			state := "imported"
			if r.Duplicate {
				state = "already stored"
			}
			fmt.Fprintf(a.out, "%-24s %s  %s\n", r.Alias, r.ObservedAt.Local().Format(time.RFC3339), state)
			if r.Registered {
				fmt.Fprintf(a.out, "  New device registered. Change its name with: nuntius node rename %q <name>\n", r.Alias)
			}
		}
		for _, r := range imported {
			if r.AheadSeconds > 0 {
				fmt.Fprintf(a.err, "Warning: %s is dated %s after this computer's clock and stays the latest observation of %q until then.\n  Check both clocks. To remove it: nuntius node forget %q --observation %s\n",
					r.ObservationID, time.Duration(r.AheadSeconds)*time.Second, r.Alias, r.Alias, r.ObservationID)
			}
		}
		a.printRetention(imported...)
		for _, f := range failed {
			fmt.Fprintf(a.err, "%s: %s\n", escapeControl(f.File, ""), escapeControl(f.Error, ""))
		}
	}
	if remaining > 0 {
		fmt.Fprintf(a.err, "Stopped early: %d of %d files were not processed\n", remaining, len(files))
		return ctx.Err()
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d files were not imported", len(failed), len(files))
	}
	return nil
}

func (a *App) printRetention(results ...service.ImportResult) {
	removed := 0
	for _, r := range results {
		removed += r.Removed
	}
	if removed > 0 {
		fmt.Fprintf(a.out, "Old observations removed: %d. Each device keeps its newest %d.\n", removed, nodestore.MaxObservationsPerNode)
	}
}

func (a *App) importFile(ctx context.Context, path, name string) (service.ImportResult, error) {
	// Check before opening: opening a named pipe would block.
	info, err := os.Stat(path)
	if err != nil {
		return service.ImportResult{}, err
	}
	if !info.Mode().IsRegular() {
		return service.ImportResult{}, errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return service.ImportResult{}, err
	}
	defer f.Close()
	observation, err := service.ReadObservation(f)
	if err != nil {
		return service.ImportResult{}, err
	}
	return a.imports.Import(ctx, observation, name)
}

// importFiles expands each directory to its own .json files, without recursion.
func importFiles(args []string) ([]string, error) {
	var files []string
	for _, arg := range args {
		// Check before opening: ReadDir would block on a named pipe.
		info, err := os.Stat(arg)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err != nil || !info.IsDir() {
			files = append(files, arg)
			continue
		}
		entries, err := os.ReadDir(arg)
		if err != nil {
			return nil, err
		}
		found := false
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".json") && !strings.HasPrefix(entry.Name(), ".") {
				files, found = append(files, filepath.Join(arg, entry.Name())), true
			}
		}
		if !found {
			return nil, fmt.Errorf("%s contains no .json files", arg)
		}
	}
	return files, nil
}

func (a *App) nodeCompare(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--max-skew"}, []string{"--save"})
	if err != nil {
		return err
	}
	if len(o.args) != 2 {
		return errors.New("usage: nuntius node compare <device> <device> [--max-skew 10m] [--save]")
	}
	skew, err := o.duration("--max-skew", service.DefaultMaxSkew, time.Second, 30*24*time.Hour)
	if err != nil {
		return err
	}
	c, err := a.comparisons.Compare(ctx, o.args[0], o.args[1], skew)
	if err = a.reportDamaged(err); err != nil {
		return err
	}
	if o.flags["--save"] {
		if err := a.comparisons.Save(ctx, c); err != nil {
			return err
		}
	}
	if jsonMode {
		return a.printValue(c, true)
	}
	a.printComparison(c)
	if o.flags["--save"] {
		fmt.Fprintf(a.out, "Saved as %s\n", c.ID)
	}
	return nil
}

func (a *App) nodeComparisons(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--limit"}, nil)
	if err != nil {
		return err
	}
	limit, err := o.integer("--limit", service.DefaultHistoryLimit, 1, service.MaxHistoryLimit)
	if err != nil {
		return err
	}
	if len(o.args) != 0 {
		return errors.New("usage: nuntius node comparisons [--limit 10]")
	}
	saved, err := a.comparisons.Recent(ctx, limit)
	if err = a.reportDamaged(err); err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(saved, true)
	}
	if len(saved) == 0 {
		fmt.Fprintln(a.out, "No saved comparisons. Create one with: nuntius node compare <device> <device> --save")
	}
	for i, c := range saved {
		if i > 0 {
			fmt.Fprintln(a.out)
		}
		a.printComparison(c)
	}
	return nil
}

func (a *App) nodeForget(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, []string{"--observation"}, []string{"--yes"})
	if err != nil {
		return err
	}
	if len(o.args) != 1 {
		return errors.New("usage: nuntius node forget <device> [--observation obs-...] [--yes]")
	}
	observation := o.values["--observation"]
	plan, err := a.nodes.PlanForget(ctx, o.args[0], observation)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.err, "This deletes from this computer:\n  - stored observations of %q: %d\n", plan.Alias, plan.Observations)
	switch {
	case plan.Registration:
		fmt.Fprintln(a.err, "  - its registration (name, group and ID)")
	case observation == "":
		fmt.Fprintf(a.err, "%q is this device, so its registration and permanent ID stay.\n", plan.Alias)
	}
	fmt.Fprintln(a.err, "Saved comparisons and exported files stay. This cannot be undone.")
	if !o.flags["--yes"] {
		if err := a.confirm(ctx, "Type yes to continue: ", errDeclined); err != nil {
			return err
		}
	}
	done, err := a.nodes.Forget(ctx, plan, observation)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(done, true)
	}
	fmt.Fprintf(a.out, "Deleted observations of %q: %d\n", done.Alias, done.Observations)
	if done.Registration {
		fmt.Fprintf(a.out, "%q is no longer registered. Importing one of its files registers it again.\n", done.Alias)
	} else {
		fmt.Fprintf(a.out, "%q is still registered.\n", done.Alias)
	}
	return nil
}

// reportDamaged names skipped files and returns nil when the rest is usable.
func (a *App) reportDamaged(err error) error {
	var damaged *port.DamagedError
	if !errors.As(err, &damaged) {
		return err
	}
	for _, entry := range damaged.Entries {
		fmt.Fprintf(a.err, "Warning: skipped damaged file %s\n", escapeControl(entry.Path, ""))
	}
	if err == error(damaged) {
		return nil
	}
	return err
}

func (a *App) printComparison(c model.NodeComparison) {
	fmt.Fprintf(a.out, "%-20s %-24s %-24s\n", "", c.A.Alias, c.B.Alias)
	fmt.Fprintf(a.out, "%-20s %-24s %-24s\n", "observed", c.A.ObservedAt.Local().Format("2006-01-02 15:04:05"), c.B.ObservedAt.Local().Format("2006-01-02 15:04:05"))
	for _, item := range c.Items {
		left, right, mark := item.A, item.B, " "
		if left == "" {
			left = "unknown"
		}
		if right == "" {
			right = "unknown"
		}
		if item.Status == model.ComparisonDifferent {
			mark = "≠"
		}
		fmt.Fprintf(a.out, "%-18s %s %-24s %-24s\n", item.Field, mark, left, right)
	}
	for _, side := range []model.ComparisonSide{c.A, c.B} {
		for _, m := range side.Missing {
			fmt.Fprintf(a.out, "%s did not collect %s (%s)\n", side.Alias, m.Field, m.Reason)
		}
	}
	for _, warning := range c.Warnings {
		fmt.Fprintln(a.out, "Warning:", warning.Message)
	}
}
