package cli

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

// scriptedProbe returns one prepared trace per call.
type scriptedProbe struct{ routes [][]string }

func (p *scriptedProbe) Ping(_ context.Context, _ netip.Addr, count int, _ time.Duration) (model.PingResult, error) {
	return model.PingResult{Sent: count, Received: count}, nil
}

func (p *scriptedProbe) Trace(_ context.Context, target netip.Addr, _ int, _ time.Duration) (model.TraceResult, error) {
	var out model.TraceResult
	for i, address := range p.routes[0] {
		hop := model.TraceHop{Hop: i + 1, Address: address, Status: model.ProbeReply}
		if address == "*" {
			hop = model.TraceHop{Hop: i + 1, TimedOut: true, Status: model.ProbeNoReply}
		}
		out.Hops = append(out.Hops, hop)
		out.Reached = out.Reached || address == target.String()
	}
	p.routes = p.routes[1:]
	return out, nil
}

func TestTraceSaveAndDiff(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	d.path.Probe = &scriptedProbe{routes: [][]string{
		{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.80"},
		{"192.0.2.1", "198.51.100.7", "192.0.2.2", "*", "192.0.2.80"},
	}}
	d.run(t, "trace", "192.0.2.80", "--save", "--name", "before")
	var saved model.SavedTrace
	if err := json.Unmarshal([]byte(d.run(t, "trace", "192.0.2.80", "--save", "--json")), &saved); err != nil || saved.Trace.Family != model.IPv4 || saved.NodeID != "" {
		t.Fatalf("%v %+v", err, saved)
	}
	if _, err := os.Stat(filepath.Join(d.root, "node")); !os.IsNotExist(err) {
		t.Fatal("saving a trace created device state")
	}
	var diff model.TraceDiff
	if err := json.Unmarshal([]byte(d.run(t, "trace", "diff", "before", saved.ID, "--json")), &diff); err != nil {
		t.Fatal(err)
	}
	if len(diff.AddedHops) != 1 || diff.AddedHops[0].Address != "198.51.100.7" || len(diff.RemovedHops)+len(diff.AddressChanges) != 0 || len(diff.UnknownHops) != 1 {
		t.Fatalf("%+v", diff)
	}
	text := d.run(t, "trace", "diff", "before", saved.ID)
	if !strings.Contains(text, "+ hop 2  198.51.100.7") || !strings.Contains(text, "? hop 3 192.0.2.3 | hop 4 *: no reply after") || !strings.Contains(text, "does not show a broken connection") {
		t.Fatal(text)
	}
	if text := d.run(t, "traces"); strings.Count(text, "192.0.2.80 (IPv4") != 2 || !strings.Contains(text, `"before"`) {
		t.Fatal(text)
	}
	d.run(t, "traces", "show", "before")
	d.run(t, "traces", "remove", "before")
	d.fail(t, "traces", "show", "before")
	d.fail(t, "trace", "diff", "before", saved.ID)
}

func TestTraceNameIsCheckedBeforeProbing(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	probe := &scriptedProbe{routes: [][]string{{"192.0.2.80"}}}
	d.path.Probe = probe
	d.run(t, "trace", "192.0.2.80", "--save", "--name=one")
	// The probe has no further route, so reaching it would panic.
	for _, args := range [][]string{{"--save", "--name", "ONE"}, {"--save", "--name", "trace-x"}, {"--name", "x"}, {"--save", "--name"}} {
		d.fail(t, append([]string{"trace", "192.0.2.80"}, args...)...)
	}
}

func TestDamagedTraceCanBeRemoved(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	d.path.Probe = &scriptedProbe{routes: [][]string{{"192.0.2.1", "192.0.2.80"}, {"192.0.2.1", "192.0.2.80"}}}
	d.run(t, "trace", "192.0.2.80", "--save", "--name", "good")
	var saved model.SavedTrace
	if err := json.Unmarshal([]byte(d.run(t, "trace", "192.0.2.80", "--save", "--json")), &saved); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(d.root, "checks", "traces", "*"+saved.ID+".json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if err := os.WriteFile(files[0], []byte(`{"cut`), 0o600); err != nil {
		t.Fatal(err)
	}
	if text := d.run(t, "traces"); !strings.Contains(text, `"good"`) || !strings.Contains(d.err.String(), "skipped damaged file") {
		t.Fatal(text, d.err)
	}
	d.run(t, "traces", "show", "good")
	d.fail(t, "traces", "show", saved.ID)
	d.run(t, "traces", "remove", saved.ID)
	d.err.Reset()
	if d.run(t, "traces"); d.err.Len() != 0 {
		t.Fatal(d.err)
	}
}
