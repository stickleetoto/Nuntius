# Hub security

## What is protected

| Threat | Protection | Test |
| --- | --- | --- |
| A stranger reads or sends reports | Mutual TLS on the report port | `TestReportPortNeedsHubCertificate` |
| A false hub collects codes or reports | Fingerprint in the code, private authority afterwards | `TestEnrollmentTrustsOnlyTheNamedHub` |
| A code is used twice, late or for another device | Single use, lifetime, binding with `--node` | `TestCodeWorksOnce`, `TestCodeCannotTakeOverDevice` |
| A lost device keeps reporting | Registry check on every request | `TestRevocationEndsOpenConnection` |
| One device reports as another | Device ID comes from the certificate | `TestReportResults` |
| One device floods the hub | Request and byte limits per device, connection and body limits | `TestLimitsArePerDevice`, `TestBadRequests` |
| A hub controls devices | No such message exists. Redirects and proxies are ignored | by design |
| A hub is opened to the network by accident | Loopback default, `--allow-remote` | `TestRemoteListeningIsExplicit` |

## What is not protected

- **The dashboard from this machine.** `hub serve --web` has no login. Any program or account on the hub can read device names, states and measurements. It checks the `Host` header and `Sec-Fetch-Site`, so a website open in your browser cannot (`internal/web`). It is off by default and never listens on other addresses.

- **Someone with access to your account on the hub or device.** Private keys are files. On Linux and macOS only the owner can read them (mode 0600). On Windows they inherit the permissions of your profile folder. They are not encrypted.
- **A flood from the network** before TLS completes. The hub limits open connections (256 for reports, 16 for enrollment), so an attacker who can reach the port can keep others out. Do not expose the ports to the internet. Use a home network or a VPN such as Tailscale.
- **A dishonest device.** An enrolled device can send false values about itself.
- **Traffic patterns.** Someone on the path sees that a device reports, when and how much.

## Data

Devices send [basic observations](../protocol/observation-v1.md). They contain no addresses, host names, Wi-Fi names, ports or processes. The hub sees the source address of each connection. It stores the address only in audit entries for enrollments, renewals and refusals.

`hub audit` shows who did what: `local:<account>` for commands, `code:<id>` or `node:<id>` for devices. Codes, keys and certificates are never written there. Equal refusals within ten minutes become one entry with a count. The files rotate at 4 MiB and five are kept.
