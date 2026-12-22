# Install Nuntius

No version has been published in a package repository yet. These steps use release files that you built or received. [Check them first](verify.md).

Installing starts nothing in the background. The optional agent and hub run only after you [turn them on](services.md).

| System | File | Program | State of a user |
| --- | --- | --- | --- |
| Windows 10 and later, x64 and ARM64 | `nuntius-VERSION-windows-ARCH.zip` | where you unpack it | `%AppData%\Nuntius` |
| macOS, Intel and Apple silicon | `nuntius-VERSION-darwin-ARCH.tar.gz` | where you unpack it | `~/Library/Application Support/Nuntius` |
| Debian, Ubuntu, Raspberry Pi OS 64-bit | `nuntius_VERSION-1_ARCH.deb` | `/usr/bin/nuntius` | `~/.config/Nuntius` |
| Fedora and compatible | `nuntius-VERSION-1.ARCH.rpm` | `/usr/bin/nuntius` | `~/.config/Nuntius` |
| Other Linux, x64 and ARM64 | `nuntius-VERSION-linux-ARCH.tar.gz` | where you unpack it | `~/.config/Nuntius` |

`NUNTIUS_HOME` selects another state directory. `nuntius version --json` shows the version, source commit, Go version and platform.

## Archives

Unpack the archive and copy the program to a directory in your `PATH`:

```bash
tar xzf nuntius-VERSION-linux-arm64.tar.gz
sudo install -m 0755 nuntius-VERSION-linux-arm64/nuntius /usr/local/bin/
```

A browser marks a downloaded macOS program as quarantined, and the programs are not notarized by Apple. After you checked the release, remove the mark with `xattr -d com.apple.quarantine nuntius`.

## deb

```bash
sudo apt install ./nuntius_VERSION-1_arm64.deb
```

The package creates the account `nuntius`, the directory `/var/lib/nuntius` for the system services, and the file `/etc/nuntius/nuntius.env` for their environment. The units `nuntius-agent.service` and `nuntius-hub.service` are installed but not enabled.

`sudo apt remove nuntius` keeps `~/.config/Nuntius`, `/var/lib/nuntius` and the environment file. `apt purge` also removes the environment file. Delete the state directories yourself if you no longer need them. `/var/lib/nuntius` can contain the private key of a hub.

## rpm

```bash
sudo dnf install ./nuntius-VERSION-1.x86_64.rpm
```

The files are the same as above. `sudo dnf remove nuntius` keeps `~/.config/Nuntius` and `/var/lib/nuntius`. It deletes `/etc/nuntius/nuntius.env` if you never changed it, and otherwise renames it to `nuntius.env.rpmsave`. The rpm carries no signature of its own, because `SHA256SUMS` covers it. A system that insists on signed packages needs `--no-gpgchecks` for this file.

## Upgrade a deb or rpm

Install the newer file with the same command. A running service restarts with the new version. One that is stopped or turned off stays that way. The state and your changes to `/etc/nuntius/nuntius.env` are kept.

## Homebrew

The formula is generated from a release and has not been submitted to a tap:

```bash
go run ./tools/release formula -dist dist -base-url "file://$PWD/dist" -out FORMULA_DIRECTORY
```

Copy the result into the `Formula` directory of your own tap, then run `brew install OWNER/TAP/nuntius`.

## WinGet

The manifests are generated in the same way and have not been submitted either:

```powershell
go run ./tools/release winget -dist dist -out manifests -base-url http://localhost:8000
winget validate --manifest manifests
winget install --manifest manifests
winget uninstall --name Nuntius --exact
```

The last command removes the program again. Your data in `%AppData%\Nuntius` stays.

Installing from a local manifest needs `winget settings --enable LocalManifestFiles` from an elevated prompt.

## Build a release

`go run ./tools/release build -out dist` needs a committed tree, without source files that git ignores, and the exact Go version that the tool names. It writes six archives, `provenance.json`, `sbom.cdx.json` and `SHA256SUMS`. Then `deb` needs `dpkg-deb`, and `rpm` needs `rpmbuild`. The same commit gives the same archives on Windows, Linux and macOS. The deb and rpm files also depend on the version of their packaging tool.
