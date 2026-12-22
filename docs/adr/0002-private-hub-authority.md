# ADR 0002: A private certificate authority per hub, and devices that connect out

Status: accepted in v0.7.0

## Context

Devices report to a hub that the user runs, often in a home network without a public name or certificate. Both sides must recognize each other, a single device must be removable, and a hub must not become a way to control devices.

## Decision

- Each hub creates its own certificate authority. It signs the hub certificate and one client certificate per device (ECDSA P-256, TLS 1.3 only). Only the Go standard library is involved.
- A one-time code carries 160 random bits and the SHA-256 fingerprint of the authority. The device checks the fingerprint during the TLS handshake, before it sends the code. An impostor hub learns nothing. The hub stores a digest of the code only.
- Reports and enrollment use separate ports. The report port refuses every connection without a certificate from this hub, before any HTTP parsing. The enrollment port can be closed with `--no-enroll`.
- Every request also checks the device registry. Revocation therefore works at once, including on open connections, without revocation lists.
- Device certificates last 90 days by default and renew at two thirds of their lifetime with a new key. The hub keeps the previous certificate valid until the new one is used, so a lost response cannot lock a device out. The same holds for a new enrollment of a known device, and a used code can be repeated with the same key until it expires.
- Only devices open connections. No message type asks a device to do anything.
- The hub listens on loopback by default. Any other address needs `--allow-remote` and a host name or address in the hub certificate.

## Alternatives

- **Shared secret per device.** Simpler, but the hub would store secrets that let a reader of its disk impersonate devices.
- **Public certificates (ACME).** Needs a public name and outside services.
- **SSH.** Every platform needs a server or client setup, and it grants more than reporting.
- **Relying on Tailscale alone.** It protects the network path, not the identity of a device record. Both can be combined.

## Consequences

- `hub/authority.pem` is the root of trust. Losing it means enrolling all devices again; a copy lets others impersonate the hub. Back it up like a password.
- The authority lasts ten years and has no rollover yet.
- Clocks matter. A device whose clock is before the certificate start cannot connect until its clock is set. The hub certificate therefore starts with the authority, which itself starts one day before its creation, but at most 300 days in the past. A slow clock then matters only if it is behind the creation of the hub, and restarting the hub changes nothing.
- Program files grow by about 15% because of the TLS and HTTP server code.
