# Palworld 서버 관리 (Palworld Server Manager)

팰월드 전용 서버를 **내 PC에서** 쉽게 굴리기 위한 단일 실행파일 관제 패널.
설치·설정·시작/정지를 브라우저 UI로 처리한다. 별도 서버 호스팅 없이, 이 프로그램이
localhost에 웹 패널을 직접 띄운다.

## 뭘 해주나

- **설치 / 업데이트** — SteamCMD로 Palworld 전용 서버(app `2394010`)를 자동으로 내려받고 패치
- **설정** — `PalWorldSettings.ini`의 주요 항목을 폼으로 편집 (경험치·포획률·PvP·인원 등). 문법 맞는 ini를 대신 써준다
- **실행** — 서버 시작/정지, 상태·로그 확인, 로컬 접속 주소 표시

## 다운로드

[Releases](../../releases)에서 OS에 맞는 파일을 받는다.

| OS | 파일 |
|----|------|
| Windows | `palserver-manager-windows-amd64.exe` |
| Linux | `palserver-manager-linux-amd64` |
| macOS (Apple Silicon) | `palserver-manager-macos-arm64` |

> macOS는 Steam이 전용 서버 바이너리를 배포하지 않아 설치/실행 기능은 동작하지 않는다(패널 UI만 확인용).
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

## 친구 접속

- **같은 공유기 안**: 패널에 표시되는 로컬 주소(`192.168.x.x:8211`)로 바로 접속.
- **외부**: 라우터에서 UDP `8211` 포트포워딩, 또는 [playit.gg](https://playit.gg) 같은 터널 사용.

## 빌드 (소스에서)

```
go build -o palserver-manager .
```

Go 1.23+ 필요. 외부 의존성 없음(표준 라이브러리만).

## 후원

호스팅 비용 없이 무료로 운영합니다. 도움이 됐다면 [☕ Ko-fi에서 커피 한 잔](https://ko-fi.com/PalLover)으로 응원해 주세요.

## 라이선스

MIT
