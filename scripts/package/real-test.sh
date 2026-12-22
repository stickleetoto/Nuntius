#!/usr/bin/env bash
# Run the test $1 of package $2 and fail unless it really ran. A test that skips
# itself ends successfully too.
set -euo pipefail
output=$(mktemp)
trap 'rm -f "$output"' EXIT
go test -count=1 -v -run "^$1\$" "$2" | tee "$output"
grep -q "^--- PASS: $1 " "$output" || { echo "FAILED: $1 did not run"; exit 1; }
