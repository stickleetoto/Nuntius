#!/usr/bin/env bash
# Run the built CLI and MCP server the way a user would, in a throwaway state directory.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export NUNTIUS_HOME="$work/home"
bin="$work/nuntius$(go env GOEXE)"
go build -o "$bin" ./cmd/nuntius

want=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' pkg/version/version.go)
got=$("$bin" version)
test "$got" = "$want" || { echo "version: got $got, want $want"; exit 1; }

# A direct pipe into grep -q would end the program early when grep stops reading.
has() { local text=$1 output; shift; output=$("$@"); grep -q "$text" <<< "$output"; }

"$bin" info --json > "$work/info.json"
grep -q '"captured_at"' "$work/info.json"
"$bin" snapshot before > /dev/null
has '"schema_version": 1' "$bin" show before --json
has 'No network changes' "$bin" diff before before
has '^\[\]$' "$bin" history --json
if "$bin" no-such-command 2> /dev/null; then echo "unknown command succeeded"; exit 1; fi

# A device can read back its own export, and importing twice stores one entry.
"$bin" node add "smoke device" --group ci > /dev/null
"$bin" node export --out "$work/observation.json" > /dev/null
has 'imported$' "$bin" node import "$work/observation.json"
has 'already stored$' "$bin" node import "$work/observation.json"
has '"observations": 1' "$bin" node list --json
if grep -Eq '"(mac|hostname|addresses|ssid)"|([0-9]{1,3}\.){3}[0-9]{1,3}' "$work/observation.json"; then
  echo "basic export contains identifiers"; exit 1
fi
if "$bin" node export --detail --out "$work/detail.json" < /dev/null 2> /dev/null; then echo "detail export skipped consent"; exit 1; fi
test ! -e "$work/detail.json"

mcp() { printf '%s\n' "$@" | "$bin" mcp; }
mcp '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
    '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"nuntius_list_snapshots"}}' \
    '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nuntius_node_observation","arguments":{"node":"smoke device"}}}' > "$work/mcp.ndjson"
test "$(wc -l < "$work/mcp.ndjson")" -eq 4
grep -q "\"version\":\"$want\"" "$work/mcp.ndjson"
for tool in env history info dns routes ports connections snapshot list_snapshots show_snapshot diff doctor ping trace path watch_once nodes node_observation node_comparisons hub_nodes targets check traces saved_trace trace_diff; do
  grep -q "\"name\":\"nuntius_$tool\"" "$work/mcp.ndjson" || { echo "missing MCP tool nuntius_$tool"; exit 1; }
done
test "$(grep -c '"isError":false' "$work/mcp.ndjson")" -eq 2
echo "smoke test passed for $got on $(go env GOOS)/$(go env GOARCH)"
