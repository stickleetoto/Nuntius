#!/usr/bin/env bash
# Register and remove both services with the real program $1 on a disposable
# machine. Nothing may run in between.
set -euo pipefail
bin=$1
shift
for role in agent hub; do
  "$bin" service install $role "$@"
  if "$bin" service install $role "$@"; then echo "FAILED: registered twice"; exit 1; fi
  status=$("$bin" service status $role "$@")
  echo "$status"
  [[ $status =~ ^$role\ +stopped ]] || { echo "FAILED: expected a stopped service"; exit 1; }
  "$bin" service uninstall $role "$@"
  "$bin" service status $role "$@" | grep "not registered"
done
echo "passed"
