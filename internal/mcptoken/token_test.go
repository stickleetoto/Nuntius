package mcptoken

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

var ctx = context.Background()

type clock struct{ now time.Time }

func registry(t testing.TB) (*Registry, *clock) {
	t.Helper()
	c := &clock{time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)}
	return &Registry{Path: filepath.Join(t.TempDir(), "mcp", "tokens.json"), Issuer: "hub-a", Now: func() time.Time { return c.now }}, c
}

func create(t testing.TB, r *Registry, name string) (string, Token) {
	t.Helper()
	text, token, err := r.Create(ctx, name, Scope{Groups: []string{"home"}}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return text, token
}

func reason(t testing.TB, r *Registry, text string) Reason {
	t.Helper()
	_, err := r.Verify(ctx, text)
	var refusal *Refusal
	if err != nil && !errors.As(err, &refusal) {
		t.Fatal(err)
	}
	if refusal == nil {
		return ""
	}
	return refusal.Reason
}

// edit changes the only stored entry.
func edit(t *testing.T, r *Registry, change func(*Token)) {
	t.Helper()
	if err := r.update(ctx, func(tokens []Token) ([]Token, error) { change(&tokens[0]); return tokens, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestEveryClaimIsChecked(t *testing.T) {
	for want, change := range map[Reason]func(*Token){
		"":            func(*Token) {},
		WrongIssuer:   func(t *Token) { t.Issuer = "hub-b" },
		WrongAudience: func(t *Token) { t.Audience = "nuntius-hub-api" },
		Expired:       func(t *Token) { t.ExpiresAt = t.CreatedAt },
		NotYetValid:   func(t *Token) { t.CreatedAt = t.CreatedAt.Add(time.Hour) },
		Revoked:       func(t *Token) { t.RevokedAt = &t.CreatedAt },
		Unknown:       func(t *Token) { t.Digest = strings.Repeat("0", 64) },
	} {
		r, _ := registry(t)
		text, _ := create(t, r, "a")
		edit(t, r, change)
		if got := reason(t, r, text); got != want {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}

func TestExpiryBoundary(t *testing.T) {
	r, c := registry(t)
	text, token := create(t, r, "a")
	c.now = token.ExpiresAt.Add(-time.Nanosecond)
	if got := reason(t, r, text); got != "" {
		t.Fatal(got)
	}
	c.now = token.ExpiresAt
	if got := reason(t, r, text); got != Expired {
		t.Fatal(got)
	}
}

func TestOnlyTheRightSecretNamesTheToken(t *testing.T) {
	r, _ := registry(t)
	text, token := create(t, r, "a")
	if _, err := r.Revoke(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	var refusal *Refusal
	if _, err := r.Verify(ctx, text); !errors.As(err, &refusal) || refusal.Name != "a" || refusal.ID != token.ID {
		t.Fatal(err)
	}
	last := byte('A')
	if text[len(text)-1] == last {
		last = 'B'
	}
	if _, err := r.Verify(ctx, text[:len(text)-1]+string(last)); !errors.As(err, &refusal) || refusal.Reason != Unknown || refusal.Name != "" || refusal.ID != "" {
		t.Fatalf("%+v", refusal)
	}
}

func TestSecretIsNotStored(t *testing.T) {
	r, _ := registry(t)
	text, token := create(t, r, "a")
	data, err := os.ReadFile(r.Path)
	if err != nil {
		t.Fatal(err)
	}
	_, secret, ok := parse(text)
	if !ok || strings.Contains(string(data), secret) || !strings.Contains(string(data), token.Digest) {
		t.Fatal("the registry must hold the digest only")
	}
}

func TestNamesAndLimits(t *testing.T) {
	r, c := registry(t)
	create(t, r, "a")
	home := Scope{Groups: []string{"home"}}
	for name, attempt := range map[string]func() error{
		"name in use":    func() error { _, _, err := r.Create(ctx, "a", home, time.Hour); return err },
		"invalid name":   func() error { _, _, err := r.Create(ctx, "A b", home, time.Hour); return err },
		"too short":      func() error { _, _, err := r.Create(ctx, "b", home, time.Second); return err },
		"too long":       func() error { _, _, err := r.Create(ctx, "b", home, MaxLifetime+1); return err },
		"unknown revoke": func() error { _, err := r.Revoke(ctx, "b"); return err },
	} {
		if attempt() == nil {
			t.Error(name)
		}
	}
	// A name is free again when its token ended, and old entries go away.
	if _, err := r.Revoke(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	create(t, r, "a")
	c.now = c.now.Add(2 * time.Hour)
	create(t, r, "a")
	if tokens, _ := r.List(ctx); len(tokens) != 3 {
		t.Fatal(len(tokens))
	}
	c.now = c.now.Add(keepEnded + 2*time.Hour)
	create(t, r, "a")
	if tokens, _ := r.List(ctx); len(tokens) != 1 {
		t.Fatal(len(tokens))
	}
}

func TestScope(t *testing.T) {
	node := func(id, group string) model.Node { return model.Node{ID: id, Group: group} }
	for _, c := range []struct {
		scope Scope
		node  model.Node
		want  bool
	}{
		{Scope{}, node("node-1", ""), false},
		{Scope{}, node("node-1", "home"), false},
		{Scope{Groups: []string{""}}, node("node-1", ""), false},
		{Scope{Groups: []string{"home"}}, node("node-1", "home"), true},
		{Scope{Groups: []string{"home"}}, node("node-1", "Home"), false},
		{Scope{Devices: []string{"node-1"}}, node("node-1", "lab"), true},
		{Scope{Devices: []string{"node-1"}}, node("node-2", "lab"), false},
		{Scope{Devices: []string{All}}, node("node-2", ""), true},
		{Scope{Groups: []string{All}}, node("node-2", "home"), false},
	} {
		if got := c.scope.Covers(c.node); got != c.want {
			t.Errorf("%+v %+v: %v", c.scope, c.node, got)
		}
	}
	r, _ := registry(t)
	for _, scope := range []Scope{{}, {Devices: []string{""}}, {Groups: []string{" "}}, {Groups: []string{All}}, {Devices: []string{All, "node-1"}}, {Devices: []string{All}, Groups: []string{"home"}}} {
		if _, _, err := r.Create(ctx, "a", scope, time.Hour); err == nil {
			t.Errorf("%+v was accepted", scope)
		}
	}
}

func TestDamagedRegistryRefusesEveryone(t *testing.T) {
	r, _ := registry(t)
	text, _ := create(t, r, "a")
	for _, data := range []string{"", "{}", `{"schema_version":2,"tokens":[]}`} {
		if err := os.WriteFile(r.Path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Verify(ctx, text); err == nil || errors.As(err, new(*Refusal)) {
			t.Fatalf("%q: %v", data, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(format("0123456789abcdef", strings.Repeat("A", secretLength)))
	f.Add("nmcp_")
	f.Add("")
	f.Fuzz(func(t *testing.T, text string) {
		if id, secret, ok := parse(text); ok && format(id, secret) != text {
			t.Fatalf("%q was read as %q %q", text, id, secret)
		}
	})
}
