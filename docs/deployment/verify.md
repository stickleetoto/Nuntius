# Verify a release

**There is no release key yet, so all current builds are unsigned.** Their checksums reveal damaged files. They do not show who made them. Only use an unsigned release from a source that you trust, or build it yourself.

## Files

- `SHA256SUMS` lists the hash of every other file.
- `SHA256SUMS.sig` is the OpenSSH signature of that list. It exists only for a signed release.
- `provenance.json` names the source commit, the Go version, the build flags, the hash of each program, and whether the release is signed.
- `sbom.cdx.json` lists the components in CycloneDX format.

## Check the signature

You need OpenSSH 8.2 or later and an `allowed_signers` file with the release key. Take that file from a source other than the release itself. A key that came with the files proves nothing. Once a key exists, `internal/release/allowed_signers` in the repository contains it.

```bash
ssh-keygen -Y verify -f allowed_signers -I nuntius-release -n nuntius-release -s SHA256SUMS.sig < SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

Use `shasum -a 256 --check --ignore-missing SHA256SUMS` on macOS. In PowerShell, compare the output of `Get-FileHash FILE` with the line in `SHA256SUMS`.

Or let the tool do both, including the provenance:

```bash
go run ./tools/release verify -dist DIRECTORY -allowed-signers allowed_signers
```

It fails for a changed file, a changed list, a file that the list does not contain, a missing signature of a signed release, and an unknown key. For an unsigned release it checks the hashes and says `UNSIGNED`.

`nuntius update check` performs the same checks before an update.

## Link a program to its source

`nuntius version --json` prints the commit. `provenance.json` holds the hash of the program for each platform. To confirm both, check out that commit and build it again:

```bash
git checkout COMMIT
go run ./tools/release build -out rebuilt
```

The archives must be identical. Compare them directly instead of comparing `SHA256SUMS`: signing changes `provenance.json`, and packages add lines to the list.

## Sign a release

For maintainers, after all packages were added:

```bash
go run ./tools/release sign -dist dist -key KEY
```

The key may be a file or a hardware key. The tool refuses a tree with uncommitted changes and a directory with files that the list does not contain, and it writes nothing if signing fails. Never store the key in the repository or in CI. [ADR 0004](../adr/0004-release-signing.md) explains the choice.
