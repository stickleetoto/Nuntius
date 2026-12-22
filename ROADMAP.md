# Nuntius Roadmap

[Skip to the v0.6–v2.0 plan · 버전별 기획 150개](#release-plan)

## v0.1 — Network state and diff

- [x] cross-platform collector boundary
- [x] `info`, snapshot/list/show/diff
- [x] JSON snapshot storage

## v0.2 — Agent and layered diagnosis

- [x] local MCP stdio server
- [x] layered `doctor`
- [x] Windows process enrichment and route normalization
- [x] timeout/cancellation policy

## v0.3 — Live observation

- [x] `watch`
- [x] category filters and NDJSON
- [x] auto snapshots on change
- [x] doctor performance summary / HTTP TTFB
- [x] MCP finite watch observation

## v0.3.1 — Inspection hardening

- [x] focused `dns`, `routes`, `ports`, `connections`
- [x] target-aware route selection
- [x] richer TLS/HTTP metadata

## v0.4 — Path and latency diagnostics

- [x] `ping <target>`
- [x] packet loss sampling
- [x] RTT min/avg/max
- [x] jitter sampling
- [x] `trace <target>`
- [x] normalized hop timing/path output
- [x] `path <target>` combined path-quality report
- [x] MCP ping/trace/path tools
- [x] Linux traceroute/tracepath fallback
- [x] test/race/vet + six-target cross-build validation

## v0.4.x follow-up

- [ ] field-test localized Windows/macOS ping/traceroute output
- [ ] IPv6 path-command parity testing
- [ ] compare two trace results / path-change diff
- [ ] resolver-specific DNS latency comparison
- [ ] optionally replace command parsing with native ICMP APIs where privilege-free and reliable
- [ ] migrate MCP boundary to official Go MCP SDK when dependency/toolchain policy is adopted

## v0.5 — Environment intelligence

- [x] Wi-Fi link detail with opt-in identifiers where available
- [x] Proxy variable names and potential VPN interfaces
- [x] MTU, link rates and IPv4 DHCP indicators
- [x] Read-only firewall provider visibility
- [x] Dual-stack route collection and family-aware diagnosis
- [x] Opt-in recent change history and read-only MCP access

## v0.5.x follow-up

- [ ] Verify native Windows and macOS outputs on physical Wi-Fi devices
- [ ] Expand localized WLAN parsing and test restricted OS location permissions

## v0.6 — Device registration and offline comparison

- [x] Random permanent device ID, names and groups
- [x] Observation files without addresses or names by default
- [x] Consent before a detailed export
- [x] Validated, duplicate-safe import
- [x] Offline comparison with a time difference warning
- [x] Read-only MCP access to devices and comparisons
- [x] Wi-Fi unavailable case verified on Korean Windows
- [ ] Connected Wi-Fi output on physical Windows and macOS devices (no hardware available)

## v0.7 — Authenticated reporting to a private hub

- [x] Hub on loopback by default, explicit remote access with TLS
- [x] One-time enrollment codes with an expiry
- [x] Certificate per device, automatic renewal, immediate revocation
- [x] Interval with random spread, bounded offline queue, duplicate-safe retries
- [x] Connection state from hub receive times
- [x] Limits per device and an audit trail without secrets
- [ ] Long run on Raspberry Pi hardware (no hardware available)

## Release plan

**15 proposed milestones · 150 work items · 10 per milestone.** Each linked Korean specification includes implementation scope, acceptance criteria and an end-to-end scenario. The numbers describe a proposed sequence, not a release schedule. Versions through v0.7.0 are implemented here. See the checklist above for open hardware checks.

**읽는 법** · 버전별 문서의 ID는 작업 추적용이다. 항목별 완료 기준을 확인한 뒤 마지막 통합 검증을 수행한다. 아래 기획은 일정이나 외부 패키지 저장소 승인을 보장하지 않는다.

| 버전 | 목표 | Focus | 항목 |
| --- | --- | --- | ---: |
| [v0.6](docs/roadmap/v0.6.md) | 장치 등록과 오프라인 비교 | Node identity and offline comparisons | 10 |
| [v0.7](docs/roadmap/v0.7.md) | 인증된 장치 보고와 중앙 수집 | Authenticated reporting to a private hub | 10 |
| [v0.8](docs/roadmap/v0.8.md) | 경로 품질과 DNS 비교 | Path quality and DNS comparisons | 10 |
| [v0.9](docs/roadmap/v0.9.md) | 설치와 업데이트 | Distribution and service lifecycle | 10 |
| [v1.0](docs/roadmap/v1.0.md) | 호환성 기준 확정 | Stable public contracts | 10 |
| [v1.1](docs/roadmap/v1.1.md) | 장기 기록과 조회 | Retention and historical queries | 10 |
| [v1.2](docs/roadmap/v1.2.md) | 경보와 복구 판정 | Alert rules and recovery | 10 |
| [v1.3](docs/roadmap/v1.3.md) | 자가 호스팅 대시보드 | A self-hosted read-only dashboard | 10 |
| [v1.4](docs/roadmap/v1.4.md) | 장애 시간선과 근거 보고서 | Incident timelines and evidence | 10 |
| [v1.5](docs/roadmap/v1.5.md) | 인증된 원격 MCP | Authenticated remote MCP and scoped queries | 10 |
| [v1.6](docs/roadmap/v1.6.md) | 서비스별 진단 프로필 | Service-specific diagnostic profiles | 10 |
| [v1.7](docs/roadmap/v1.7.md) | 팀별 권한과 장애 인수인계 | Team workspaces and handover | 10 |
| [v1.8](docs/roadmap/v1.8.md) | 외부 관측 도구와 사건 연동 | Observability and incident integrations | 10 |
| [v1.9](docs/roadmap/v1.9.md) | 장애 복구와 v2 전환 리허설 | Upgrade rehearsals and resilience | 10 |
| [v2.0](docs/roadmap/v2.0.md) | 여러 허브를 잇는 분산 진단 | Federated read-only network diagnostics | 10 |

### Development order

- **v0.6–v0.9** · 파일로 비교를 먼저 검증한 뒤 인증된 보고, 경로 진단과 설치로 확장한다.
- **v1.0–v1.4** · 공개 인터페이스를 고정하고 장기 기록, 경보, 화면과 조사 보고서를 연결한다.
- **v1.5–v1.8** · 원격 조회 권한을 제한하고 서비스별 진단과 팀 운영, 외부 연동을 추가한다.
- **v1.9–v2.0** · 복귀 절차를 먼저 검증하고 여러 허브를 잇는 조회를 도입한다.

### Scope and decisions

Nuntius remains a read-oriented network diagnostics tool. Remote components are optional. Hosts initiate reports to explicitly configured hubs. Remote clients may query approved observations. Arbitrary shell commands, unapproved targets and automatic network reconfiguration are outside this plan.

기존 v0.4.x의 경로 및 DNS 과제는 v0.8에서, MCP SDK 검토는 v1.0에서 다룬다. v0.5.x의 실제 Wi-Fi 장비 검증은 v0.6에서 이어 간다. 기존 패키징 과제는 v0.9, 원격 장치와 MCP 설계는 v0.6–v0.7 및 v1.5로 나눴다.
