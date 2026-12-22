# Run the agent or hub as a service

A service keeps `nuntius agent run` or `nuntius hub serve` running. Registering it and starting it are separate steps, and no installation does either for you.

```bash
nuntius service install agent
nuntius service start agent
nuntius service status
nuntius service stop agent
nuntius service uninstall agent
```

- `install` writes the registration. Nothing runs yet.
- `start` turns the service on now and after each reboot.
- `stop` turns it off, also after a reboot.
- `uninstall` stops it and removes the registration. The state directory stays.

Set up the agent or hub before you start it. The service uses the program that ran `service install`, so put it in its final place first.

After an error the service manager waits 30 seconds and starts the service again. Exit code 78 means that the hub refused the device permanently, and there is no restart. On Linux and Windows `service status` shows this. On macOS it shows exit code 0, and `nuntius agent status` names the reason. Enroll the device again, then start the service.

## Options

A registration contains no options. Save them for the agent and the hub instead. Without them, the agent reports every five minutes and runs no checks, and the hub listens on this machine only.

```bash
nuntius agent configure --interval 10m --check nas
nuntius hub configure --listen 192.0.2.10:8743 --enroll-listen 192.0.2.10:8744 --allow-remote
nuntius hub configure          # shows what a start without options uses
```

`--no-enroll` closes the enrollment port. Restart the service afterwards.

Options that you add to a registration by hand work too. If `service status` says that a registration was edited, Nuntius cannot read its program and state directory. An update then restarts the service, but neither checks nor saves its settings.

## Linux

Without further options the service belongs to your user and uses your state directory. It ends when you log out. Run `loginctl enable-linger` to keep it running.

`--system` registers a service of the machine. It runs as the account `nuntius`, keeps its state in `/var/lib/nuntius` and may write nowhere else. The deb and rpm packages contain these units already, so there you only turn them on:

```bash
sudo -u nuntius NUNTIUS_HOME=/var/lib/nuntius nuntius agent COMMAND   # set it up
sudo systemctl enable --now nuntius-agent
journalctl -u nuntius-agent
```

Without a package, create the account and the directory before the registration, and install the program where only `root` can replace it:

```bash
sudo useradd --system --user-group --home-dir /var/lib/nuntius --shell /usr/sbin/nologin nuntius
sudo install -d -m 0700 -o nuntius -g nuntius /var/lib/nuntius
sudo install -m 0755 nuntius /usr/local/bin/
sudo nuntius service install agent --system
```

`service install` refuses a program that another account can change. A unit from a package is removed together with the package. `service uninstall` leaves it alone.

The units block new privileges, and the hub has no capabilities. The agent keeps `CAP_NET_RAW`, because Debian and Ubuntu allow `ping` only with it. The unit also forbids packet sockets, so the agent cannot capture traffic. A service of your user cannot have this capability. On these distributions its `ping` checks fail, so use the system service for them.

Both system services run as the account `nuntius`. The unit of each one hides the folder with the keys of the other. This is a second barrier and not a complete separation: run the hub and the agent on different machines if that matters to you.

## macOS

The service is a LaunchAgent. It runs while you are logged in, and its output is in `logs/nuntius-agent.log` below the state directory. The log starts over at 1 MiB, and `nuntius-agent.log.old` keeps the part before. `--system` is not available. Do not use `sudo`.

macOS cannot exclude one exit code from restarts. After a permanent refusal the program therefore ends successfully, and the log contains the reason.

## Windows

Run the commands in an elevated prompt. Copy `nuntius.exe` to a directory such as `C:\Program Files\Nuntius` first, because the service account cannot read user profiles. `service install` refuses a program that ordinary users can replace, for example in a new folder directly below `C:\`, and a path with a percent sign, which Windows would expand.

Each service runs as its own virtual account, `NT SERVICE\NuntiusAgent` or `NT SERVICE\NuntiusHub`. The state is in `%ProgramData%\Nuntius`. Register the service first, because this creates the protected directory. Then set `NUNTIUS_HOME` to it and set up the agent or hub:

```powershell
nuntius service install agent
$env:NUNTIUS_HOME = "$env:ProgramData\Nuntius"
nuntius agent COMMAND
nuntius service start agent
```

| Folder | Who may change it |
| --- | --- |
| `hub` | administrators and the hub |
| `agent`, `node`, `checks` | administrators and the agent |
| `logs` | administrators and both services |
| everything else | administrators |

`service install` replaces all other rights in the directory, and `service uninstall` takes away those of the removed service. Every local user can create folders in `ProgramData`. If the directory contains a link or something that belongs to another user, the registration stops and names it. Rename the directory, register again and copy only files that you know into the new one.

The output is in `logs\nuntius-agent.log` in the state directory. The log starts over at 1 MiB, and `nuntius-agent.log.old` keeps the part before.

[ADR 0005](../adr/0005-operating-system-services.md) explains the design.
