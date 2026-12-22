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

After an error the service manager waits 30 seconds and starts the service again. Exit code 78 means that the hub refused the device permanently, and there is no restart. `service status` shows this. Enroll the device again, then start the service.

## Options

A registration contains no options. Save them for the agent and the hub instead. Without them, the agent reports every five minutes and runs no checks, and the hub listens on this machine only.

```bash
nuntius agent configure --interval 10m --check nas
nuntius hub configure --listen 192.0.2.10:8743 --enroll-listen 192.0.2.10:8744 --allow-remote
nuntius hub configure          # shows what a start without options uses
```

`--no-enroll` closes the enrollment port. Restart the service afterwards.

## Linux

Without further options the service belongs to your user and uses your state directory. It ends when you log out. Run `loginctl enable-linger` to keep it running.

`--system` registers a service of the machine. It runs as the account `nuntius`, keeps its state in `/var/lib/nuntius` and may write nowhere else. The deb and rpm packages contain these units already, so there you only turn them on:

```bash
sudo -u nuntius NUNTIUS_HOME=/var/lib/nuntius nuntius agent COMMAND   # set it up
sudo systemctl enable --now nuntius-agent
journalctl -u nuntius-agent
```

The units drop all capabilities and block new privileges. On a distribution where `ping` needs a file capability, a system service cannot use it.

## macOS

The service is a LaunchAgent. It runs while you are logged in, and its output is in `logs/nuntius-agent.log` below the state directory. `--system` is not available. Do not use `sudo`.

macOS cannot exclude one exit code from restarts. After a permanent refusal the program therefore ends successfully, and the log contains the reason.

## Windows

Run the commands in an elevated prompt. Copy `nuntius.exe` to a directory such as `C:\Program Files\Nuntius` first, because the service account cannot read user profiles and nobody else should be able to replace the program.

Each service runs as its own virtual account, `NT SERVICE\NuntiusAgent` or `NT SERVICE\NuntiusHub`. The state is in `%ProgramData%\Nuntius`. Only administrators and the registered services can read it. Set `NUNTIUS_HOME` to that directory when you set up the agent or hub:

```powershell
$env:NUNTIUS_HOME = "$env:ProgramData\Nuntius"
nuntius agent COMMAND
```

The output is in `logs\nuntius-agent.log` in the state directory.

[ADR 0005](../adr/0005-operating-system-services.md) explains the design.
