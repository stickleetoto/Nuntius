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
- it can read the formats of your settings and snapshots,
- the disk has room for the new program and the backup.

| Option | Effect |
| --- | --- |
| `--allow-unsigned` | Accept a release without a signature. All current releases are [unsigned](verify.md). A wrong signature is never accepted. |
| `--allow-downgrade` | Accept the same or an older version. |
| `--allowed-signers FILE` | Trust the keys in this file instead of the built-in ones. |

## Apply

```bash
nuntius update apply nuntius-1.0.0-linux-arm64.tar.gz
```

This repeats the check and runs the new program once. Then it stops the running services of this program, saves the program and the settings in `update/previous` below the state directory, replaces the program and starts the services again. A stopped service stays stopped.

A service must keep running for 10 seconds (`--health-wait`). If it does not, the previous version comes back at once and its services start again. The command then fails and names the reason.

Use `sudo` or an elevated prompt when the program or a service belongs to the system. With `sudo` the state directory is the one of `root`, and `rollback` needs `sudo` too. A service of a normal user is not visible to `sudo`, so restart it yourself.

## Return

```bash
nuntius update rollback
```

This restores the version before the latest update, once. Settings that the previous version can read stay as they are, because they may contain newer devices, revocations and certificates. Files that are missing, damaged or in another format come from the backup. `--restore-settings` brings back every file from the time of the update. On a hub this can make a revoked device valid again.

Snapshots, history and received reports are never changed.

If the installed program no longer runs, start the saved one:

```bash
~/.config/Nuntius/update/previous/nuntius update rollback
```

The backup contains private keys and is readable only for your user.

On Windows the replaced program can remain as `nuntius.exe.old0` next to the new one until the next update.

## Return by hand

1. Stop the services: `nuntius service stop agent`.
2. Copy the program from `update/previous` over the installed one.
3. If the old version reports an unreadable file, copy that file from `update/previous/state/0`.
4. Start the services: `nuntius service start agent`.
