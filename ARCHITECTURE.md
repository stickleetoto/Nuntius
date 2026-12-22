# Nuntius Architecture — v0.7

## Principle

Nuntius has one core and multiple interfaces. Human CLI and local MCP must call the same services and receive the same transport-neutral models.

```text
                    CLI
                     |
                     v
Platform -> Ports -> Core Services <- Storage
                     ^
                     |
                    MCP
```

## Core services

- `EnvironmentService` filters Wi-Fi identifiers and annotates likely tunnel names.
- `InfoService`: current normalized network state
- `SnapshotService`: state persistence
- `DiffService`: semantic state comparison
- `DoctorService`: interface/route/DNS/TCP/TLS/HTTP diagnosis
- `WatchService`: polling-based state change observation
- `PathService`: ICMP quality and hop-path diagnostics
- `NodeService`: device registry, names and groups
- `ObservationService`: privacy-limited summary of the current state
- `ImportService`: validated import of observation files
- `ComparisonService`: offline comparison of two devices

## Ports

`internal/core/port` defines replaceable boundaries:

- `EnvironmentProbe` collects optional platform details independently of snapshots.
- `HistoryStorage` records and reads watch batches.
- `NodeStorage`, `ObservationStorage` and `ComparisonStorage` keep device data.
- `LinkInspector` classifies interfaces and finds the outgoing link without sending traffic.
- `Collector`
- `SnapshotStorage`
- `PathProbe`

`PathService` knows nothing about `ping.exe`, `tracert`, `traceroute`, or `tracepath`. Those commands live behind the platform `PathProbe` implementation.

## v0.4 path flow

```text
nuntius ping/trace/path
        |
        v
    PathService
        |
        v
     PathProbe
        |
  +-----+------------------+
  |            |           |
Windows       Linux       macOS
ping/tracert  ping +      ping +
              traceroute  traceroute
              /tracepath
```

The platform layer converts OS command output into:

- `PingResult`
- `PingSample`
- `TraceResult`
- `TraceHop`

The CLI only formats these models; MCP returns the same values as structured content.

### Ping quality

For each requested echo sample Nuntius records success/failure and RTT. It derives:

- sent / received
- packet-loss percentage
- minimum / average / maximum RTT
- jitter as mean absolute change between consecutive successful RTT observations

This jitter value is a practical diagnostic summary, not an RTP/RFC-specific jitter estimator.

### Trace behavior

Nuntius asks the platform traceroute tool for numeric-address output and normalizes hop number, address, RTT, and timeout status. Windows `tracert` returns multiple probes per hop; v0.4 reports their parsed mean RTT. Linux/macOS request one probe per hop when supported.

### Reachability interpretation

ICMP echo may be filtered even when TCP/HTTP traffic works. Therefore `PathReport` treats zero ping replies plus a traceroute that still reaches the target as `degraded`, not definitively unreachable.

## Doctor vs Path

`DoctorService` answers "which application connectivity layer failed?".

`PathService` answers "what are packet loss, RTT variation, and hop-path behavior?".

They intentionally remain separate so a normal `doctor` run does not become slow due to a full traceroute.

## Watch

Watch continues to reuse normalized snapshot-diff semantics. Polling keeps behavior portable; active connections remain opt-in because of churn.

A watch with `RecordHistory` persists filtered nonempty batches after optional snapshot creation and before emission. Each batch is published by renaming a temporary file. Retention only prunes matching batch filenames. Collection failures suppress affected watch categories on both sides of a comparison to avoid spurious removal and recovery events.

## Devices and observations

```text
Collector (no sockets) + LinkInspector
        |
        v
BuildObservation: explicit field list ---> file ---> DecodeObservation: validation
        |                                                   |
        v                                                   v
   this device's store  <------- nodestore -------  imported devices
                                    |
                                    v
                            ComparisonService
```

`BuildObservation` copies named fields instead of removing private ones, so a new collector field cannot leak into exports. Collector failures become reason codes because error text can contain paths and addresses. See [ADR 0001](docs/adr/0001-file-first-device-exchange.md).

`atomicfile` flushes and renames every state file. `filelock` holds an operating system lock during each read-modify-write cycle in `nodestore`.

## Hub and agent

```text
device                                             hub
agent.Run                                          hub.Server
  capture -> queue on disk -> POST /v1/reports ->    certificate -> registry -> limits
                  ^                                  -> validation -> hubstore
                  |                                         |
                  +---- stored / duplicate / rejected <-----+
```

| Package | Responsibility |
| --- | --- |
| `hubapi` | Messages, limits and error codes shared by both sides |
| `pki` | Private authority, server and device certificates, fingerprint pinning |
| `hub` | Listeners, per-request authorization, rate limits, audit, device state |
| `agent` | Enrollment, offline queue, retries, renewal |
| `storage/hubstore` | Registry with codes, reports per device, audit files |
| `storage/records` | Time-ordered directories of immutable JSON files |

A report leaves the queue of a device only after the hub confirmed it, and the hub confirms only after the file is flushed. Repeated delivery is harmless because the observation ID is the key.

The connection state uses only the receive time of the hub. The clock of a device is shown as an estimated offset and never decides whether the device looks healthy.

A device opens all connections, and no message asks it to act. See [ADR 0002](docs/adr/0002-private-hub-authority.md), the [protocol](docs/protocol/hub-v1.md) and the [security notes](docs/security/hub.md).

## Environment and privacy

`EnvironmentProbe` reads local interface metadata and optional OS tools under the request context. Each optional command has a five-second ceiling. Proxy reporting uses a fixed list of variable names. Missing providers leave fields unset or produce warnings. `EnvironmentService` applies a second identifier filter before returning the report. The MCP entry point always requests redaction. The snapshot model does not contain an environment report.

## Timeout/cancellation

Finite CLI commands default to a 60-second overall context in v0.4 because traceroute can legitimately take longer than earlier diagnostic commands. `--timeout` and `NUNTIUS_TIMEOUT` override it.

Path probes also have explicit per-probe/per-hop `--probe-timeout` values. OS commands run via `exec.CommandContext` so cancellation propagates.

## Safety boundary

Current network operations are inspection/probing only. Nuntius does not change DNS, routes, interfaces, firewall rules, or OS network configuration. Snapshot and history persistence are limited to Nuntius-owned files.
