# Raider 릴리스 기록.

## v3.1.0. 2026-12-26.

- **운영 성능 및 안정성 보강**:
  - **정적 자산 캐시 정책**: `?v=` 해시 쿼리가 붙은 정적 자산에 `Cache-Control: public, max-age=31536000, immutable`을 부여하고, 버전 쿼리 없는 요청은 `no-cache`로 재검증하도록 분리했다.
  - **SOOP 카테고리 TTL 캐시**: 비어있지 않은 정상 카테고리 응답만 1시간 인메모리 캐싱해 불필요한 외부 API 반복 호출을 줄였다(오류·빈 응답은 캐시하지 않음).
  - **`ChatWorker` 복원력 강화**: WebSocket `conn.Read`에 2분 읽기 데드라인을 도입해 half-open 좀비 소켓을 방지하고, jitter 기반 지수 백오프(`5s → 60s`, 안정 연결 30초 유지 시 초기화)와 `MessageTimeMs` 기반 정밀 날짜 집계(범위 검증 + 서버 시각 fallback)를 적용했다.
  - **즐겨찾기 닉네임 자동 동기화**: 플랫폼 전체 수집 완료(`Settled`) 시 실제로 닉네임이 바뀐 즐겨찾기 행만 단일 트랜잭션으로 갱신한다.
- **기능·관측성 확장**:
  - **리캡 기간 필터 (하이브리드 뱃지)**: `/recap?range=all|90d|30d` 필터를 추가했다. `개근`·`일편단심`·`메뚜기`·출석률·연속 출석·월별 차트는 선택 기간 기준으로 계산하며, `고인물` 뱃지와 수집 시작일은 본진 전체 누적 기준을 유지한다.
  - **검색 정렬 및 카테고리 편집/삭제**: 홈 라이브 목록 정렬(`?sort=viewers|platform|name`)과 즐겨찾기 카테고리 이름 변경(`PUT /api/favorites/categories/{category}`)·삭제(`DELETE /api/favorites/categories/{category}`, 소속 스트리머 `'기본'` 이동) API 및 사이드바 UI를 추가했다.
  - **`/status` 관측성 보강**: 제네릭 고정 링 버퍼 기반 최근 20회 수집 이력(`최근 수집 이력`)과 CHZZK 채팅 대기 버퍼·마지막 저장 시각을 표시한다.
- **보안·프론트엔드·CI/CD 강화**:
  - **CSP 헤더**: HTML 응답에 요청별 nonce 기반 `Content-Security-Policy` 헤더(`script-src 'self' 'nonce-...'`, `img-src 'self' https: data:`, `object-src 'none'`, `frame-ancestors 'none'`)를 적용하고 `index.html`의 인라인 스타일을 제거했다.
  - **프론트엔드 모듈 분리 및 단위 테스트**: `wwwroot/js/favorites-model.js`로 순수 그룹화·정렬·편집 로직을 분리(`render()` 복잡도 `61 → 5`)하고, 외부 패키지 없이 Node 내장 `node --test`(`test/js/favorites.test.mjs`)를 추가했다.
  - **CI/CD 및 컨테이너 검증**: `Dockerfile`의 `golang:1.26-alpine` digest 고정, `actions/setup-go@v6` 업그레이드, `Verify release` 잡에 `node --test`와 컨테이너 스모크 테스트(`scripts/test_container_image.sh`)를 통합했다.

## v3.0.3. 2026-12-26.

- **핵심 버그 및 보안 수정**:
  - **SOOP `ChannelID` 매핑 복구**: `mapSoopBroadcasts`가 `ChannelID`에 `user_id` 대신 `broad_no`를 넣던 회귀 버그를 수정하고 양수 `broad_no` 검증을 추가해 SOOP 즐겨찾기 라이브 매칭과 오프라인 스테이션 링크(`/station/<user_id>`)를 정상화했다.
  - **OAuth Login CSRF 방어**: `/auth/chzzk/callback`에서 `raider-oauth-state` 쿠키와 `state` 쿼리를 상수 시간 비교(`subtle.ConstantTimeCompare`)로 검증하도록 보강했다.
  - **안정성·엣지케이스 수정**: `formatInt64(math.MinInt64)` 무한 재귀 수정, `SnapshotStore.ApplyFailure` 시 `ObservedAt` 보존(stale 감지 복구), `ChatWorker` DB 일시 오류 시 활성 WebSocket 유지 및 `pruneIfDue` 실패 후 당일 재시도 허용, CHZZK 커서 순환·최대 페이지 가드, HTTP 비정상 응답 본문 드레인 및 크기 제한, `ParseYMD` 달력 롤오버 차단, `ParseDuration` 음수 일수 부호 수정, DB 초기화 오류·핸들 누수 수정, 수동 새로고침 종료 대기(`Registry.Wait`), 템플릿 `sync.Pool` 버퍼 렌더링, 프론트엔드 드래그 후 클릭 무반응 버그(`favorites-list.js`) 수정을 반영했다.
- **성능 및 시간복잡도 개선**:
  - **리캡 집계 최적화**: `handleRecap`의 이중 `BuildViewerRecap` 호출과 전체 채널 시청자 로딩(`O(U log U)`)을 제거하고, `FindHomeChannelID` + SQLite 단일 행 순위 쿼리(`QueryChannelViewerFirstSeenRank`) + `O(U)` 무할당 순위 계산으로 전환했다.
  - **스냅샷·검색·인기 태그 캐싱**: `NewStream` 사전 정규화 검색 필드와 `Snapshot`의 `sync.Once` 인덱스(`FindByChannel`, `SettledByChannel`, `PopularTags`)를 도입하고, 플랫폼별 정렬 슬라이스 `O(N)` 병합(`MergeSortedDisjoint`)과 `Platform`/`apperr`/`buildIndexURL`의 호출당 `map` 할당 제거를 적용했다.
  - **SOOP 병렬 수집 및 SQLite 쓰기 절감**: SOOP 2페이지 이후 수집을 최대 4워커 병렬 처리로 전환하고, `IncrementChatCounts`/`RecordBroadcastDays`에 트랜잭션 `PrepareContext`와 커밋 후 반영되는 인메모리 ID 캐시 및 당일 중복 방송일 쓰기 생략을 적용했다.
  - **고빈도 자료구조·DOM 정리**: `StatusLog` 고정 링 버퍼화, `OAuthStateStore` 크기 상한(`4096`), `ParseChatFrame` 무복사 `bytes.TrimSpace`, `favorites-list.js` `DocumentFragment` 일괄 렌더링·인플레이스 카테고리 접기를 적용했다.
- **중복 및 데드코드 정리**: `model.ChannelKey`, `util.DefaultNow`, `doJSON` 재사용, `favorites-api.js` 공통 요청 헬퍼 추출, 미사용 `DB.QueryChannelFirstSeen` 및 `Worker.StartCollectOnce` 제거를 완료했다.

## v3.0.2. 2026-12-17.

- **새로고침(`multipart/form-data`) 및 수집 상태 반영 버그 수정**: `refresh.js`가 `FormData`로 전송하는 새로고침 요청을 `parseRequestForm`으로 정상 파싱해 CSRF 검증 실패(`400`)를 해결하고, `StartCollectOnce`로 수집 시작 직후 `isRefreshing` 상태를 즉시 반영하도록 수정했다.
- **레이어드 패키지 구조 개편**: 기존 도메인 패키지를 Go 표준 레이어드 구조(`internal/{config,handler,service,repository,model}`, `pkg/{apperr,util}`, `configs/`, `test/fixtures/`)로 정리하고 `Dockerfile`·`.dockerignore`·`.gitignore`를 갱신했다.

## v3.0.1. 2026-12-16.

- **프로덕션 Go 코드 다이어트 (-50.0%)**: 프로덕션 Go 코드를 5,318줄(26파일)에서 2,658줄(7파일)로 축소하고, C# 마이그레이션 잔재인 과분할 패키지(`live`+`collection`+`status`, `chzzk`+`soop`), 빈 스토어 래퍼(`FavoriteStore`/`ChatCountStore`/`FavoriteCatalog`), 1회성 ViewModel 구조체, `appsettings.json` 포인터 DTO 보일러플레이트를 정리했다.
- **안티패턴 및 중첩 정리**: SQLite 매 쿼리 `sql.Open`/`Close` 반복을 단일 연결 풀(`SetMaxOpenConns(1)`, `busy_timeout = 5000`)로 전환하고, 세션 쿠키 AES-GCM cipher를 서버 초기화 시 1회 생성하도록 변경했다. `handleRecap`, `connectAndRead`, `ParseChatFrame`, `CollectOnce` 등의 깊은 중첩을 평탄화했다.

## v3.0.0. 2026-12-16.

- **Go 백엔드 전면 재작성 및 C# 코드 제거**: 기존 ASP.NET Core(.NET 10) 백엔드를 Go 단일 바이너리(`net/http`, `html/template`, `modernc.org/sqlite`, `coder/websocket`)로 전환하고, 기존 API 스펙·환경변수(`RAIDER__*`)·SQLite 스키마·프론트엔드 DOM 계약을 그대로 유지했다.
- **이미지·메모리 경량화 (`FROM scratch`)**: 정적 바이너리(`CGO_ENABLED=0`, `TARGETARCH` 멀티아키텍처 지원, `GOMEMLIMIT=96MiB`)와 `scratch` 베이스 이미지로 컨테이너 크기를 `193MB` → `20.5MB`(-89.4%), 실사용(CHZZK+SOOP 수집 완료 상태) 메모리를 `216.4MiB` → `34.79MiB`(-83.9%)로 줄였다.
- **보안 및 운영 안정성 강화**: 공통 보안 응답 헤더(`X-Content-Type-Options`, `Referrer-Policy`, `X-Frame-Options`), 카테고리 JSON 요청 본문 `4KB` 제한(`413`), 루프백/사설 프록시 기반 `X-Forwarded-Proto` 검증, 정적 디렉터리 리스팅 차단(`404`), HTTP 서버 타임아웃(`ReadTimeout`/`WriteTimeout`/`IdleTimeout`)을 적용했다.
- **호환 CLI 및 CI/CD 전환**: `--healthcheck`, `--init-data` 내장 명령과 `VERSION`(`3.0.0`) 기반 GitHub Actions(`gofmt`, `go vet`, `go test -race`, `go build`, Docker publish) 및 Dependabot(`gomod` + `docker`)을 적용했다.

## v2.5.1. 2026-12-09.

- **컨테이너 경량화 (Chiseled Distroless + 단일 RID Publish)**: 런타임 베이스를 `mcr.microsoft.com/dotnet/aspnet:10.0-noble-chiseled`(digest 고정)으로 전환하고, `linux-x64` 단일 RID(`--no-self-contained`, 심볼/개발 설정 제외)로 게시해 불필요한 크로스 플랫폼 SQLite 바이너리(67MB)와 OS 레이어를 제거했다(`docker images` 465MB → 192MB, virtual 327MB → 133MB). `.dockerignore`를 보강하고 `.github/dependabot.yml`로 베이스 이미지 digest 주간 갱신을 추가했다.
- **헬스 체크 개선**: `/health/live`, `/health/ready`를 ASP.NET Core Health Checks 기반(`Cache-Control: no-store`, 구조화 JSON)으로 전환해 프로세스 종료 상태, `StoreGate`, SQLite `SELECT 1;` 응답성, 플랫폼 수집 준비 상태를 검증한다. `Dockerfile`의 `bash /dev/tcp` 검사를 내장 exec-form 프로브(`dotnet Raider.Web.dll --healthcheck`)로 교체했다.
- **Chiseled 호환성**: 시스템 `tzdata`가 없는 환경에서도 동작하도록 `SeoulCalendar.Zone`에 고정 UTC+9(`Asia/Seoul`) fallback을 통합하고, `docker-compose.yml`의 `raider-data-init`이 쉘 없이 내장 `--init-data /data` 명령으로 권한을 초기화하도록 변경했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 169개 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |
| 컨테이너 검증 | Chiseled 이미지 로컬 빌드 및 `--read-only`/non-root 런타임, `--init-data`, `--healthcheck`, `/health/live`, `/health/ready`, `/`, `/status`, `/recap`, `SIGTERM` 종료 통과. |

## v2.5.0. 2026-12-05.

- **SQLite `chat_day_counts` 스키마 최적화**: `chat_channels`·`chat_senders` surrogate `INTEGER` 매핑 테이블, `WITHOUT ROWID` 복합 PK `(channel_id, sender_id, date_ymd)`, `idx_chat_day_counts_sender` 보조 인덱스를 적용해 중복 저장과 Full Scan을 제거했다.
- **동시성 및 저장소 관리**: `WAL` 저널 모드, `auto_vacuum = INCREMENTAL`, `busy_timeout = 5000`을 적용하고, `AddChatCountsAsync`를 단일 트랜잭션 Prepared Statement `ON CONFLICT DO UPDATE`로, `ListFirstSeenAsync`를 SQLite 내부 `GROUP BY` 스트리밍 집계로 전환했다.
- **로그인 시청자 자동 추적 및 선택적 보관 기간**: 치지직 OAuth 로그인 또는 `/recap` 접속 시 `tracked_viewers`에 본인 계정을 자동 등록해 등록된 시청자의 채팅만 집계하며, `Raider:Chat:RetentionDays`(기본 `null`, 무기한 보관) 설정 시 일 1회 일별 청크 삭제와 `incremental_vacuum`을 수행한다.
- **무손실 마이그레이션 스크립트**: `scripts/migrate_chat_counts.py`를 추가해 원본 백업, `PRAGMA integrity_check`, `--sender-ids` 필터링, 5단계 정합성 검증을 지원한다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 168개 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |

## v2.4.9. 2026-12-04.

- **계약 테스트 및 린트 강제**: 아키텍처 의존 경계, 플랫폼 DTO 은닉, 금지 타입 접미사, `async`/`Async` 명명, 금지 패키지, 단일 CSS·다크 토큰·외부 폰트 CDN 금지, `Dockerfile`/`docker-compose.yml` 보안 제한, 홈 필터 쿼리 파라미터의 헤더 새로고침 폼 보존, `.editorconfig`(`EnforceCodeStyleInBuild`, `IDE1006`)을 기계적 검사로 전환했다.
- **에이전트 지침 정리**: 코드·린트·테스트와 중복되거나 실제 코드와 어긋난 산문(`.agent/PLAN.md`, `ENGINEERING.md`, `DESIGN.md`, `DEPLOYMENT.md`, `plans/*.md`)을 제거하고, 3×3 블라인드 제거 평가와 21건 변이 테스트를 거쳐 최소 루트 지침([AGENTS.md](.agent/AGENTS.md))만 유지했다.
- 앱 런타임 동작, 수집, SQLite 스키마, 화면 UI는 v2.4.8과 같다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 158개 통과 (계약 테스트 13개 포함). 변이 테스트 21/21 killed. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |

## v2.4.8. 2026-11-15.

`v2.4.7` 태그는 `8a38276`에 있다. `ubuntu-latest`가 Ubuntu 26.04가 된 뒤 Playwright 1.60.0이 Chromium 의존성을 설치하지 못해 이미지 게시가 실행되지 않았다. 그 태그는 옮기지 않는다. 검증 잡은 `ubuntu-24.04`에서 돈다.

화면 변경은 v2.4.7과 같다.

- **화면 기반**: 다크 전용은 유지한다. 글자 크기는 rem이고 페이지 높이는 dvh다. 홈, 리캡, 상태는 다크 `color-scheme`과 본문 건너뛰기를 가진다.
- **방송 카드**: 제목 링크 하나가 썸네일까지 눌린다. 태그와 즐겨찾기 별은 그 위에 남는다. `fetchpriority="high"`는 페이지당 하나다.
- **검색**: `search`와 보이는 라벨을 둔다. 플레이스홀더는 그대로다.
- **카테고리**: 브라우저 `prompt` 대신 `dialog`다. 빈 이름과 중복은 저장하지 않는다.
- **즐겨찾기 서랍**: 모바일에서 열릴 때만 대화상자로 읽히고 포커스가 안으로 간다. 넓은 화면의 사이드바는 그대로다.
- **오늘의 픽**: 배치와 넘김은 그대로다. 사용자가 넘길 때만 순서를 읽어 준다.
- 수집, SQLite, 채팅 워커, `/health/live`, `/health/ready`, 즐겨찾기 API, 헤더 링크 수, 열 수는 바꾸지 않았다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 145개 통과. 이 환경에 Playwright Chromium이 없어 그 테스트는 로컬에서 실행하지 않았다. 게시 워크플로의 검증 잡이 Chromium 테스트를 실행한다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build -warnaserror` 경고 0. |
| 브라우저 | 1440px에서 썸네일 한가운데는 제목 링크, 태그는 태그 링크, 별은 즐겨찾기 버튼이었다. `fetchpriority="high"`는 1개였고 가로 스크롤은 없었다. 390px는 1열이고 서랍은 열릴 때 dialog이며 Escape와 배경 닫기 뒤 열기 버튼으로 포커스가 돌아왔다. |

## v2.4.7. 2026-11-15.

- **화면 기반**: 다크 전용은 유지한다. 글자 크기는 rem이고 페이지 높이는 dvh다. 홈, 리캡, 상태는 다크 `color-scheme`과 본문 건너뛰기를 가진다.
- **방송 카드**: 제목 링크 하나가 썸네일까지 눌린다. 태그와 즐겨찾기 별은 그 위에 남는다. `fetchpriority="high"`는 페이지당 하나다.
- **검색**: `search`와 보이는 라벨을 둔다. 플레이스홀더는 그대로다.
- **카테고리**: 브라우저 `prompt` 대신 `dialog`다. 빈 이름과 중복은 저장하지 않는다.
- **즐겨찾기 서랍**: 모바일에서 열릴 때만 대화상자로 읽히고 포커스가 안으로 간다. 넓은 화면의 사이드바는 그대로다.
- **오늘의 픽**: 배치와 넘김은 그대로다. 사용자가 넘길 때만 순서를 읽어 준다.
- 수집, SQLite, 채팅 워커, `/health/live`, `/health/ready`, 즐겨찾기 API, 헤더 링크 수, 열 수는 바꾸지 않았다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 145개 통과. 이 환경에 Playwright Chromium이 없어 그 테스트는 로컬에서 실행하지 않았다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build -warnaserror` 경고 0. |
| 브라우저 | 1440px에서 썸네일 한가운데는 제목 링크, 태그는 태그 링크, 별은 즐겨찾기 버튼이었다. `fetchpriority="high"`는 1개였고 가로 스크롤은 없었다. 검색 “봉준”과 태그 링크는 필터로 남았다. 카테고리 대화상자는 빈 이름, 공백, 중복, 취소, Escape에서 저장하지 않았다. 390px는 1열이고 서랍은 열릴 때 dialog이며 Escape와 배경 닫기 뒤 열기 버튼으로 포커스가 돌아왔다. 리캡과 상태의 건너뛰기 링크는 제목으로 이동했다. 리캡은 로그인하지 않아 표는 렌더되지 않았다. |

## v2.4.6. 2026-10-07.

`v2.4.5` 태그는 `8cb9a9c`에 있다. 그 커밋의 프로젝트 버전은 `2.4.4`이고 이미지 게시 워크플로는 실행되지 않았다. 그 태그는 옮기지 않는다.

- **SQLite**: 즐겨찾기와 채팅 건수는 EF Core로 읽고 쓴다. 작업마다 컨텍스트를 빌리고 반환한다. SQLite 연결 풀은 꺼 둔다. 홈 p95 기준은 100ms다. 스키마와 파일 경로는 그대로다.
- **즐겨찾기 링크**: 행을 누르면 새 탭으로 연다. 라이브이거나 직전 방송 주소가 있으면 그 시청 주소다. 없으면 CHZZK는 `https://chzzk.naver.com/live/{channelId}`, SOOP는 `https://www.sooplive.com/station/{channelId}`다. 드래그하면 열리지 않는다. 라이브 행은 오늘의 픽에 그 방송이 있으면 큰 카드로 올린다.
- **새로고침**: 플랫폼 수집이 진행 중이면 즐겨찾기는 마지막에 확정된 상태와 링크를 유지한다. 수집이 끝나면 그 결과로만 바뀐다. 수집이 실패로 끝나거나 마지막 성공이 20분을 넘기면 `상태 확인 지연`이다. 한 번도 성공한 적이 없어도 그 문구다. 메인 방송 타일은 수집 중간 목록으로 갱신된다.
- **여백**: 데스크톱 즐겨찾기 가로는 240px다. 열 수는 375px 1열, 1280px 4열, 1920px 6열 그대로다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 145개 통과. 이 환경에 Playwright Chromium이 없어 그 테스트는 로컬에서 실행하지 않았다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |
| 브라우저 | 1440px에서 즐겨찾기 가로는 240px이고 가로 스크롤은 없었다. 즐겨찾기 행은 새 탭으로 `https://chzzk.naver.com/live/channel-short`를 열었다. 390px와 375px는 1열이고 즐겨찾기 서랍은 열리고 닫혔다. 리캡과 상태는 열렸다. 수집을 끈 첫 화면의 즐겨찾기는 `상태 확인 지연`이었다. |

## v2.4.4. 2026-10-05.

- **여백**: 홈에서 화면 가장자리와 즐겨찾기 패널 사이를 줄인다. 왼쪽, 상단 바 아래, 화면 아래가 8px다. 상단 바 높이는 64px다.
- 수집, SQLite 스키마, 채팅 워커, `/health/live`, `/health/ready`, 즐겨찾기 API 응답, 오늘의 픽, 방송 타일 내용, 열 수는 바꾸지 않았다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 144개 통과. 이 환경에 Playwright Chromium이 없어 그 테스트는 로컬에서 실행하지 않았다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |
| 브라우저 | 1440px에서 즐겨찾기 패널은 왼쪽 8px, 상단 바 아래 8px, 화면 아래 7px였다. 가로 스크롤은 없었다. 390px는 좌우 8px, 1열, 즐겨찾기 서랍은 닫혀 있었다. 리캡과 상태는 헤더가 유지되고 가로 스크롤이 없었다. |

## v2.4.3. 2026-10-05.

- **방송 타일**: 제목 칸을 썸네일 아래로 빼지 않는다. 16:9 화면이 카드 전체다. 왼쪽 위는 LIVE와 시청자 수, 오른쪽 위는 즐겨찾기 별, 아래 그라데이션에는 플랫폼, 방송인 이름, 제목 한 줄, 태그다.
- 수집, SQLite 스키마, 채팅 워커, `/health/live`, `/health/ready`, 즐겨찾기 API 응답, 오늘의 픽 배치, 열 수는 바꾸지 않았다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 144개 통과. 이 환경에 Playwright Chromium이 없어 그 테스트는 로컬에서 실행하지 않았다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |
| 브라우저 | 1440px에서 한 줄 4장, 카드 높이 150px, 썸네일 148px이라 제목 칸이 아래로 늘지 않았다. 120장 모두 캡션이 카드 안에 있었다. 즐겨찾기 별은 너비 44px이고 카드 오른쪽 끝에서 1px이며 태그와 겹치지 않았다. 390px는 1열, 즐겨찾기 서랍은 닫혀 있었고 가로 스크롤은 없었다. |

## v2.4.2. 2026-10-05.

- **오늘의 픽**: 라이브 즐겨찾기에서 새로고침마다 최대 10장을 고른다. 다섯 장 이상이면 큰 카드 하나와 오른쪽 작은 카드 넷만 보인다. 작은 카드는 위가 1·2, 아래가 3·4다. 이전·다음은 그 10장을 유지한 채 한 칸씩 돌려, 작은 카드 하나를 크게 올리고 숨겨 둔 카드 하나를 오른쪽 아래로 들인다. 사이드바의 라이브 행도 그 10장 안의 방송을 큰 칸으로 올린다. 다섯 장 미만은 같은 크기 칸으로 둔다.
- **즐겨찾기 사이드바**: 안쪽 여백과 본문과의 간격을 줄이고, 반투명 유리 면으로 바꾼다. 방송 타일과 오늘의 픽 카드는 불투명하다.
- 수집, SQLite 스키마, 채팅 워커, `/health/live`, `/health/ready`, 즐겨찾기 API 응답은 바꾸지 않았다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 144개 통과. 이 환경에 Playwright Chromium이 없어 그 테스트는 로컬에서 실행하지 않았다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |
| 브라우저 | 1440px에서 보이는 카드는 5장이고 그 아래 줄은 없었다. 큰 카드는 541×318, 작은 카드는 271×153이며 위 1·2, 아래 3·4였다. 다음은 같은 10명 안에서 큰 카드를 다음 장으로 바꿨고, 이전은 되돌렸다. 사이드바에서 숨겨 둔 10번째를 누르면 그 방송이 큰 칸이 됐다. 390px에서는 큰 카드가 위에 있고 작은 넷이 2열이며, 즐겨찾기 서랍은 닫힌 상태였다. 확인에 쓴 즐겨찾기는 삭제했고 `/api/favorites`는 `[]`였다. |

## v2.4.1. 2026-10-05.

- **방송 타일**: 넓은 화면에서 한 줄에 더 보여 준다. 1280px부터 4열, 1600px부터 5열, 1920px부터 6열이다. 375px 1열, 480–767px 2열, 1100px 3열은 그대로다.
- **오늘의 픽**: 썸네일을 칸에 맞춰 자르지 않는다. 16:9 전체를 보여주고, 가로는 최대 640px, 세로는 최대 360px이다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 138개 통과. 이 환경에 Playwright Chromium이 없어 그 2개는 로컬에서 실행하지 않았다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |
| 브라우저 | 열 수는 375에서 1, 600에서 2, 1099에서 2, 1100에서 3, 1280에서 4, 1440에서 4, 1600에서 5, 1920에서 6이었다. 가로 스크롤은 없었다. 피처드 원본 480×270은 1440px 화면에서 640×360으로 비율이 유지됐다. 390px에서는 340×191이었다. |

## v2.4.0. 2026-10-05.

- **화면**: 홈, 리캡, 상태를 코랄 다크 레이아웃으로 맞춘다. 가운데 알약에서 라이브, 리캡, 상태로 이동한다.
- **오늘의 픽**: 현재 스냅샷의 라이브 즐겨찾기 가운데 시청자가 가장 많은 방송을 보여 준다. 이전, 다음, 점, 다른 라이브, 사이드바의 라이브 행을 누를 때만 바뀐다. 라이브 즐겨찾기가 없으면 그 구역은 나오지 않는다.
- **리캡**: 채널 비중, 최근 6개월 막대, 바로 이전 달이 있을 때의 증감, 본진 방송이 있던 최근 7일 칸을 더한다. 배지와 연속 출석 계산은 그대로다.
- **스크립트**: 홈은 `type="module"` 스크립트 하나만 불러온다. `var`와 인라인 스크립트는 뺐다. 리캡과 상태는 이 스크립트를 불러오지 않는다.
- 수집, SQLite 스키마, 채팅 워커, `/health/live`, `/health/ready`, 즐겨찾기 API 응답은 바꾸지 않았다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 138개 통과. 이 환경에 Playwright Chromium이 없어 그 2개는 실행하지 않았다. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0. |
| 브라우저 | 로컬 Brave에서 검색, CHZZK·SOOP·즐겨찾기·태그·카테고리 필터, 칩 해제, 초기화, 태그 서랍 유지, 즐겨찾기 추가와 삭제, 카테고리 추가와 드래그, 사이드바 접기, 390px 서랍의 열기·배경 닫기·Escape, 피처드 이전·다음·점·다른 라이브·사이드바 행을 확인했다. 즐겨찾기 라이브가 없으면 피처드가 없다. 가로 스크롤은 375, 390, 600, 1099, 1100, 1440에서 없었다. 방송 그리드는 375에서 1열, 600과 1099에서 2열, 1100에서 3열이다. 리캡은 로그아웃 상태의 `/auth/chzzk` 링크를 확인했다. 로그인 세션이 없어 로그인 후 수치는 보지 못했다. 상태는 가동, 메모리, 두 플랫폼, 채팅, 저장, 빈 경고를 확인했다. 메모리 한도는 없어 그 칸이 빠졌다. 경고가 있는 상태는 이 실행에 나오지 않았다. `/health/live`와 `/health/ready`는 200이다. 비교 이미지는 `images/v2.4-ui/`에 있다. |

## v2.3.0. 2026-10-04.

- **서버 상태**: `/status`에서 가동 시간, 작업 메모리, 유한한 cgroup 메모리 한도, CHZZK·SOOP 마지막 수집, 채팅 소켓, SQLite와 키 디렉터리, 최근 경고를 본다. 홈과 리캡 헤더의 `상태`로 들어간다.
- 수집 카드는 기존 약 10분 주기 스냅샷이다. 이 페이지를 연다고 CHZZK나 SOOP에 상태 확인 요청을 보내지 않는다. 실패해도 이전 성공 목록을 유지하고, 성공 후 20분이 지나면 오래됨으로 표시한다.
- `/health/live`는 프로세스가 응답하는지만 보고, `/health/ready`는 양쪽 플랫폼의 첫 수집 시도가 끝났는지만 본다. 컨테이너가 죽으면 `/status`도 열리지 않는다.
- 최근 경고는 플랫폼, 동작, 오류 종류, 시각만 최신순으로 남긴다. 토큰, 쿠키, 예외 문장, Docker 로그, 호스트 CPU는 넣지 않는다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 135개 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | C# 경고 0. 이 환경의 NuGet 감사 캐시 권한으로 `NU1900`이 발생할 수 있다. |
| 브라우저 | 로컬에서 홈의 `상태`로 `/status`에 들어가고, 리캡을 거쳐 다시 `/status`로 돌아왔다. 데스크톱과 390px에서 가로 스크롤이 없다. Playwright 홈 테스트는 이 환경에서 실행하지 않았다. |

## v2.2.2. 2026-10-04.

- **채팅 건수 배치**: 소켓으로 받은 CHZZK 채팅 건수를 채널, 발신자, KST 날짜별로 메모리에 모으고, 15초마다와 정상 종료 시에 짧은 트랜잭션 한 번으로 SQLite에 더한다. 채팅 한 줄마다 공용 즐겨찾기 DB를 커밋하지 않는다. 연결 풀과 WAL은 넣지 않았다.
- 프로세스가 강제 종료되면 아직 쓰지 않은 최대 약 15초 건수를 잃을 수 있다. 리캡은 페이지를 열 때 DB를 읽으므로 최대 15초 늦게 보일 수 있다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 129개 통과. |
| 빌드 | C# 경고 0. 이 환경의 NuGet 감사 캐시 권한으로 `NU1900`이 발생할 수 있다. |

## v2.2.1. 2026-09-21.

- **운영 500 수정**: 쿠키 암호화 키를 SQLite와 같은 `/data/dp-keys`에 저장한다. 채팅 건수 SQLite와는 별개다. Traefik `X-Forwarded-Proto`를 반영한다. 채팅 워커 예외가 프로세스를 끄지 않는다. 치지직 토큰 교환이 네트워크/DNS로 실패해도 500 대신 로그인 실패 화면으로 돌아간다.
- **컨테이너 DNS**: Tailscale 검색 도메인을 피하기 위해 `8.8.8.8`/`1.1.1.1`과 IPv6 비활성(`DOTNET_SYSTEM_NET_DISABLEIPV6`)을 Compose에 넣는다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 125개 통과. |
| 원인 | `/auth/chzzk` 503 다음에 env를 넣고 재생성하자 전 페이지 500. 쿠키 인증이 쓰기 불가 경로에 키를 만들려 한 것으로 본다. |

## v2.2.0. 2026-09-18.

- **CHZZK 채팅 리캡**: 치지직 OAuth로 로그인한 이용자를 위해 즐겨찾기 CHZZK 라이브 방송의 채팅을 읽기 전용 소켓으로 수집해 날짜 건수와 방송일을 SQLite에 저장하고 `/recap`에서 리캡 통계를 제공한다.
- **개인 통계 및 뱃지**: 본진 비율과 채널명, 총 채팅, 활동 채널 수, 활동 일수, 뱃지(개근·고인물·일편단심·메뚜기), 최장 연속 출석, 월별 채팅 수, 채널별 내 채팅 건수와 개근율을 표시한다.
- **격리 및 개인정보 보호**: 채팅 본문, 후원 금액, VOD 채팅은 저장하지 않으며, 피라미드 순위 및 전 이용자 대비 백분위는 제공하지 않는다. 채팅 소켓 또는 리캡 오류는 홈 라이브 수집에 전파되지 않는다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 125개 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 및 경고 | C# 경고 0개. 이 환경의 NuGet 감사 캐시 권한으로 `NU1900`이 발생할 수 있다. |
| Playwright | 이 환경에 Chromium이 없어 브라우저 테스트는 실행하지 않았다. |
| 로컬 로그인 | 치지직 OAuth로 `/recap` 세션 확인. 과거 채팅은 모으지 않으며 즐겨찾기 CHZZK 라이브만 이후 집계한다. |
| Playwright | 로컬 환경에 Chromium 브라우저 바이너리가 없어 CI에서 실행. |

## v2.1.2. 2026-09-14.

- **부분 HTML 갱신 후 썸네일**: 수집 완료 폴링과 수동 새로고침이 `DOMParser`로 끼워 넣은 `<img>`는 브라우저가 요청을 시작하지 않는 경우가 있다. 삽입 직후 `src`를 다시 넣어 로드를 재시작한다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 원인 | 첫 방문 시 스냅샷이 준비되면 그리드를 fetch HTML로 교체한다. 그 경로의 이미지가 빈 칸으로 남고, 전체 새로고침 후에야 보인다. |
| Playwright | 브라우저 픽스처 이미지가 SVG라 decode 계약은 CI에 넣지 않았다. 수정은 `refresh.js`의 `src` 재지정. |

## v2.1.1. 2026-09-14.

- **문서**: `AGENTS.md`, `DEPLOYMENT.md`의 현재 버전과 Compose 이미지 태그를 `v2.1.1`에 맞춘다.
- **첫 화면 썸네일**: 홈 그리드 앞 8장은 `loading=eager`와 `fetchpriority=high`로 즉시 요청하고, 나머지는 기존처럼 `lazy`다. 플랫폼 CDN 자체 지연(수 초~수십 초)은 앱이 줄이지 못한다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 운영 홈 HTML | `https://raider.astral-ataraxia.com/` 약 86ms, 200. |
| 썸네일 URL | CHZZK Akamai `image_480.jpg`와 SOOP `liveimg.sooplive.com`을 브라우저가 직접 요청. 같은 8장 중 30ms~21s. |
| 자동 테스트 | 첫 8장 eager / 이후 lazy 계약을 포함. |

## v2.1.0. 2026-09-14.

- **코드 다이어트**: 수집 HTTP 오류 매핑, 즐겨찾기 쓰기 가드, 워커 등록을 공유하고 `IProgressiveLiveSource`와 미사용 Options `Validate`/`ToString`을 제거했다. SOOP 페이지 수집은 DOP=1 Parallel 대신 순차 `for`다.
- **즐겨찾기 드롭**: 스트리머를 커스텀 카테고리에 놓아도 그 카테고리가 localStorage `customCategories`에서 지워지지 않는다.
- **스냅샷 부분 갱신**: `ApplyPartial`이 더 오래된 시각의 부분 결과로 최신 성공 스냅샷을 덮지 않는다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 94개 통과. 스냅샷 stale partial 회귀를 포함. |
| 즐겨찾기 드롭 | 배포 전 소스 루프에서 splice 제거 확인. 라이브 사이트는 이 태그 배포 전이라 구코드를 서빙했다. |
| Playwright | 이 환경에 Chromium이 없어 브라우저 테스트는 실행하지 않았다. |

## v2.0.1. 2026-09-06.

- **플랫폼 키 누락 격리**: CHZZK 또는 SOOP 인증 설정이 없어도 프로세스가 시작된다. 키가 없는 플랫폼만 Configuration 오류로 화면에 표시하고, 키가 있는 플랫폼 수집과 HTTP 응답은 계속한다.
- **화면 안내**: 한쪽만 빠지면 `CHZZK API 키가 설정되지 않았습니다` 같은 배너와 나머지 플랫폼 타일을 함께 보여준다. 둘 다 없으면 재시도 문구 대신 키 미설정을 표시한다.
- **수집 계약**: 클라이언트 생성자에서 키를 검사해 기동을 중단하지 않는다. 수집 시점에 키가 없으면 HTTP 호출 없이 Configuration 오류를 게시한다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | Playwright 제외 `dotnet test` 93개 통과. 기동, 수집 Configuration 오류, 홈 화면 배너 계약을 포함. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror`에서 C# 경고 0개. 이 환경의 NuGet 감사 캐시 권한으로 `NU1900`이 발생할 수 있다. |
| Playwright | 이 환경에 Chromium이 없어 브라우저 테스트는 실행하지 않았다. |

## v2.0.0. 2026-08-30.

- **SOOP 공식 API 전환**: 기존 공개 웹 JSON 수집을 SOOP Developers 공식 `broad/list` API로 교체했다. 운영 설정의 `Raider:Soop:ClientId` 또는 `RAIDER__SOOP__CLIENTID`가 필요하다.
- **SOOP 카테고리 API 연동**: 공식 `broad/category/list` 응답을 재귀적으로 읽어 카테고리 이름을 공통 태그로 제공한다. 카테고리 메타데이터가 일시적으로 실패해도 방송 수집 자체는 계속한다.
- **시청자 수 계약 결정**: 공식 응답의 `total_view_cnt`를 공통 모델의 현재 시청자 수로 매핑한다.
- **즐겨찾기 호환성 유지**: 기존과 동일하게 SOOP `broad_no`를 `channel_id`로 사용한다. SQLite 즐겨찾기 파일 경로와 테이블 구조는 변경하지 않으며, 구버전 파일에 `category`가 없을 때만 기존 행을 보존한 채 컬럼을 추가한다.
- **배포 버전 상향**: 공식 API 인증과 응답 계약 전환을 포함하는 큰 내부 호환성 변경으로 프로젝트 버전을 `2.0.0`으로 올렸다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 실제 일반 runtime 기동 | 시스템 `Microsoft.AspNetCore.App 10.0.11`에서 SOOP 공식 API 수집 성공, 1,391개 방송 확인. |
| 실제 앱 HTTP | `/health/live` 200, SOOP 홈 200, 재생 링크 120개와 카테고리 태그 링크 렌더링 확인. |
| 실제 필터 | SOOP 카테고리 필터 요청 200 및 결과 화면 렌더링 확인. |
| Chzzk 격리 | 검증 프로세스에서 Chzzk 수집을 비활성화하고 SOOP 요청만 확인. |
| 자동 테스트 | `dotnet test` 88개 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes --no-restore` 통과. |
| 빌드 | `dotnet build --no-restore -warnaserror` 경고 0개, 오류 0개. |

## v1.3.11. 2026-07-12.

- **SOOP 일시 네트워크 장애 복구**: 나머지 페이지를 순차 수집하고, DNS 또는 TCP의 일시 오류가 난 페이지는 최대 3회까지 재시도한다. 한 페이지의 순간 실패로 전체 SOOP 목록을 폐기할 가능성을 낮춘다.
- **운영 원인 확인**: Docker resolver의 외부 DNS 질의 timeout이 SOOP 및 CHZZK의 `Network` 실패와 같은 시각에 반복됨을 확인했다.

## v1.3.10. 2026-07-11.

- **수집 실패 원인 로그**: 수집 재시도와 최종 실패에 내부 예외를 함께 기록해 DNS, TLS, 연결, HTTP 오류를 운영 컨테이너 로그에서 구분할 수 있게 한다.

## v1.3.9. 2026-07-11.

- **운영 수집 timeout 일원화**: CHZZK 5초, SOOP 15초의 HTTP 클라이언트 제한을 제거하고 기존 플랫폼별 전체 수집 timeout 180초만 적용한다. 느린 외부 API를 조기 수집 실패로 오인하지 않는다.
- **회귀 테스트**: 두 플랫폼 HTTP 클라이언트가 별도 timeout 없이 수집 worker의 취소 토큰을 따르는지 고정했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 공개 사이트 재현 | 수동 새로고침에서 CHZZK `Timeout` 11.1초, SOOP `Network` 17.9초를 브라우저 Console과 운영 컨테이너 로그에서 확인. |
| 전체 자동 테스트 | `dotnet test tests\Raider.Web.Tests\Raider.Web.Tests.csproj --no-restore` 86개 통과. |
| 코드 포맷 | `dotnet format tests\Raider.Web.Tests\Raider.Web.Tests.csproj --verify-no-changes --no-restore` 통과. |
| 빌드 | `dotnet build src\Raider.Web\Raider.Web.csproj --no-restore -warnaserror` 경고 0개, 오류 0개. |

## v1.3.8. 2026-07-11.

- **수집 결과 진단**: 플랫폼별 마지막 수집 성공 또는 실패, 전체 소요 시간, 안전한 오류 종류를 상태 API로 제공한다.
- **브라우저 Console 출력**: 수동 새로고침이 완료되면 CHZZK과 SOOP의 수집 결과를 각각 한 줄로 출력해 지연 또는 실패한 API를 즉시 구분할 수 있다.
- **실제 Compose 검증**: 운영용 CHZZK 인증정보를 주입한 Docker Compose에서 초기 수집과 수동 새로고침 수집이 두 플랫폼 모두 성공함을 확인했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 전체 자동 테스트 | `dotnet test tests\Raider.Web.Tests\Raider.Web.Tests.csproj --no-restore` 85개 통과. |
| 초기 컨테이너 수집 | CHZZK 3,856개 약 3.99초, SOOP 3,118개 약 1.31초에 성공. |
| 수동 새로고침 수집 | CHZZK 3,870개 약 5.35초, SOOP 3,137개 약 0.90초에 성공. |

## v1.3.7. 2026-07-03.

- **SOOP 운영 timeout 확대**: 운영 서버에서 SOOP 공개 웹 JSON 페이지 일부가 로컬보다 느리게 응답해 전체 수집이 반복 timeout되는 현상을 확인하고, SOOP 요청 timeout을 15초, 전체 수집 timeout을 180초로 늘렸다.
- **SOOP 설정 회귀 테스트**: SOOP 전체 수집 timeout도 대형 페이지네이션과 느린 운영망을 감당하는 값인지 설정 테스트로 고정했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 설정 테스트 | `dotnet test tests\Raider.Web.Tests\Raider.Web.Tests.csproj --filter CollectionOptionsTests --no-restore` 2개 통과. |

## v1.3.6. 2026-07-03.

- **CHZZK 수집 timeout 확대**: 운영에서 CHZZK 전체 라이브 규모가 6천 개 이상으로 커지며 20개 단위 순차 페이지 수집이 60초 제한에 걸릴 수 있어, CHZZK 전체 수집 timeout을 180초로 늘렸다.
- **운영 기본값 회귀 테스트**: CHZZK 수집 timeout이 대형 페이지네이션 규모를 감당하는지 설정 테스트로 고정했다.
- **SOOP 병렬 테스트 안정화**: 병렬 수집 테스트의 최대 동시성 관측값을 원자적으로 갱신해 테스트 race를 제거했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 설정 테스트 | `dotnet test tests\Raider.Web.Tests\Raider.Web.Tests.csproj --filter CollectionOptionsTests --no-restore` 1개 통과. |
| SOOP 병렬 테스트 반복 | `dotnet test tests\Raider.Web.Tests\Raider.Web.Tests.csproj --filter FullyQualifiedName~SoopClientTests.PublishesFirstPageAndFetchesRemainingPagesConcurrently --no-restore` 10회 통과. |
| 전체 자동 테스트 | `dotnet test tests\Raider.Web.Tests\Raider.Web.Tests.csproj --no-restore` 83개 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |

## v1.3.5. 2026-06-28.

- **부분 새로고침 전환**: 수집 완료 감지 시 `window.location.reload()`로 전체 문서를 다시 불러오던 흐름을 제거하고, 현재 HTML을 fetch한 뒤 헤더 상태, 통계, 라이브 결과 영역만 교체하도록 바꿨다.
- **새로고침 버튼 UX 개선**: 앱 내부 새로고침 버튼 제출을 fetch 기반으로 처리해 URL과 사이드바 상태를 유지하면서 수집 진행 상태와 완료 결과를 반영한다.
- **즐겨찾기 재바인딩 안정화**: 라이브 카드 영역이 부분 교체된 뒤에도 즐겨찾기 버튼 상태와 클릭 핸들러가 다시 적용되도록 `favorites.js`에 공개 refresh hook과 중복 방지 바인딩을 추가했다.
- **배포 태그 정리**: 패키지 버전, README, 운영 문서, favicon 캐시 파라미터를 `v1.3.5` 기준으로 갱신했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 전체 자동 테스트 | `dotnet test --no-restore` 82개 통과. |
| 빌드 | `dotnet build src\Raider.Web\Raider.Web.csproj --no-restore` 경고 0개, 오류 0개. |
| 실제 브라우저 | 로컬 `http://127.0.0.1:5127/`에서 새로고침 버튼 클릭 후 URL 유지, `data-live-content` 부분 교체, 새로고침 버튼 재등장, 즐겨찾기 버튼 120개 재바인딩 확인. |
| 배포 사이트 관찰 | `https://raider.astral-ataraxia.com/` 첫 로드 대기가 45초 브라우저 제어 타임아웃에 걸릴 정도로 길어 기존 전체 reload UX 문제가 재현됐다. |

## v1.3.4. 2026-06-27.

- **한국 시간 고정 표시**: 홈 화면의 스냅샷 갱신 시각을 서버 또는 컨테이너 로컬 타임존과 무관하게 `Asia/Seoul` 기준 `HH:mm`으로 표시한다.
- **SQLite 전이 취약 패키지 해소**: `SQLitePCLRaw.bundle_e_sqlite3`를 3.0.3으로 명시해 `SQLitePCLRaw.lib.e_sqlite3` 2.1.11의 `NU1903` 취약점 경고를 제거했다.
- **문서 최신화**: README, 제품 계획, 엔지니어링 계약, 디자인 계약, 배포 문서를 `v1.3.4`와 현재 시간 표시 계약 기준으로 정리했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 홈 화면 테스트 | `dotnet test --filter "FullyQualifiedName~HomePageTests"` 10개 통과. |
| 전체 자동 테스트 | `dotnet test` 82개 통과. |
| 취약 패키지 확인 | `dotnet list src/Raider.Web/Raider.Web.csproj package --include-transitive --vulnerable` 취약 패키지 없음. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 및 경고 | `dotnet build --no-restore -warnaserror` 경고 0개, 오류 0개. |
| 공백 검사 | `git diff --check` 통과. |

## v1.3.3. 2026-06-16.

- **빠른 수동 새로고침**: 새로고침 요청이 수집 worker를 즉시 실행하고, CHZZK과 SOOP 모두 첫 페이지 결과를 부분 스냅샷으로 먼저 게시해 인기 방송이 더 빨리 화면에 반영된다.
- **SOOP 수집 병렬화**: SOOP 나머지 페이지를 최대 4개 요청으로 제한해 병렬 수집하고, 페이지 DTO를 오래 보관하지 않고 즉시 공통 `LiveStream`으로 변환한다.
- **부분 갱신 안전성**: 이후 페이지 실패 시 부분 결과를 최종 성공 결과로 확정하지 않고 마지막 완성 스냅샷으로 복구한다.
- **메모리와 로그 정리**: `LiveStream`에서 중복 검색 문자열과 `Uri` 객체 보관을 줄이고, 반복 HTTP client 정보 로그를 억제했다.
- **죽은 CSS 정리와 즐겨찾기 보존**: 사용하지 않는 CSS를 제거하고, 즐겨찾기 반복 등록 시 기존 카테고리를 유지한다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 이전 검증에서 82개 통과. 현재 Windows 로컬에서는 애플리케이션 제어 정책이 테스트 출력 `Raider.Web.dll` 로드를 차단해 재실행 불가. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 및 경고 | `dotnet build --no-restore -warnaserror` 경고 0개, 오류 0개. |
| 공백 검사 | `git diff --check` 통과. |

## v1.3.2. 2026-06-14.

- **즐겨찾기 카테고리 필터**: 메인 화면에서 `[즐겨찾기]` 필터가 켜졌을 때, 즐겨찾기에 속한 고유 카테고리들이 서브 필터 바로 노출되며, 특정 카테고리를 눌러 필터링할 수 있는 기능을 제공한다. 카테고리 필터 선택 상태는 플랫폼, 검색, 페이지네이션과 완벽히 동기화된다.
- **Favicon 캐싱 및 라우팅 해결**: 브라우저 탭에 Favicon이 뜨지 않던 문제를 캐시 방지 파라미터(`?v=1.3.2`) 및 단일 `/favicon.ico` redirect 처리로 완전히 해결하여, 보라색 concentric circle 디자인의 브랜드 마크가 브라우저 탭에 항상 안정적으로 노출되게 했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 로컬에서 73개 테스트 통과 (카테고리 필터링 통합 테스트 추가). |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 및 경고 | `dotnet build --no-restore -warnaserror` 경고 0개, 오류 0개. |
| 실제 브라우저 | 카테고리 필터 선택 시 해당 스트리머만 렌더링 검증, 액티브 카테고리 칩 정상 노출 및 필터 해제 확인, 보라색 동그라미 브랜드 Favicon 탭 정상 렌더링 확인. |

## v1.3.1. 2026-06-14.

- **카테고리 접고 펼치기**: 사이드바 내의 카테고리 헤더를 클릭하여 접거나 펼칠 수 있으며, chevron 아이콘(`▼`/`▶`)으로 접힘 상태를 표시하고 이 상태는 `localStorage`를 통해 영구 보존된다.
- **드래그 앤 드롭 카테고리 이동**: 스트리머 행을 원하는 카테고리로 직접 드래그 앤 드롭하여 소속을 편리하게 옮길 수 있으며, 기존의 인라인 드롭다운을 제거해 UI를 단순화했다.
- **카테고리 순서 재배치**: 카테고리 헤더 자체를 드래그하여 위아래로 순서를 직관적으로 변경할 수 있으며, 이 순서 역시 로컬 브라우저에 저장되어 영구 보존된다.
- **시청자 수 내림차순 정렬**: 각 카테고리 내부의 즐겨찾기 스트리머들을 라이브 시청자 수 내림차순(오프라인은 이름순)으로 자동 정렬했다.
- **새 카테고리 ➕ 추가**: 즐겨찾기 헤더의 ➕ 버튼으로 빈 카테고리를 직관적으로 미리 생성하여 스트리머를 드래그 앤 드롭할 대상을 쉽게 준비할 수 있다.
- **Favicon 탭 렌더링 수정**: 루트 `<svg>`의 width/height 속성을 추가하고, `/favicon.ico` 주소 직접 호출 시에도 올바른 MIME type의 svg 파일로 응답하도록 미들웨어에 라우팅을 추가하여 favicon이 탭에 나타나지 않던 문제를 해결했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 로컬에서 72개 테스트 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 및 경고 | `dotnet build --no-restore -warnaserror` 경고 0개, 오류 0개. |
| 실제 브라우저 | 카테고리 접기/펴기 로컬스토리지 보존, 카테고리 및 스트리머 드래그 앤 드롭 이동 확인, 빈 카테고리 생성 확인, 시청자 순 정렬 확인. |

## v1.3.0. 2026-06-14.

- **즐겨찾기 카테고리 관리**: 즐겨찾는 스트리머를 카테고리별로 분류하여 폴더(📁) 형태로 관리하고, 인라인 드롭다운으로 즉시 다른 카테고리로 변경하거나 새 카테고리를 추가할 수 있는 기능을 추가했다.
- **정보 밀도 개선 및 시청인원 표시**: 사이드바의 즐겨찾기 항목 간격(높이 및 여백)을 좁히고, 라이브 중인 스트리머 우측에 현재 시청자 수를 표시했다.
- **즐겨찾기 전용 검색 필터**: 상단 플랫폼 필터 바에 `[즐겨찾기]` 버튼과 필터 칩을 추가하여 현재 즐겨찾기 등록된 채널들만 필터링하여 볼 수 있도록 하고, 검색어/플랫폼/태그와의 결합 검색을 지원했다.
- **브라우저 Favicon 적용**: Raider 전용 브랜드 로고가 브라우저 탭에 표시되도록 커스텀 SVG Favicon을 등록했다.
- **안전한 스키마 마이그레이션**: SQLite 테이블에 `category` 컬럼을 신설하고 데이터베이스 시작 시 자동 ALTER TABLE 마이그레이션을 지원했다.
- **Playwright E2E 테스트 보강**: 반응형 뷰포트 상태 검사에서의 Flake 현상을 `page.WaitForFunctionAsync`를 도입하여 해결하고 전체 CI 안정성을 다졌다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 로컬에서 72개 테스트 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 및 경고 | `dotnet build --no-restore -warnaserror` 경고 0개, 오류 0개. |
| 실제 브라우저 | 카테고리 추가 및 인라인 이동, 시청인원 배지 노출, 즐겨찾기 필터 결합, SVG Favicon 확인. |

## v1.2.1. 2026-06-14.

- 즐겨찾기 버튼을 더 작은 오른쪽 하단 버튼으로 옮기고 카드 태그와 겹치지 않게 본문 공간을 확보했다.
- Compose가 앱 시작 전에 호스트 데이터 디렉터리 권한을 자동 준비해 기본 Docker 배포에서도 SQLite 즐겨찾기를 쓸 수 있게 했다.
- 실제 Chromium 클릭과 배치 조건, Compose 데이터 초기화 계약을 회귀 테스트로 추가했다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 로컬과 GitHub Actions에서 68개 통과. |
| 코드 포맷 | `dotnet format Raider.slnx --verify-no-changes --no-restore` 통과. |
| 빌드 및 경고 | `dotnet build Raider.slnx --no-restore -warnaserror` 경고 0개, 오류 0개. |
| 실제 브라우저 | 즐겨찾기 추가·삭제·사이드바 반영, 44px 클릭 영역, 태그 비겹침 확인. |
| 컨테이너 게시 | GitHub Actions에서 `1.2.1`, `1.2`, `latest` GHCR 이미지 게시 성공. |

## v1.2.1 이후 운영 정리.

- GitHub Actions가 Node.js 24 런타임을 사용하는 최신 메이저 액션을 사용하도록 갱신했다.
- Traefik 배포에서도 데이터 초기화 서비스와 즐겨찾기 SQLite 경로 설정을 유지하도록 운영 문서를 보강했다.

## v1.2.0. 2026-06-14.

### 제공 기능.

- **서버 공용 즐겨찾기**: 모든 접속 기기가 하나의 방송인 즐겨찾기 목록을 공유하며 `(Platform, ChannelId)`로 중복 없이 저장한다.
- **라이브 상태 사이드바**: 데스크톱 왼쪽 접이식 사이드바와 모바일 드로어에서 즐겨찾기 방송인의 라이브, 오프라인, 상태 확인 지연을 표시한다.
- **호스트 영속 저장소**: SQLite 파일을 서버 호스트 데이터 디렉터리에서 bind mount해 컨테이너 재생성과 이미지 업데이트 뒤에도 유지한다.
- **안전한 변경 API**: 현재 스냅샷에 존재하는 canonical 채널만 추가하며 쓰기 요청에 antiforgery 검증을 적용한다.

### 핵심 결정.

- 사용자 계정과 로그인 없이 개인 서버 전체가 하나의 공용 즐겨찾기 목록을 사용한다.
- 최신 수집 성공 목록에 있으면 라이브, 없으면 오프라인이며 수집 실패 또는 오래된 상태는 상태 확인 지연으로 구분한다.
- 즐겨찾기 DB 초기화와 접근 실패는 라이브 수집과 기본 홈 화면에 전파하지 않는다.
- SQLite 접근에는 `Microsoft.Data.Sqlite`를 직접 사용하고 Entity Framework Core는 도입하지 않는다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 67개 통과. |
| 코드 포맷 | `dotnet format --verify-no-changes` 통과. |
| 빌드 및 경고 | `dotnet build --no-restore -warnaserror` 경고 0개, 오류 0개. |
| 실제 브라우저 | 데스크톱 사이드바 접힘과 모바일 375px 드로어·스크롤 잠금·가로 스크롤 없음 확인. |
| 컨테이너 | 현재 환경에 Docker Compose 플러그인이 없어 bind mount 재생성 검증 미실행. |

## v1.1.1. 2026-06-14.

- 웹 통합 테스트를 실제 CHZZK 인증정보와 백그라운드 수집에서 격리했다.
- GitHub Actions의 깨끗한 환경에서도 합성 인증정보만으로 회귀 테스트를 실행한다.
- GHCR 게시 전에 Playwright Chromium을 설치하고 전체 검증을 실행한다.

## v1.1.0. 2026-06-13.

### 제공 기능.

- **즉시 새로고침**: 마지막 수집 시간 영역에 새로고침 버튼을 제공하며, 비동기 백그라운드 수집 실행 및 실시간 진행 상태 조회(`/api/refresh/status`) API를 통해 수집 완료 시 화면 자동 갱신을 지원한다.
- **2단 컨트롤 뷰**: 플랫폼 필터와 검색창을 상단에, 추천 태그 목록과 드로어를 하단에 분리 구성하여 레이아웃을 간소화하고 가독성을 개선한다.
- **필터 해제/토글**: 이미 활성화된 태그 버튼 재클릭 시 필터가 해제되며, 활성화된 필터 조건(플랫폼, 태그, 검색어)을 개별적으로 닫을 수 있는 활성 필터 칩 영역을 제공한다.
- **인기 태그 드로어**: 기본 8개 추천 태그 외에 최대 30개의 모든 인기 태그를 펼쳐볼 수 있는 아코디언 드로어를 지원한다.
- **방송 카드 내 태그 링크**: 방송 타일의 태그를 클릭 시 해당 태그 필터가 즉시 적용된다.
- **Legibility 및 화면 여백 최적화**: 카드 내 태그들을 투명 배경의 브랜드 색상 텍스트 링크(샵 `#` 기호 제외)로 리스타일링하여 시각적 복잡도를 제거하고, 히어로 영역 및 통계 수치를 슬림화하여 방송 콘텐츠를 더 상단에 노출한다.

### 핵심 결정.

- **비동기 갱신 구조**: 수집 동기 대기로 인한 스레드 블로킹을 배제하고, 백그라운드 스레드에서 수집이 돌도록 유도하며 UI에서 가벼운 JS 폴링으로 갱신을 감지한다.
- **순수 HTML/CSS/Vanilla JS**: 프레임워크나 중대형 외부 라이브러리 없이 2단 토글 및 드로어, 폴링 로직을 구축한다.
- **# 접두사 배제**: 해시태그 디자인을 도입하되 불필요한 '#' 기호를 완전히 제거하고 순수 텍스트 브랜드 색상만으로 단순성을 강화한다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 60개 통과. |
| 코드 포맷 | dotnet format 검사 규칙 완벽 준수. |
| 빌드 및 경고 | 에러 0개, 경고 0개 빌드 성공. |
| 반응형 UI | 데스크톱 2단 구성 및 모바일 수직 스택 반응형 검증 완료. |

## v1.0.0. 2026-06-13.

### 제공 기능.

- CHZZK 공식 Open API와 SOOP 공개 웹 JSON에서 현재 라이브 전체 목록을 독립적으로 수집한다.
- 플랫폼 장애를 격리하고 마지막 정상 목록을 유지하는 불변 메모리 스냅샷을 제공한다.
- 플랫폼, 방송인 이름, 제목, 태그 검색과 필터, 시청자 수 정렬, 서버 측 페이지네이션을 제공한다.
- 반응형 Razor Pages 타일 화면과 수집 상태 화면을 제공한다.
- 비루트, 읽기 전용 루트, 무볼륨 단일 컨테이너 배포를 지원한다.

### 핵심 결정.

- .NET 10과 ASP.NET Core 모듈식 모놀리스를 사용한다.
- 화면 요청은 외부 호출이나 잠금 없이 현재 스냅샷만 읽는다.
- CHZZK은 공식 API를 사용하고 SOOP은 공식 Client ID를 확보할 때까지 공개 웹 JSON을 사용한다.
- 영구 데이터베이스, Redis, 외부 검색 엔진, 프론트엔드 프레임워크를 도입하지 않는다.
- 코드 품질은 적은 개념, 명확한 이름, 직접적인 데이터 흐름을 우선한다.

### 외부 수집 계약.

- CHZZK 공식 API는 최대 페이지 크기 20과 `page.next` cursor를 사용하며 완성된 전체 순회만 반영한다.
- SOOP 공개 JSON은 페이지당 60건이며 현재 시청자 수로 `current_view_cnt`를 사용한다. `total_view_cnt`는 실제 비교에서 현재 시청자 수와 달라 제외했다.
- SOOP 순회는 시청자 수 정렬보다 중복이 적었던 `broad_start` 정렬을 사용한다.
- SOOP 요청은 로그인, API 키, 요청 쿠키 없이 수행한다. 응답이 설정하는 지역 판별 쿠키도 저장하거나 재전송하지 않는다.

### 검증 결과.

| 항목 | 결과 |
| --- | --- |
| 자동 테스트 | 59개 통과. |
| 검색 성능 | 방송 5,000건과 태그 100개 조합 검색 p95 `0.216ms`. |
| 홈 화면 | 실제 수집 중 p95 `35.321ms`, 준비 완료 후 p95 `10.034ms`. |
| 반응형 UI | 1440px 데스크톱 4열과 375px 모바일 1열, 가로 스크롤 없음 Playwright 검증 통과. |
| 컨테이너 | Docker Engine `29.5.2`, 비루트, 읽기 전용, 무볼륨, 재생성 복구 검증 통과. |
| 자원 사용 | 실제 전체 수집 후 메모리 약 `73MB`, 상한 CPU 1·메모리 256MB·PID 128. |
| 외부 수집 | CHZZK과 SOOP 전체 페이지 실제 API 스모크 통과. |
| 보안 | 비밀값, 쿠키, 원본 JSON, 사용자 검색어의 로그와 HTML 비노출 확인. |

### 알려진 운영 위험.

- SOOP 공개 웹 JSON은 비공식 계약이므로 예고 없이 변경되거나 차단될 수 있다.
- 두 플랫폼의 동적 페이지네이션은 한 번의 순회에서 중복이나 누락을 만들 수 있다. 중복은 제거하고 누락은 다음 폴링에서 복구한다.
- 제한 초과 응답은 다음 기본 폴링 주기에 다시 시도하며 현재 `Retry-After` 헤더는 반영하지 않는다.
- 실제 외부 API 스모크 테스트는 자격 증명과 네트워크가 필요하므로 반복 가능한 기본 테스트와 분리한다.

### 완료된 구현 단계.

디자인 승인, 엔지니어링 계약, API 수집 가능성 검증, .NET 기반과 도메인, CHZZK 어댑터, SOOP 어댑터, 수집 오케스트레이션, 웹 UI, 컨테이너 출시 준비를 완료했다. 세부 실행 체크리스트와 일회성 조사 기록은 이 릴리스 기록으로 압축했다.
