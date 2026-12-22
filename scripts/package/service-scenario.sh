#!/usr/bin/env bash
# Run the real hub and agent as services on a disposable machine: enroll on
# loopback, report, survive a killed process, and stay off after a revocation.
# usage: service-scenario.sh <installed program> <user|system>
set -euo pipefail
bin=$1 scope=$2 os=$(uname -s)
reports=127.0.0.1:18743 enrollment=127.0.0.1:18744
option= admin=
case $os-$scope in
Linux-system)
  home=/var/lib/nuntius files=$home option=--system admin=sudo
  sudo install -d -m 0700 -o nuntius -g nuntius $home
  as() { sudo -u nuntius env NUNTIUS_HOME=$home "$bin" "$@"; }
  ;;
MINGW* | MSYS*)
  # Bash keeps the spelling that Windows uses for this variable.
  data=${PROGRAMDATA:-${ProgramData:?}}
  home="$data\\Nuntius" files=$(cygpath -u "$data")/Nuntius
  as() { NUNTIUS_HOME=$home "$bin" "$@"; }
  ;;
*)
  home=$(mktemp -d) files=$home
  as() { NUNTIUS_HOME=$home "$bin" "$@"; }
  ;;
esac
service() { $admin env NUNTIUS_HOME="$home" "$bin" service "$@" $option; }
field() { service status "$1" --json | jq -r ".[0].$2 // empty" | tr -d '\r'; }
received() { as hub nodes --json | jq -r '.[0].reports' | tr -d '\r'; }
exists() { $admin test -s "$files/$1"; }
say() { echo "== $(date -u +%T) $*"; }
fail() {
  echo "FAILED: $*"
  service status || true
  as agent status || true
  as hub audit || true
  $admin cat "$files"/logs/*.log 2> /dev/null || true
  exit 1
}
finish() {
  for role in agent hub; do service uninstall $role > /dev/null 2>&1 || true; done
}
trap finish EXIT
wait_for() { # <seconds> <description> <command...>
  local end=$((SECONDS + $1)) what=$2
  shift 2
  until "$@"; do
    [ $SECONDS -lt $end ] || fail "no $what"
    sleep 1
  done
  say "$what"
}
running() { [ "$(field "$1" running)" = true ]; }
stopped() { ! running "$1"; }
more_than() { [ "$(received)" -gt "$1" ]; }
listening() { (exec 3<> "/dev/tcp/${enrollment%:*}/${enrollment#*:}") 2> /dev/null; }
restarted() { running agent && [ "$(field agent pid)" != "$1" ]; }

say "register and set up"
service install hub
service install agent
as hub init
as hub configure --listen $reports --enroll-listen $enrollment
service start hub
wait_for 30 "hub that listens at the saved address" listening
as hub code scenario | as agent enroll $enrollment
as target add loop 127.0.0.1 --checks ping,trace
as agent configure --interval 30s --check loop
service start agent
wait_for 120 "first report" more_than 0

say "results of the approved checks"
measured() { $admin find "$files/hub/measurements" -name '*.json' -exec cat {} + 2> /dev/null; }
has_measured() { [ -n "$(measured)" ]; }
wait_for 30 "stored result" has_measured
checks=$(measured | jq -s -c '.[0].measurement.checks')
echo "$checks"
result() { jq -r ".[] | select(.check == \"$1\") | .status" <<< "$checks" | tr -d '\r'; }
if [ "$os-$scope" = Linux-user ]; then
  # A user service cannot get the capability that ping needs on some systems.
  echo "::notice::ping in a user service: $(result ping)"
elif [ "$(result ping)" != pass ]; then
  fail "ping does not work in the service"
fi
if command -v traceroute || command -v tracepath || command -v tracert; then
  [ "$(result trace)" != fail ] || fail "trace does not work in the service"
else
  echo "::notice::this machine has no program for trace"
fi

pid=$(field agent pid)
case $os-$scope in
Linux-system)
  say "agent and hub do not see each other's folder"
  hub=$(field hub pid)
  sudo test -s "/proc/$pid/root$home/agent/credentials.json" || fail "cannot look into the agent"
  sudo test -s "/proc/$hub/root$home/hub/authority.pem" || fail "cannot look into the hub"
  if sudo test -e "/proc/$pid/root$home/hub/authority.pem"; then fail "the agent sees the hub key"; fi
  if sudo test -e "/proc/$hub/root$home/agent/credentials.json"; then fail "the hub sees the device key"; fi
  grep -E '^Cap(Eff|Bnd|Amb)' "/proc/$pid/status" "/proc/$hub/status"
  ;;
MINGW* | MSYS*)
  say "only the own service and administrators reach a key"
  hub_rights=$(icacls "$home\\hub\\authority.pem") agent_rights=$(icacls "$home\\agent\\credentials.json")
  echo "$hub_rights" "$agent_rights"
  [ "$(grep -c ':(' <<< "$hub_rights")" = 3 ] && grep -q NuntiusHub <<< "$hub_rights" || fail "rights of the hub key"
  [ "$(grep -c ':(' <<< "$agent_rights")" = 3 ] && grep -q NuntiusAgent <<< "$agent_rights" || fail "rights of the device key"
  ;;
esac

say "kill the agent, process $pid"
count=$(received)
case $os in
MINGW* | MSYS*) taskkill //F //PID "$pid" ;;
*) $admin kill -9 "$pid" ;;
esac
wait_for 90 "restart after the kill" restarted "$pid"
wait_for 120 "report after the restart" more_than "$count"

say "revoke the device"
as hub revoke scenario --yes
wait_for 120 "stopped agent" stopped agent
code=$(field agent exit_code)
if [ "$os" = Darwin ]; then
  grep -q "refused permanently\|enroll again" "$files/logs/nuntius-agent.log" || fail "the log has no reason"
else
  [ "$code" = 78 ] || fail "exit code $code instead of 78"
fi
# Longer than the restart delay of every service manager.
for _ in $(seq 45); do
  stopped agent || fail "a refused agent was started again"
  sleep 1
done
running hub || fail "the hub stopped too"
service status

say "remove both services"
service uninstall agent
service uninstall hub
[ "$(service status | grep -c 'not registered')" = 2 ] || fail "still registered"
for file in agent/credentials.json hub/authority.pem hub/config.json checks/targets.json; do
  exists $file || fail "$file is gone"
done
case $os in
MINGW* | MSYS*)
  [ "$(icacls "$home\\hub\\authority.pem" | grep -c ':(')" = 2 ] || fail "a removed service keeps its rights"
  ;;
esac
say "passed"
