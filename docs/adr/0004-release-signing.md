# ADR 0004: Sign the checksum list with an OpenSSH key

Status: accepted for v0.9.0. No release key exists yet.

## Context

A user must be able to detect a changed release file with common tools on Windows, macOS and Linux. The project has no signing certificate and adds no third-party code.

## Decision

- `SHA256SUMS` covers all files, and only this list is signed. Verifying a release directory fails if it holds a file outside the list.
- `ssh-keygen -Y sign` and `-Y verify` create and check the signature, with the namespace `nuntius-release`. A signature for another purpose, such as a git commit, does not pass.
- Trusted keys are in an `allowed_signers` file. The program contains the repository's copy. It never trusts a key that lies next to a release.
- The state is explicit. `provenance.json` says `signed` with the key fingerprint, or `unsigned`. A release that claims a signature fails without it. Every tool prints `UNSIGNED` or `none` for the rest, and an update needs `--allow-unsigned`.
- CI builds are unsigned. A maintainer signs on their own machine. CI never sees the key and tests with a temporary one.

## Alternatives

- GPG needs a separate installation on Windows and macOS and a keyring to maintain.
- minisign and cosign are additional programs for every user. Keyless cosign also needs an online service.
- Authenticode and Apple notarization prove an identity to the operating system, but need paid certificates. They can be added later and do not replace the signed list, which covers all platforms.

## Consequences

- Windows SmartScreen and macOS Gatekeeper still warn about the programs.
- Verification needs OpenSSH 8.2 or later. Without `ssh-keygen` a signed release cannot be installed by `nuntius update`.
- To replace a key, add the new one, limit the old one with `valid-before`, and publish a version that contains both. If a key is stolen, installed programs trust it until they are updated.
