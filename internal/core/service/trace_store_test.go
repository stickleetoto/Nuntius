package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

type memoryTraces struct{ items []model.SavedTrace }

func (m *memoryTraces) SaveTrace(_ context.Context, t model.SavedTrace) error {
	m.items = append([]model.SavedTrace{t}, m.items...)
	return nil
}

func (m *memoryTraces) Traces(context.Context, int) ([]model.SavedTrace, error) { return m.items, nil }
func (m *memoryTraces) RemoveTrace(context.Context, string) error               { return nil }

// noIdentity fails the test if anything tries to create an identity.
type noIdentity struct {
	port.NodeStorage
	t  *testing.T
	id string
}

func (n noIdentity) Identity(context.Context) (model.NodeIdentity, error) {
	if n.id == "" {
		return model.NodeIdentity{}, port.ErrNoIdentity
	}
	return model.NodeIdentity{ID: n.id}, nil
}

func (n noIdentity) EnsureIdentity(context.Context) (model.NodeIdentity, error) {
	n.t.Error("saving a trace created an identity")
	return model.NodeIdentity{}, nil
}

func TestSavedTraceKeepsContextWithoutCreatingIdentity(t *testing.T) {
	ctx := context.Background()
	store := &memoryTraces{}
	trace := route(true, "192.0.2.1", "192.0.2.80")
	trace.Target, trace.ResolvedIP, trace.Family = "service.example", "192.0.2.80", model.IPv4
	trace.Tool, trace.Protocol, trace.Method, trace.MaxHops, trace.ProbeTimeoutMS = "tracert", "icmp", "command", 20, 2000

	saved, err := TraceService{Storage: store, Nodes: noIdentity{t: t}}.Save(ctx, trace, "before")
	if err != nil || saved.NodeID != "" {
		t.Fatalf("%v %+v", err, saved)
	}
	id := NewID(NodeIDPrefix)
	registered := TraceService{Storage: store, Nodes: noIdentity{t: t, id: id}}
	if saved, err = registered.Save(ctx, trace, ""); err != nil || saved.NodeID != id {
		t.Fatalf("%v %+v", err, saved)
	}
	list, err := registered.List(ctx, 0)
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	got := list[1]
	if got.Name != "before" || got.Target != "service.example" || got.ResolvedIP != "192.0.2.80" || got.Family != model.IPv4 || got.Tool != "tracert" || got.Protocol != "icmp" || got.HopCount != 2 {
		t.Fatalf("%+v", got)
	}
	for _, name := range []string{"before", "BEFORE", "trace-1", "a/b", strings.Repeat("x", 65)} {
		if _, err := registered.Save(ctx, trace, name); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
	if _, err := registered.Save(ctx, model.TraceResult{}, ""); err == nil {
		t.Error("a trace without hops was saved")
	}
	if _, err := registered.Get(ctx, "../node/identity"); !errors.Is(err, port.ErrNotFound) {
		t.Error(err)
	}
}

func TestDiffTracesNamesDifferentDestinations(t *testing.T) {
	a := model.SavedTrace{ID: "a", Trace: route(true, "192.0.2.1", "192.0.2.80")}
	b := model.SavedTrace{ID: "b", Trace: route(false, "192.0.2.1", "*", "*")}
	a.Trace.Target, a.Trace.ResolvedIP, a.Trace.Family = "service.example", "192.0.2.80", model.IPv4
	b.Trace.Target, b.Trace.ResolvedIP, b.Trace.Family = "service.example", "2001:db8::80", model.IPv6
	d := DiffTraces(a, b)
	notes := strings.Join(d.Notes, "\n")
	for _, want := range []string{"different addresses", "IPv4 and the other IPv6", "does not show a broken connection", "does not show that it is unreachable"} {
		if !strings.Contains(notes, want) {
			t.Errorf("missing note %q in:\n%s", want, notes)
		}
	}
	if !d.DestinationChanged || len(d.RemovedHops) != 0 {
		t.Errorf("%+v", d)
	}
	if same := DiffTraces(a, a); same.DestinationChanged || len(same.Notes) != 0 {
		t.Errorf("%+v", same)
	}
}
