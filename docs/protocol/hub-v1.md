# Hub protocol, version 1

Devices talk to a hub with HTTP/1.1 over TLS 1.3. A device uses one connection; the hub refuses more than four per device. All bodies are JSON. The types are in [`internal/hubapi`](../../internal/hubapi/hubapi.go).

| Request | Port | Client certificate | Body limit |
| --- | --- | --- | --- |
| `POST /v1/enroll` | 8744 | none | 16 KiB |
| `POST /v1/reports` | 8743 | required | 1 MiB |
| `POST /v1/renew` | 8743 | required | 16 KiB |

## Enrollment

The code has the form `nuntius1.<secret>.<fingerprint>`. The fingerprint is the unpadded base64url SHA-256 of the authority certificate. The hub sends that certificate in the handshake. A device must compare it, and check the server name, before it sends anything. Both ports use the same certificate, so a device that will report to another name checks that name here as well.

The request holds the code, the device ID, OS, architecture and a PKCS #10 certificate request. The hub ignores all names in the certificate request and issues a certificate for the device ID. The answer contains the device certificate, the authority certificate, the report port and the name the hub uses for the device.

A device ID that the hub already knows is refused unless the code was made for that device. That device then has two certificates. The first use of the new one ends the old one.

The answer can get lost. The device therefore stores its new key before it sends the request, and repeats the request with the same key when the user enters the same code again. Until the code expires, the hub returns the same certificate to the same device ID and key. It refuses the code from any other key, after a revocation, and once that certificate was replaced.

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

`clock` is the estimate of the device about its own clock: `offset_ms` ahead of the hub, with an uncertainty of `error_ms` in both directions. The device gets it from an exchange. Its clock was at `t0` before the request and at `t1` after the answer, and the hub answered with `received_at`. The offset lies between `t0 - received_at` and `t1 - received_at`. The clock drifts after that, so the hub adds the distance between the estimate and `sent_at - received_at` of this request to the error. It stores the result without a clock when the error is then more than 10 seconds, or when the result would have been measured after it arrived.

## Renewal

The request holds a new certificate request, the answer the new certificate. The previous certificate works until the first request with the new one. An unused earlier renewal ends, an unused enrollment does not.

## Errors

| HTTP | `code` | Device behavior |
| --- | --- | --- |
| 400, 413 | `invalid_request` | Sends the batch one by one to find the bad entry |
| 400 | `unsupported_protocol` | Keeps the queue and retries slowly |
| 408 | `incomplete_request` | Keeps the queue and retries. The body stalled or broke off |
| 403 | `enrollment_refused` | Stops. The user needs a new code |
| 403 | `revoked`, `not_enrolled` | Stops with exit code 78 |
| 403 | `certificate_expired` | Keeps the queue and retries. The user needs a new code unless a clock is wrong |
| 429 | `rate_limited` | Waits for `Retry-After`. The hub closes the connection |
| 503 | `unavailable` | Keeps the queue and retries |

A device deletes an observation only when it is `stored`, `duplicate` or `rejected`, or when 400 or 413 with `invalid_request` answers a request that holds nothing else. It keeps the queue and retries after any other status or code, known or not.

Unknown fields are ignored on both sides. Adding a field keeps version 1.
