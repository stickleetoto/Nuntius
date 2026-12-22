# ADR 0003: System ping command or native ICMP

Status: accepted for v0.8.0

## Context

`ping` starts one process per sample. Its text depends on language and version, and Windows `ping` exits with 0 when a router reports "TTL expired" or "unreachable". All three systems also let a program send echo requests without administrator rights:

- Windows: `IcmpSendEcho` and `Icmp6SendEcho2` in `iphlpapi.dll`
- Linux: `SOCK_DGRAM` ICMP sockets, if the user's group is in `net.ipv4.ping_group_range`
- macOS: `SOCK_DGRAM` ICMP sockets

## Decision

| System | Native ICMP | Reason |
| --- | --- | --- |
| Windows | Adopted as opt-in: `ping --method native` | Works for every user, reports status codes instead of text, and a sample costs about 1 ms instead of 40 ms |
| Linux | Deferred | Not permitted with the tested default settings, and it needs extra code (`IP_RECVERR`) to see ICMP errors. The command reports RTTs in microseconds already |
| macOS | Deferred | Works for every user, but the command reports RTTs in microseconds already. Error replies and networks other than loopback are not evaluated |

The command stays the default everywhere, including for `path`, `check` and MCP. Every result names its `method`. Traces always use the system command.

## Measurements

20 samples per method, alternating, one at a time. "Per sample" is wall-clock time including the round trip. No sample was lost. All values are in milliseconds.

| System and target | Command, per sample (median / max) | Native, per sample (median / max) | RTT reported by the command (median) |
| --- | --- | --- | --- |
| Windows 10, 127.0.0.1 | 36.5 / 48.5 | 0.5 / 2.0 | `<1ms` in 20 of 20 |
| Windows 10, ::1 | 47.5 / 97.5 | 0.5 / 2.5 | `<1ms` in 20 of 20 |
| Windows 10, local router | 49.0 / 70.5 | 1.0 / 10.0 | `<1ms` in 12 of 20 |
| Ubuntu 24.04 (WSL 2), 127.0.0.1 | 0.92 / 1.28 | 0.05 / 0.17 | 0.008 |
| Ubuntu 24.04 (WSL 2), ::1 | 1.18 / 1.44 | 0.07 / 0.13 | 0.013 |
| Ubuntu 24.04 (WSL 2), IPv4 through one virtual router | 0.91 / 1.23 | 0.07 / 0.11 | 0.015 |
| Ubuntu 24.04 (WSL 2), IPv6 through one virtual router | 2.67 / 11.64 | 0.10 / 0.20 | 0.030 |
| macOS 26 (Apple silicon, GitHub runner), 127.0.0.1 | 3.16 / 3.41 | 0.09 / 0.16 | 0.055 |
| macOS 26 (Apple silicon, GitHub runner), ::1 | 3.55 / 4.14 | 0.09 / 0.17 | 0.072 |
| macOS 15 (Intel, GitHub runner), 127.0.0.1 | 7.11 / 10.58 | 0.23 / 0.39 | 0.099 |
| macOS 15 (Intel, GitHub runner), ::1 | 6.81 / 10.00 | 0.22 / 0.62 | 0.141 |

The clock that Go uses on this Windows version advances in steps of about 0.5 ms, so the native Windows times are coarse. The native Linux times include opening the socket.

To repeat it: `NUNTIUS_ICMP_TARGET=127.0.0.1 go test ./internal/platform -run TestICMPEvaluation -v`. CI repeats it on macOS in the step "ICMP measurements for ADR 0003".

## Accuracy and permissions

- **Windows:** both methods count whole milliseconds, so native is cheaper, not more precise. Below 1 ms both report a bound (`rtt_below_ms`). No special permission is needed.
- **Linux:** the tested system had `ping_group_range` set to `1 0`, which permits nobody, and opening the socket failed with "permission denied". The measurements were possible only inside a private network namespace with a changed range. Distributions differ. The `ping` program has its own permission and works in both cases.
- **macOS:** an unprivileged socket worked on both runners. IPv4 replies include the IP header. How the socket reports "unreachable" and "TTL expired" is not evaluated.

## Consequences

- `--method native` is an error on Linux and macOS. It never falls back to the command silently.
- A native Windows request cannot be interrupted. After a cancellation Nuntius returns at once and the request ends by itself within its timeout.
- Revisit Linux if starting processes becomes a measurable cost, and macOS once error replies have been evaluated on a real network.
