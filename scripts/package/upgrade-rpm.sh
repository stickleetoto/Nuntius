#!/usr/bin/env bash
# Run upgrade.sh in a Fedora container with its own systemd:
# upgrade-rpm.sh <older rpm> <rpm>, both below the current directory.
set -euo pipefail
name=nuntius-upgrade
trap 'docker rm -f $name > /dev/null' EXIT
docker run -d --name $name --privileged -e container=docker --tmpfs /run --tmpfs /tmp -v "$PWD:/src:ro" fedora:latest \
  sh -c 'dnf -y -q install systemd util-linux && exec /usr/lib/systemd/systemd'
# The container first downloads systemd, which can take minutes.
for _ in $(seq 200); do
  state=$(docker exec $name systemctl is-system-running 2> /dev/null || true)
  case $state in running | degraded) break ;; esac
  sleep 3
done
echo "systemd in the container: $state"
case $state in running | degraded) ;; *) docker logs $name; exit 1 ;; esac
docker exec $name bash /src/scripts/package/upgrade.sh "/src/$1" "/src/$2"
