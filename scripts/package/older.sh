#!/usr/bin/env bash
# Build release files of an older version for upgrade tests. Only the version
# number differs from this commit: older.sh <new directory> <targets>
set -euo pipefail
mkdir -p "$1"
out=$(cd "$1" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git clone -q . "$work/tree"
cd "$work/tree"
sed -i 's/^const Version = .*/const Version = "0.8.99"/' pkg/version/version.go
git -c user.name=test -c user.email=test@example.invalid commit -q -a -m "older version"
go run ./tools/release build -out "$out" -targets "$2"
