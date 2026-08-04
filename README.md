# Palworld 서버 관리 (Palworld Server Manager)

팰월드 전용 서버를 **내 PC에서** 쉽게 굴리기 위한 단일 실행파일 관제 패널.
설치·설정·시작/정지를 브라우저 UI로 처리한다. 별도 서버 호스팅 없이, 이 프로그램이
localhost에 웹 패널을 직접 띄운다.

## 뭘 해주나

- **설치 / 업데이트** — SteamCMD로 Palworld 전용 서버(app `2394010`)를 자동으로 내려받고 패치
- **자동 업데이트** — 30분마다 새 빌드를 확인하고, **접속자가 없을 때만** 저장→종료→패치→재시작. 실행 중 서버의 접속자 확인에는 게임 REST API가 필요하다(설정에서 `REST API 사용`+`관리자 비밀번호`)
- **설정** — `PalWorldSettings.ini`의 주요 항목을 폼으로 편집 (경험치·포획률·PvP·인원 등). 문법 맞는 ini를 대신 써준다
- **월드 불러오기** — 내 PC의 협동/싱글 월드를 자동 탐색해 서버로 가져오거나, 서버의 다른 월드로 전환. 월드 자체 설정(`WorldOption.sav`) 유지 여부 선택 가능
- **호스트 캐릭터 이어받기** — 협동 월드의 방장 캐릭터를 전용 서버 ID로 자동 재연결(레벨·팰·인벤토리·길드·팰 소유권 유지). 신형(PlM/Oodle) 세이브 포맷 지원, 실행 전 자동 백업
- **실행** — 서버 시작/정지, 상태·로그 확인, 로컬 접속 주소 표시

## 다운로드

[Releases](../../releases)에서 OS에 맞는 파일을 받는다.

| OS | 파일 |
|----|------|
| Windows | `palserver-manager-windows-amd64.exe` |
| Linux | `palserver-manager-linux-amd64` |

> macOS 릴리스는 v0.4.0부터 제공하지 않는다 — Steam이 전용 서버를 mac에 배포하지 않아
> 원래 패널 UI 확인용이었고, 내장한 Oodle 해제기(ooz)가 x86 전용이라 Apple Silicon 빌드가 없다.
> 실제 서버 운영은 Windows 또는 Linux에서.

## 실행

1. 받은 파일을 실행한다. (Windows에서 "알 수 없는 게시자" 경고가 뜨면 `추가 정보 → 실행`)
2. 브라우저가 자동으로 `http://127.0.0.1:8080` 을 연다.
3. **1. 설치** → **2. 설정** → **3. 실행** 순서로 진행.

옵션:

```
palserver-manager -addr 127.0.0.1:8080 -dir palworld-server -open=true
```

- `-addr` 패널 주소, `-dir` 서버 설치 폴더, `-open` 시작 시 브라우저 자동 열기
- `-auth 사용자:비밀번호` 패널 로그인. **다른 기기에서 접근 가능한 주소(`0.0.0.0` 등)로 열려면 필수** — 지정하지 않으면 실행을 거부한다. 패널은 서버 정지·설정 변경·월드 덮어쓰기가 가능하므로 인증 없이 공개하면 서버를 통째로 내줄 수 있다
- `-dir`를 상대 경로로 주면(기본값 포함) **실행파일이 있는 폴더 기준**으로 만든다. 어디서 실행하든 exe 옆에 `palworld-server\` 폴더가 생긴다.
- 폴더 구조: `<dir>\steamcmd\`(SteamCMD), `<dir>\server\`(게임 서버 본체·설정·세이브)

## 친구 접속

- **같은 공유기 안**: 패널에 표시되는 로컬 주소(`192.168.x.x:8211`)로 바로 접속.
- **외부**: 라우터에서 UDP `8211` 포트포워딩, 또는 [playit.gg](https://playit.gg) 같은 터널 사용.

## 요구사항

- **OS**: Windows 10/11 또는 Linux (x86-64). macOS는 서버 미지원(패널 UI 확인용).
- **RAM**: 최소 8GB, 권장 16GB+. 플레이어·베이스가 늘면 메모리 사용량이 계속 오른다(팰서버 특성).
- **포트**: UDP `8211`(기본) 인바운드 개방 필요.
- **디스크**: 서버 설치에 약 8GB.

## 문제 해결

### 백신이 실행을 막을 때 (AhnLab V3, Windows Defender 등)
서명되지 않은 실행파일이라 백신이 오탐(false positive)으로 차단할 수 있다. 악성코드가 아니다.
- **임시 해결**: 백신의 "예외 처리 / 신뢰하는 항목"에 파일을 추가하거나 격리 해제.
- **Windows SmartScreen** 경고: `추가 정보 → 실행`.
- 근본적으로는 코드 서명 인증서를 적용할 예정. 소스가 공개돼 있으니 직접 빌드해서 쓰는 것도 방법(아래 참고).

### 친구가 접속이 안 될 때
- 방화벽에서 UDP `8211` 인바운드 허용 (윈도우: Windows Defender 방화벽 → 인바운드 규칙).
- 공유기 포트포워딩(UDP 8211) 또는 [playit.gg](https://playit.gg) 터널 사용.
- 공인 IP가 없는 회선(CGNAT)이면 포트포워딩이 막히니 터널 필수.

## 빌드 (소스에서)

```
go build -o palserver-manager .
```

Go 1.23+ 와 C 컴파일러(gcc/clang — Windows는 mingw-w64)가 필요하다. 세이브 파일의
Oodle(PlM) 압축 해제에 cgo로 [ooz](https://github.com/oriath-net/gooz)를 내장하기 때문.

## 후원

호스팅 비용 없이 무료로 운영합니다. 도움이 됐다면 커피 한 잔으로 응원해 주세요.

[![Ko-fi에서 후원하기](https://ko-fi.com/img/githubbutton_sm.svg)](https://ko-fi.com/PalLover)

## 라이선스

GPL-3.0. 세이브 파일의 Oodle 압축 해제를 위해 GPL-3.0인 [ooz](https://github.com/oriath-net/gooz)
디컴프레서를 내장하면서 v0.4.0부터 MIT에서 전환했다.
