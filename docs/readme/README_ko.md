<h1 align="center">golang-anything</h1>

<p align="center"><b>코드를 한 덩어리씩 Go로 옮기고, 각 단계를 원본이 실제로 하는 동작과 대조해 검증합니다. 무료 오픈소스, 내 컴퓨터에서 실행, 계정 불필요.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>10개 언어 · 실제 저장소에서 온 11개 포트가 <code>gate</code> 통과 · 모든 단계에 다시 실행할 수 있는 명령이 있음 (2026-12-05 기준)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · **한국어** · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


<a href="../install.md"><img alt="Get started" src="https://img.shields.io/badge/Get%20started-4493F8?style=for-the-badge" height="40"></a> <a href="../manual.md"><img alt="Manual" src="https://img.shields.io/badge/Manual-111111?style=for-the-badge" height="40"></a> <a href="https://github.com/XiaoBinGan/golang-anything/issues"><img alt="Issues" src="https://img.shields.io/badge/Issues-000000?style=for-the-badge&logo=github&logoColor=white" height="40"></a>

<br />

```text
$ golang-anything analyze testdata/sample
| `src/text.ts` | 25 | 4 | 0 | 86 | 70 |
Start here: src/text.ts

$ golang-anything record --unit src/text.ts testdata/sample/port-rs
Recorded 636 cases for 4 functions (13d623b7382de4d1) from src/text.ts; 1 throw paths need a failing case each.

$ golang-anything gate testdata/sample/port-rs
636/636 recorded cases match.
gate: every case matches, every export is in the port, and every throw path has a failing case.
```

<p align="center"><sub>샘플 crate에서 이 세 명령: 포트의 "완료"는 원본의 답을 재현했다는 뜻이고, 컴파일된다는 뜻이 아닙니다.</sub></p>

> golang-anything 안에는 번역기가 없습니다. Go 코드는 당신의 코딩 에이전트가 씁니다. golang-anything은 원본의 동작을 기록하고, 기록한 모든 케이스를 포트에 재생하며, 전부 일치할 때만 완료라고 말합니다. [문서](../install.md)
>
> [rust-anything](https://github.com/erkamyaman/rust-anything)의 **두 번째 프로젝트**입니다. 같은 방법 — 동작을 기록하고 포트를 증명 — 에 대상 언어만 Go. Go에 대응물이 없는 부분은 자체 답을 갖습니다. [PARITY.md](../../PARITY.md)

**목차:** [왜](#why) · [설치](#install) · [시작하기](#try-it) · [결과](#results) · [동작 방식](#how-it-works) · [언어](#languages) · [Rust판에 없는 것](#this-port-does-what-the-rust-one-cannot) · [명령](#commands) · [보안과 개인정보](#security-and-privacy) · [더 보기](#more) · [라이선스](#license) · [커뮤니티](#community)

## Why

코딩 에이전트 덕분에 "다시 쓰기"는 싸졌습니다. 어려운 것은 그 다음 질문입니다. Go 판이 같은 것인가? 같은 출력, 같은 오류, 같은 경계 조건인가.

- **완료는 동작으로 정해집니다. 당신의 테스트가 아니라.** `gate`는 네 가지가 모두 성립할 때만 통과합니다: 모든 케이스 일치, 각 익스포트에 최소 한 케이스, 각 throw 경로에 실패하는 케이스, 원본에 남긴 익스포트에는 이유.
- **한 번에 한 유닛.** 호출자의 API는 그대로, 나머지 코드도 그대로, `disable`은 바이트 단위로 되돌립니다.
- **앱 전체도.** Go 프런트도어가 진입점을 갖고, 아직 옮기지 않은 요청은 원본으로. 어느 단계에서도 앱은 동작합니다.
- **내 컴퓨터에서 실행.** 텔레메트리 없음, 계정 불필요. `analyze`는 모델을 쓰지 않고 토큰도 쓰지 않습니다.
- **남이 쓴 실제 코드로 검증.** Pester 13/13, click 28/28과 31/31, commons-lang 10/10과 6/6, Newtonsoft.Json 16/16과 17/17, rack 35/35와 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # 설치된 에이전트의 MCP 설정을 씁니다(codex는 TOML을 출력)
golang-anything doctor     # 원본이 필요로 하는 런타임을 점검하고 고치는 법을 알려줍니다
```

설치, `doctor`의 9개 항목, 에이전트 등록, 제거와 업그레이드: [docs/install.md](../install.md).
**명령별 인자와 함정: [docs/manual.md](../manual.md).**

## Try it

에이전트에 한 번만 붙여 넣으세요.

```text
`go install github.com/XiaoBinGan/golang-anything@latest`로 설치하고 `golang-anything setup`을 실행한 뒤,
`golang-anything analyze .`로 유닛 하나를 골라 `record` → `scaffold` → port.go 작성 → `gate`.
gate가 통과할 때까지 `enable`하지 마.
```

직접 하려면:

```sh
golang-anything analyze testdata/sample                    # 우선순위가 매겨진 계획
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # 완료의 정의
```

`go`는 "가장 뜨거운 유닛 선택 → 브리지 → 기록 → 포트를 에이전트에 인계 → 빌드·비교·gate"를 한 번에 실행하고 **다음 한 걸음만** 출력합니다. 포트를 대신 써 주지는 않습니다.

## Results

남이 쓴 실제 코드를 전체 사슬(`record` → 직접 쓴 포트 → `gate`)로 통과시킨 결과입니다. 각 행은 날짜·명령·맞춰야 했던 의미론으로 연결됩니다: [docs/real-projects.md](../real-projects.md).

| 프로젝트 | 옮긴 것 | 동작 | 맞춰야 했던 의미론 |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | PowerShell `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")`는 **한 번만** 반복; `$true -eq "a b  c"`는 참 |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | 두 글자 접두사; 폭 **0** 열도 결과에 남음 |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean`은 **null**일 수 있음: `negate(null)`은 null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)`는 **16비트 부호 없음** 캐스트: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)`의 요소가 하나면 값은 **`nil`** |
| [escape-string-regexp](../real-projects.md) | 기본 익스포트 | 10/10 | `-`는 `\x2d`로 써야 함 |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | 끝의 백슬래시는 **같은 수의 NUL 바이트**로: `"x\" → "x\0"` |

같은 저장소의 **이식 가능성**(`analyze` 수치, 포트 수 아님): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash`는 **0 유닛**(UMD 단일 파일, ESM 익스포트 없음).

언어를 넘는 호출은 실제로 동작합니다.

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**완료는 동작으로 정해집니다.** `record`는 생성한 입력과 주어진 입력으로 원본을 실행해 각 호출의 반환·예외·출력을 `cases.jsonl`에 저장합니다. `gate`는 네 가지를 요구하고, `check`는 다른 길로 `diff`의 대역이 아니라 **실제 래퍼**(`index.cjs`, `portctl`)로 케이스를 재생합니다.

**하지 않는 것:** `gate`는 당신의 테스트도, gofmt/vet도 실행하지 않습니다. 그건 이 저장소의 `make check`입니다.

**한 번에 한 유닛.** `analyze`는 보고만; `go`는 선택 → scaffold → 기록 → 브리지 → 빌드까지 하고 **다음 한 걸음만** 출력합니다. `gate`는 직접 돌리고, 전부 일치한 뒤에 `enable`. `disable`은 바이트 단위로 되돌립니다.

**브리지는 세 가지, 빠른 것은 cgo 없음.** 상주 stdio 프로세스, `c-shared` 인프로세스 브리지(`fast`), `wasm`. 실측 네 단계: JSON 양방향 1.4–2.0 µs → 인자 분리 0.73 µs → 단일 문자열 0.21–0.23 µs → **배치 타입 호출 0.051 µs**. 솔직히 말하면 **단일 호출은 rust-anything보다 약 3배 느립니다**(0.215 대 napi 0.073, 구조적). **배치**만이 그 아래로 갑니다.

**앱 전체: CLI와 서버.** `app record`는 프로세스 전체를, `--http`는 서버 응답을 기록합니다. `front-door new`가 진입점을 만들고, `wire`가 요청을 하나씩 옮기며, `lift`는 폴백률이 0이 되면 순수 Go 프로그램을 남깁니다.

**원본이 계속 바뀌나요?** `fuzz`는 새 시드로 기록에 없던 차이를 찾고, `refresh`는 바인딩을 다시 만들며 바이트가 바뀌었는지 말하고, `map`은 모든 유닛·crate·케이스 수·마지막 diff를 보여 줍니다.

## Languages

**이 도구의 로드맵에는 15개 언어**가 있습니다. 10개는 배선 완료(parse → record → gate 동작), 5개는 문법이 의존성에 있지만 미배선입니다. 첫 표가 로드맵, 두 번째가 **호출자를 인계할 수 있는** 9개입니다(`enable`은 원본을 고치므로 그 표의 각 행은 코드와 대조됩니다).

| 언어 | 상태 | 검증 대상 |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | 실제 저장소 `port-rs`, `gate` 328/328, `enable`/`disable` 바이트 동일 |
| Python | Tested | 이 저장소 fixture; `record` 19 케이스 |
| Ruby | Tested | 같은 fixture; `promote`가 클래스를 다시 엽니다 |
| PHP | Tested | 같은 fixture; 프록시가 `php -l` 통과 |
| Java | Tested | 같은 fixture; 프록시가 `javac` 통과 |
| Kotlin | Tested | 같은 fixture; `object`/companion/`@JvmStatic` 포함 |
| C# | Tested | 같은 fixture; 프록시가 `dotnet build` 통과 |
| PowerShell | Tested | 같은 fixture; `enable` 후 `Get-Twice 3`은 7 |
| C | Tested | 같은 fixture; sweep이 매번 실행 |
| C++ | Tested | 같은 fixture; sweep이 매번 실행 |
| Swift | Planned | 문법은 의존성에 있음; 배선 3단계는 [ROADMAP](../../ROADMAP.md) 6절 |
| Scala | Planned | 위와 같음 |
| Lua | Planned | 위와 같음 |
| Bash | Planned | 위와 같음 |
| Elixir | Planned | 위와 같음 |

**Verified** = 남의 실제 코드에서 끝까지 통과; **Tested** = 이 저장소 테스트와 9개 언어 sweep이 커버; **Planned** = 문법은 `smacker/go-tree-sitter`에 있고 익스포트 추출·레코더·인계는 아직 — **배선 전에는 아래 표에 쓰지 않습니다**. 각 언어 블록과 제한은 [docs/enable.md](../enable.md), 동적 언어 포트의 절반이 "원본 오류 재현"인 이유는 [docs/python.md](../python.md).

## This port does what the Rust one cannot

같은 방법에 Go 쪽에만 있는 것 여섯 가지([rust-anything](https://github.com/erkamyaman/rust-anything)에는 없음):

| 추가한 것 | 왜 필요한가 | 근거 |
| --- | --- | --- |
| **세 가지 브리지**: stdio / `c-shared` / wasm | Rust는 napi-rs로 프로세스에 들어갑니다. Go에는 대응물이 없어 브리지 자체가 설계 대상이 됩니다 | `bridge`는 상주 프로세스, `fast`는 인프로세스만, `wasm`은 세 번째 산출물 |
| **배치 타입 호출 0.051 µs** | 단일 호출은 약 3배 느립니다(0.215 대 0.073). 배치만이 그 아래로 갑니다 | 실측 네 단계: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051**([PERF.md](../../PERF.md)) |
| **`jswire`가 JSON이 담지 못하는 의미를 보존** | `-0`, UTF-16 서로게이트 쌍, `undefined`는 JSON에서 `0`·깨진 문자·`null`이 됩니다 | 와이어 형식은 `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: 상태를 건드리지 않는 인스턴스 메서드도 이식** | 라이브러리 메서드는 대개 인스턴스 메서드이고 브리지는 함수만 옮깁니다 | Ruby는 클래스를 다시 열고, PHP/Java/Kotlin/C#은 프록시를 만들어 각 컴파일러를 통과시킵니다. `--revert`는 바이트 동일 |
| **`check`: 실제 래퍼로 재생** | `diff`는 대역을 씁니다. 대역의 일치는 실제 호출의 일치가 아닙니다 | 스캐폴드 상태에서는 케이스마다 `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: 전환 전에 양쪽 실행** | `enable`은 마지막 1미터의 위험 | 양쪽을 실행해 **원본**의 답을 돌려주고 차이를 함수별로 요약 |

게이트 모양의 차이 세 가지: `scaffold`는 **타입 있는 진입점**을 가진 Go 스텁을 쓰고, `--test-coverage`는 원본 테스트로 아무도 안 건드리는 익스포트를 찾고, `analyze`는 클로저/Promise/Map/Set/이터레이터를 **이유와 함께 거절**합니다. 자체 명령은 여섯 개(`check` `fast` `scaffold` `shadow-report` `wasm` `promote`), 업스트림 26개와의 대조는 [PARITY.md](../../PARITY.md).

## Commands

| 명령 | 하는 일 |
| --- | --- |
| `golang-anything analyze <repo>` | 순위가 매겨진 이식 계획: 유닛, 익스포트, 이식성, 위험 |
| `golang-anything profile <repo> -- <workload>` | 실제 부하에서 뜨거운 함수 |
| `golang-anything scaffold --unit U <crate>` | crate 골격과 `port.go` 스텁(타입 있는 진입점 포함) |
| `golang-anything record --unit U <crate>` | 각 호출의 반환·예외·출력 기록(`--inputs`로 실제 호출 재생) |
| `golang-anything bridge` / `build` / `fast <crate>` | `answer.go` 작성 / stdio·인프로세스 브리지 빌드 / 인프로세스만 |
| `golang-anything diff` / `bench` / `fuzz <crate>` | 케이스별 비교 / 시간 측정 / 새 시드 |
| `golang-anything gate <crate>` | 완료의 정의 |
| `golang-anything enable` / `disable <crate>` | 호출자를 Go로, 또는 바이트 단위로 되돌리기 |
| `golang-anything shadow` / `shadow-report <crate>` | 전환 전 양쪽 실행, 원본 답 반환, 차이 기록 |
| `golang-anything promote --unit U [--revert] <repo>` | 상태 없는 인스턴스 메서드의 진입점(Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md`와 카드 / `PORT-MAP.md` / 바인딩 재생성 / 배포물 |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | 앱 전체 기록·재생, 진입점 인계 |
| `golang-anything go <repo> -- <workload>` | 선택 → 브리지 → 기록 → 포트 인계 → 빌드·비교·gate |
| `golang-anything check` / `wasm` / `clean <crate>` | 실제 래퍼로 자체 점검 / wasm 산출물 / 빌드 산출물 삭제 |
| `golang-anything setup` / `doctor` / `mcp` | 에이전트 등록 / 런타임 점검 / MCP 서버 |

`map`의 `Last diff`·`Built` 열은 **이 컴퓨터**가 남긴 보고를 읽으므로 `diff`/`build` 후 `map`을 다시 돌리면 커밋된 두 파일이 지저분해집니다. 깨끗한 클론은 `not run`과 `no`를 읽습니다.

전체 인자는 `golang-anything --help`. rust-anything과의 대조는 [PARITY.md](../../PARITY.md) — **업스트림 26개 명령 모두 정합**, 그리고 **자체 6개**.

## Security and privacy

`record`는 **원본 코드를 실제로 실행합니다**. 복사본에서 작업하고 서비스는 테스트 데이터베이스를 향하게 하세요. `record`와 `app record`는 `<repo>/<crate>/` 아래에만 씁니다. `clean`이 지웁니다.

golang-anything은 당신의 컴퓨터에서 실행됩니다. CLI와 MCP 서버는 코드·기록·결과를 어디로도 보내지 않고 텔레메트리도 수집하지 않으며 계정도 필요 없습니다. 네트워크로 나가는 것은 당신이나 에이전트가 실행하는 것(`go install`, 원본이 필요로 하는 패키지 관리자)뿐입니다.

## More

- [docs/manual.md](../manual.md): 조작 매뉴얼(유닛의 일생, 인계, 앱 전체, 성능, 배포, 에이전트, 함정).
- [docs/rounds.md](../rounds.md): 개발 로그(오래된 것부터).
- [RECORD.md](../../RECORD.md): 무엇을 고쳤고 어떻게 찾았는지. 각 항목은 먼저 빨개지는 것을 확인했습니다.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md)(성능 수치는 여기에만).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, [LICENSE](../../LICENSE) 참조. 당신 저장소에서 생성된 포트와 코드는 당신 것입니다.

## Community

질문과 아이디어는 [issues](https://github.com/XiaoBinGan/golang-anything/issues)로. 처음이라면 [docs/rounds.md](../rounds.md)에서 지금 하는 일과 가까운 회차를 읽어 보세요.
