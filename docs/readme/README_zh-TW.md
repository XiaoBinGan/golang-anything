<h1 align="center">golang-anything</h1>

<p align="center"><b>把程式碼一塊一塊移植到 Go，每一步都被原式的真實行為核對過。免費開源，跑在你自己的機器上，不需要帳號。</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>十種語言 · 十一個來自真實倉庫的埠跑到 <code>gate</code> 綠 · 每一步都有可重跑的命令（2026-12-05 讀）</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · **繁體中文** · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>在範例 crate 上跑這三條：埠「完成」的標準是原式的答案都被重現，而不是它能編譯。</sub></p>

> golang-anything 裡沒有轉譯器。你的編碼助手寫 Go。golang-anything 記錄原式做什麼，把每條錄下來的用例重放到埠上，全對上才算完成。[文件](../install.md)
>
> 它是 [rust-anything](https://github.com/erkamyaman/rust-anything) 的**二號專案**：同一套方法——錄行為、證明埠——目標語言換成 Go；Go 與 Rust 不能一一對應的地方給了自己的答案，見 [我們比一號任務多做的](#我們比一號任務多做的)。[PARITY.md](../../PARITY.md)

**目錄：** [為什麼](#為什麼) · [安裝](#安裝) · [上手](#上手) · [結果](#結果) · [它怎麼運作](#它怎麼運作) · [語言](#語言) · [我們比一號任務多做的](#我們比一號任務多做的) · [命令](#命令) · [安全與隱私](#安全與隱私) · [更多](#更多) · [授權](#授權) · [社群](#社群)

## 為什麼

編碼助手讓「重寫」變便宜了。難的是它之後那個問題：Go 版本是同一個東西嗎？同樣的輸出、同樣的報錯、同樣的邊界？

- **完成看行為，不看你的測試。** `gate` 只在四件事都成立時通過：每一例都對上、每個匯出至少有一例、每條拋錯路徑都有一條會失敗的用例、每個「留在原式」的匯出都帶理由。
- **一次一個單元。** 呼叫方看到同一個 API，其餘程式碼原地不動，`disable` 按位元組回滾。
- **整程式也行。** Go 接管入口，沒移植的請求回落到原式，程式在每一步都能跑。
- **跑在你機器上。** 沒有遙測、不要帳號；`analyze` 不需要模型，不燒 token。
- **在別人寫的真實程式碼上核過。** Pester 13/13、click 28/28 與 31/31、commons-lang 10/10 與 6/6、Newtonsoft.Json 16/16 與 17/17、rack 35/35 與 30/30、escape-string-regexp 10/10、symfony/console 29/29。

## 安裝

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # 寫入你已安裝 agent 的 MCP 設定；codex 會印出 TOML 讓你自己貼
golang-anything doctor     # 檢查原式需要的執行環境，每條都給修法
```

安裝、`doctor` 的九項、給 agent 裝、卸載與升級：[docs/install.md](../install.md)。
**每條命令怎麼用、參數與常見坑：[docs/manual.md](../manual.md)。**

## 上手

把下面這句丟給編碼助手：

```text
用 `go install github.com/XiaoBinGan/golang-anything@latest` 裝好，跑 `golang-anything setup`，
然後 `golang-anything analyze .` 選一個單元，`record` → `scaffold` → 填 port.go → `gate`，
直到 gate 通過再 `enable`。
```

或自己一步步來：

```sh
golang-anything analyze testdata/sample                    # 排序後的計畫：單元、匯出、可移植度、風險
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # 完成的定義
```

`go` 把「挑最熱的單元 → 建橋 → 錄製 → 交給你的助手 → 建、比、門禁」一條命令跑完，**只印下一步**；它不會替你寫埠。

## 結果

別人寫的真實程式碼，跑完整條鏈（`record` → 手寫埠 → `gate`）。每一行都有日期、命令與踩到的語義：[docs/real-projects.md](../real-projects.md)。

| 專案 | 移植了什麼 | 行為 | 埠腳下踩到的語義 |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | PowerShell 的 `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")` **只迭代一次**；`$true -eq "a b  c"` 為真 |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28、31/31 | 雙字元前綴；寬為 **0** 的欄位也要出現 |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10、6/6 | `Boolean` 可為 **null**：`negate(null)` 是 null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16、17/17 | `(char)` 是 **16 位元無號**強制轉型：`-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35、30/30 | `split('=', 2)` 單元素時值為 **`nil`** |
| [escape-string-regexp](../real-projects.md) | 預設匯出 | 10/10 | `-` 要寫成 `\x2d`，其餘特殊字元反斜線轉義 |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | 尾部的反斜線變成**等量的 NUL 位元組**：`"x\" → "x\0"` |

同一批倉庫的**可移植率**（`analyze` 的數字，不是埠數）：commons-lang 1947/1947、Pester 616/616、date-fns 414/591、okio 2066/2155、Newtonsoft.Json 282/285、symfony/console 163/546、rack 65/77、flask 56/57。`lodash` 是 **0 單元**——UMD 單檔，沒有 ESM 匯出。

跨語言呼叫真的通：

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## 它怎麼運作

**完成的定義是行為，不是你的測試。** `record` 讓原式在生成的和給定的輸入上跑，把每次呼叫的回傳、拋出的錯誤、印出的輸出存進 `cases.jsonl`。`gate` 要四件事；`check` 是另一條路：把用例從**真正的 wrapper**（`index.cjs` 或 `portctl`）走一遍，而不是走 `diff` 的替身。

**它不做什麼**：`gate` 不跑你的測試、不跑 gofmt/vet——那是這個倉庫自己的 `make check`。

**一次只動一個單元。** `analyze` 只報告；`go` 做完挑單元 → scaffold → 錄製 → 建橋 → build，然後**只印下一步**；埠寫完自己跑 `gate`，全對上才 `enable`；`disable` 按位元組回滾。

**三種橋，快的那個不帶 cgo。** 長駐 stdio 程序（任何 runtime 都能 spawn）、`c-shared` 行程內橋（`fast`）、以及 `wasm`。四步實測：JSON 雙向 1.4–2.0 µs → 分開傳參 0.73 µs → 單字串入口 0.21–0.23 µs → **批次型別化直呼 0.051 µs**；要說清楚另一半：**單次呼叫我們落後 rust-anything 約 3 倍**（0.215 對 napi 的 0.073），只有**批次**能壓到它以下。

**整程式：CLI 與服務。** `app record` 錄整個行程或 `--http` 錄服務的應答；`front-door new` 生成接管入口的執行檔，`front-door wire` 一次搬一個請求，`front-door lift` 在回落率為零後留下純 Go 程式。

**原式還在改？** `fuzz` 用新種子找錄不到的分歧；`refresh` 重新生成繫結並明說位元組有沒有變；`map` 給出每個單元、它的 crate、用例數與上次 diff。

## 語言

**十五種語言在這個工具的路線圖上**：十種已經接線，五種 grammar 已在相依裡、接線未做。第一張表是路線圖，第二張表是**已經能接管呼叫方**的那九種——`enable` 會改動原式，那張表每一行都能被程式碼核對。

| 語言 | 狀態 | 核對在什麼上 |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | 真實倉庫 `port-rs`，`gate` 328/328；`enable`/`disable` 位元組一致 |
| Python | Tested | 本倉 fixture；`record` 19 例；啟用答 7、關閉答 6 |
| Ruby | Tested | 本倉 fixture；`promote` 重開類別 |
| PHP | Tested | 本倉 fixture；代理類別過 `php -l`；`enable` 位元組一致 |
| Java | Tested | 本倉 fixture；代理過 `javac`；`enable` 後答 7 |
| Kotlin | Tested | 本倉 fixture；含 `object`/companion/`@JvmStatic` |
| C# | Tested | 本倉 fixture；代理過 `dotnet build`；`enable` 後答 7 |
| PowerShell | Tested | 本倉 fixture；`enable` 後 `Get-Twice 3` 答 7 |
| C | Tested | 本倉 fixture；sweep 每輪跑一次 |
| C++ | Tested | 本倉 fixture；sweep 每輪跑一次 |
| Swift | Planned | grammar 在相依裡；接線三步見 [ROADMAP](../../ROADMAP.md) 第六節 |
| Scala | Planned | 同上 |
| Lua | Planned | 同上 |
| Bash | Planned | 同上 |
| Elixir | Planned | 同上 |

**Verified** = 在別人寫的真實程式碼上端到端跑通；**Tested** = 由本倉測試與九語言 sweep 覆蓋；**Planned** = grammar 已在 `smacker/go-tree-sitter` 裡，匯出提取、錄製器與接管還沒做——**沒接線之前不寫進下面那張表**。

## 我們比一號任務多做的

同一套方法，Go 這一側有六件事是 [rust-anything](https://github.com/erkamyaman/rust-anything) 沒有的：

| 我們多做的 | 為什麼需要 | 證據 |
| --- | --- | --- |
| **三套橋**：stdio / `c-shared` / wasm | Rust 用 napi-rs 直接進行程；Go 沒有對等物，所以橋本身成了設計對象 | `bridge` 寫長駐程序，`fast` 只編行程內橋，`wasm` 出第三種產物 |
| **`wasm` 批次型別化直呼 0.051 µs/次** | 單次呼叫落後約 3 倍；批次是唯一能壓下去的形態 | 四步實測：1.4–2.0 → 0.73 → 0.21–0.23 → **0.051**（[PERF.md](../../PERF.md)） |
| **`jswire` 保住 JSON 裝不下的語義** | `-0`、UTF-16 代理對、`undefined` 在 JSON 裡會變成 `0`、亂碼、`null` | 線上格式帶 `{"$number":"-0"}`、`{"$utf16":[…]}`、`{"$undefined":true}` |
| **`promote`：不碰狀態的實例方法也能進埠** | 函式庫裡的方法常常是實例方法，而橋只搬函式 | Ruby 重開類別；PHP/Java/Kotlin/C# 生成代理並各自過編譯器；`--revert` 位元組一致 |
| **`check`：從真 wrapper 複核** | `diff` 走的是替身；替身對了不等於真呼叫鏈對了 | 腳手架期間逐例報 `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`：切之前先並行跑** | `enable` 是最後一米的風險 | 兩邊並行、回傳**原式**答案並記錄差異 |

另有門禁形狀上的差別：`scaffold` 直接生成**帶型別化入口**的 Go 樁，`--test-coverage` 用原式的測試找出沒人碰的匯出，`analyze` 對閉包/Promise/Map/Set/迭代器**直接拒絕**並說明理由。自創命令六條（`check` `fast` `scaffold` `shadow-report` `wasm` `promote`），與上游 26 條命令的逐項狀態在 [PARITY.md](../../PARITY.md)。

## 命令

| 命令 | 做什麼 |
| --- | --- |
| `golang-anything analyze <repo>` | 排序後的移植計畫：單元、匯出、可移植度、風險 |
| `golang-anything profile <repo> -- <workload>` | 真實負載下哪些函式熱，該先移植誰 |
| `golang-anything scaffold --unit U <crate>` | 生成 crate 骨架與 `port.go` 樁（含型別化入口） |
| `golang-anything record --unit U <crate>` | 錄製原式每一例的回傳、例外、輸出（`--inputs` 回放真實呼叫） |
| `golang-anything bridge` / `build` / `fast <crate>` | 寫 `answer.go` / 編出 stdio 與行程內橋 / 只編行程內橋 |
| `golang-anything diff` / `bench` / `fuzz <crate>` | 逐例比對 / 計時 / 新種子找分歧 |
| `golang-anything gate <crate>` | 完成的定義 |
| `golang-anything enable` / `disable <crate>` | 把呼叫方切到 Go，或按位元組回滾 |
| `golang-anything shadow` / `shadow-report <crate>` | 切之前先並行跑，回傳原式答案並記差異 |
| `golang-anything promote --unit U [--revert] <repo>` | 給不碰狀態的實例方法寫入口（Ruby/PHP/Java/Kotlin/C#） |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md`+卡片 / `PORT-MAP.md` / 重生成繫結 / 打包給別人裝 |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | 整程式黑盒錄製、回放、接管入口 |
| `golang-anything go <repo> -- <workload>` | 一條命令跑完「挑單元 → 建橋 → 錄製 → 交埠 → 建、比、門禁」 |
| `golang-anything check` / `wasm` / `clean <crate>` | 自檢（走真 wrapper）/ wasm 產物 / 清建置產物 |
| `golang-anything setup` / `doctor` / `mcp` | 裝給 agent / 查執行環境 / MCP 伺服器 |

`map` 的 `Last diff` 與 `Built` 兩列讀的是**本機**留下的報告，跑過 `diff`/`build` 之後重跑 `map` 會讓這兩個提交過的檔案變髒；乾淨的 clone 讀到 `not run` 與 `no`。

完整參數見 `golang-anything --help`；與 [rust-anything](https://github.com/erkamyaman/rust-anything) 的逐項對照見 [PARITY.md](../../PARITY.md)——**上游 26 條命令全部對齊**，另有 **6 條自創**。

## 安全與隱私

`record` 會**真的跑原式的程式碼**。請在副本上工作，把服務指向測試資料庫。`record` 與 `app record` 只寫 `<repo>/<crate>/`，`clean` 負責清掉。

golang-anything 跑在你的機器上：CLI 與 MCP 伺服器不把程式碼、錄製或結果送到任何地方，不收集遙測，也不需要帳號。會連網的是你自己或助手跑的東西。

## 更多

- [docs/manual.md](../manual.md)：操作手冊——單元的完整生命週期、接管呼叫方、整程式、效能、交付、給 agent 用、常見坑。
- [docs/rounds.md](../rounds.md)：開發日誌，由舊到新——每一輪改了什麼、用什麼命令驗的。
- [RECORD.md](../../RECORD.md)：修過什麼、怎麼發現的，每條都先見過紅。
- [PARITY.md](../../PARITY.md)：與 rust-anything 的逐項對照；[PERF.md](../../PERF.md)：效能口徑，數字只寫在那裡。
- [docs/real-projects.md](../real-projects.md)、[docs/enable.md](../enable.md)、[docs/install.md](../install.md)、[docs/python.md](../python.md)。
- [ROADMAP.md](../../ROADMAP.md)、[CONTRACT.md](../../CONTRACT.md)、[CHANGELOG.md](../../CHANGELOG.md)、[CONTRIBUTING.md](../../CONTRIBUTING.md)、[RELEASE.md](../../RELEASE.md)。

## 授權

MIT，見 [LICENSE](../../LICENSE)。你倉庫裡生成的埠與程式碼是你的。

## 社群

問題與想法走 [issues](https://github.com/XiaoBinGan/golang-anything/issues)；想先看別人怎麼用，讀 [docs/rounds.md](../rounds.md) 裡和你正在做的事相關的一輪。
