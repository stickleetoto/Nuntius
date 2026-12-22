# Changelog

## 0.9.0

### Added

- `tools/release` builds archives for six platforms that are identical for the same commit, with checksums, a CycloneDX component list and a provenance file that links each program to its commit.
- Signing and verification of the checksum list with OpenSSH keys. No release key exists yet, so builds are marked as unsigned.
- deb and rpm packages for amd64 and arm64 with systemd units that stay disabled, and generated Homebrew and WinGet files. Nothing has been submitted to a package repository.
- `service install`, `uninstall`, `start`, `stop` and `status` run the agent or hub with systemd, launchd or the Windows service manager. Installing starts nothing, and a permanently refused device is not restarted. A service of the machine needs a program that only administrators can replace, and agent and hub are kept away from each other's keys.
- `update check`, `apply` and `rollback` work with local release files. An update stops before any change when the platform, version, data format or disk space does not fit. It returns to the previous version when a service does not start. After an interruption, `update rollback` finishes the work.
- `agent configure` and `hub configure` save the interval, the targets and the addresses that a service uses, because a service starts without options.
- `version --json` prints the source commit, Go version and platform.

### Compatibility

- The plain `version` output, all earlier commands and MCP tools, and all data formats are unchanged. No third-party dependency was added.

## 0.8.0

### Added

- `target add|list|remove` registers hosts with the only checks that may run against them. `check <name>` runs them within a time budget.
- `-4`, `-6` and `--family` for `ping`, `trace`, `path` and targets. A missing family is an error, never a silent fallback.
- `trace --save`, `traces` and `trace diff` keep and compare routes. One inserted hop does not mark the later hops as changed, and hops without an answer are listed separately.
- `dns compare` shows time and result per resolver and tells timeout, missing name, empty answer and server errors apart. `dns resolver` manages approved resolvers.
- `agent run --check <target>` sends the results of approved targets to the hub, without resolved, router or resolver addresses. `hub compare <device> <device> <target>` compares two devices over their common time and corrects their clocks. When one device lost nearly everything it shows the difference in loss.
- Jitter, median and p95 with their sample counts, or the reason why a value is missing.
- `ping --method native` on Windows. Results name their `method`.
- MCP tools `nuntius_targets`, `nuntius_check`, `nuntius_traces`, `nuntius_saved_trace` and `nuntius_trace_diff`. The ping, trace and path tools accept `family`.

### Changed

- At most four measurements run at the same time per device. With a read-only Nuntius directory, measurements warn and run without this limit.
- `ping`, `trace` and `path` fail for a host name that does not resolve. Before, all samples were reported as lost.
- `loss_percent` is `null` when no ping output was understood. It was 0 or 100.
- The `error` texts of ping samples name the cause.
- A registered name that resolves to a multicast, broadcast or unspecified address is not measured.
- Human `ping` output shows jitter on its own line with its sample count.

### Fixed

- Windows `ping` replies such as "TTL expired" and "destination unreachable" were counted as successful, because the command exits with 0. `received`, `loss_percent` and `success` are now correct for them.
- When the RTT could not be read, the run time of the command was reported as RTT. Such samples are now `unparsed` without an RTT.
- `<1ms`, a true 0 ms and a missing reply are no longer mixed up. New fields: `status`, `rtt_below_ms`, `responder`.
- Ping and traceroute output is read by structure, so other system languages work.
- A probe that a timeout or Ctrl+C interrupted is no longer counted as loss. The result is marked `incomplete`.
- MCP `notifications/cancelled` stops the running or waiting request. Closing the input still lets piped requests finish, for at most three minutes.
- Closing the terminal (SIGHUP) stops running probes.
- Stopping a measurement also ends the child processes of the system commands.

### Compatibility

- Existing CLI commands, JSON fields and MCP tools keep their names. No third-party dependency was added.

## 0.7.0

### Added

- `hub init`, `hosts`, `code`, `serve`, `nodes`, `revoke` and `audit` run a private hub that collects basic observations. It listens on loopback unless you add `--allow-remote`.
- `agent enroll`, `run` and `status` connect a device with a one-time code and report at an interval. Each device has its own certificate, which renews by itself.
- Observations wait in a bounded queue while the hub is unreachable, and the device keeps observing while a backlog is sent. The hub stores each one once, even when a confirmation is lost. Only an explicit rejection removes an unconfirmed one.
- `agent run --once --interval 1h` suits schedulers: it sends everything that waits and tells the hub when to expect the next report.
- When the answer to `agent enroll` is lost, the same code works again on the same device until it expires. With `--replace` the old certificate works until the new one is used.
- Revoking a device ends its certificate and cancels unused codes made for it.
- The hub limits requests, bytes and connections per device and enrollments per source address. It records enrollments, renewals, revocations, host changes and refusals.
- MCP tool `nuntius_hub_nodes`, read-only.

### Compatibility

- Existing commands, MCP tools and files are unchanged. Nothing listens or sends until you run a hub or agent command. No third-party dependency was added.

## 0.6.0

### Added

- `node add`, `rename`, `group` and `list` register devices under a random permanent ID with a local name and group.
- `node export`, `import` and `observe` exchange observations as validated JSON files. The default file holds no addresses, hardware IDs or names. `--detail` asks for consent first.
- `node compare` and `comparisons` compare MTU, default routes, DNS state and active links of two devices offline, with a warning when the observations are too far apart.
- `node forget` deletes the stored observations and registration of a device, or one observation, after confirmation.
- MCP tools `nuntius_nodes`, `nuntius_node_observation` and `nuntius_node_comparisons`, all read-only.
- CI on Windows, Linux (x64 and ARM64) and macOS (Intel and Apple silicon) with Go 1.23 and 1.27, plus build checks for 32-bit x86 and ARMv7 Linux.

### Changed

- `info` on Windows runs its queries at the same time and takes about half as long.

### Fixed

- Two snapshots saved under the same name at the same time no longer share a temporary file. State files are flushed before they replace the previous version.
- On Windows, saving or reading state no longer fails when another Nuntius process has the file open for a moment.
- Terminal output escapes control characters in file, process and host names.
- `diff` lists changes of the same kind in a stable order. It changed from run to run before.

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
