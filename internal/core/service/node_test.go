package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

type memoryNodes struct {
	identity model.NodeIdentity
	nodes    []model.Node
}

func (m *memoryNodes) Identity(context.Context) (model.NodeIdentity, error) {
	if m.identity.ID == "" {
		return model.NodeIdentity{}, port.ErrNoIdentity
	}
	return m.identity, nil
}

func (m *memoryNodes) EnsureIdentity(context.Context) (model.NodeIdentity, error) {
	if m.identity.ID == "" {
		m.identity = model.NodeIdentity{Version: 1, ID: NewID(NodeIDPrefix)}
	}
	return m.identity, nil
}

func (m *memoryNodes) Nodes(context.Context) ([]model.Node, error) {
	return append([]model.Node(nil), m.nodes...), nil
}

func (m *memoryNodes) UpdateNodes(_ context.Context, edit func([]model.Node) ([]model.Node, error)) error {
	next, err := edit(append([]model.Node(nil), m.nodes...))
	if err == nil {
		m.nodes = next
	}
	return err
}

func TestIDs(t *testing.T) {
	a, b := NewID(NodeIDPrefix), NewID(NodeIDPrefix)
	if a == b || !ValidID(NodeIDPrefix, a) || ValidID(ObservationIDPrefix, a) {
		t.Fatal(a, b)
	}
	if got := ShortID(a); len(got) != 8 || !strings.HasPrefix(a, "node-"+got) {
		t.Fatal(got)
	}
	for _, bad := range []string{"", "node-", "node-../../etc", "node-" + strings.Repeat("A", 32), a + "\n"} {
		if ValidID(NodeIDPrefix, bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestNodeRegistration(t *testing.T) {
	ctx := context.Background()
	store := &memoryNodes{}
	s := NodeService{Storage: store, Now: func() time.Time { return time.Unix(100, 0) }}

	local, err := s.AddLocal(ctx, " 거실 PC ", "home")
	if err != nil || local.Alias != "거실 PC" || local.RegisteredAt.Unix() != 100 {
		t.Fatal(local, err)
	}
	if _, err := s.AddLocal(ctx, "again", ""); err == nil {
		t.Fatal("registered this device twice")
	}
	remote, err := s.Add(ctx, model.Node{ID: NewID(NodeIDPrefix), Alias: "pi4"})
	if err != nil {
		t.Fatal(err)
	}

	// A name collision is refused and leaves both entries as they were.
	if _, err := s.Add(ctx, model.Node{ID: NewID(NodeIDPrefix), Alias: "PI4"}); err == nil {
		t.Fatal("alias collision accepted")
	}
	if _, err := s.Rename(ctx, "pi4", "거실 pc"); err == nil {
		t.Fatal("rename onto another device accepted")
	}
	if got, _ := s.Resolve(ctx, remote.ID); got != remote {
		t.Fatalf("existing entry changed: %#v", got)
	}

	renamed, err := s.Rename(ctx, "pi4", "Pi4")
	if err != nil || renamed.ID != remote.ID || renamed.Alias != "Pi4" {
		t.Fatal(renamed, err)
	}
	if grouped, err := s.SetGroup(ctx, "Pi4", "lab"); err != nil || grouped.Group != "lab" {
		t.Fatal(grouped, err)
	}
	if cleared, err := s.SetGroup(ctx, "Pi4", ""); err != nil || cleared.Group != "" {
		t.Fatal(cleared, err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 2 || list[0].Alias != "Pi4" || list[0].Local || !list[1].Local {
		t.Fatalf("%#v %v", list, err)
	}
	if _, err := s.Resolve(ctx, "../identity"); !errors.Is(err, port.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestRefusedFirstRegistrationCreatesNoIdentity(t *testing.T) {
	store := &memoryNodes{nodes: []model.Node{{ID: NewID(NodeIDPrefix), Alias: "desk"}}}
	s := NodeService{Storage: store}
	for _, alias := range []string{"", "Desk", "node-1", "-pi", "--force", " -x", "tab\tname", "\x1b[31mred", strings.Repeat("a", 65)} {
		if _, err := s.AddLocal(context.Background(), alias, ""); err == nil {
			t.Fatalf("accepted %q", alias)
		}
	}
	if store.identity.ID != "" || len(store.nodes) != 1 {
		t.Fatal(store)
	}
}

// macOS hands over file names and input in decomposed form.
func TestAliasComparisonComposesHangul(t *testing.T) {
	ctx := context.Background()
	s := NodeService{Storage: &memoryNodes{}}
	const composed, decomposed = "거실 각PC", "\u1100\u1165\u1109\u1175\u11af \u1100\u1161\u11a8pc"
	node, err := s.Add(ctx, model.Node{ID: NewID(NodeIDPrefix), Alias: composed})
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{decomposed, "거시\u11af 가\u11a8PC"} {
		if _, err := s.Add(ctx, model.Node{ID: NewID(NodeIDPrefix), Alias: alias}); err == nil {
			t.Errorf("accepted look-alike %+q", alias)
		}
		if got, err := s.Resolve(ctx, alias); err != nil || got.ID != node.ID {
			t.Error(got, err)
		}
	}
	// Not a syllable: a lone vowel, a compatibility jamo, a second final.
	for _, text := range []string{"\u1161", "ㄱㅏ", "각\u11a8", "\u1100", "plain", ""} {
		if got := composeHangul(text); got != text {
			t.Errorf("%+q became %+q", text, got)
		}
	}
}
