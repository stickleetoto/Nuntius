#!/usr/bin/env bash
# Install a deb on a disposable machine that runs systemd and check that the
# service manager agrees: systemd.sh <package>
set -euo pipefail
sudo dpkg -i "$1"
trap 'sudo dpkg --purge nuntius' EXIT
for role in agent hub; do
  unit=nuntius-$role.service
  echo "== $unit: $(systemctl is-enabled $unit || true), $(systemctl is-active $unit || true)"
  test "$(systemctl is-enabled $unit)" = disabled
  test "$(systemctl is-active $unit)" = inactive
  # Older versions print problems and end successfully.
  problems=$(systemd-analyze verify /usr/lib/systemd/system/$unit 2>&1) || { echo "$problems"; exit 1; }
  if grep -F "$unit" <<< "$problems"; then echo "FAILED: systemd complains about $unit"; exit 1; fi
  systemd-analyze security --no-pager $unit | tail -n 1
done
if pgrep -x nuntius; then echo "a process started"; exit 1; fi
nuntius service status --system
echo "passed"
