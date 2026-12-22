# Hub protocol, version 1

Devices talk to a hub with HTTP/1.1 over TLS 1.3. All bodies are JSON. The types are in [`internal/hubapi`](../../internal/hubapi/hubapi.go).

| Request | Port | Client certificate | Body limit |
| --- | --- | --- | --- |
| `POST /v1/enroll` | 8744 | none | 16 KiB |
| `POST /v1/reports` | 8743 | required | 1 MiB |
| `POST /v1/renew` | 8743 | required | 16 KiB |

## Enrollment

The code has the form `nuntius1.<secret>.<fingerprint>`. The fingerprint is the unpadded base64url SHA-256 of the authority certificate. The hub sends that certificate in the handshake. A device must compare it, and check the server name, before it sends anything.

The request holds the code, the device ID, OS, architecture and a PKCS #10 certificate request. The hub ignores all names in the certificate request and issues a certificate for the device ID. The answer contains the device certificate, the authority certificate, the report port and the name the hub uses for the device.

A device ID that the hub already knows is refused unless the code was made for that device.

## Reports

`sent_at`, `interval_seconds` and up to 20 [observations](observation-v1.md) with basic detail. The answer has one result per observation in the same order:

| Status | Meaning for the device |
| --- | --- |
| `stored` | Remove it from the queue |
| `duplicate` | Same as stored. An earlier answer was lost |
| `rejected` | Remove it. Sending it again cannot succeed. `reason` says why |

An observation must carry the ID of the device whose certificate is used. The observation ID makes retries safe: the same ID with the same contents is stored once, and with other contents it is rejected.

### Measurements

Since v0.8 a report can also hold `measurements`, the results of targets that the user approved on the device. Observations and measurements together may be 1 to 20 entries. The answer has a separate list `measurement_results` with the same three states. A hub before v0.8 sends no such list. The device then drops the measurements and says so in its status, because that hub cannot store them.

A measurement has the ID prefix `msr-` and is at most 32 KiB. It contains the name and host of the target, the address family, the time, and per check a status, a reason code and numbers: DNS and TCP times, ping round trips and losses, number of hops, number of silent hops. It contains no resolved, router or resolver address. Unknown fields are rejected here, so a newer device cannot store data that this hub does not check.

`clock` is the estimate of the device about its own clock: `offset_ms` ahead of the hub, with an uncertainty of `error_ms` in both directions. The device gets it from an exchange. Its clock was at `t0` before the request and at `t1` after the answer, and the hub answered with `received_at`. The offset lies between `t0 - received_at` and `t1 - received_at`. The hub drops an estimate that does not fit the request it came with.

## Renewal

The request holds a new certificate request, the answer the new certificate. The previous certificate works until the first request with the new one.

## Errors

| HTTP | `code` | Device behavior |
| --- | --- | --- |
| 400, 413 | `invalid_request` | Sends the batch one by one to find the bad entry |
| 400 | `unsupported_protocol` | Keeps the queue and retries slowly |
| 403 | `enrollment_refused` | Stops. The user needs a new code |
| 403 | `revoked`, `not_enrolled` | Stops with exit code 78 |
| 429 | `rate_limited` | Waits for `Retry-After` |
| 503 | `unavailable` | Keeps the queue and retries |

Unknown fields are ignored on both sides. Adding a field keeps version 1.
