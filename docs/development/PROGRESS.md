# Progress

Goal since 2026-12-22: v0.9.0. The versions after it are paused, their roadmap stays. Per-requirement status is in [REQUIREMENTS.md](REQUIREMENTS.md).

| Version | Branch | State |
| --- | --- | --- |
| v0.6.0 | `dev/v0.6.0` | Implemented, reviewed, pull request open. 0.6-09 is PARTIAL for lack of hardware |
| v0.7.0 | `dev/v0.7.0` | Implemented, reviewed, pull request open |
| v0.8.0 | `dev/v0.8.0` | Implemented, reviewed twice, pull request open |
| v0.9.0 | `dev/v0.9.0` | Implemented, review findings being fixed |
| v1.0.0 and later | `work/v1.*` | Paused. Early results are kept on their branches |

## How the branches fit together

Each version branch starts from the final commit of the previous version, and its pull request targets that branch. Work branches are merged with a merge commit, so their individual commits stay. History is never rewritten after a push.

## Quality gates per version

Architecture, implementation, verification, performance, independent review, completion. Results are in `docs/validation/`, measurements in `docs/benchmarks/`.

## Resume

1. Read this file, [REQUIREMENTS.md](REQUIREMENTS.md), [DECISIONS.md](DECISIONS.md) and [KNOWN_ISSUES.md](KNOWN_ISSUES.md) on the newest `dev/v*` branch.
2. Run `go test ./...`, `bash scripts/smoke.sh` and `bash scripts/hub-scenario.sh <binary>`.
3. Continue with the first version that is not complete.

Needs approval by the maintainer: anything on `main`, releases, tags, package registries, deleting branches.
