// Package mcptoken issues, checks and revokes the access tokens of the remote
// MCP endpoint. A token is a random secret. Everything it stands for is in a
// registry on the hub, so a change there takes effect with the next request.
package mcptoken

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/filelock"
)

const (
	DefaultLifetime = 30 * 24 * time.Hour
	MinLifetime     = time.Minute
	MaxLifetime     = 366 * 24 * time.Hour

	// Audience names the only service that accepts these tokens.
	Audience = "nuntius-hub-mcp"

	registryVersion = 1
	maxTokens       = 200
	// keepEnded lets usage records be matched to a name after the end.
	keepEnded = 90 * 24 * time.Hour
	// clockTolerance accepts small corrections of the hub clock.
	clockTolerance = 5 * time.Minute

	prefix       = "nmcp_"
	idLength     = 16
	secretLength = 43 // 32 random bytes in unpadded base64url
)

var (
	idPattern   = regexp.MustCompile(`^[0-9a-f]{16}$`)
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// Token is the registry entry. It holds a digest, so the file cannot be used
// to sign in.
type Token struct {
	ID        string     `json:"token_id"`
	Name      string     `json:"name"`
	Digest    string     `json:"sha256"`
	Issuer    string     `json:"issuer"`
	Audience  string     `json:"audience"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	Scope     Scope      `json:"scope"`
}

// Valid reports whether the token is neither expired nor revoked.
func (t Token) Valid(now time.Time) bool {
	return now.Before(t.ExpiresAt) && (t.RevokedAt == nil || now.Before(*t.RevokedAt))
}

// Reason tells the operator why a token was refused. Clients are not told.
type Reason string

const (
	Malformed     Reason = "malformed_token"
	Unknown       Reason = "unknown_token"
	WrongIssuer   Reason = "wrong_issuer"
	WrongAudience Reason = "wrong_audience"
	NotYetValid   Reason = "not_yet_valid"
	Expired       Reason = "expired"
	Revoked       Reason = "revoked"
)

// Refusal names the token only when the secret was right. Anyone can send the
// ID of another client.
type Refusal struct {
	Reason   Reason
	ID, Name string
}

func (r *Refusal) Error() string { return "token refused: " + string(r.Reason) }

// Registry keeps the tokens of one hub in one file. Commands and a running hub
// share it.
type Registry struct {
	Path string
	// Issuer identifies the hub. Entries of another hub, for example from a
	// copied file, are refused.
	Issuer string
	Now    func() time.Time
}

func (r *Registry) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

// Create returns the token text once. Only its digest is stored.
func (r *Registry) Create(ctx context.Context, name string, scope Scope, lifetime time.Duration) (string, Token, error) {
	if !namePattern.MatchString(name) {
		return "", Token{}, errors.New("token name needs 1 to 64 lowercase letters, digits, - or _")
	}
	if lifetime < MinLifetime || lifetime > MaxLifetime {
		return "", Token{}, fmt.Errorf("token lifetime must be between %s and %d days", MinLifetime, MaxLifetime/(24*time.Hour))
	}
	if err := scope.validate(); err != nil {
		return "", Token{}, err
	}
	raw := make([]byte, idLength/2+32)
	if _, err := rand.Read(raw); err != nil {
		return "", Token{}, err
	}
	id, secret := hex.EncodeToString(raw[:idLength/2]), base64.RawURLEncoding.EncodeToString(raw[idLength/2:])
	now := r.now()
	token := Token{ID: id, Name: name, Digest: hex.EncodeToString(digest(secret)), Issuer: r.Issuer, Audience: Audience,
		CreatedAt: now, ExpiresAt: now.Add(lifetime), Scope: Scope{Devices: slices.Concat([]string{}, scope.Devices), Groups: slices.Concat([]string{}, scope.Groups)}}
	err := r.update(ctx, func(tokens []Token) ([]Token, error) {
		tokens = slices.DeleteFunc(tokens, func(t Token) bool { return !t.Valid(now.Add(-keepEnded)) })
		if slices.ContainsFunc(tokens, func(t Token) bool { return t.Name == name && t.Valid(now) }) {
			return nil, fmt.Errorf("a valid token is already named %q", name)
		}
		if len(tokens) >= maxTokens {
			return nil, fmt.Errorf("at most %d tokens", maxTokens)
		}
		return append(tokens, token), nil
	})
	if err != nil {
		return "", Token{}, err
	}
	return format(id, secret), token, nil
}

// Revoke ends a valid token at once. The reference is its ID or name.
func (r *Registry) Revoke(ctx context.Context, ref string) (Token, error) {
	var revoked Token
	now := r.now()
	err := r.update(ctx, func(tokens []Token) ([]Token, error) {
		i := slices.IndexFunc(tokens, func(t Token) bool { return (t.ID == ref || t.Name == ref) && t.Valid(now) })
		if i < 0 {
			return nil, fmt.Errorf("no valid token has the name or ID %q", ref)
		}
		tokens[i].RevokedAt = &now
		revoked = tokens[i]
		return tokens, nil
	})
	return revoked, err
}

// Verify returns the entry of a valid token. A *Refusal means that the token is
// not accepted; other errors mean that the registry cannot be read.
func (r *Registry) Verify(ctx context.Context, text string) (Token, error) {
	id, secret, ok := parse(text)
	if !ok {
		return Token{}, &Refusal{Reason: Malformed}
	}
	tokens, err := r.List(ctx)
	if err != nil {
		return Token{}, err
	}
	i := slices.IndexFunc(tokens, func(t Token) bool { return t.ID == id })
	if i < 0 {
		return Token{}, &Refusal{Reason: Unknown}
	}
	t := tokens[i]
	stored, err := hex.DecodeString(t.Digest)
	if err != nil || subtle.ConstantTimeCompare(stored, digest(secret)) != 1 {
		return Token{}, &Refusal{Reason: Unknown}
	}
	refuse := func(reason Reason) (Token, error) { return Token{}, &Refusal{Reason: reason, ID: t.ID, Name: t.Name} }
	now := r.now()
	switch {
	case r.Issuer == "" || t.Issuer != r.Issuer:
		return refuse(WrongIssuer)
	case t.Audience != Audience:
		return refuse(WrongAudience)
	case t.RevokedAt != nil:
		return refuse(Revoked)
	case !now.Before(t.ExpiresAt):
		return refuse(Expired)
	case now.Before(t.CreatedAt.Add(-clockTolerance)):
		// The hub clock was set back, so the expiry cannot be judged.
		return refuse(NotYetValid)
	}
	return t, nil
}

type file struct {
	Version int     `json:"schema_version"`
	Tokens  []Token `json:"tokens"`
}

// List returns all known tokens, the oldest first.
func (r *Registry) List(ctx context.Context) ([]Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(r.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if json.Unmarshal(data, &f) != nil || f.Version != registryVersion {
		return nil, fmt.Errorf("%s is damaged or from an unsupported version; restore it from a backup", r.Path)
	}
	return f.Tokens, nil
}

func (r *Registry) update(ctx context.Context, edit func([]Token) ([]Token, error)) error {
	release, err := filelock.Acquire(ctx, r.Path+".lock")
	if err != nil {
		return err
	}
	defer release()
	tokens, err := r.List(ctx)
	if err != nil {
		return err
	}
	if tokens, err = edit(tokens); err != nil {
		return err
	}
	data, err := json.MarshalIndent(file{Version: registryVersion, Tokens: tokens}, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(r.Path, append(data, '\n'), 0o600)
}

func digest(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// format gives tokens a fixed prefix and length, so that secret scanners can
// recognize a leaked one.
func format(id, secret string) string { return prefix + id + "_" + secret }

func parse(text string) (id, secret string, ok bool) {
	rest, ok := strings.CutPrefix(text, prefix)
	if !ok || len(rest) != idLength+1+secretLength || rest[idLength] != '_' {
		return "", "", false
	}
	id, secret = rest[:idLength], rest[idLength+1:]
	return id, secret, idPattern.MatchString(id)
}
