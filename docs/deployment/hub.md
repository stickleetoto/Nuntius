# Run a hub

A hub collects basic observations from your devices. Any supported computer works, including a Raspberry Pi with a 64-bit system.

## One machine first

```bash
nuntius hub init
nuntius hub serve
```

The hub now listens on `127.0.0.1` only. Stop it with Ctrl+C.

Device certificates last 90 days and renew by themselves. Choose between 7 and 825 days with `hub init --certificate-days`. A device that stays off for longer than a third of that time may need a new code.

## Accept other devices

Set the name or address that devices will use, then allow remote connections. An address from Tailscale or another VPN is the safest choice, because the ports are then not reachable from the rest of the network.

```bash
nuntius hub hosts hub.example,192.0.2.10
nuntius hub serve --listen 192.0.2.10:8743 --enroll-listen 192.0.2.10:8744 --allow-remote
```

Nuntius does not change your firewall. If a device cannot connect, allow TCP 8743 and 8744 yourself.

## Add a device

On the hub, a second terminal:

```bash
nuntius hub code kitchen-pi --group home
```

A code works for ten minutes, or up to 24 hours with `--ttl`. A hub keeps up to 1,000 valid codes and refuses to make more until some expire.

On the device, paste the code when asked:

```bash
nuntius agent enroll 192.0.2.10
nuntius agent run
```

`agent run` observes every five minutes. Set another interval between 30 seconds and 24 hours with `--interval`.

`agent run --once` observes and sends a single time, including everything that still waits. Use it with cron, a systemd timer or the Windows task scheduler, and give it the interval of the schedule. Otherwise the hub expects a report every five minutes and shows the device as missing in between.

```bash
0 * * * * nuntius agent run --once --interval 1h
```

## Compare how devices reach a target

Approve the same target under the same name on both devices, and name it when you start the agent:

```bash
nuntius target add nas nas.example --checks dns,tcp:443,ping,trace
nuntius agent run --check nas
```

The agent then runs only the approved checks at each interval and sends the results to your hub. After a few intervals, on the hub:

```bash
nuntius hub compare desktop kitchen-pi nas --since 6h
```

The comparison uses only the time in which both devices measured, after correcting their clocks. It gives a reason instead of numbers when there is no such time, when a clock difference is unknown, or when the name stands for different hosts. When one device lost nearly everything, it shows the difference in loss without a time. `--since` counts from the time of a measurement, not from its arrival. When the results use both IPv4 and IPv6, ping and TCP are compared per address family.

Nuntius sends no addresses, so the hub cannot tell when the same host name leads to different addresses on the two devices. Run `nuntius check nas` on both and compare the addresses when that is possible, for example with a private DNS server. The hub keeps the newest 4,032 results per device, which is two weeks for one target at the default interval.

## Check the state

`nuntius hub nodes` on the hub:

| State | Last report arrived |
| --- | --- |
| `fresh` | within two intervals plus one minute |
| `delayed` | within six intervals plus one minute |
| `missing` | longer ago |
| `uncertain` | in the future, because the clock of the hub was set back |
| `never_reported` | never |

`nuntius agent status` on the device shows the queue and the last problem. Without a connection a device keeps up to 2,016 entries or 16 MiB, then drops the oldest and shows how many and from when. Observations and results of targets share this queue, so a device that also checks targets keeps a shorter time. Entries that a full disk did not take count as dropped too.

## Remove or replace a device

```bash
nuntius hub revoke kitchen-pi
nuntius hub code --node kitchen-pi     # allows the same device to return
nuntius agent enroll 192.0.2.10 --replace     # on the device
```

A revocation also cancels unused codes made for the device before. `agent run` ends with exit code 78 after a revocation. Service managers should not restart it then.

Without a revocation the old certificate works until the device first uses the new one. Revoke a lost or stolen device before you make a code for its replacement.

If `agent enroll` ends without an answer from the hub, run it again with the same code. The hub recognizes the device.

## Back up

Copy the `hub` folder below the Nuntius directory while the hub is stopped. It contains `authority.pem`, the private key of the hub. Whoever has it can pretend to be your hub.

## Restore a backup

An older backup does not know what happened since:

| Since the backup | After restoring it |
| --- | --- |
| A device was revoked | It can report again |
| A code was used or cancelled | It works again until its original expiry, at most 24 hours after it was made |
| A device renewed its certificate or enrolled again | The hub refuses it, and `agent run` ends with exit code 78 |
| A device was enrolled | The hub does not know it, with the same result |
| Reports and audit entries arrived | They are missing |

Keep a copy of the replaced `hub` folder if it is still readable, because its audit trail lists the revocations. Then, before you start the hub again:

1. Repeat every revocation with `nuntius hub revoke <device>`. This works while the hub is stopped and also cancels codes made for that device.
2. Start with `nuntius hub serve --no-enroll` until all codes from the backup have expired.
3. Let refused devices return with `nuntius hub code --node <device>`, or `nuntius hub code <name>` for one that the hub does not know, and `nuntius agent enroll <hub> --replace` on the device. It keeps the observations that still wait.
