# Known issues

| Since | Severity | Issue | Plan |
| --- | --- | --- | --- |
| v0.5 | High | Windows `ping` ends successfully for "TTL expired" and "unreachable" replies, so Nuntius counts them as received. A time that cannot be parsed is replaced by the run time of the command | v0.8 (0.8-03) |
| v0.6 | Medium | Seven findings of the independent review, listed under 0.6-04, 0.6-07 and 0.6-08 in REQUIREMENTS.md | Before v0.6.0 is final |
| v0.7 | Medium | The hub reads its whole registry for every request, and `hub nodes` lists every report file. Fine for tens of devices, slow for thousands | v1.1 storage |
| v0.7 | Low | The hub authority has no rollover. It is valid for ten years | v1.9 |
| v0.7 | Low | The hub does not lock its ports against a second hub with the same directory on other ports. State stays consistent through file locks | v1.0 |

## Not verified for lack of hardware

- Raspberry Pi 4B and 5: only the ARM64 Linux runners of GitHub Actions were used.
- Connected Wi-Fi on Windows and macOS, and macOS on a physical machine.
- The Apple silicon runners were not available for the first runs ("job was not acquired by Runner").
