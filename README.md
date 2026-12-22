# Nuntius CLI

**Cross-platform network inspection, snapshot/diff, live watch, layered diagnosis, path quality, offline device comparison, and local MCP access.**

Nuntius is a read-oriented network diagnostic utility for Windows, Linux, and macOS. The CLI and MCP server share the same core services and structured models.

[Roadmap · v0.6–v2.0 버전별 기획](ROADMAP.md#release-plan)

## Commands

```text
nuntius env [--show-wifi] [--json]
nuntius info [--json]
nuntius dns [--json]
nuntius dns compare <name> [--resolver IP]... [--type a,aaaa] [--no-system] [--json]
nuntius dns resolver add|remove <IP> | list
nuntius routes [--json]
nuntius ports [--json]
nuntius connections [--json]
nuntius snapshot <name> [--json]
nuntius list [--json]
nuntius show <name> [--json]
nuntius diff <from> <to> [--json]
nuntius doctor <host|host:port|url> [--json]
nuntius ping <host> [-4|-6] [--count 4] [--probe-timeout 2s] [--method command|native] [--json]
nuntius trace <host> [-4|-6] [--max-hops 20] [--probe-timeout 2s] [--save [--name NAME]] [--json]
nuntius trace diff <trace> <trace> [--json]
nuntius traces [--limit 10] | show|remove <trace>
nuntius path <host> [-4|-6] [--count 4] [--max-hops 20] [--probe-timeout 2s] [--json]
nuntius target add <name> <host> --checks ping,trace,dns,tcp:443 [-4|-6]
nuntius target list | remove <name>
nuntius check <target name> [--json]
nuntius watch [--interval 2s] [--json] [filters] [--auto-snapshot] [--record]
nuntius history [--limit 10] [--json]
nuntius node add|rename|group|list|observe|export|import|compare|comparisons|forget
nuntius hub init|hosts|code|serve|configure|nodes|compare|revoke|audit
nuntius agent enroll|run|configure|status
nuntius service install|uninstall|start|stop|status [agent|hub] [--system]
nuntius update check|apply|rollback
nuntius mcp
nuntius version [--json]
```

Global finite-command timeout defaults to 60 seconds and can be changed with `--timeout` or `NUNTIUS_TIMEOUT`.

## Inspect the local environment

Use `nuntius env` to check link state, MTU, available link rates, IPv4 DHCP status, potential tunnel interfaces, proxy variable names and firewall status. The report is local and makes no connectivity probes.

```bash
nuntius env
nuntius env --json
nuntius env --show-wifi
```

The CLI hides SSID and BSSID unless you pass `--show-wifi`. Availability depends on the OS, permissions, language and optional commands. Interface names and network details can still identify a machine. Review reports before sharing them.

| OS | Link and Wi-Fi sources | Firewall scope |
| --- | --- | --- |
| Windows | PowerShell adapter and DHCP data, English or Korean `netsh wlan` output for signal, channel and optional SSID/BSSID | ActiveStore profile settings |
| Linux | sysfs, optional `iw` for signal, frequency, transmit rate and optional SSID/BSSID, `nmcli` for lease evidence | firewalld running state or UFW status when readable |
| macOS | Ethernet media, `ipconfig` lease evidence, `networksetup` for Wi-Fi device and optional SSID | Application firewall global state |

- Link speed is the reported interface rate. Actual throughput may differ.
- A tunnel hint such as `tailscale` or `wg` comes from the interface name. Verify which route carries traffic separately.
- Proxy markers cover process environment variables, including the bypass list. Values stay hidden. OS proxy preferences and app-specific settings may differ.
- Missing fields mean no observation was available. An unavailable firewall status does not establish whether traffic is permitted.
- `routes` and `doctor` now use IPv4 and IPv6 routes. Windows falls back to IPv4 if the legacy route command is needed. Check `info --json` for collection warnings.

## Record and review changes

Start a watch before reproducing the issue. Stop it with Ctrl+C, then read the last five batches.

```bash
nuntius watch --dns --route --interface --record
nuntius history --limit 5
nuntius history --json
```

Recording is off by default. A running watch records one batch per poll with matching changes. It keeps the latest 100 batches in `Nuntius/history` (or `$NUNTIUS_HOME/history`). History reads default to 10 batches, newest first, and accept limits from 1 to 100. CLI JSON returns an array. No background service is installed.

History can include IP addresses, MAC addresses, DNS settings and process names. Connections require `--connections` or `--all`. The separate `--auto-snapshot` option saves the **full** network state on matching changes. Its files are outside history retention. Stop recording and remove the dedicated history directory to clear local history.

## Compare devices offline

Give each device a name, export one observation file per device, and compare them on any machine. Files can travel on a USB stick. Nuntius opens no port and sends nothing.

```bash
# on each device
nuntius node add "living room pi" --group home
nuntius node export --out pi.json

# on the machine where you compare
nuntius node import ./observations --json
nuntius node rename device-52c18ec4 pi
nuntius node add desktop
nuntius node observe
nuntius node compare desktop pi --save
```

- `node add` creates a random permanent ID. Renaming the device or its host does not change it.
- A normal export contains link kinds, MTU, link state, whether a default route exists, and how many DNS servers are set. It contains no IP or MAC address, host name, interface name, Wi-Fi name or process name.
- `node export --detail` lists the extra fields and the file path, then waits for you to type `yes`. Any other answer writes nothing. Scripts can confirm with `--yes`, which still prints the list. MAC addresses inside interface names and IPv6 addresses are removed.
- `node import` accepts files and directories, checks every field, and stores the same observation once. A new device gets a name derived from its ID. If it is interrupted, it still prints what it finished.
- `node compare` uses the most recent pair taken within 10 minutes of each other (`--max-skew`). Without such a pair it compares the closest two and says so. A value that could not be collected is `unknown`, never a difference.
- With a full-tunnel VPN, the default link is the tunnel, not the physical adapter below it.
- An existing export file is kept unless you pass `--force`.
- `node import` warns when an observation is dated more than 10 minutes after the local clock, because it would stay the newest one. It also reports how many old observations it removed.
- A damaged observation or comparison is skipped with a warning that names the file. Nuntius never deletes it on its own.
- `node forget pi` deletes the stored observations and the registration of a device. `--observation obs-...` deletes one observation. Both list what goes and wait for `yes` (or `--yes`). The ID and registration of the local device always stay, and so do saved comparisons and exported files.

The file format is described in [docs/protocol/observation-v1.md](docs/protocol/observation-v1.md). If you clone a disk or SD card, delete `node/identity.json` in the clone's Nuntius directory before registering it.

## Collect reports on your own hub

One computer runs the hub, the others send it basic observations. Nothing leaves your machines, and the hub cannot send commands to a device.

```bash
# on the hub
nuntius hub init
nuntius hub serve
nuntius hub code laptop

# on the device
nuntius agent enroll <hub>
nuntius agent run
```

`nuntius agent run --check nas` also sends the results of an [approved target](#approved-targets). `nuntius hub compare laptop pi nas` then shows how both devices reach it.

The hub accepts connections from its own machine only until you add `--allow-remote`. See [how to run a hub](docs/deployment/hub.md) and [what is protected and what is not](docs/security/hub.md).

## Path examples

```bash
nuntius ping 1.1.1.1
nuntius ping example.com --count 10 --probe-timeout 1s
nuntius trace example.com --max-hops 24
nuntius path example.com
nuntius path example.com --json
```

Example human output:

```text
Nuntius Ping: example.com (93.184.216.34)
  #1  12.40ms
  #2  13.10ms
  #3  12.80ms
  #4  13.00ms

Sent 4  Received 4  Loss 0.0%
RTT  min 12.40ms  avg 12.83ms  max 13.10ms
jitter 0.40ms from 4 samples
median 12.90ms from 4 samples
p95    not available: needs at least 20 valid samples, got 4
```

### Reading the numbers

- The host name is resolved once, and the report shows the address that was measured. `-4`, `-6` or `--family ipv4|ipv6` picks the family. If the host has no such address, the command fails instead of using the other family.
- Loss needs 1 sample, jitter 2 and median 3 replies, and p95 needs 20 (`--count 20`). With fewer, the report gives the reason instead of a value.
- `<1ms` means the system only reported a bound. JSON has `rtt_below_ms` for these samples and uses half of the bound as `rtt_ms`. A missing `rtt_ms` means there was no reply.
- A reply from another address, such as a router reporting "unreachable", is not a success.
- Output that Nuntius does not understand is marked `unparsed`. It is not counted as loss.
- `ping --method native` uses the Windows ICMP interface instead of `ping.exe`. It is faster and not more precise. See [ADR 0003](docs/adr/0003-icmp-measurement-method.md).

### Save and compare routes

```bash
nuntius trace example.com --save --name before
nuntius trace example.com --save --name after
nuntius traces
nuntius trace diff before after
```

A saved trace records the requested name, the measured address, the method and its limits, and this device's ID if you registered it. Nuntius keeps the newest 200 in `Nuntius/checks`. They contain addresses of routers on the way.

`trace diff` lines up equal routers, so one inserted hop does not mark all later hops as changed. A hop that did not answer is listed separately. Many routers ignore these probes, so a silent hop is not a broken connection. Traces to different addresses of the same name are pointed out.

## Approved targets

A target is a host plus the only checks that may run against it.

```bash
nuntius target add shop shop.example --checks dns,tcp:443,ping,trace -4
nuntius check shop
nuntius check shop --json
```

`check` accepts registered names only, never a host. It resolves the host once and runs the checks one after the other. TCP checks connect and close without sending data. JSON uses reason codes such as `no_reply` or `time_limit` instead of system error text.

At most four ping, trace, path, check or DNS comparison runs work at the same time on one device, across all Nuntius processes. A run lasts at most 10 minutes, a `check` at most 90 seconds. `--timeout` ends both earlier, after 60 seconds unless you set it. Ctrl+C stops the running command together with its child processes and starts no further checks.

## Compare DNS resolvers

```bash
nuntius dns compare example.com
nuntius dns compare example.com --resolver 192.0.2.53 --type a
nuntius dns resolver add 192.0.2.53
```

Nuntius asks the resolvers of this system plus either the ones you name with `--resolver` or the ones you approved. `--no-system` leaves out the system's. No other server is contacted. The name you look up is visible to every resolver asked.

| Result | Meaning |
| --- | --- |
| `answered` | The resolver returned addresses |
| `nxdomain` | The name does not exist (NXDOMAIN) |
| `empty` | The name exists, without an address of this type |
| `servfail`, `refused`, `other_rcode` | The resolver answered with this error |
| `timeout` | No answer in time |
| `unreachable` | The system reported that the resolver cannot be reached |
| `truncated` | The answer did not fit into UDP, and the resolver did not answer over TCP |
| `malformed` | The answer was not a valid reply to the question |

Times include a repeat over TCP if the UDP answer was cut off. Different addresses are normal for large services.

### Path implementation note

v0.4 intentionally uses the operating system's normal ICMP/traceroute programs instead of requiring raw-socket privileges. Nuntius parses and normalizes their results into one cross-platform model. This keeps ordinary use unprivileged on common systems.

Required commands:

- Windows: `ping`, `tracert` (normally built in)
- Linux: `ping`, plus `traceroute` or `tracepath`
- macOS: `ping`, `traceroute` (normally available)

If a required path command is missing, Nuntius returns a clear error/warning instead of silently inventing path data.

## Doctor

`doctor` remains the layered application-connectivity check:

```text
local interface -> target route -> DNS -> TCP -> TLS -> HTTP
```

It reports DNS/TCP/TLS/HTTP timing, target-aware longest-prefix route selection, certificate information, redirects, selected HTTP response metadata, and environment-proxy use.

Use `path` alongside `doctor` when the question is packet loss, jitter, or hop path rather than application-layer connectivity.

## Watch

Default categories are interface, DNS, route, and listening ports. Active connections are opt-in.

```bash
nuntius watch
nuntius watch --dns --route
nuntius watch --all
nuntius watch --json
nuntius watch --auto-snapshot --snapshot-prefix lab
```

Filters: `--dns --route --interface --ports --connections --host --all`

## MCP

Start the local stdio server:

```bash
nuntius mcp
```

Current tools:

```text
nuntius_env
nuntius_history
nuntius_info
nuntius_dns
nuntius_routes
nuntius_ports
nuntius_connections
nuntius_snapshot
nuntius_list_snapshots
nuntius_show_snapshot
nuntius_diff
nuntius_doctor
nuntius_ping
nuntius_trace
nuntius_path
nuntius_watch_once
nuntius_nodes
nuntius_node_observation
nuntius_node_comparisons
nuntius_hub_nodes
nuntius_targets
nuntius_check
nuntius_traces
nuntius_saved_trace
nuntius_trace_diff
```

`nuntius_env` takes no arguments and always omits SSID/BSSID. `nuntius_history` accepts an optional integer `limit` and returns a `batches` array. Both tools are read-only. The three node tools read registered devices, their newest observation and saved comparisons. They accept a registered name or ID only, and leave out addresses and host names even if an imported file contains them. `nuntius_hub_nodes` lists the devices of a hub on the same machine with their connection state. `nuntius_check` runs an approved target by name and cannot add targets or change their checks. The trace tools read saved traces, which contain addresses. Only give trusted clients access to network data.

Example generic MCP config:

```json
{
  "mcpServers": {
    "nuntius": {
      "command": "/absolute/path/to/nuntius",
      "args": ["mcp"]
    }
  }
}
```

MCP remains local stdio and read-oriented. Snapshot creation only writes Nuntius-owned local snapshot files.

## Install, services and updates

- [Install](docs/deployment/install.md) from an archive, deb or rpm, or with a generated Homebrew formula or WinGet manifest. Nothing has been submitted to a package repository.
- [Verify](docs/deployment/verify.md) release files. There is no release key yet, so current builds are **unsigned**.
- [Run the agent or hub as a service](docs/deployment/services.md). Installing starts nothing. You turn a service on yourself.
- [Update and return](docs/deployment/update-rollback.md) with local files. Nuntius never downloads an update.

## Storage and compatibility

By default Nuntius uses the operating-system user config directory and creates `Nuntius/snapshots`. Set `NUNTIUS_HOME` to override it.

Snapshot schema is still version 1, so earlier v0.1-v0.5 snapshot files stay readable. Device data lives in `Nuntius/node` and exports without `--out` in `Nuntius/exports`. Each device keeps its newest 1,000 observations. Targets, approved resolvers and saved traces live in `Nuntius/checks`. If it cannot be written, measurements still run, with a warning and without the limit of four at a time.

## Platform state collection

- Windows: Go interfaces, `Get-NetRoute`/`route`, `Get-DnsClientServerAddress`, `netstat`, `tasklist`
- Linux: Go interfaces, `ip route`, `/etc/resolv.conf`, `ss`
- macOS: Go interfaces, `netstat`, `scutil --dns`, `lsof`

## Build

No third-party Go dependencies are required.

```bash
go build -o nuntius ./cmd/nuntius
```

Build targets include Windows/Linux/macOS on amd64 and arm64. `go run ./tools/release build -out dist` creates reproducible release files with the pinned Go version.
