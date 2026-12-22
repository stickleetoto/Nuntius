# ADR 0003: Day files instead of a database for history

Status: accepted for v1.1.0

## Context

A hub keeps months of measurements, often on a Raspberry Pi with an SD card. It writes small batches all day, reads by device and time range, and deletes by age. A report may be acknowledged only when it would survive a crash.

## Measurements

`bench/storage` stored the same data with three engines on GitHub's Linux machines (4 CPUs, Go 1.27.5): 200,000 measurements from 10 devices, then 1,500 reports of 5 measurements, each flushed to disk. [Workflow run](https://github.com/stickleetoto/Nuntius/actions/runs/50971098415).

| | Day files | bbolt 1.4.0 | SQLite 1.37.0 (pure Go) |
| --- | ---: | ---: | ---: |
| ARM64: one report, median / p95 | 0.69 / 0.89 ms | 0.74 / 0.91 ms | 0.41 / 0.64 ms |
| x64: one report, median / p95 | 0.54 / 0.80 ms | 0.48 / 0.66 ms | 0.29 / 0.49 ms |
| Written to disk per report | 5.7 KiB | 43.5 KiB | 31.0 KiB |
| ARM64: read one device and day | 7.3 ms | 3.2 ms | 4.8 ms |
| ARM64: read one device, 26 days | 106 ms | 46 ms | 69 ms |
| Size on disk | 68.9 MiB | 150.3 MiB | 75.3 MiB |
| ARM64: peak memory | 49.0 MiB | 153.6 MiB | 23.7 MiB |
| Confirmed measurements lost after SIGKILL | 0 | 0 | 0 |
| Added to a binary (ARM64) | 0 | 0.1 MiB | 4.2 MiB |

These machines have server disks, not SD cards. SIGKILL does not test power loss. Peak memory includes the bulk load of 5,000 measurements at a time.

## Decision

Keep history in append-only day files per device, with a checksum per line and hourly summaries beside them.

- They write 5 to 8 times less, which matters most for an SD card.
- Deleting a day is deleting a file. Space returns at once, without a compaction.
- Damage stays within a line, and the files remain readable without Nuntius.
- No dependency is added.

## Costs

- Reads take about 1.5 to 2.5 times as long as with the databases. Long ranges therefore use hourly summaries.
- Each append reads the day's file again to recognize repeated entries, so its cost grows during the day.
- There is no general query language. Each new kind of query needs code.

## Reconsider when

- a query is needed that neither device and time nor hourly summaries can answer, or
- a real hub misses its latency target on a Raspberry Pi. SQLite would be the first choice: it was the fastest writer and used the least memory.
