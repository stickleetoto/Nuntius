# Known issues

| Since | Severity | Issue | Plan |
| --- | --- | --- | --- |
| v0.7 | Medium | The hub reads its whole registry for every request, and `hub nodes` lists every report file. Fine for tens of devices, slow for thousands | v1.1 storage |
| v0.7 | Low | The hub authority has no rollover. It is valid for ten years | v1.9 |
| v0.7 | Low | The hub does not lock its ports against a second hub with the same directory on other ports. State stays consistent through file locks | v1.0 |
| v0.7 | Low | One network address can hold all 16 enrollment connections of a hub and delay other enrollments. Reports use another port | None planned |
| v0.7 | Low | A hub whose `state.json` was deleted looks new and refuses every device permanently, so each needs a new enrollment. A damaged file stops the hub instead | v1.1 storage |
| v0.7 | Low | A damaged `dropped.json` on a device causes a message for every observation until it is deleted. Observations are still stored and sent | v1.1 storage |
| v0.8 | Low | Native ICMP exists on Windows only. Linux allows it only where `ping_group_range` includes the user | After v1.0 |
| v0.8 | Low | The hub gets no addresses, so `hub compare` cannot tell when a host name leads to different addresses on two devices | None planned |
| v0.8 | Low | On Linux and macOS a probe outlives a Nuntius that was killed with SIGKILL, at most until its own time limit | None planned |
| v0.9 | Medium | There is no release key and no operating system certificate, so nothing is signed. Windows and macOS warn about the programs | The maintainer creates a key before the first release |
| v0.9 | Medium | The repository has no license file, which package repositories ask for | The maintainer decides |
| v0.9 | Low | Hub and agent of a Linux machine share one account. Each unit hides the folder of the other | The maintainer decides |
| v0.9 | Low | `ping` fails in an agent that runs as a user service on Debian and Ubuntu, because only system services get the capability | None planned |
| v0.9 | Low | An interrupted update must return to the previous version before it can start again | None planned |
| v0.9 | Low | The tests of `internal/update` do not compile at 49a854a, df37e73 and ec21a36. Skip these commits in `git bisect` | None |

## Not verified for lack of hardware

- Raspberry Pi 4B and 5: only the ARM64 Linux runners of GitHub Actions were used.
- Connected Wi-Fi on Windows and macOS, and macOS on a physical machine.
- Hub and device on two separate machines, and Tailscale. Tests use loopback.
- Real routes with several hops and IPv6 networks.
- Runs over several days.
- WinGet on ARM64 and Raspberry Pi OS.
- `sbom.cdx.json` with a CycloneDX validator.
