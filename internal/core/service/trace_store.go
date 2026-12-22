package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const (
	SavedTraceVersion = 1
	TraceIDPrefix     = "trace"
)

// TraceService stores traces and compares stored ones. It never measures.
type TraceService struct {
	Storage port.TraceStorage
	Nodes   port.NodeStorage
}

// CheckName validates an optional name before the caller spends time tracing.
func (s TraceService) CheckName(ctx context.Context, name string) error {
	if name == "" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(name), TraceIDPrefix+"-") {
		return errors.New("trace name must not start with trace-")
	}
	if err := validLabel("trace name", name); err != nil {
		return err
	}
	if _, err := s.Get(ctx, name); err == nil {
		return fmt.Errorf("a saved trace is already named %q", name)
	} else if !errors.Is(err, port.ErrNotFound) {
		return err
	}
	return nil
}

// Save records the observing device only if it is registered already. Saving a
// trace is no reason to create an identity.
func (s TraceService) Save(ctx context.Context, trace model.TraceResult, name string) (model.SavedTrace, error) {
	name = strings.TrimSpace(name)
	if len(trace.Hops) == 0 {
		return model.SavedTrace{}, errors.New("the trace has no hops to save")
	}
	if err := s.CheckName(ctx, name); err != nil {
		return model.SavedTrace{}, err
	}
	saved := model.SavedTrace{Version: SavedTraceVersion, ID: NewID(TraceIDPrefix), Name: name, SavedAt: time.Now().UTC(), Trace: trace}
	identity, err := s.Nodes.Identity(ctx)
	if err != nil && !errors.Is(err, port.ErrNoIdentity) {
		return model.SavedTrace{}, err
	}
	saved.NodeID = identity.ID
	return saved, s.Storage.SaveTrace(ctx, saved)
}

// List returns the readable traces together with a port.DamagedError when some
// were skipped.
func (s TraceService) List(ctx context.Context, limit int) ([]model.TraceSummary, error) {
	traces, err := s.Storage.Traces(ctx, limit)
	if _, damaged := err.(*port.DamagedError); err != nil && !damaged {
		return nil, err
	}
	out := make([]model.TraceSummary, len(traces))
	for i, trace := range traces {
		out[i] = summarizeTrace(trace)
	}
	return out, err
}

// Get accepts an ID or a name.
func (s TraceService) Get(ctx context.Context, ref string) (model.SavedTrace, error) {
	ref = strings.TrimSpace(ref)
	traces, err := s.Storage.Traces(ctx, 0)
	damaged, _ := err.(*port.DamagedError)
	if err != nil && damaged == nil {
		return model.SavedTrace{}, err
	}
	for _, trace := range traces {
		if trace.ID == ref || trace.Name != "" && strings.EqualFold(trace.Name, ref) {
			return trace, nil
		}
	}
	if damaged != nil && slices.Contains(damaged.IDs(), ref) {
		return model.SavedTrace{}, damaged
	}
	return model.SavedTrace{}, fmt.Errorf("saved trace %q: %w", ref, port.ErrNotFound)
}

func (s TraceService) Remove(ctx context.Context, ref string) (model.SavedTrace, error) {
	trace, err := s.Get(ctx, ref)
	if _, damaged := err.(*port.DamagedError); damaged {
		trace.ID = strings.TrimSpace(ref) // only its ID is still known
	} else if err != nil {
		return model.SavedTrace{}, err
	}
	return trace, s.Storage.RemoveTrace(ctx, trace.ID)
}

func (s TraceService) Diff(ctx context.Context, from, to string) (model.TraceDiff, error) {
	a, err := s.Get(ctx, from)
	if err != nil {
		return model.TraceDiff{}, err
	}
	b, err := s.Get(ctx, to)
	if err != nil {
		return model.TraceDiff{}, err
	}
	return DiffTraces(a, b), nil
}

func DiffTraces(a, b model.SavedTrace) model.TraceDiff {
	d := model.TraceDiff{From: summarizeTrace(a), To: summarizeTrace(b), TraceComparison: CompareTraces(a.Trace, b.Trace), Notes: []string{}}
	d.DestinationChanged = d.From.ResolvedIP != d.To.ResolvedIP
	note := func(condition bool, text string) {
		if condition {
			d.Notes = append(d.Notes, text)
		}
	}
	sameTarget := strings.EqualFold(d.From.Target, d.To.Target)
	note(!sameTarget, "The traces have different targets.")
	note(sameTarget && d.DestinationChanged, fmt.Sprintf("%s resolved to different addresses, so the routes lead to different destinations.", d.From.Target))
	note(d.From.Family != d.To.Family, "One trace used IPv4 and the other IPv6. Their hop addresses cannot match.")
	note(d.From.NodeID != d.To.NodeID, "The traces were taken by different or unregistered devices.")
	note(d.From.Method != d.To.Method || d.From.Tool != d.To.Tool || d.From.Protocol != d.To.Protocol, "The traces used different tools or protocols, which routers can treat differently.")
	note(a.Trace.Incomplete || b.Trace.Incomplete, "A time limit ended at least one trace early.")
	note(len(d.UnknownHops) > 0, "Some hops did not answer. Routers often ignore probes, so this does not show a broken connection.")
	note(d.ReachedChanged, "The target answered in only one trace. This alone does not show that it is unreachable.")
	return d
}

func summarizeTrace(saved model.SavedTrace) model.TraceSummary {
	t := saved.Trace
	return model.TraceSummary{
		ID: saved.ID, Name: saved.Name, NodeID: saved.NodeID, StartedAt: t.StartedAt, Target: t.Target, ResolvedIP: t.ResolvedIP,
		Family: t.Family, Method: t.Method, Tool: t.Tool, Protocol: t.Protocol, Reached: t.Reached, HopCount: len(t.Hops),
	}
}
