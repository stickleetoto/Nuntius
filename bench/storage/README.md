# Storage engine comparison

Compares the day files of Nuntius with bbolt and SQLite on the same data. It is a separate module, so the other engines never become dependencies of Nuntius.

It runs in the `storage-benchmark` workflow on x64 and ARM64 Linux. To run it yourself, use `go mod tidy && go run . -dir /path/on/the/disk/to/test`. That downloads modules.
