#!/usr/bin/env bash
# Runs a hub and two devices as separate processes on loopback. Kills the hub
# without warning, restarts it and checks that nothing is lost or stored twice.
# usage: scripts/hub-scenario.sh <nuntius binary>
set -euo pipefail
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
work=$(mktemp -d)
hub_pid=
cleanup() { [ -z "$hub_pid" ] || kill -9 "$hub_pid" 2> /dev/null || true; rm -rf "$work"; }
trap cleanup EXIT
report=127.0.0.1:${REPORT_PORT:-18743}
enroll=127.0.0.1:${ENROLL_PORT:-18744}

as() { local name=$1; shift; NUNTIUS_HOME="$work/$name" "$bin" "$@"; }
# A direct pipe into grep -q would end the program early when grep stops reading.
has() { local text=$1 output; shift; output=$("$@"); grep -q "$text" <<< "$output"; }
fail() { echo "FAILED: $1"; cat "$work/hub.log"; exit 1; }
expect() { local got=$1 want=$2; [ "$got" = "$want" ] || fail "$3: got $got, want $want"; }

serve() {
  : > "$work/hub.log"
  NUNTIUS_HOME="$work/hub" "$bin" hub serve --listen "$report" --enroll-listen "$enroll" 2> "$work/hub.log" &
  hub_pid=$!
  for _ in $(seq 100); do grep -q enrollment "$work/hub.log" && return; sleep 0.05; done
  fail "hub did not start"
}
reports() { as hub hub nodes --json | tr -d ' \r' | awk -v name="\"alias\":\"$1\"," '$0 == name { found = 1 } found && /^"reports":/ { gsub(/[^0-9]/, ""); print; exit }'; }
status() { set +e; as "$@" > "$work/out.log" 2>&1; local code=$?; set -e; echo "$code"; }

as hub hub init > /dev/null
serve
for name in steady removed; do
  as hub hub code "$name" 2> /dev/null | as "$name" agent enroll "$enroll" > /dev/null 2>&1 || fail "enroll $name"
  as "$name" agent run --once
done
expect "$(reports steady)" 1 "first report"

kill -9 "$hub_pid"; wait "$hub_pid" 2> /dev/null || true; hub_pid=
expect "$(status steady agent run --once)" 1 "report without a hub"
expect "$(status steady agent run --once)" 1 "second report without a hub"
has 'Waiting to be sent: 2' as steady agent status || fail "queue"

serve
as steady agent run --once
expect "$(reports steady)" 4 "reports after the outage"
has 'Waiting to be sent: 0' as steady agent status || fail "queue was not emptied"

as hub hub revoke removed --yes > /dev/null
expect "$(status removed agent run --once)" 78 "revoked device"
as steady agent run --once
expect "$(reports steady)" 5 "other device after the revocation"
expect "$(reports removed)" 1 "reports of the revoked device"
has 'refused .*revoked' as hub hub audit || fail "audit"
echo "hub scenario passed"
