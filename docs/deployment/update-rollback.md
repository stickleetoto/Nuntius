# Update and return

`nuntius update` works with release files on this machine. It downloads nothing and contacts no server. If Homebrew, WinGet, apt or dnf installed Nuntius, update it there. The commands below refuse to touch such a program.

## Check

```bash
nuntius update check nuntius-1.0.0-linux-arm64.tar.gz
```

Pass the archive or the directory that contains it. `SHA256SUMS` and `provenance.json` must be next to it. The check changes nothing and reports whether

- the signature belongs to a trusted key, and all hashes match,
- the program is built for this system and processor,
- the version is newer than the installed one,
- it can read the [formats](#formats) of your settings and records,
- the disk has room for the new program and the backup,
- an earlier update was [interrupted](#interruption).

A `Note` does not stop the update. It names a release that was built with uncommitted changes, a damaged settings file, or a service whose definition you edited.

| Option | Effect |
| --- | --- |
| `--allow-unsigned` | Accept a release without a signature. All current releases are [unsigned](verify.md). A wrong signature is never accepted. |
| `--allow-downgrade` | Accept the same or an older version. |
| `--allowed-signers FILE` | Trust the keys in this file instead of the built-in ones. |

## Apply

```bash
nuntius update apply nuntius-1.0.0-linux-arm64.tar.gz
```

This repeats the check and runs the new program once. Then it stops the running services of this program, saves the program and the settings, replaces the program and starts the services again. A stopped service stays stopped.

The previous program is saved in `update/previous` below your state directory. Settings are saved in a `copy-…` folder in `update/previous-state` below the state directory they belong to, so the key of a hub that runs as a system service stays there.

A service must keep running for 10 seconds (`--health-wait`). If it does not, the previous version comes back at once and its services start again. The command then fails and names the reason.

Use `sudo -H` or an elevated prompt when the program or a service belongs to the system. `rollback` then needs the same.

- `-H` selects the state directory of `root`. Without it, `sudo` on macOS keeps your own home directory, and the update refuses to start: whoever can change the backup could choose the program that `root` installs later.
- An elevated rollback only uses a backup that belongs to `root`, or to the administrators on Windows, and that nobody else can change.
- A service of a normal user is not visible to `sudo`, so restart it yourself. This includes every service on macOS.

Two updates of the same program cannot run at once, even with different state directories. The lock `.nuntius.update.lock` stays next to the program and is harmless.

## Interruption

A lost SSH connection does not stop a running update or return. A power failure, a kill or a closed console window on Windows does, and the services can then stay off, also after a restart of the machine. While the work runs, `.nuntius.update.json` next to the program records it. If that file is left over, `check` and `apply` report the interruption and change nothing. Finish it as the same user:

```bash
nuntius update rollback
```

This brings the previous version back if the program was already replaced, and starts the services that ran before. If a service does not start, the work stays open: solve the problem and repeat the command, or remove the service with `nuntius service uninstall` first. Then repeat the update.

## Return

```bash
nuntius update rollback
```

This restores the version before the latest update, once. It refuses when the installed program is not the one that the update installed.

- Settings that the previous version can read stay as they are, because they may contain newer devices, revocations and certificates.
- Missing and damaged settings come from the backup. `--restore-settings` brings back every file from the time of the update.
- Files in a format that the previous version cannot read move to `update/aside-TIME` below the same state directory, and the command names them. Replaced settings move there too. Delete the directory when you no longer need it. It can contain private keys.
- Settings of a service that is no longer registered stay as they are.

**Revoked devices:** if the device list of a hub comes from the backup, devices that were revoked after the update can report again. The command prints a warning and the names it still knows. Compare `nuntius hub nodes` with `nuntius hub audit`, and revoke them again.

If the installed program no longer runs, start the saved one:

```bash
~/.config/Nuntius/update/previous/nuntius update rollback
```

On macOS the directory is `~/Library/Application Support/Nuntius`, on Windows `%AppData%\Nuntius`. The backup contains private keys and is readable only for your user, or only for administrators after an elevated update.

On Windows the replaced program can remain as `nuntius.exe.old0` next to the new one until the next update.

## Return by hand

1. Stop the services: `nuntius service stop agent`.
2. Copy the program from `update/previous` over the installed one.
3. If the old version reports an unreadable file, copy that file from the folder in `update/previous-state`.
4. Start the services: `nuntius service start agent`.
5. Delete `.nuntius.update.json` next to the program if it exists. On Windows it is `.nuntius.exe.update.json`.

## Formats

Every release lists the newest format it reads for each directory below the state directory: `agent`, `checks`, `history`, `hub`, `node` and `snapshots`. A JSON file states its format in `schema_version`. A file without it has format 1. An update stops when a file has a newer format than the new version reads, or when the new version does not know a directory that contains files. Damaged files have no format and do not stop an update. The audit trail of a hub and exported files have no format and are not checked.
