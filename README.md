# AlfGoogleSuggestPlus

[![테스트](https://github.com/inchanS/AlfGoogleSuggestPlus/actions/workflows/test-go.yml/badge.svg?branch=main)](https://github.com/inchanS/AlfGoogleSuggestPlus/actions/workflows/test-go.yml)
[![릴리스 빌드](https://github.com/inchanS/AlfGoogleSuggestPlus/actions/workflows/release.yml/badge.svg)](https://github.com/inchanS/AlfGoogleSuggestPlus/actions/workflows/release.yml)
[![GitHub 스타](https://img.shields.io/github/stars/inchanS/AlfGoogleSuggestPlus?style=flat&logo=apachespark)](https://github.com/inchanS/AlfGoogleSuggestPlus/stargazers)
[![누적 다운로드](https://img.shields.io/github/downloads/inchanS/AlfGoogleSuggestPlus/total?logo=github)](https://github.com/inchanS/AlfGoogleSuggestPlus/releases)
[![최신 릴리스](https://img.shields.io/github/v/release/inchanS/AlfGoogleSuggestPlus?logo=rocket)](https://github.com/inchanS/AlfGoogleSuggestPlus/releases/latest)
[![라이선스 MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

AlfNaverSearchPlus를 쓰면서 익숙해진 빠른 자동완성을 Google 검색에서도 쓰고 싶어 만들었습니다. Alfred 공식 [Google Suggest workflow](https://github.com/alfredapp/google-suggest-workflow)는 키워드를 모두 입력한 후 약 0.5\~1초 정도 뒤에 자동완성 목록이 나타나는 불편함이 있었습니다.  
이 워크플로우는 입력한 검색어를 첫 행에 바로 표시하고 Go 바이너리로 추천을 가져옵니다. 같은 검색어를 3분 안에 다시 입력하면 디스크 캐시에서 추천을 읽기에 더 빠른 로딩이 가능합니다.

연결 재사용을 도입하기 전, 같은 Mac에서 `서울 날씨`의 추천을 받아오는 데 걸린 중앙값은 공식 워크플로우 480.5 ms, 이 워크플로우 256.5 ms였고, 캐시 적중 시에는 7.8 ms였습니다. 측정 범위는 프로세스 시작부터 추천 JSON 반환까지입니다. [측정 조건과 결과](#이전-구현의-측정-결과)

Alfred에서 `g`를 입력하고 ↩를 누른 뒤 검색어를 입력하거나, `g 서울 날씨`처럼 바로 입력하면 직접 검색 행과 Google 추천 검색어가 표시됩니다. ↩로 선택한 검색어를 기본 브라우저에서 열고, ⇥로 추천 검색어를 입력창에 채울 수 있습니다.

<img src="images/alfgsp.png" width="600">


## 사용 환경

- **Alfred 5.0 이상 + Powerpack**이 필요합니다. 검색 키워드와 자동 업데이트 설정에는 Alfred 5.0에서 도입된 워크플로우 사용자 설정을 사용합니다. 실제 검색 동작은 Alfred 6에서 확인했습니다. [Alfred 5.0 변경 내역](https://www.alfredapp.com/changelog/v5/)
- **macOS 13 Ventura 이상**이 필요합니다. 현재 패키지에 포함된 Apple Silicon용과 Intel용 실행 파일의 최소 macOS 버전은 모두 13.0입니다.
- **추가 런타임 설치는 필요 없습니다.** 릴리스 패키지에 실행 파일이 포함되어 있어 Python이나 Go를 설치하지 않고 사용할 수 있습니다.

## 설치

1. [최신 릴리스 페이지](https://github.com/inchanS/AlfGoogleSuggestPlus/releases/latest)의 **Assets**에서 `AlfGoogleSuggestPlus.alfredworkflow`를 다운로드합니다.
2. Alfred Powerpack이 설치된 Mac에서 다운로드한 파일을 열고 워크플로우를 가져옵니다.

**Configure Workflow → Search Keyword**에서 기본 키워드 `g`를 바꿀 수 있습니다. 같은 키워드를 쓰는 기존 워크플로우가 있으면 서로 다른 키워드를 지정하세요.

### 📌 ‼️macOS에서 `googlesuggest`를 열 수 없다고 표시될 때

<img src="images/alfgsp-warning.png" width="600">

현재 릴리스의 실행 파일은 ad-hoc 서명으로 배포되며 Apple 공증을 받지 않았습니다. 인터넷에서 받은 패키지를 처음 실행할 때 macOS가 개발자를 확인할 수 없다는 경고를 표시할 수 있습니다. 공식 릴리스에서 받은 파일임을 확인한 경우, 경고에서 **완료**를 누른 뒤 **시스템 설정 → 개인정보 보호 및 보안 → 보안**에서 `googlesuggest`에 대해 **그래도 열기**를 선택하고 Alfred에서 검색을 다시 실행하세요. [Apple의 개별 실행 허용 안내](https://support.apple.com/ko-kr/guide/mac-help/mh40617/mac)

## 업데이트

처음 검색할 때, 이후 마지막 확인에서 **7일이 지난 뒤 처음 검색할 때** GitHub의 최신 정식 릴리스를 확인합니다. 확인을 맡은 프로세스는 검색과 별도로 한 번 실행한 뒤 종료합니다. 네트워크 오류가 발생하면 다음 날 이후 첫 검색에서 재시도합니다.

새 버전이 있으면 검색 목록의 맨 아래(빈 검색어에서는 두 번째 행)에 업데이트 항목이 나타납니다. 항목을 선택하고 ↩를 누르면 최신 릴리스를 다시 확인해 설치 파일을 내려받고 Alfred의 가져오기 창을 엽니다. 수동으로 확인하려면 `g workflow:update`를 입력하고 ↩를 누르세요. 키워드를 변경했다면 `g` 대신 설정한 키워드를 사용합니다. **Configure Workflow → 업데이트 → 새 버전 자동 확인**에서 주간 확인을 끌 수 있습니다.

## 실행과 캐시

검색 키워드는 Script Filter 하나에 연결됩니다. 빈 검색어로 진입하면 세션이 Google 연결을 미리 준비합니다. 이때 첫 행에서 ↩를 누르면 Alfred가 설정된 키워드 뒤에 공백 한 칸을 채우고 입력을 기다립니다. 검색어를 입력하면 필터가 직접 검색 행을 먼저 반환합니다. 3분 이내의 캐시가 있으면 추천을 즉시 표시합니다. 그 밖에는 첫 실행에서 세션에 Google 조회를 맡깁니다. 같은 검색어의 캐시가 저장된 지 10분 이내라면 그 목록을 먼저 표시하고, 갱신이 실패해도 기한 안에서는 그대로 유지합니다. 0.1초 뒤 Alfred가 필터를 다시 실행하면 같은 검색어의 결과를 받습니다. 조회가 먼저 끝났다면 세션이 기록한 디스크 캐시를 즉시 읽고, 진행 중이면 남은 시간만 기다립니다. 현재 검색어의 캐시 없이 검색어를 이어 쓰면 첫 행은 즉시 새 입력을 반영하고 아래 추천은 직전 순서를 유지합니다(현재 입력과 같은 추천은 중복 표시하지 않습니다). 한글 조합 중이나 단어 뒤 공백 입력에도 같은 방식으로 표시하며, 새 응답이 도착하면 추천 목록을 한 번에 교체합니다. 검색어를 지우거나 다른 내용으로 바꾸면 이전 추천을 지웁니다. 네트워크 오류가 발생하거나 추천이 없어도 첫 행에서 입력한 검색어를 열 수 있습니다.

Script Filter는 검색어를 argv로 받고 실행마다 JSON을 stdout에 한 번 출력합니다. 캐시가 비면 필터가 사용자 전용 Unix 소켓을 통해 세션 프로세스에 검색어를 전달하며, 세션이 아직 떠 있지 않으면 초기 예열·프리페치 작업을 실행 인자로 바로 넘기고 대기 없이 반환합니다. 새 입력이 들어오면 세션은 재실행에서 아직 사용하지 않은 이전 검색어의 조회를 취소합니다. 완료된 응답은 세션이 비동기로 디스크 캐시에 기록하므로 재실행 시 소켓 왕복 없이 캐시를 바로 읽거나, 연속 입력 중 완료된 이전 추천도 재활용할 수 있습니다. Google HTTPS 연결과 TLS 세션 캐시는 다음 입력에서도 재사용되며, 마지막 소켓 요청에서 2분이 지나면 세션이 리스닝 소켓을 먼저 닫고 진행 중인 작업을 마친 뒤 종료됩니다. 소켓을 사용할 수 없으면 필터가 Google에 직접 요청합니다. 추천을 기다리는 실행은 소켓 연결부터 직접 요청까지 하나의 1.5초 기한을 공유합니다. 빈 입력은 예열 요청을 보내면 응답을 기다리지 않고 안내 행을 반환합니다. 이어 쓰던 중 요청이 실패하면 직전 추천을 유지합니다. 정상 응답은 Google 순서대로 출력하며 빈 항목과 직접 검색 행에 이미 표시한 원문은 생략합니다. 각 행은 원문 문자열을 Open URL에 넘기고 Alfred가 URL 쿼리 인코딩을 적용합니다.

검색어의 UTF-8 바이트를 MD5로 해시해 Alfred의 `alfred_workflow_cache` 아래 JSON 파일 이름으로 사용합니다. 캐시의 신선도는 수정 시각 기준 3분입니다. 3분 이내의 캐시 적중은 네트워크를 사용하지 않으며, 정상적인 빈 추천 목록도 캐시합니다. 임시 파일 쓰기와 rename으로 쓰기를 마칩니다. 약 하루에 한 번 세션 프로세스가 백그라운드에서 24시간이 지난 추천 파일을 정리합니다. 파일 잠금으로 동시 정리를 제한합니다. 캐시 파일에는 검색어와 추천 목록이 포함됩니다. 같은 세션에서 동일 검색어의 조회가 진행 중이면 그 요청을 공유합니다.

## 참고 소스와 차이

| 확인한 소스 | 구현에서 확인한 내용 |
| --- | --- |
| [AlfNaverSearchPlus · 6836e5f](https://github.com/inchanS/AlfNaverSearchPlus/tree/6836e5f1c4d49a0c3fd0b8b4e62f7bd2812be038) | 일반검색 `n`은 Script Filter → Bash 실행기 → Go의 search 핸들러 순서로 실행됩니다. Naver JSON의 `items[0]`를 순회해 Alfred JSON을 만들고, 검색 원문을 첫 행에 둡니다. 검색 캐시 30초, 요청 기한 3초, 업데이트 작업자의 캐시 정리 기준 24시간입니다. |
| [공식 Google Suggest · dc32c30](https://github.com/alfredapp/google-suggest-workflow/blob/dc32c304345df9493b1859123ab81ae288de6d91/Workflow/info.plist) | 새 입력은 JXA가 원문과 이전 추천을 먼저 반환합니다. 0.1초 후 재실행해 Google에 동기 요청하고 JSON 배열의 두 번째 원소를 읽습니다. 선택한 문자열은 Alfred의 Google 시스템 웹 검색에 전달합니다. |

Naver의 `cmd/`, `internal/cache/`, `workflow/` 구조와 Universal 빌드 → ad-hoc 서명 → ZIP 패키징 방식을 따릅니다. Go 표준 라이브러리만 사용합니다. 연결을 유지하는 프로세스는 검색 중에만 실행됩니다. Google용 Script Filter는 `queuedelaymode=0`, `queuemode=2`, `queuedelayimmediatelyinitially=true`를 사용합니다. Naver 일반검색의 해당 값은 각각 `0`, `1`, `false`입니다.

## Google 엔드포인트

공식 Alfred 예제와 같은 `https://suggestqueries.google.com/complete/search`에 `output=chrome`, `ie=utf8`, `oe=utf8`, `q=<검색어>`를 전달합니다. 캐시 미스 시 입력 중인 부분 검색어도 Google로 전송될 수 있습니다. Google은 이 자동완성 인터페이스를 비공개·미지원 API로 설명합니다. 응답 형식, 접근 가능 여부, 호출 한도가 바뀌면 추천 기능이 중단될 수 있습니다. [Google Search Central의 안내](https://developers.google.com/search/blog/2015/07/update-on-autocomplete-api)

## 빌드와 테스트

macOS에서 Go와 Xcode Command Line Tools를 사용할 수 있는 환경이 필요합니다.

```sh
go test -race ./...
go vet ./...
./make.sh
```

`./build.sh`는 arm64와 amd64를 각각 빌드해 `workflow/googlesuggest`로 결합하고 두 아키텍처의 서명을 확인합니다. `./make.sh`는 빌드부터 plist 검사와 압축 검증까지 실행한 뒤 루트에 설치 패키지를 생성합니다. 로컬 빌드는 `VERSION`(기본 `v.test`)에서, 태그 릴리스는 태그에서 버전을 읽어 배포용 plist의 `{{VERSION_INFO}}` 자리를 채웁니다. `v.test` 빌드에서는 주간 자동 업데이트 확인을 생략하되, `g workflow:update`를 실행하면 최신 정식 릴리스를 내려받아 설치할 수 있습니다. 배포 패키지에는 프로젝트의 [MIT 라이선스](LICENSE), AlfNaverSearchPlus에서 가져온 코드의 [원본 MIT 고지](workflow/LICENSE-Naver), 공식 Google Suggest 아이콘의 [BSD 3-Clause 고지](workflow/LICENSE-icon)가 포함됩니다.

### GitHub 릴리스

릴리스할 커밋에 `v1.0.0` 형식의 태그를 붙여 GitHub에 푸시합니다. 예를 들어 `main`과 해당 태그를 함께 올리는 명령은 `git push origin main v1.0.0`입니다. [릴리스 액션](.github/workflows/release.yml)은 태그의 숫자 부분을 배포용 plist 버전에 반영하고, macOS에서 Go 검사와 테스트를 통과한 Universal 패키지를 GitHub Release에 첨부합니다. 릴리스 노트는 이전 정식 태그 이후의 커밋을 11개 유형으로 분류하고 변경이 있는 섹션만 한국어로 표시합니다. 분류되지 않은 제목은 ‘기타 변경’에 포함됩니다. 영문 제목에 한국어 본문이 있으면 작성자의 설명을 우선하고, 영어로만 작성된 설명은 릴리스 러너에서 Argos Translate로 번역합니다. 범위 이름과 작성자명은 원문을 유지합니다. 각 항목에 커밋과 관련 PR을 연결하며, `feat!:` 또는 `BREAKING CHANGE:`로 표시한 변경은 ‘호환성 변경’에도 표시합니다. 첫 릴리스는 프로젝트 시작부터 해당 태그까지의 커밋을 사용합니다.

업데이트 설치 시에는 32 MiB 다운로드 한도, 64 MiB 압축 해제 합계, 1 MiB plist 한도를 적용하고 번들 ID와 태그 버전을 확인합니다. 설치 파일은 워크플로우 캐시의 `updates`에 보관하고 다음 수동 확인 또는 설치 때 하루가 지난 패키지를 정리합니다. 태그 빌드는 두 아키텍처의 최소 macOS가 13.0 이하인지 검사합니다. 빌드와 릴리스 노트 생성은 읽기 권한으로 수행하고 완성된 자산과 노트를 게시하는 작업에만 쓰기 권한을 부여합니다. 관련 PR 조회가 두 번 실패하면 커밋 링크로 릴리스 노트를 생성합니다.

### 현재 빌드의 Alfred 화면 측정

2026-11-29, Apple Silicon과 Alfred 6에서 임시 키워드로 실제 Google 응답을 사용했습니다. 매회 빈 검색창에서 연결을 예열한 뒤 같은 문자 `j`를 입력했습니다. 캐시 없음, 직전 응답 재사용, 수정 시각이 60초 전인 한 항목 캐시 순서로 세 번 반복했습니다. 아래는 각 조건 3회의 중앙값입니다.

| 조건 | 첫 추천이 화면에서 관측됨 | 최종 목록이 화면에서 관측됨 | 최종 추천 JSON 반환 |
|---|---:|---:|---:|
| 캐시 없음 | 294 ms | 294 ms | 207 ms |
| 30초 이내 | 103 ms | 103 ms | 22 ms |
| 60초 경과 | 109 ms | 277 ms | 193 ms |

기준 시점은 첫 Go 바이너리를 호출하기 직전입니다. 테스트 실행기는 화면 샘플링을 먼저 시작할 수 있도록 첫 호출 직전에 0.8초를 기다렸고, 이 준비 시간은 수치에서 제외했습니다. 화면 수치는 추천 행이 포함된 첫 캡처를 받은 시각으로, 캡처 간격과 관측 오버헤드를 포함합니다. JSON 수치에는 Alfred의 재실행 간격과 테스트 실행기 호출 비용이 포함됩니다. 선택 동작은 별도로 갱신을 잠시 보류해 검사했습니다. 세 번째 행의 추천이 두 번째로 이동하면 선택도 따라갔고, 선택된 추천이 삭제되면 첫 번째 직접 검색 행이 선택됐습니다.

캐시 정리는 별도 측정했습니다. 로컬 모의 소켓이 즉시 같은 추천을 반환하도록 하고 정리 예정 상태에서 프로세스 시작부터 종료까지 각 3회 측정했습니다. 만료 파일 0개일 때 중앙값은 11.7 ms, 3,000개일 때 10.8 ms였습니다. 3,000개 모두 백그라운드에서 삭제됐습니다.

### 이전 구현의 측정 결과

연결 재사용 도입 전 측정입니다. 2026-11-27, macOS 27.2.1, Apple Silicon, Go 1.27.4. 같은 Mac에서 `서울 날씨`를 사용해 프로세스 시작부터 추천 JSON 반환까지 측정했습니다. Alfred 창의 렌더링과 키 입력 대기는 측정 범위 밖입니다.

| 실행 경로 | 횟수 | 중앙값 | 최소–최대 |
| --- | ---: | ---: | ---: |
| AlfGoogleSuggestPlus · 캐시 미스 | 7 | 256.5 ms | 248.5–263.6 ms |
| 공식 Google Suggest · 새 입력 | 7 | 480.5 ms | 471.5–502.8 ms |
| AlfGoogleSuggestPlus · 캐시 적중 | 35 | 7.8 ms | 6.8–9.2 ms |
| AlfNaverSearchPlus · 일반검색 캐시 적중 | 35 | 10.8 ms | 9.8–11.3 ms |

Google 비교는 두 구현을 번갈아 실행했습니다. 새 구현은 매회 해당 캐시를 지웠고, 공식 구현은 실제 plist의 JXA를 두 번 실행해 두 프로세스 시간과 지정된 재실행 간격 100 ms를 합산했습니다. 캐시 적중 비교는 예열 후 Google의 실제 응답과 Naver 형식의 추천 15개 고정 데이터를 사용했습니다. Naver는 같은 커밋의 로컬 바이너리를 정상 실행기 경유로 호출했습니다. 네트워크 시간은 서버와 연결 상태에 따라 달라집니다.

실제 Google에서 한국어·영어·혼합·특수문자·분해형 한글의 추천을 확인했습니다. 자동 테스트는 순서, 입력 인코딩, 빈 결과, 캐시 적중·만료·손상, 연결 실패, 타임아웃, HTTP 429, 잘못된 응답 처리를 검증합니다. Alfred 6와 Safari에서는 연속 입력 직후 Enter로 전체 검색어가 열린 경우와 추천 행을 골라 검색한 경우를 확인했습니다. x86_64 슬라이스와 서명은 검사했으며 Intel 하드웨어에서의 실행은 검증하지 못했습니다.
