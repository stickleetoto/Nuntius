#!/usr/bin/env bash
# Sign the release files in $1 with a throwaway key and show that every kind of
# change is found. The key never leaves the temporary directory.
set -euo pipefail
dist=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
release=$work/release$(go env GOEXE)
go build -o "$release" ./tools/release
key() {
  ssh-keygen -q -t ed25519 -N '' -C test -f "$work/$1"
  echo "nuntius-release namespaces=\"nuntius-release\" $(cat "$work/$1.pub")" > "$work/$1.signers"
}
key right
key wrong
fresh() { rm -rf "$work/dist"; cp -r "$dist" "$work/dist"; "$release" sign -dist "$work/dist" -key "$work/right"; }
rejected() {
  if "$release" verify -dist "$work/dist" -allowed-signers "$work/$2.signers"; then echo "FAILED: accepted $1"; exit 1; fi
  echo "== rejected as expected: $1"
}

"$release" verify -dist "$dist" | tee "$work/log"
grep -q '^UNSIGNED' "$work/log"
fresh
"$release" verify -dist "$work/dist" -allowed-signers "$work/right.signers" | tee "$work/log"
grep -q '^SIGNED' "$work/log"
echo "== the documented command works too"
ssh-keygen -Y verify -f "$work/right.signers" -I nuntius-release -n nuntius-release -s "$work/dist/SHA256SUMS.sig" < "$work/dist/SHA256SUMS"

rejected "a wrong key" wrong
echo x >> "$work/dist/sbom.cdx.json"
rejected "a changed file" right
sum=$(sha256sum < "$work/dist/sbom.cdx.json" | cut -c1-64)
sed "s/^.*  sbom/$sum  sbom/" "$work/dist/SHA256SUMS" > "$work/sums"
mv "$work/sums" "$work/dist/SHA256SUMS"
rejected "a changed checksum list" right
fresh
rm "$work/dist/SHA256SUMS.sig"
rejected "a missing signature" right
