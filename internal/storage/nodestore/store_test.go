package nodestore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
)

var ctx = context.Background()

func observation(nodeID string, at int64) model.Observation {
	return model.Observation{ID: service.NewID("obs"), NodeID: nodeID, ObservedAt: time.Unix(at, 0).UTC(), Links: []model.ObservedLink{}, Missing: []model.MissingField{}}
}

func TestIdentitySurvivesRestartAndRename(t *testing.T) {
	root := t.TempDir()
	if _, err := New(root).Identity(ctx); !errors.Is(err, port.ErrNoIdentity) {
		t.Fatal(err)
	}
	nodes := service.NodeService{Storage: New(root)}
	first, err := nodes.AddLocal(ctx, "desk", "")
	if err != nil {
		t.Fatal(err)
	}
	nodes = service.NodeService{Storage: New(root)}
	if _, err := nodes.Rename(ctx, "desk", "laptop"); err != nil {
		t.Fatal(err)
	}
	identity, err := New(root).Identity(ctx)
	if err != nil || identity.ID != first.ID {
		t.Fatal(identity, first, err)
	}
	if again, err := New(root).EnsureIdentity(ctx); err != nil || again != identity {
		t.Fatal(again, err)
	}
}

func TestConcurrentFirstUseCreatesOneIdentity(t *testing.T) {
	root := t.TempDir()
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			identity, err := New(root).EnsureIdentity(ctx)
			if err != nil {
				t.Error(err)
			}
			ids[i] = identity.ID
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatal(ids)
		}
	}
}

func TestConcurrentRegistrationLosesNothing(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := service.NodeService{Storage: New(root)}
			if _, err := s.Add(ctx, model.Node{ID: service.NewID("node"), Alias: fmt.Sprint("pi", i)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if nodes, err := New(root).Nodes(ctx); err != nil || len(nodes) != 12 {
		t.Fatal(len(nodes), err)
	}
}

func TestDamagedStateIsReportedAndKept(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	if _, err := s.EnsureIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{"identity.json": "{", "registry.json": `{"schema_version":99}`} {
		path := filepath.Join(root, "node", name)
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.EnsureIdentity(ctx); err == nil {
		t.Fatal("replaced a damaged identity")
	}
	if err := s.UpdateNodes(ctx, func(n []model.Node) ([]model.Node, error) { return n, nil }); err == nil {
		t.Fatal("overwrote an unsupported registry")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "node", "identity.json")); string(got) != "{" {
		t.Fatalf("identity changed to %q", got)
	}
}

func TestObservationsAreStoredOnce(t *testing.T) {
	s := New(t.TempDir())
	node := service.NewID("node")
	old, recent := observation(node, 100), observation(node, 200)
	for _, o := range []model.Observation{recent, old} {
		if added, _, err := s.SaveObservation(ctx, o); err != nil || !added {
			t.Fatal(added, err)
		}
	}
	if added, _, err := s.SaveObservation(ctx, old); err != nil || added {
		t.Fatal("duplicate stored", added, err)
	}
	altered := old
	altered.DNS.ServerCount = 9
	if _, _, err := s.SaveObservation(ctx, altered); !errors.Is(err, port.ErrConflict) {
		t.Fatal(err)
	}
	got, err := s.Observations(ctx, node, 0)
	if err != nil || len(got) != 2 || got[0].ID != recent.ID || got[1].ID != old.ID {
		t.Fatal(got, err)
	}
	index, err := s.ObservationIndex(ctx, node)
	if err != nil || len(index) != 2 || index[0].ID != recent.ID || !index[0].ObservedAt.Equal(recent.ObservedAt) {
		t.Fatal(index, err)
	}
	for _, bad := range []string{"..", "node-1", "../registry"} {
		if _, err := s.Observations(ctx, bad, 0); err == nil {
			t.Fatalf("accepted node ID %q", bad)
		}
	}
}

func TestDamagedRecordIsSkippedAndKept(t *testing.T) {
	s, node := New(t.TempDir()), service.NewID("node")
	good, bad := observation(node, 100), observation(node, 200)
	for _, o := range []model.Observation{good, bad} {
		if _, _, err := s.SaveObservation(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(s.dir, "observations", node, recordKey{at: bad.ObservedAt, id: bad.ID}.name())
	if err := os.WriteFile(path, []byte(`{"observation_id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{0, 1} {
		got, err := s.Observations(ctx, node, limit)
		damaged, ok := err.(*port.DamagedError)
		if !ok || len(damaged.Entries) != 1 || damaged.Entries[0] != (port.DamagedEntry{ID: bad.ID, Path: path}) {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].ID != good.ID {
			t.Fatal(got)
		}
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 18 {
		t.Fatalf("damaged file changed: %q %v", data, err)
	}
}

func TestRetentionKeepsNewest(t *testing.T) {
	r := records{dir: filepath.Join(t.TempDir(), "r"), max: 3}
	total := 0
	add := func(at int64) error {
		_, removed, err := r.add(ctx, recordKey{at: time.Unix(at, 0), id: service.NewID("obs")}, at)
		total += removed
		return err
	}
	for _, at := range []int64{30, 10, 20, 40} {
		if err := add(at); err != nil {
			t.Fatal(err)
		}
	}
	if total != 1 {
		t.Fatalf("reported %d removed entries", total)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "notes.json"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := load[int64](ctx, r, 0); err != nil || fmt.Sprint(got) != "[40 30 20]" {
		t.Fatal(got, err)
	}
	if err := add(5); err == nil {
		t.Fatal("accepted an entry that retention would remove at once")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "notes.json")); err != nil {
		t.Fatal("retention removed an unrelated file")
	}
}

func TestParallelImportsRegisterOnce(t *testing.T) {
	root, node := t.TempDir(), service.NewID("node")
	registered := make([]bool, 12)
	var wg sync.WaitGroup
	for i := range registered {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := New(root)
			imports := service.ImportService{Nodes: service.NodeService{Storage: s}, Observations: s}
			result, err := imports.Import(ctx, observation(node, int64(i)), "")
			if err != nil {
				t.Error(err)
			}
			registered[i] = result.Registered
		}()
	}
	wg.Wait()
	count := 0
	for _, r := range registered {
		if r {
			count++
		}
	}
	if index, err := New(root).ObservationIndex(ctx, node); err != nil || len(index) != 12 || count != 1 {
		t.Fatal(len(index), count, err)
	}
}

func TestImportFillsUnknownPlatform(t *testing.T) {
	s, node := New(t.TempDir()), service.NewID("node")
	nodes := service.NodeService{Storage: s}
	if _, err := nodes.Add(ctx, model.Node{ID: node, Alias: "pi", Group: "lab"}); err != nil {
		t.Fatal(err)
	}
	imports := service.ImportService{Nodes: nodes, Observations: s}
	for i, source := range []model.ObservationSource{{OS: "linux", Arch: "arm64"}, {OS: "windows", Arch: "amd64"}} {
		o := observation(node, int64(i))
		o.Source = source
		if _, err := imports.Import(ctx, o, ""); err != nil {
			t.Fatal(err)
		}
		if got, err := nodes.Resolve(ctx, "pi"); err != nil || got.OS != "linux" || got.Arch != "arm64" || got.Group != "lab" {
			t.Fatal(got, err)
		}
	}
}
