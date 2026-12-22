#!/usr/bin/env bash
# Upgrade from the package $1 to $2 on a disposable machine that runs systemd.
# Run it as root. Data, settings and the state of both services must survive.
set -euo pipefail
old=$1 new=$2
home=/var/lib/nuntius settings=/etc/nuntius/nuntius.env
say() { echo "== $*"; }
fail() { echo "FAILED: $*"; systemctl status --no-pager 'nuntius-*' || true; exit 1; }
expect() { [ "$1" = "$2" ] || fail "$3: got $1, want $2"; echo "$3: $1"; }
state() { echo "$(systemctl is-enabled "nuntius-$1" || true) $(systemctl is-active "nuntius-$1" || true)"; }
pid() { systemctl show -p MainPID --value nuntius-hub; }
as() { runuser -u nuntius -- env NUNTIUS_HOME=$home nuntius "$@"; }
hash() { sha256sum "$1" | cut -d' ' -f1; }
case $new in
*.deb)
  install() { dpkg -i "$1"; }
  remove() { dpkg --remove nuntius; }
  kept=$settings
  ;;
*.rpm)
  install() { rpm -U --nosignature --replacepkgs "$1"; }
  remove() { rpm -e nuntius; }
  kept=$settings.rpmsave
  ;;
esac

say "older version with a running hub and an agent that is off"
install "$old"
before=$(nuntius version)
expect "$(state hub)" "disabled inactive" "hub after the installation"
as hub init
as hub configure --listen 127.0.0.1:18753 --enroll-listen 127.0.0.1:18754
echo "NUNTIUS_TIMEOUT=45s" >> $settings
authority=$(hash $home/hub/authority.pem) config=$(hash $home/hub/config.json)
nuntius service start hub --system
sleep 3
expect "$(state hub)" "enabled active" "hub"
expect "$(state agent)" "disabled inactive" "agent"
old_pid=$(pid)

unchanged() {
  expect "$(hash $home/hub/authority.pem)" "$authority" "hub key"
  expect "$(hash $home/hub/config.json)" "$config" "hub settings"
  grep -q '^NUNTIUS_TIMEOUT=45s$' "$1" || fail "the changed $1 was lost"
}

say "upgrade"
install "$new"
after=$(nuntius version)
[ "$after" != "$before" ] || fail "still version $before"
sleep 3
expect "$(state hub)" "enabled active" "running hub after the upgrade from $before to $after"
expect "$(state agent)" "disabled inactive" "agent after the upgrade"
[ "$(pid)" != "$old_pid" ] || fail "the hub was not restarted"
expect "$(hash "/proc/$(pid)/exe")" "$(hash /usr/bin/nuntius)" "program of the running hub"
unchanged $settings

say "a stopped service stays off"
systemctl stop nuntius-hub
install "$new"
expect "$(state hub)" "enabled inactive" "stopped hub after another installation"

say "only the package manager removes a unit of the package"
if message=$(nuntius service uninstall hub --system 2>&1); then fail "removed the unit of the package"; fi
grep -q 'belongs to the installed package' <<< "$message" || fail "$message"

say "removal"
systemctl start nuntius-hub
sleep 3
last_pid=$(pid)
[ "$last_pid" != 0 ] || fail "the hub did not start"
remove
[ ! -e /usr/bin/nuntius ] || fail "the program is still there"
[ ! -e "/proc/$last_pid" ] || fail "the hub still runs"
expect "$(systemctl show -p LoadState --value nuntius-hub)" "not-found" "unit"
unchanged $kept
say "passed"
