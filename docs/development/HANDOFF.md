# 인수인계 문서

기준일 2026-12-22. 최종 개발 목표는 v0.9.0이다. v1.0부터 v2.0까지는 지시에 따라 중단했고, 로드맵과 선행 개발 결과는 보존했다.

- 버전별 진행 상태: [PROGRESS.md](PROGRESS.md)
- 요구사항별 상태와 근거: [REQUIREMENTS.md](REQUIREMENTS.md)
- 미해결 결함: [KNOWN_ISSUES.md](KNOWN_ISSUES.md)
- 설계 결정: [DECISIONS.md](DECISIONS.md), [ADR](../adr/)
- GPT 독립 검수용 보고서: [REVIEW_REPORT.md](REVIEW_REPORT.md)

## 1. 현재 아키텍처

```text
             장치 (Windows, Linux, macOS)                          허브 (직접 운영하는 장비 한 대)
 CLI ─┐
      ├─ core/service ── platform (OS 명령, 소켓)
 MCP ─┘        │
               ├─ storage: snapshots, history, node, checks
               │
 agent ── 관측과 승인된 대상 검사 ── 디스크 대기열 ── TLS 1.3, 장치 인증서 ──> hub ── hubstore
               ▲                                                                │
 osservice ── systemd, launchd, Windows 서비스                      hub nodes, hub compare, 감사 기록
 update ───── 서명과 해시 검사, 백업, 교체, 복귀
```

| 패키지 | 책임 |
| --- | --- |
| `internal/core/model`, `port`, `service` | 자료형, 저장소와 수집기의 인터페이스, 진단 규칙. 운영체제에 의존하지 않는다 |
| `internal/platform`, `internal/dnsprobe` | 운영체제별 수집, ping과 traceroute 해석, DNS 질의 |
| `internal/storage/*` | JSON 파일 저장. 모든 쓰기는 임시 파일, 동기화, 이름 변경 순서다 |
| `internal/cli`, `internal/mcp` | 사용자 명령과 로컬 stdio MCP 서버 |
| `internal/hubapi`, `pki`, `hub`, `agent` | 장치와 허브 사이의 프로토콜, 사설 인증 기관, 서버, 보고 장치 |
| `internal/osservice`, `update`, `release`, `tools/release` | 서비스 등록, 업데이트와 복귀, 릴리스 생성과 검증 |

지켜야 할 규칙은 다음과 같다.

- 표준 라이브러리만 사용한다. Go 1.23에서 빌드되어야 한다.
- 허브는 장치에 명령할 수 없다. 장치만 연결을 열고, 프로토콜에 지시 메시지가 없다.
- 장치 밖으로 나가는 값은 `BuildObservation`과 `BuildMeasurement`에 하나씩 적는다. 여기에 없는 값은 전송되지 않는다.
- 허브와 MCP는 기본적으로 이 장비에서만 접근할 수 있다. 원격 수신에는 `--allow-remote`가 필요하다.
- 손상된 파일은 건너뛰고 이름을 알리며, 지우지 않는다.
- 0.5.0의 CLI 명령, MCP 도구 16개, 스냅샷 형식은 그대로다.

자세한 설명은 [ARCHITECTURE.md](../../ARCHITECTURE.md)에 있다.

## 2. 버전별 구현 현황

| 버전 | 내용 | 브랜치 | PR | 커밋 | 문서 |
| --- | --- | --- | --- | ---: | --- |
| v0.6.0 | 장치 식별, 관측 파일 교환과 비교 | `dev/v0.6.0` | [PR 10](https://github.com/stickleetoto/Nuntius/pull/10) | 84 | [릴리스 노트](../releases/v0.6.0.md), [검증](../validation/v0.6.0.md), [측정](../benchmarks/v0.6.0.md) |
| v0.7.0 | 사설 허브, 장치 인증, 오프라인 대기열 | `dev/v0.7.0` | [PR 11](https://github.com/stickleetoto/Nuntius/pull/11) | 64 | [릴리스 노트](../releases/v0.7.0.md), [검증](../validation/v0.7.0.md), [측정](../benchmarks/v0.7.0.md) |
| v0.8.0 | 승인된 대상 검사, 경로와 DNS 비교, 장치 비교 | `dev/v0.8.0` | [PR 12](https://github.com/stickleetoto/Nuntius/pull/12) | 72 | [릴리스 노트](../releases/v0.8.0.md), [검증](../validation/v0.8.0.md), [측정](../benchmarks/v0.8.0.md) |
| v0.9.0 | 재현 가능한 패키지, 서비스 등록, 업데이트와 복귀 | `dev/v0.9.0` | [PR 13](https://github.com/stickleetoto/Nuntius/pull/13) | 70 | [릴리스 노트](../releases/v0.9.0.md), [검증](../validation/v0.9.0.md), [측정](../benchmarks/v0.9.0.md) |

커밋 수는 이 문서를 마지막으로 고치기 직전의 값이고 병합 커밋을 뺐다. 모든 버전의 내부 관문 결과는 [REVIEW_REPORT.md](REVIEW_REPORT.md)에 있다. main 병합, 태그, 릴리스는 하지 않았다.

## 3. 요구사항 충족 여부

| 버전 | PASS | PARTIAL | 그 외 |
| --- | ---: | ---: | --- |
| v0.6.0 | 9 | 1 | 없음 |
| v0.7.0 | 10 | 0 | 없음 |
| v0.8.0 | 10 | 0 | 없음 |
| v0.9.0 | 7 | 3 | 없음 |

완전히 충족하지 못한 항목은 다음과 같다.

- **0.6-09**: 서비스가 꺼진 한국어 Windows의 Wi-Fi 수집만 실제로 측정했다. 연결된 Wi-Fi와 물리적인 Mac은 장비가 없어 확인하지 못했다
- **0.9-02**: 서명과 변조 검출은 임시 키로 시험했다. 실제 릴리스 키가 없어 서명한 배포 파일이 없다
- **0.9-05**: x64에서는 로컬 매니페스트로 설치와 제거를 확인했다. ARM64 실행 환경에는 winget이 없어 시험하지 못했다
- **0.9-06**: Debian 12와 13의 amd64, arm64에서 설치, 갱신, 제거를 확인했다. Raspberry Pi OS에서는 시험하지 못했다

항목별 근거와 커밋은 [REQUIREMENTS.md](REQUIREMENTS.md)에 있다.

## 4. 미해결 결함과 기술 부채

전체 목록은 [KNOWN_ISSUES.md](KNOWN_ISSUES.md)에 있다. 심각도가 높은 미해결 결함은 없다. 다음 개발자가 알아야 할 것은 아래와 같다.

| 구분 | 내용 | 처리할 버전 |
| --- | --- | --- |
| 구조 | 허브가 요청마다 전체 장치 목록 파일을 읽는다. 수십 대에는 충분하지만 수천 대에는 느리다 | v1.1 |
| 구조 | 허브의 인증 기관을 교체하는 절차가 없다. 유효 기간은 10년이다 | v1.9 |
| 보안 | Linux의 허브와 에이전트 서비스가 한 계정을 쓴다. unit이 서로의 폴더를 가릴 뿐이다 | 결정 필요 |
| 동작 | MCP 입력이 닫혀도 남은 요청은 최대 3분 동안 계속된다. 취소 알림은 바로 동작한다 | v1.0에서 결정 |
| 동작 | 중단된 업데이트는 이전 버전으로 돌아간 뒤 다시 시작해야 한다 | 계획 없음 |
| 코드 | `internal/update`와 `internal/osservice`에 파일 권한 검사가 따로 있다. 조건이 달라 합치지 않았다 | v1.0 정리 후보 |
| 시험 | `internal/update` 시험은 실제 프로그램을 두 번 빌드하므로 Windows에서 약 90초 걸린다. `-short`로 줄일 수 있다 | |
| 배포 | 릴리스 키가 없어 서명한 파일이 없다. 저장소에 LICENSE 파일도 없다 | 관리자 결정 |

장비가 없어 확인하지 못한 항목은 Raspberry Pi 4B와 5, 서로 다른 두 장비, Tailscale, 연결된 Wi-Fi, 물리적인 Mac, 여러 날의 연속 실행이다.

## 5. 후속 버전의 선행 개발 결과와 보존 브랜치

아래 결과는 v0.9.0에 들어 있지 않다. 모두 원격 저장소에 있고, 시작 지점은 v0.7의 `37c1cb2`다. v1.2, v1.3, v1.5, v1.8은 v1.1 위에서 갈라졌으므로 앞 버전의 커밋을 함께 포함한다.

| 버전 | 브랜치 | 마지막 커밋 | 상태 |
| --- | --- | --- | --- |
| v1.1 기록 저장소 | `work/v1.1-store` | `b9e8445aaaad2d0d09bea0421f2b384b76790aa2` | 저장, 페이지 조회, 요약, 보존 정책, 내보내기, 백업 라이브러리 완성. 허브와 명령에 연결되지 않음 |
| v1.2 알림 | `work/v1.2-alerts` | `fff3abd2b80a0484b1206b8345e274e815cd625d` | 규칙, 사건, 유지보수 시간, 전달 라이브러리 완성. 연결되지 않음. 전달 결함 2건 |
| v1.3 대시보드 | `work/v1.3-dashboard` | `6ba0ca0b5e428a5d289e797e31c1bbbeff281403` | React 화면 동작. 10개 중 8개 통과, 2개 부분 충족 |
| v1.5 원격 MCP | `work/v1.5-remote-mcp` | `ff60a43b559f9a1b787c1656dd1a7114c5faecc4` | 토큰과 필터만 있음. 원격 접속 지점은 없음 |
| v1.8 외부 연동 | `work/v1.8-integrations` | `bb0986230b9b03d90ff25981db57764a455019c1` | 코드 없음. 설계와 규격 조사만 있음 |

v1.0, v1.4, v1.6, v1.7, v1.9, v2.0은 시작하지 않았다. 각 브랜치의 `docs/development/preserved/`에 요구사항별 상태, 알려진 문제, 연결할 인터페이스가 있다. 예를 들어 다음 명령으로 읽는다.

```bash
git show origin/work/v1.3-dashboard:docs/development/preserved/v1.3-dashboard.md
```

이어서 개발하기 전에 알아야 할 점은 다음과 같다.

- 알림 전달 결함: 유지보수 시간 안에 복구된 사건은 외부로 전달되지 않고, 첫 전달이 실패하면 같은 사건의 순서가 바뀔 수 있다. 외부 연동을 붙이기 전에 고친다.
- ADR 번호: v0.8과 v1.1에 모두 ADR 0003이 있다. v1.1 문서를 다음 빈 번호로 바꾼다.
- 저장소 비교 측정은 day 파일을 선택하는 근거다. bbolt와 SQLite는 GitHub Actions에서만 받아 비교했다.
- 대시보드의 npm 패키지는 react, react-dom, typescript, vite와 그 의존성이다. 설치 스크립트 없이 사용했고, 빌드 결과는 저장소에 포함되어 있다.

## 6. v1.0 개발 재개 방법

1. `git switch dev/v0.9.0` 다음 `git switch -c dev/v1.0.0`.
2. 이 문서와 [KNOWN_ISSUES.md](KNOWN_ISSUES.md)를 읽고 8절의 검증을 실행해 기준선을 확인한다.
3. [v1.0 요구사항](../roadmap/v1.0.md)을 순서대로 구현한다. 핵심은 CLI 출력과 종료 코드의 고정, JSON 스키마, MCP 호환성 기록, 프로토콜 버전 협상, 지원 정책이다. MCP Go SDK 채택 여부는 GitHub Actions에서만 측정한다.
4. v1.1을 시작할 때 `work/v1.1-store`에 `dev/v1.0.0`을 병합하고, 허브가 측정값을 `internal/history`에 쓰게 한다. 그다음 v1.2, v1.3, v1.5, v1.8 순서로 앞 버전을 병합한다.
5. 버전마다 독립 검수, 성능 측정, 문서, PR을 마친 뒤 다음 버전으로 간다. PR은 앞 버전의 브랜치를 대상으로 한다.

main 병합, 릴리스와 태그, 패키지 저장소 제출, 브랜치 삭제, 강제 푸시, 기록 재작성, 실제 외부 서비스로의 전송에는 관리자의 승인이 필요하다.

## 7. v2.0까지의 로드맵

| 버전 | 주제 | 명세 |
| --- | --- | --- |
| v1.0 | 안정된 계약 | [v1.0](../roadmap/v1.0.md) |
| v1.1 | 기록 데이터 | [v1.1](../roadmap/v1.1.md) |
| v1.2 | 알림과 복구 | [v1.2](../roadmap/v1.2.md) |
| v1.3 | 웹 대시보드 | [v1.3](../roadmap/v1.3.md) |
| v1.4 | 사건 분석 | [v1.4](../roadmap/v1.4.md) |
| v1.5 | 원격 MCP | [v1.5](../roadmap/v1.5.md) |
| v1.6 | 진단 프로필 | [v1.6](../roadmap/v1.6.md) |
| v1.7 | 팀과 작업 공간 | [v1.7](../roadmap/v1.7.md) |
| v1.8 | 외부 연동 | [v1.8](../roadmap/v1.8.md) |
| v1.9 | 신뢰성과 이전 | [v1.9](../roadmap/v1.9.md) |
| v2.0 | 여러 허브의 연합 | [v2.0](../roadmap/v2.0.md) |

로드맵의 내용은 바꾸지 않았다.

## 8. 테스트와 검증 재현

Go 1.23 이상과 Bash가 필요하다. Windows에서는 Git Bash를 쓴다.

```bash
gofmt -l .                                   # 출력이 없어야 한다
go vet ./...
go test ./...
go test -race ./...                          # Linux 또는 macOS
go build -trimpath -o nuntius ./cmd/nuntius
bash scripts/smoke.sh                        # 명령, 스냅샷, MCP 호출
bash scripts/hub-scenario.sh ./nuntius       # 허브 강제 종료, 재전송, 해지
for t in windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  GOOS=${t%/*} GOARCH=${t#*/} go build -o /dev/null ./cmd/nuntius && echo "$t"
done
python3 scripts/measure.py ./nuntius         # 시작 시간, 대기 메모리
python3 scripts/measure_hub.py ./nuntius     # 허브와 장치의 메모리, CPU
python3 scripts/requirements.py              # REQUIREMENTS.md 갱신
```

서비스 등록, deb, rpm, Homebrew, WinGet 설치는 시스템을 바꾸므로 GitHub Actions의 `Package` 워크플로에서만 실행한다. 설치 없이 릴리스 파일만 만들어 검사하는 방법은 [verify.md](../deployment/verify.md)에 있다.
