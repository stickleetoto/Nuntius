package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func TestHistoryCLI(t *testing.T) {
	t.Setenv("NUNTIUS_HOME", t.TempDir())
	var out bytes.Buffer
	a, err := New(&out, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--limit", "101"}, {"--limit=0"}, {"--limit"}, {"--limit=1.5"}, {"--other"}} {
		if err := a.Run(context.Background(), append([]string{"history"}, args...)); err == nil {
			t.Fatal(args)
		}
	}
	if err := a.Run(context.Background(), []string{"history", "--limit=1", "--json"}); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatal(err, out.String())
	}
	opts, err := parseWatchArgs([]string{"--record", "--dns"})
	if err != nil || !opts.RecordHistory || opts.AutoSnapshot {
		t.Fatal(err, opts)
	}
}

type changingDNS struct{ cycle int }

func (c *changingDNS) Collect(context.Context) (model.NetworkState, error) {
	c.cycle++
	s := model.NetworkState{CapturedAt: time.Unix(int64(c.cycle), 0).UTC()}
	if c.cycle > 1 {
		s.DNS.Servers = []string{"2001:db8::53"}
		s.Connections = []model.Connection{{Remote: "excluded.example"}}
	}
	return s, nil
}

func TestRecordedHistorySurvivesRestart(t *testing.T) {
	t.Setenv("NUNTIUS_HOME", t.TempDir())
	var out bytes.Buffer
	start := func() *App {
		app, err := New(&out, &out)
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	app := start()
	app.watch.Collector = &changingDNS{}
	ctx := context.Background()
	if err := app.Run(ctx, []string{"watch", "--interval=500ms", "--count=1", "--dns", "--auto-snapshot", "--record", "--json"}); err != nil {
		t.Fatal(err)
	}
	var emitted model.WatchBatch
	if err := json.Unmarshal(out.Bytes(), &emitted); err != nil || emitted.SnapshotName == "" {
		t.Fatal(err, out.String())
	}
	out.Reset()
	restarted := start()
	if err := restarted.Run(ctx, []string{"history", "--json", "--limit", "1"}); err != nil {
		t.Fatal(err)
	}
	var history []model.WatchBatch
	if err := json.Unmarshal(out.Bytes(), &history); err != nil || len(history) != 1 || len(history[0].Events) != 1 || history[0].Events[0].After != "2001:db8::53" || history[0].SnapshotName != emitted.SnapshotName || strings.Contains(out.String(), "excluded.example") {
		t.Fatal(err, out.String())
	}
	snap, err := restarted.snap.Load(ctx, emitted.SnapshotName)
	if err != nil || snap.Version != 1 || len(snap.State.Connections) != 1 {
		t.Fatal(err, snap)
	}
}
