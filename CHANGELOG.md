# Changelog

## 0.9.0 (unreleased)

### Added

- `tools/release` builds archives for six platforms that are identical for the same commit, with checksums, a CycloneDX component list and a provenance file that links each program to its commit.
- Signing and verification of the checksum list with OpenSSH keys. No release key exists yet, so builds are marked as unsigned.
- deb and rpm packages for amd64 and arm64 with systemd units that stay disabled, and generated Homebrew and WinGet files. Nothing has been submitted to a package repository.
- `service install`, `uninstall`, `start`, `stop` and `status` run the agent or hub with systemd, launchd or the Windows service manager. Installing starts nothing, and a permanently refused device is not restarted.
- `update check`, `apply` and `rollback` work with local release files. An update stops before any change when the platform, version, data format or disk space does not fit. It returns to the previous version when a service does not start.
- `version --json` prints the source commit, Go version and platform.

### Compatibility

- The plain `version` output, all earlier commands and MCP tools, and all data formats are unchanged. No third-party dependency was added.

## 0.6.0

### Added

- `node add`, `rename`, `group` and `list` register devices under a random permanent ID with a local name and group.
- `node export`, `import` and `observe` exchange observations as validated JSON files. The default file holds no addresses, hardware IDs or names. `--detail` asks for consent first.
- `node compare` and `comparisons` compare MTU, default routes, DNS state and active links of two devices offline, with a warning when the observations are too far apart.
- MCP tools `nuntius_nodes`, `nuntius_node_observation` and `nuntius_node_comparisons`, all read-only.
- CI on Windows, Linux (x64 and ARM64) and macOS (Intel and Apple silicon) with Go 1.23 and 1.27.

### Changed

- `info` on Windows runs its queries at the same time and takes about half as long.

### Fixed

- Two snapshots saved under the same name at the same time no longer share a temporary file. State files are flushed before they replace the previous version.

### Compatibility

- Snapshot schema 1, the existing CLI commands and all 16 earlier MCP tools are unchanged. No third-party dependency was added.

## 0.5.0

### Added

- `env` and `nuntius_env` provide local link, Wi-Fi, DHCPv4, possible tunnel, proxy and firewall observations. Only the CLI accepts `--show-wifi` to include available SSID/BSSID values.
- `watch --record` keeps up to 100 filtered change batches. Read them through `history --limit N` or `nuntius_history`.
- Dual-stack route collection on Linux, macOS and Windows, including partial collection warnings.

### Fixed

- HTTP diagnosis removes credentials, paths and query data from proxy metadata.
- Watch ignores missing and recovered data from failed DNS, socket or route queries. Route failures can be scoped to one address family.

### Compatibility

- Snapshot schema remains at version 1. Recording is opt-in, and existing snapshots remain outside retention.
- The existing 14 MCP tools remain available alongside the two new read-only tools. Go 1.23 and standard-library-only builds remain supported.

## 0.4.0

### Added

- `nuntius ping` with ICMP reachability samples, loss percentage, RTT min/avg/max, and jitter.
- `nuntius trace` with normalized cross-platform hop output.
- `nuntius path` combining quality and route information.
- Core `PathProbe` port and `PathService` so platform commands stay out of CLI/MCP/core policy code.
- Windows path backend using `ping` and `tracert`.
- Linux path backend using `ping`, `traceroute`, and `tracepath` fallback.
- macOS path backend using `ping` and `traceroute`.
- MCP tools `nuntius_ping`, `nuntius_trace`, and `nuntius_path`.
- Unit tests for RTT parsing, trace parsing, path report behavior, and CLI path options.

### Changed

- Default finite-command timeout increased from 15s to 60s for realistic traceroute runs.
- Path reachability logic does not treat ICMP echo filtering alone as definitive host unreachability when tracing reaches the target.
- Version advanced to 0.4.0.

### Compatibility

- Snapshot schema remains version 1.
- Existing v0.1-v0.3.1 snapshots and CLI/MCP commands remain supported.
- No third-party Go dependencies were added.

### Validation

- `go test ./...`
- `go test -race ./...`
- `go vet ./...`
- local Linux ping/trace/path smoke tests against `127.0.0.1`
- MCP initialize/tools/list + `nuntius_ping` smoke test
- Windows/Linux/macOS cross-builds for amd64 and arm64
