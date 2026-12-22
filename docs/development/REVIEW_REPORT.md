# GPT 독립 검수용 보고서

기준일 2026-12-22. 대상은 v0.6.0부터 v0.9.0까지다. 이 문서는 검수를 위한 자료이며 릴리스 준비 완료를 뜻하지 않는다. 최종 판정은 검수자가 한다.

## 1. 검수 대상

| 버전 | PR | 비교 범위 | 커밋 | 변경 |
| --- | --- | --- | ---: | --- |
| v0.6.0 | [Nuntius PR 10](https://github.com/stickleetoto/Nuntius/pull/10) | `main...dev/v0.6.0` | 84 | 파일 82개, +6,574 −64 |
| v0.7.0 | [Nuntius PR 11](https://github.com/stickleetoto/Nuntius/pull/11) | `dev/v0.6.0...dev/v0.7.0` | 64 | 파일 56개, +7,893 −241 |
| v0.8.0 | [Nuntius PR 12](https://github.com/stickleetoto/Nuntius/pull/12) | `dev/v0.7.0...dev/v0.8.0` | 73 | 파일 122개, +9,467 −503 |
| v0.9.0 | [Nuntius PR 13](https://github.com/stickleetoto/Nuntius/pull/13) | `dev/v0.8.0...dev/v0.9.0` | 72 | 파일 113개, +11,206 −68 |

PR은 앞 버전의 브랜치를 대상으로 하므로 v0.6부터 차례로 보면 각 버전의 변경만 보인다. main에는 아무것도 병합하지 않았고, 태그와 릴리스를 만들지 않았다.

## 2. 판정 요약

| 버전 | 구조 | 구현 | 검증 | 성능 | 내부 독립 검수 | 완료 |
| --- | --- | --- | --- | --- | --- | --- |
| v0.6.0 | PASS | PASS | PASS | PASS | PASS | PARTIAL |
| v0.7.0 | PASS | PASS | PASS | PASS | PASS | PARTIAL |
| v0.8.0 | PASS | PASS | PASS | PASS | PASS | PARTIAL |
| v0.9.0 | PASS | PASS | PARTIAL | PASS | PASS | PARTIAL |

내부 독립 검수는 구현에 참여하지 않은 다른 AI 에이전트가 했다. 사람이나 외부 기관의 검수가 아니다. 완료 관문은 이 검수가 끝나야 통과한다.

근거는 버전마다 `docs/validation/`에, 측정값은 `docs/benchmarks/`에, 요구사항 40개의 상태와 커밋은 [REQUIREMENTS.md](REQUIREMENTS.md)에 있다.

## 3. 먼저 볼 곳

위험이 큰 순서다.

| 영역 | 파일 | 확인할 점 |
| --- | --- | --- |
| 장치 등록과 인증 | `internal/hub/handlers.go`, `internal/hub/admin.go`, `internal/pki/pki.go`, `internal/agent/client.go` | 같은 코드의 재사용 범위, 해지 뒤 재연결, 인증서 갱신의 경합 |
| 장치 밖으로 나가는 자료 | `internal/core/service/observation.go`, `measurement.go` | 주소, 호스트 이름, 경로의 홉이 빠지는지. 대상의 이름과 호스트는 의도적으로 보낸다 |
| 권한 있는 업데이트 | `internal/update/apply.go`, `backup.go`, `files_unix.go`, `files_windows.go` | 서명 없는 릴리스의 취급, 중단 뒤 복구, 백업을 바꿔 권한을 얻는 경로 |
| 서비스 등록 | `internal/osservice/security_windows.go`, `systemd.go` | `ProgramData`의 권한 교체, 링크, 서비스 계정의 분리 |
| 장치 비교의 해석 | `internal/core/service/stats.go`, `series.go`, `internal/hub/compare.go` | 시계 보정과 공통 구간, 표본이 적을 때의 표현 |
| 시스템 명령의 해석 | `internal/platform/pathparse.go`, `pathprobe_*.go` | 언어별 출력, `<1ms`, 라우터 오류를 응답으로 세지 않는지 |

## 4. 내부 검수에서 찾은 결함

| 버전 | 발견 | 처리 |
| --- | --- | --- |
| v0.6.0 | 중간 7, 낮음 9 | 모두 수정하고 시험을 추가했다 |
| v0.7.0 | 높음 2, 중간 7, 낮음 15 | 수정했다. 허브의 등록 연결 16개 제한처럼 남은 항목은 KNOWN_ISSUES에 있다 |
| v0.8.0 (1차) | 높음 3, 중간 8, 낮음 11 | 높음과 중간은 모두 수정했다. 남은 낮음은 문서에 적었다 |
| v0.8.0 (2차) | 중간 5, 낮음 5 | 모두 처리했다. 같은 이름이 장치마다 다른 주소로 풀리는 경우는 허브가 알 수 없어 문서에 적었다 |
| v0.9.0 | 높음 3, 중간 7, 낮음 13 | 수정했다. Linux 서비스 계정 공유처럼 남은 항목은 KNOWN_ISSUES에 있다 |
| v0.9.0 (CI) | 1 | 폴더가 없으면 systemd가 `InaccessiblePaths`를 무시해 허브와 에이전트의 키가 서로 보였다. 실제 서비스 시험이 찾았고 수정했다 |
| Codex의 PR 검토 | v0.6 1건, v0.7 1건, v0.8 1건, v0.9 2건(모두 P2) | 다섯 건 모두 재현하거나 코드로 확인하고 수정했다. 가장 큰 것은 요청 ID가 객체이면 MCP 서버가 종료되던 문제다 |
| 전체 (CI) | 1 | Windows 서버가 드물게 DNS 질의용 포트를 주지 못하면 서버에 연결할 수 없다고 표시했다. 다시 시도하게 했다 |

## 5. 실행한 검증과 실행하지 않은 검증

실제로 실행한 환경은 Windows 10 PC, 같은 PC의 WSL 2 Ubuntu 24.04, GitHub Actions의 Windows, Ubuntu(x64, ARM64), macOS(Intel, Apple silicon)다. windows/arm64, linux/386, linux/arm은 컴파일만 했다.

| 검증 | 결과 | 환경 |
| --- | --- | --- |
| gofmt, 6개 대상의 `go vet` | PASS | 로컬 |
| `go test ./...` | PASS. v0.9의 마지막 코드는 Apple silicon에서 빈 장비가 없어 실행하지 못했다 | Windows Go 1.23, CI의 Windows, Ubuntu x64와 ARM64, macOS의 Go 1.23, 1.27 |
| `go test -race ./...` | PASS | Linux Go 1.27 |
| 실제 프로그램의 명령과 MCP 호출(`smoke.sh`) | PASS | Windows, Linux, CI |
| 허브 강제 종료, 재전송, 해지(`hub-scenario.sh`) | PASS | Windows, Linux, CI |
| v0.5.0의 MCP 도구 16개 호환성 | PASS | 13개는 그대로, ping, trace, path에는 선택 인자 `family`만 추가 |
| 실제 에이전트와 허브의 업데이트와 복귀 | PASS | Windows, Linux |
| 실제 systemd, launchd, Windows 서비스의 설치, 시작, 중지, 제거, 업데이트 | PASS. Apple silicon은 `update`의 마지막 두 수정 이전 커밋(1b9c9eb)에서 확인했다 | GitHub Actions |
| deb와 rpm의 설치, 갱신, 제거 | PASS | GitHub Actions의 Debian 12, 13과 Fedora. amd64와 arm64 |
| Homebrew 설치와 제거 | PASS | GitHub Actions의 Intel, Apple silicon |
| WinGet 설치와 제거 | PASS (x64), BLOCKED (ARM64) | GitHub Actions |
| Windows, Linux, macOS에서 만든 아카이브의 해시 비교 | PASS | GitHub Actions |
| 임시 키로 서명, 검증, 업데이트 | PASS (Windows, Linux). macOS는 GitHub에 빈 장비가 없어 시험하지 못했다 | GitHub Actions |

다음은 검증하지 못했다.

- Raspberry Pi 4B와 5의 실제 장비
- 서로 다른 두 장비 사이의 허브 연결과 Tailscale. 모든 시험은 loopback이다
- 연결된 Wi-Fi, 물리적인 Mac, 여러 홉과 IPv6가 있는 실제 네트워크
- 여러 날의 연속 실행, 실제 정전
- 릴리스 키를 쓴 서명. 키가 없어 **아무 파일도 서명하지 않았다.** 서명 절차는 임시 키로만 시험했다
- 패키지 저장소 제출. 저장소에 LICENSE 파일이 없으므로 제출 전에 관리자가 라이선스를 정해야 한다

## 6. 검수자에게 묻는 점

1. MCP 서버의 입력이 닫혀도 남은 측정을 바로 멈추지 않고 최대 3분 동안 처리한다. 요청을 파이프로 보내고 닫는 기존 스크립트를 지키려는 선택이다. 타당한가?
2. v0.5부터 있던 `nuntius_ping`, `nuntius_trace`, `nuntius_path`는 등록하지 않은 호스트도 받는다. 호환성을 위해 유지했다. v1.0에서 제한해야 하는가?
3. Linux의 허브와 에이전트 서비스는 한 계정을 함께 쓴다. unit이 서로의 키 폴더를 가리지만 완전한 분리는 아니다. 계정을 나눠야 하는가?
4. 업데이트가 중단되면 먼저 이전 버전으로 돌아간 뒤 다시 시도한다. 이어서 진행하는 방식이 필요한가?
5. `loss_percent`가 `null`일 수 있게 바뀌었다. 잘못된 숫자보다 낫다고 판단했다. 호환성 위반으로 보는가?

## 7. 재현 방법

[HANDOFF.md](HANDOFF.md)의 8절에 명령이 있다.
