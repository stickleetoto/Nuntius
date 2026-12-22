# Observation file, version 1

An observation is one summary of one device's network state. `nuntius node export` writes it and `nuntius node import` reads it. The format is JSON in UTF-8, at most 256 KiB.

## Example

```json
{
  "format": "nuntius.observation",
  "schema_version": 1,
  "observation_id": "obs-855bf6b303380bf14ce28caaa144c3ea",
  "node_id": "node-52c18ec438e6949ab8d3065fc2ced496",
  "observed_at": "2026-12-22T03:43:19Z",
  "tool_version": "0.6.0",
  "source": { "os": "linux", "arch": "arm64" },
  "detail": "basic",
  "links": [
    { "ref": "loopback-1", "kind": "loopback", "up": true, "mtu": 65536 },
    { "ref": "ethernet-1", "kind": "ethernet", "up": true, "mtu": 1500 }
  ],
  "routes": {
    "ipv4": { "default": "present", "link": "ethernet-1" },
    "ipv6": { "default": "unknown" }
  },
  "dns": { "status": "configured", "server_count": 2 },
  "missing": [{ "field": "routes.ipv6", "reason": "collector_failed" }]
}
```

## Fields

All fields above are required except `routes.*.link`.

| Field | Values |
| --- | --- |
| `observation_id`, `node_id` | `obs-` or `node-` and 32 lowercase hexadecimal digits. Random, unrelated to hardware |
| `observed_at` | RFC 3339 time from the device's own clock, from 1970 to 9999 in UTC |
| `detail` | `basic` or `extended` |
| `links` | At most 256. On a device with more, the links of the default routes and the first others are kept |
| `dns.server_count` | 0 to 1000 |
| `links[].kind` | `ethernet`, `wifi`, `tunnel`, `loopback`, `virtual`, `other` |
| `links[].ref` | Kind and a counter. Real interface names are not used because they can contain a MAC address or a personal label |
| `links[].mtu` | 0 means the platform reported no limit |
| `routes.*.default` | `present`, `absent`, or `unknown` when the query failed |
| `routes.*.link` | The link the system uses for outgoing traffic. With a full-tunnel VPN this is the tunnel, even if the route table has no default entry for it |
| `dns.status` | `configured`, `none`, or `unknown`. Windows placeholder resolvers (`fec0::/10`) are not counted |
| `missing[].reason` | `collector_failed`, `unresolved`, `not_reported`, `truncated`. Error text is never included. `truncated` means the writer shortened the value to fit the limits |

`extended` appears only with `"detail": "extended"`. It may hold `hostname`, `links` (`ref`, `name`, `addresses`), `default_gateways` and `dns_servers`. Neither level contains MAC addresses, Wi-Fi names, ports, connections or processes. A MAC address inside a name is replaced by `(hidden)`, so `enx00005e005301` becomes `enx(hidden)`. An EUI-64 IPv6 address, which is built from a MAC address, is reduced to its `/64` network.

## Limits

A reader refuses a file above any of these limits. The writer applies the same rules before it creates the file.

| Limit | Value | When a device has more |
| --- | --- | --- |
| File | 256 KiB | Addresses per link are reduced first, then `extended.links`, `dns_servers` and `default_gateways` are dropped |
| Entries in any list, including addresses per link | 256 | The first 256 are kept |
| Host names, interface names, addresses in `extended` | 256 bytes, no control or formatting characters | The text is cut, and `?` replaces each refused character |

Every shortened field is listed in `missing` with the reason `truncated`, for example `extended.links.addresses`.

## Reader rules

- Another `format` or `schema_version` is refused before any other check.
- Every missing or invalid field is reported with a JSON pointer such as `/links/0/mtu`, up to 100 per file.
- Field names are case-sensitive. A name that differs from a known one only in case, such as `LINKS`, is refused.
- Unknown fields are ignored and are not stored.
- Text with control or formatting characters is refused, so a file cannot rewrite the reader's terminal.
- The same `observation_id` with the same contents counts once. With other contents it is refused.

Adding optional fields keeps version 1. Changing or removing a field needs a new version.
