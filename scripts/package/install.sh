#!/bin/sh
# Install, use and remove a deb or rpm. Run it as root in a disposable
# container: install.sh <package> <sha256 of the program>
set -eu
package=$1 want=$2
say() { echo "== $*"; }
fail() { echo "FAILED: $*" >&2; exit 1; }
running() { ls -l /proc/[0-9]*/exe 2> /dev/null | grep '/usr/bin/nuntius'; }

. /etc/os-release
say "$PRETTY_NAME on $(uname -m): $package"
case $package in
*.deb)
	dpkg -i "$package"
	remove() { dpkg --remove nuntius; }
	;;
*.rpm)
	# The package itself carries no signature. SHA256SUMS covers it.
	rpm -i --nosignature "$package"
	remove() { rpm -e nuntius; }
	;;
esac

got=$(sha256sum /usr/bin/nuntius | cut -d' ' -f1)
test "$got" = "$want" || fail "the installed program has hash $got, the provenance says $want"
nuntius version --json

say "nothing runs and nothing is enabled"
! running || fail "a process started"
! find /etc/systemd -name 'nuntius*' | grep . || fail "a unit is enabled"
for role in agent hub; do test -f /usr/lib/systemd/system/nuntius-$role.service; done
grep -q NUNTIUS_TIMEOUT /etc/nuntius/nuntius.env
test "$(stat -c '%a %U' /var/lib/nuntius)" = "700 nuntius" || fail "/var/lib/nuntius: $(stat -c '%a %U' /var/lib/nuntius)"
test -s /usr/share/man/man1/nuntius.1.gz || echo "note: this image leaves out manual pages"

say "user data and device data survive the removal"
export HOME=/root
nuntius snapshot before
echo kept > /var/lib/nuntius/marker
remove
test ! -e /usr/bin/nuntius || fail "the program is still there"
test ! -e /usr/lib/systemd/system/nuntius-agent.service || fail "a unit is still there"
grep -q '"name": "before"' /root/.config/Nuntius/snapshots/before.json
grep -q kept /var/lib/nuntius/marker

say "a second installation reads the old snapshot"
case $package in *.deb) dpkg -i "$package" ;; *.rpm) rpm -i --nosignature "$package" ;; esac
nuntius list | grep before
remove
say "passed"
