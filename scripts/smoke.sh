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

"$bin" info --json > "$work/info.json"
grep -q '"captured_at"' "$work/info.json"
"$bin" snapshot before > /dev/null
"$bin" show before --json | grep -q '"schema_version": 1'
"$bin" diff before before | grep -q 'No network changes'
"$bin" history --json | grep -q '^\[\]$'
if "$bin" no-such-command 2> /dev/null; then echo "unknown command succeeded"; exit 1; fi

mcp() { printf '%s\n' "$@" | "$bin" mcp; }
mcp '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
    '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"nuntius_list_snapshots"}}' > "$work/mcp.ndjson"
test "$(wc -l < "$work/mcp.ndjson")" -eq 3
grep -q "\"version\":\"$want\"" "$work/mcp.ndjson"
for tool in env history info dns routes ports connections snapshot list_snapshots show_snapshot diff doctor ping trace path watch_once; do
  grep -q "\"name\":\"nuntius_$tool\"" "$work/mcp.ndjson" || { echo "missing MCP tool nuntius_$tool"; exit 1; }
done
grep -q '"isError":false' "$work/mcp.ndjson"
echo "smoke test passed for $got on $(go env GOOS)/$(go env GOARCH)"
