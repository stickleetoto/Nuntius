# Run a hub

A hub collects basic observations from your devices. Any supported computer works, including a Raspberry Pi with a 64-bit system.

## One machine first

```bash
nuntius hub init
nuntius hub serve
```

The hub now listens on `127.0.0.1` only. Stop it with Ctrl+C.

## See it in a browser

```bash
nuntius hub serve --web
```

Open `http://127.0.0.1:8745`. Give another address with `--web 127.0.0.1:9000`. The dashboard only reads and only listens on this machine: other addresses are refused, also with `--allow-remote`. It has no login, so every program and account on this machine can read it.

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

On the device, paste the code when asked:

```bash
nuntius agent enroll 192.0.2.10
nuntius agent run
```

`agent run` observes every five minutes. Set another interval between 30 seconds and 24 hours with `--interval`. `agent run --once` reports a single time, for example from a scheduler.

## Check the state

`nuntius hub nodes` on the hub:

| State | Last report arrived |
| --- | --- |
| `fresh` | within two intervals plus one minute |
| `delayed` | within six intervals plus one minute |
| `missing` | longer ago |
| `uncertain` | in the future, because the clock of the hub was set back |
| `never_reported` | never |

`nuntius agent status` on the device shows the queue and the last problem. Without a connection a device keeps up to 2,016 observations or 16 MiB, then drops the oldest and shows how many and from when.

## Remove or replace a device

```bash
nuntius hub revoke kitchen-pi
nuntius hub code --node kitchen-pi     # allows the same device to return
nuntius agent enroll 192.0.2.10 --replace     # on the device
```

`agent run` ends with exit code 78 after a revocation. Service managers should not restart it then.

## Back up

Copy the `hub` folder below the Nuntius directory while the hub is stopped. It contains `authority.pem`, the private key of the hub. Whoever has it can pretend to be your hub.
