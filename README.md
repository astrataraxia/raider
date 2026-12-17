# Raider.

CHZZK과 SOOP의 현재 라이브 방송을 한 화면에서 검색하고 탐색하는 개인용 스트리밍 레이더다.

## 현재 릴리스.

- 버전: `v3.0.0`.
- 런타임: Go 1.26 (`net/http`, `html/template`, `modernc.org/sqlite`, `coder/websocket`).
- 저장 방식: 라이브는 `atomic.Pointer` 기반 불변 메모리 스냅샷, 공용 즐겨찾기와 CHZZK 채팅 날짜 건수는 서버 호스트 SQLite(`WAL`, `WITHOUT ROWID`).
- 배포 방식: 단일 정적 Go 바이너리(`CGO_ENABLED=0`, `FROM scratch`) 컨테이너와 일회성 `--init-data` 권한 초기화 서비스.
- 시간 표시: 홈 화면의 스냅샷 갱신 시각은 서버 타임존과 무관하게 `Asia/Seoul` 기준으로 표시(`time/tzdata` 내장).
- 새로고침 방식: 앱 내부 새로고침과 수집 완료 반영은 전체 문서 reload 없이 라이브 영역만 부분 갱신한다.
- 수집 진단: 브라우저 개발자 도구 Console에서 플랫폼별 성공 또는 실패, 소요 시간, 안전한 오류 종류를 확인할 수 있다.
- 서버 상태: `/status`에서 프로세스, 마지막 수집, 채팅 소켓, 저장 상태를 본다. `/health/live`와 `/health/ready`는 기존 계약을 유지한다.
- 플랫폼 키: CHZZK 또는 SOOP 키가 없어도 앱은 시작되고, 키가 없는 플랫폼만 화면에 오류로 표시한다.

## 시작하기.

로컬 실행 시 `.env` 또는 환경변수(`RAIDER__CHZZK__CLIENTID`, `RAIDER__CHZZK__CLIENTSECRET`, `RAIDER__CHZZK__REDIRECTURI`, `RAIDER__SOOP__CLIENTID`)를 설정한 뒤 실행한다.

```bash
go run ./cmd/raider
```

앱 실행 후 `http://localhost:8080` 또는 `ASPNETCORE_HTTP_PORTS`에 지정한 포트를 연다.

## Docker Compose 실행.

Docker Compose v2를 사용한다. 이미지가 레지스트리에 게시된 후 다른 컴퓨터에는 `docker-compose.yml`과 `.env`만 있으면 된다. `configs/.env.example`을 루트의 `.env`로 복사하고 이미지 주소와 인증정보를 입력한다.

```bash
docker compose pull
docker compose up -d
docker compose ps
```
