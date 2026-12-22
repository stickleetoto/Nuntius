# Hub security

## What is protected

| Threat | Protection | Test |
| --- | --- | --- |
| A stranger reads or sends reports | Mutual TLS on the report port | `TestReportPortNeedsHubCertificate` |
| A false hub collects codes or reports | Fingerprint in the code, private authority afterwards | `TestEnrollmentTrustsOnlyTheNamedHub` |
| A code is used twice, late or for another device | Single use, lifetime, binding with `--node`. Only the holder of the same private key can repeat a request | `TestCodeWorksOnce`, `TestCodeCannotTakeOverDevice`, `TestCodeCanBeRepeatedByTheSameKeyOnly` |
| A certificate is used after its end | Checked in the handshake and on every request | `TestExpiredCertificateIsRefused` |
| A lost device keeps reporting | Registry check on every request. A revocation cancels unused codes for the device | `TestRevocationEndsOpenConnection`, `TestRevocationCancelsUnusedCodes` |
| One device reports as another | Device ID comes from the certificate | `TestReportResults` |
| One device floods the hub | Request, byte and connection limits per device, body limit | `TestLimitsArePerDevice`, `TestByteLimit`, `TestConnectionsArePerDevice`, `TestBadRequests` |
| One stranger uses up the enrollment limit | Limit per source address | `TestEnrollmentLimits` |
| A hub controls devices | No such message exists. Redirects and proxies are ignored | by design |
| A hub is opened to the network by accident | Loopback default, `--allow-remote` | `TestRemoteListeningIsExplicit` |

## What is not protected

- **Someone with access to your account on the hub or device.** Private keys are files. On Linux and macOS only the owner can read them (mode 0600). On Windows they inherit the permissions of your profile folder. They are not encrypted.
- **A flood from the network.** Enrollment requests are limited to 10 per minute for each source address (/64 network for IPv6) and 60 in total. The hub limits open connections (256 for reports, 16 for enrollment), so an attacker who can reach the port can keep others out. Do not expose the ports to the internet. Use a home network or a VPN such as Tailscale.
- **A dishonest device.** An enrolled device can send false values about itself.
- **Restoring an old backup.** It brings back revoked devices and used codes. See [what to do then](../deployment/hub.md#restore-a-backup).
- **Traffic patterns.** Someone on the path sees that a device reports, when and how much.

## Data

Devices send [basic observations](../protocol/observation-v1.md). They contain no addresses, host names, Wi-Fi names, ports or processes. The hub sees the source address of each connection. It stores the address only in audit entries for enrollments, renewals and refusals.

With `agent run --check` a device also sends [results of the targets you name](../protocol/hub-v1.md#measurements), including the host name of the target. Resolved addresses, routers and DNS servers stay on the device. The hub cannot ask for a check.

`hub audit` shows who did what: `local:<account>` for commands, `code:<id>` or `node:<id>` for devices. Codes, keys and certificates are never written there. The first of several equal refusals is written at once. The others become one entry with a count after a minute, then every two, four, eight and ten minutes, so a crash loses at most that much. The files rotate at 4 MiB and five are kept.
