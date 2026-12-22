package nodestore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
)

func savedTrace(name string, at int64) model.SavedTrace {
	rtt := 1.5
	return model.SavedTrace{Version: 1, ID: service.NewID("trace"), Name: name, SavedAt: time.Unix(at, 0).UTC(), Trace: model.TraceResult{
		Target: "service.example", ResolvedIP: "192.0.2.80", Family: model.IPv4,
		Hops: []model.TraceHop{{Hop: 1, Address: "192.0.2.80", RTT: model.RTT{RTTMS: &rtt}}, {Hop: 2, TimedOut: true}},
	}}
}

func TestTracesSurviveRestart(t *testing.T) {
	root := t.TempDir()
	first, second := savedTrace("home", 1), savedTrace("", 2)
	for _, trace := range []model.SavedTrace{first, second} {
		if err := NewChecks(root).SaveTrace(ctx, trace); err != nil {
			t.Fatal(err)
		}
	}
	got, err := NewChecks(root).Traces(ctx, 0)
	if err != nil || len(got) != 2 || got[0].ID != second.ID || *got[1].Trace.Hops[0].RTTMS != 1.5 || got[1].Trace.Hops[1].RTTMS != nil {
		t.Fatalf("%v %+v", err, got)
	}
	if err := NewChecks(root).RemoveTrace(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := NewChecks(root).RemoveTrace(ctx, first.ID); !errors.Is(err, port.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "node")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("storing traces touched the device directory")
	}
	unsupported := savedTrace("", 3)
	unsupported.Version = 2
	if err := NewChecks(root).SaveTrace(ctx, unsupported); err != nil {
		t.Fatal(err)
	}
	if _, err := NewChecks(root).Traces(ctx, 0); err == nil {
		t.Fatal("an unsupported version was read")
	}
}

func TestConcurrentTraceNamesStayUnique(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = NewChecks(root).SaveTrace(ctx, savedTrace("same", int64(i+1)))
		}()
	}
	wg.Wait()
	saved := 0
	for _, err := range errs {
		if err == nil {
			saved++
		}
	}
	if got, err := NewChecks(root).Traces(ctx, 0); err != nil || saved != 1 || len(got) != 1 {
		t.Fatalf("%d saved, %d stored, %v", saved, len(got), err)
	}
}

func TestCheckSlotsAreShared(t *testing.T) {
	root := t.TempDir()
	var release func()
	for range MaxConcurrentChecks {
		var err error
		if release, err = NewChecks(root).AcquireSlot(ctx); err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	short, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	if _, err := NewChecks(root).AcquireSlot(short); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "already running") {
		t.Fatal(err)
	}
	release()
	again, err := NewChecks(root).AcquireSlot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestTargetsAndResolversSurviveRestart(t *testing.T) {
	root := t.TempDir()
	targets := service.TargetService{Storage: NewChecks(root)}
	if _, err := targets.Add(ctx, model.TargetProfile{Name: "web", Host: "service.example", Checks: []string{"tcp:443"}, Family: model.IPv6}); err != nil {
		t.Fatal(err)
	}
	if _, err := (service.DNSService{Storage: NewChecks(root)}).Approve(ctx, "192.0.2.53"); err != nil {
		t.Fatal(err)
	}
	got, err := service.TargetService{Storage: NewChecks(root)}.Get(ctx, "WEB")
	if err != nil || got.Host != "service.example" || got.Family != model.IPv6 || got.AddedAt.IsZero() {
		t.Fatalf("%v %+v", err, got)
	}
	resolvers, err := NewChecks(root).Resolvers(ctx)
	if err != nil || len(resolvers) != 1 || resolvers[0].Address != "192.0.2.53" {
		t.Fatalf("%v %+v", err, resolvers)
	}
	// A damaged file is reported, not replaced.
	path := filepath.Join(root, "checks", "targets.json")
	for _, content := range []string{"{", `{"schema_version":2,"items":[]}`} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := targets.Add(ctx, model.TargetProfile{Name: "b", Host: "b.example", Checks: []string{"ping"}}); err == nil {
			t.Errorf("%q was overwritten", content)
		}
		if data, _ := os.ReadFile(path); string(data) != content {
			t.Errorf("file changed to %q", data)
		}
	}
}

// A file with valid JSON but no known version must not hide the others either.
func TestForeignTraceDoesNotHideOthers(t *testing.T) {
	root := t.TempDir()
	s := service.TraceService{Storage: NewChecks(root), Nodes: New(root)}
	first, err := s.Save(context.Background(), model.TraceResult{Hops: []model.TraceHop{{Hop: 1}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	s.Save(context.Background(), model.TraceResult{Hops: []model.TraceHop{{Hop: 1}}}, "good")
	files, _ := filepath.Glob(filepath.Join(root, "checks", "traces", "*"+first.ID+".json"))
	os.WriteFile(files[0], []byte("{}"), 0o600)
	list, err := s.List(context.Background(), 0)
	if len(list) != 1 {
		t.Errorf("listed %d: %v", len(list), err)
	}
	if _, err := s.Get(context.Background(), "good"); err != nil {
		t.Error(err)
	}
	if _, err := s.Remove(context.Background(), first.ID); err != nil {
		t.Error(err)
	}
}
