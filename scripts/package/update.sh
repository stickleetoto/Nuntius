#!/usr/bin/env bash
# Update the real program from the release files in $1 and return again, inside
# a temporary directory. Both versions are the same build, so this needs
# --allow-downgrade.
set -euo pipefail
dist=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export NUNTIUS_HOME=$work/home
bin=$work/bin/nuntius$(go env GOEXE)
mkdir "$work/bin"
go build -o "$bin" ./cmd/nuntius
before=$(sha256sum < "$bin")
"$bin" node add "update test" > /dev/null
"$bin" snapshot before > /dev/null

if "$bin" update check "$dist"; then echo "FAILED: accepted an unsigned release"; exit 1; fi
if "$bin" update apply "$dist" --allow-unsigned; then echo "FAILED: installed the same version"; exit 1; fi
test "$(sha256sum < "$bin")" = "$before"
"$bin" update check "$dist" --allow-unsigned --allow-downgrade
"$bin" update apply "$dist" --allow-unsigned --allow-downgrade
test "$(sha256sum < "$bin")" != "$before"
"$bin" version --json | grep '"commit"'
"$bin" list | grep -q before
"$bin" update rollback
test "$(sha256sum < "$bin")" = "$before"
"$bin" node list | grep -q 'update test'
"$bin" list | grep -q before
echo "passed"
