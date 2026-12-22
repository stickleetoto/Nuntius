# ADR 0006: Opaque tokens with a registry for remote MCP

Status: accepted for v1.5, which is paused. The token registry exists in `internal/mcptoken`; the endpoint does not.

## Context

An AI client on another machine shall read stored data of some devices. Requirement 1.5-02 demands that issuer, audience and expiry are checked. A withdrawn permission must end the next request, also between two pages of one query. Nuntius uses only the Go standard library, and a private hub has no authorization server.

"Standard authentication library" is read as: proven primitives (`crypto/rand`, `crypto/sha256`, `crypto/subtle`), no cryptography of our own.

## Options

| | (a) Signed token (JWT, ES256) with a registry | (b) Random token with a registry |
| --- | --- | --- |
| Issuer, audience, expiry | in the token | in the registry entry |
| Immediate revocation and changing scope | registry read for each request | registry read for each request |
| Copy of the hub's files | contains the signing key, which makes new valid tokens | contains digests, which cannot be used to sign in |
| Code that strangers reach before authentication | base64, JSON, algorithm and key selection, signature | a check of length and form, one digest |
| Other issuers | possible | not possible |

A signed token saves the registry read only when revocation may be late. Here it may not, so (a) has the costs of both designs.

## Decision

Option (b).

- A token is `nmcp_<ID>_<secret>`: a public 64-bit ID and 256 random bits. The fixed form lets secret scanners find a leaked one.
- The registry stores the SHA-256 digest of the secret. A slow password hash is not needed, because the secret is random and cannot be guessed. Digests are compared in constant time.
- Each entry has an issuer (the fingerprint of the hub authority), an audience (`nuntius-hub-mcp`), an expiry and a scope. Every request checks all of them. The issuer check refuses entries copied from another hub or kept after a hub was created again. The audience check separates these tokens from later ones, such as the API keys of v1.7.
- The endpoint shall give clients the same answer for every refusal. Only the operator sees the reason, and a refusal names a client only when the secret was right.
- An empty scope is refused. All devices need a written `*`.

## MCP rules

Read in the versions 2025-06-18, 2025-11-25 and [2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization), the current one.

Authorization is optional in MCP, and clients and servers may agree on [their own method](https://modelcontextprotocol.io/specification/2026-07-28/basic/index#auth). The endpoint shall follow the parts that apply without an authorization server: the `Authorization: Bearer` header on every request, no tokens in URLs, 401 for missing, invalid and expired tokens with a `WWW-Authenticate` header, and tokens for this server only.

It deviates in one point. The specification requires protected resource metadata (RFC 9728) that names an authorization server. There is none, and pointing to one would make clients start a sign-in that cannot succeed. Clients therefore need a setting for a fixed header.

## OAuth later

Clients that only support OAuth need an authorization server that the operator chooses. The hub would then publish the metadata document and verify signed tokens of that issuer. This belongs beside the registry, behind the same function that turns a credential into a client and its scope. It needs a new decision about keys and token libraries.

## Consequences

- Whoever has a token has its rights until it expires or is revoked. Tokens are not bound to a machine.
- `tokens.json` decides who may read. Someone who can write to it can grant access, as with the other files of the hub.
- After the hub clock is set back by more than five minutes, tokens that are newer than the clock are refused, because their expiry cannot be judged.
