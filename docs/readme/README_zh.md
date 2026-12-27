<div align="center">

# golang-anything: 把代码转换成 Go

**把代码库按计划转换成 Go，每个转换单元都用原式的行为逐条核对。**

你的编码助手负责转换代码。golang-anything 规划工作、记录原式行为、生成并连接 Go 端口，再逐条证明结果一致，<br />
**全对上才算完成**——不是「编译过了」，是「行为一样」。免费开源，跑在你自己的机器上，不需要账号。

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat-square&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat-square&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="PARITY.md"><img src="https://img.shields.io/badge/rust--anything%206.3.0-parity-111111?style=flat-square&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat-square&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<sub>[English](../../README.md) · **简体中文** · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>

<a href="docs/install.md"><img alt="开始使用" src="https://img.shields.io/badge/%E5%BC%80%E5%A7%8B%E4%BD%BF%E7%94%A8-4493F8?style=for-the-badge" height="40"></a> <a href="docs/manual.md"><img alt="操作手册" src="https://img.shields.io/badge/%E6%93%8D%E4%BD%9C%E6%89%8B%E5%86%8C-111111?style=for-the-badge" height="40"></a> <a href="https://github.com/XiaoBinGan/golang-anything/issues"><img alt="Issues" src="https://img.shields.io/badge/Issues-000000?style=for-the-badge&logo=github&logoColor=white" height="40"></a>

</div>

<img src="../assets/readme/hero.svg" alt="golang-anything: analyze, record and gate on the sample crate" width="1080" />

<p align="center"><sub>在样例 crate 上跑这三条：端口「完成」的标准是原式的答案都被复现，而不是它能编译。</sub></p>

<details>
<summary>同一段会话的文本（可复制、可复现）</summary>

```text
$ golang-anything analyze testdata/sample
| `src/text.ts` | 25 | 4 | 0 | 86 | 70 |
Start here: src/text.ts

$ golang-anything record --unit src/text.ts testdata/sample/port-rs
Recorded 636 cases for 4 functions (13d623b7382de4d1) from src/text.ts; 1 throw paths need a failing case each.

$ golang-anything gate testdata/sample/port-rs
636/636 recorded cases match.
gate: every case matches, every export is in the port, and every function with a throw path has a failing case.
```

</details>

> `synth` 会对能从原式源码翻译的纯函数（Rust/Python 子集）写 Go 端口，或按录到的调用生成决定表；超出这个范围的部分由你的编码助手来写。golang-anything 记录原式做什么，把每条录下来的用例重放到端口上，
> 全对上才算完成。[文档](../install.md)
>
> 它是 [rust-anything](https://github.com/erkamyaman/rust-anything) 的**二号任务**：同一套方法——录行为、证明端口——
> 目标语言换成 Go；Go 与 Rust 不能一一对应的地方（没有 napi、没有 #[no_mangle] 之外的 ABI）给了自己的答案，
> 见 [我们比一号任务多做的](#我们比一号任务多做的)。逐项能力对照：[PARITY.md](../../PARITY.md)。

**Contents:** [它做什么](#它做什么) · [为什么](#为什么) · [安装](#安装) · [上手](#上手) · [结果](#结果) · [它怎么工作](#它怎么工作) · [语言](#语言) · [我们比一号任务多做的](#我们比一号任务多做的) · [命令](#命令) · [安全与隐私](#安全与隐私) · [常见问题](#常见问题) · [更多](#更多) · [License](#license) · [社区](#社区)

## 它做什么

看见一个库、一个 CLI、一个服务里你想要的函数，想把它搬到 Go 里？让编码助手用 golang-anything 去做：它把原式的行为**录下来**，
把端口接到同一批输入上，用**原式的答案**判断端口对不对；对不上就把差异逐条列出来。

它连接的是几件具体的事：`analyze` 把仓库拆成可移植的单元并排序；`record` 用真实调用把行为存进 `cases.jsonl`；
`gate` 是「完成」的定义（每一例都对上、每个导出至少有一例、每个含抛错路径的函数至少有一条会失败的用例）；
`enable` 才让调用方真的走 Go，`disable` 按字节回滚。**分析在你自己的机器上跑**，每条结论都带得出证据与限制。

它**不是**整程序翻译器：`synth` 处理它翻得动的纯函数或按调用建表的端口，其余由你的助手写；golang-anything 负责证明端口和原式一样——或者明确告诉你哪里还没证明。

## 为什么

编码助手让「重写」变便宜了。难的是它之后那个问题：Go 版本是同一个东西吗？同样的输出、同样的报错、同样的边界？

- **完成看行为，不看你的测试。** `gate` 只在那四件事都成立时通过：每一例都对上、每个导出至少有一例、每个含抛错路径的函数至少有一条会失败的用例、每个「留在原式」的导出都带理由。
- **一次一个单元。** 调用方看到同一个 API，其余代码原地不动，`disable` 按字节回滚。
- **整程序也能做，范围是录到的 CLI 命令/HTTP 路由。** `front-door` 接管已录制的命令与路由（也能绑定 library unit），未接管的流量回落到原式，`serve` 可代理环回原式；`app record`/`replay` 与 `app capture` 覆盖 CLI 和 HTTP 录制。生成的前门仍不等价于上游完整语义。
- **跑在你机器上。** 没有遥测、不要账号；`analyze` 不需要模型，不烧 token。
- **在别人写的真实代码上核过。** `Pester` 13/13、`click` 28/28 与 31/31、`commons-lang` 10/10 与 6/6、
  `Newtonsoft.Json` 16/16 与 17/17、`rack` 35/35 与 30/30、`escape-string-regexp` 10/10、`symfony/console` 29/29。
  见 [结果](#结果)。

## 安装

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # 写 claude / cursor 的 MCP 配置（只碰已装的）；codex 打印 TOML 自己贴，见 docs/install.md
golang-anything doctor     # 检查原式需要的运行时，每条都给修法
```

安装、`doctor` 的九项、给 agent 装、卸载与升级：[docs/install.md](../install.md)。
**每条命令怎么用、参数、常见坑：[docs/manual.md](../manual.md)。**

## 上手

把下面这句丢给编码助手，就这一次：

```text
用 `go install github.com/XiaoBinGan/golang-anything@latest` 装好，跑 `golang-anything setup`，
然后 `golang-anything analyze .` 选一个单元，`scaffold` → `record` → 填 `port.go` → `bridge` → `gate`，
直到 gate 通过再 `enable`。
```

想自己一步步来：

```sh
golang-anything analyze testdata/sample                    # 排序后的计划：单元、导出、可移植度、风险
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # 完成的定义
```

`go` 跑本地设置循环：profile（未给 `--unit` 时）→ 挑单元 → scaffold → record → synth → bridge → gate → build → check → report。`synth` 只写它能从原式翻译或按录到的调用建表的部分，所以生成的端口仍可能在 `gate` 失败并要求编码助手继续；`go` 在该失败处停止。

## 结果

别人写的真实代码，跑完整条链（`record` → 手写端口 → `gate`）。每一行都有日期、命令与踩到的语义，
全部记录在 [docs/real-projects.md](../real-projects.md)。

| 项目 | 移植了什么 | 行为 | 端口脚下踩到的语义 |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | PowerShell 的 `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")` **只迭代一次**；`$true -eq "a b  c"` 为真 |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28、31/31 | 双字符前缀；宽为 **0** 的列也要出现（`[['','']] → (0, 0)`） |
| [colorsys](../real-projects.md) | CPython `colorsys.py` —— 6 个颜色转换 | 3,828/3,828 | Python 的 `bool` 是 `int`：`rgb_to_hsv(True,True,True)` 答 `[0,0,true]`；浮点 `%` 取除数的符号 |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10、6/6 | `Boolean` 可为 **null**：`negate(null)` 是 null |
| [commons-lang](../real-projects.md) | `CharUtils` —— 8 个字符判断与 `compare` | 2,554/2,554 | Java 的 `char` 是 16 位无符号码元：`compare` 是码元相减，不是按字节 |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16、17/17 | `(char)` 是 **16 位无符号**强转：`-13 → '#'`、`1048576 → 'W'` |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils` —— `IntLength` / `IntToHex` / `ApproxEquals` | 3,683/3,683 | `(char)` 是对回绕 int32 的 **16 位无符号**强转：`IntToHex(-1) = '/'`；`ApproxEquals` 是严格 `-tol < d1-d2 < tol` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35、30/30 | `split('=', 2)` 单元素时值为 **`nil`**；`to_s` 的拼法 |
| [shellwords](../real-projects.md) | Ruby 4.0 的 `shellwords.rb` —— split / escape / join | 2,484/2,484 | 反斜杠后跟换行保留（Ruby `gsub` 的 `.` 不匹配换行）；`Array#to_s` 是 inspect，`["a"]` 带引号 |
| [escape-string-regexp](../real-projects.md) | 默认导出 | 10/10 | `-` 要写成 `\x2d`，其余特殊字符反斜杠转义 |
| [vercel/ms](../real-projects.md) | `parse` / `parseStrict` / `format` / `ms` | 4,470/4,470 | JS 数字转字符串：`${0.1+0.2}` 是 `0.30000000000000004`，`1e6` 是 `1000000`；`Math.round(-2.5)` 是 `-2`；长度按 UTF-16 码元计 |
| [Fuse.js](../real-projects.md) | `typeGuards` —— `isArray` / `baseToString` / `toString` / `isBlank` / …（10 个导出） | 3,405/3,405 | `isObject(null)` 是 true（`typeof null === "object"`）；`baseToString(-0)` 是 `"-0"`；`[null] + ""` 是 `""`；`isBlank` 会 trim Unicode 空白/BOM |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | 尾部的反斜杠变成**等量的 NUL 字节**：`"x\" → "x\0"` |
| [PEAR XML_Util](../real-projects.md) | `apiVersion` / `createComment` / `createCDataSection` / `createEndElement` / `splitQualifiedName` | 3,112/3,112 | PHP `sprintf("%s")` 的转换：`null → ""`、`true → "1"`、数组 → `"Array"`；CDATA 里的 `]]>` 会被拆成两段 |

同一批仓库的**可搬率**（`analyze` 的数字，不是端口数）：`commons-lang` 1947/1947、`Pester` 616/616、
`date-fns` 414/591、`okio` 2066/2155、`Newtonsoft.Json` 282/285、`symfony/console` 163/546、`rack` 65/77、`flask` 56/57。
`lodash` 是 **0 单元**——UMD 单文件，没有 ESM 导出。

跨语言调用真的通：

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## 它怎么工作

**完成的定义是行为，不是你的测试。** `record` 让原式在生成的和给定的输入上跑，把每次调用的返回、抛出的错误、打印的输出存进
`cases.jsonl`。`gate` 要四件事：每一例都对上、每个导出至少有一例、每个含抛错路径的函数至少有一条会失败的用例、每个「留在原式」的导出都带理由。
`check` 是另一条路：把用例从**真正的 wrapper**（`index.cjs` 或 `portctl`）走一遍，而不是走 `diff` 的替身。

**它不做什么**：`gate` 不跑你的测试、不跑 gofmt/vet——那是这个仓库自己的 `make check`。

**一次只动一个单元。** `analyze` 只报告（排序后的计划）；未给 `--unit` 时 `go` 先 profile 再挑单元，然后依次 scaffold → record → synth → bridge → gate → build → check → report。生成的端口只覆盖 `synth` 能证明的部分；`gate` 失败时 `go` 停止，仍要你修端口，全部用例对上后才 `enable`；`disable` 按字节回滚。

**桥有三种，快的那个不带 cgo。** 长驻 stdio 进程（任何 runtime 都能 spawn，每次调用几十微秒）、`c-shared`
进程内桥（`fast`）与 `wasm`。在 4.0.0 历史基线上四步优化都实测过：JSON 双向 1.4–2.0 µs → 分开传参 0.73 µs →
单字符串入口 0.21–0.23 µs → **批量类型化直调 0.051 µs/次**。同样在该基线上，**单次调用落后 napi 约 3 倍**
（0.215 µs 对 0.073 µs，结构性的），只有**批量**这条形态能压到它以下（0.051 对 0.073）；6.3.0 对比尚未重测，数字见 [PERF.md](../../PERF.md)。

**整程序今天覆盖：CLI argv、HTTP 抓包、HTTP 路由与 shadow。** `app record` 用 argv/stdin/env 跑 CLI，并保存退出码、stdout 与 stderr；它不记录写了哪些文件，也不记录 HTTP 应答。其余 `app` 子命令是真实后端，不是别名：`capture` 是环回 HTTP/1.x 代理，写 trace 元数据，`--save-cases` 只为通过跳过规则的交换写可回放的明文 fixture；`inspect` 读取 CLI cases 或 capture 的 `trace.jsonl`（可按 method/status/耗时过滤并查看 payload）；`shadow-replay` 通过 `--build` 回放录到的依赖调用 trace；`client-check` 跑 7 个离线 suite（`sse` `retry` `cancel` `schema` `credentials` `memory` `transport`）或 `--local` 传输检查；`shadow` 在同一批实时 HTTP 请求上并行跑构建与原式，并记录脱敏后的差异（`--keep` 保存去除凭据头的可回放请求）。`app replay` 现在可回放 CLI cases、capture 录下的 HTTP fixtures 与 library front-door 的 units。11 个 `app` 子命令包含 `front-door`/`wire`/`lift`/`drift`，它们与顶层 `front-door` 委派到同一实现；顶层入口现有 `new`（CLI/HTTP/library）、`wire`（命令/路由/library unit）、library 的 `build`/`replay`、`lift`/`drift`，以及 `serve`（仅代理，不接 unit 的回环原式）；未接管的命令或路由仍回落到原式。它与上游仍非完全等价。

**原式还在改？** `fuzz` 用新种子找录不到的分歧；`refresh` 重新生成绑定并明说字节有没有变；`map` 给出「每个单元、它的 crate、用例数、上次 diff」。

**你把关。** 端口行为你改对了，就写进提交；每一步都有可复现的证据，RED 与 GREEN 都在 [RECORD.md](../../RECORD.md) 与
[docs/rounds.md](../rounds.md) 里。

## 语言

**路线图上的十七种语言已全部在 parse 接线**：十六种已打通端到端 record；Go 在路线图上仍是 analyze-only，现已补上 record/scaffold 的 P1 基础（尚未接 gate/check 的完整 CLI 闭环与 takeover）；Scala 已补 record、fuzz、bench、profile 与 takeover；Elixir 已补 record、fuzz、bench、profile 与 takeover；C、C++ 与 Go 还没有 takeover。
下面第一张表是路线图，第二张表是**已经能接管调用方**的那十四种——`enable` 会改动原式，那张表的每一行都能被代码核对。

| 语言 | 状态 | 核对在什么上 |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | `vercel/ms`（`parse` / `parseStrict` / `format` / `ms`）：`gate` 4,470/4,470，`check` 走 `portctl` 8,820/8,820；Fuse.js `typeGuards`（10 个导出）：`gate` 3,405/3,405，`check` 6,788/6,788，`bench` 3.14x；真实库 `port-rs`，`gate` 328/328；`enable`/`disable` 字节一致 |
| Python | **Verified** | CPython 的 `colorsys.py`（6 个函数）：`gate` 3,828/3,828，`check` 走 `portctl` 6,288/6,288，`bench` 3.81x；本仓 fixture：`record` 19 例；启用答 7、关闭答 6 |
| Ruby | **Verified** | Ruby 4.0 的 `shellwords.rb`（3 个函数）：`gate` 2,484/2,484，`check` 走 `portctl` 4,719/4,719，`bench` 15.72x；本仓 fixture：`promote` 重开类 |
| PHP | **Verified** | PEAR `XML_Util`（5 个静态方法）：`gate` 3,112/3,112，`check` 走 `portctl` 6,224/6,224，`bench` 4.12x；PEAR `Validate`（`validGroupName` / `validState` / `getValidStates` / `validVersion`）：`gate` 2,361/2,361，`check` 走 `portctl` 4,722/4,722，`bench` 4.93x，`report` 4.85x，`fuzz` 120/120，覆盖率 4/590；本仓 fixture：代理类过 `php -l`；`enable` 字节一致 |
| Java | **Verified** | `apache/commons-lang` 的 `CharUtils`（8 个静态方法）：`gate` 2,554/2,554，`check` 走 `portctl` 5,108/5,108，`bench` 4.14x；`ClassPathUtils` 的 `packageToPath` / `pathToPackage`（4 个 `Class<?>` 重载 Blocked）：`gate` 2,482/2,482，`check` 走 `portctl` 4,964/4,964，`bench` 1.11x，`report` 1.14x，`fuzz` 60/60，覆盖率 2/201；本仓 fixture：代理过 `javac`；`enable` 后答 7 |
| Kotlin | **Verified** | `arrow-kt/arrow` 的 `arrow-core` `kotlin/arrow/core/string.kt`（`String.escaped()`）：`gate` 2,391/2,391，`check` 走 `portctl` 4,782/4,782，`bench` 1.58x slower（Kotlin 原式 vs 通用 Go 端口），`report` 0.64x，`fuzz` 30/30，覆盖率 3/5（60.0%）；`glureau/klevenshtein` 的 `CharSequence.levenshtein`（Kotlin 第二个真实单元）：`gate` 2,421/2,421，`check` 走 `portctl` 4,698/4,698，`bench` 1.42x slower，`report` 0.68x，`fuzz` 30/30，覆盖率 66.7%（16/24），精确匹配原库 off-by-one 循环与 UTF-16 索引；`doyaaaaaken/levenshtein-distance-sample` 的 `checkDistance`（Kotlin 第三个真实单元）：`gate` 2,421/2,421，`check` 走 `portctl` 4,842/4,842，`bench` 2.80x slower，`report` 0.34x，`fuzz` 30/30，覆盖率 53.1%（17/32），UTF-16 code unit DP；本仓 fixture：含 `object`/companion/`@JvmStatic` |
| C# | **Verified** | Newtonsoft.Json 的 `MathUtils`（`IntLength` / `IntToHex` / `ApproxEquals`）：`gate` 3,683/3,683，`check` 走 `portctl` 7,366/7,366，`report` 1.13x；Google.Protobuf 的 `CodedOutputStream.ComputeSize`（19 个标量方法）：`gate` 2,682/2,682，`check` 走 `portctl` 5,364/5,364，`bench` 3.27x，`report` 含桥 2.93x，覆盖率 47/260；`WireFormat.GetTagFieldNumber(uint)`（`GetTagWireType` enum 返回 / `MakeTag` enum 参数 Blocked）：`gate` 2,316/2,316，`check` 走 `portctl` 4,632/4,632，`bench` 30.90x，`report` 2.75x，`fuzz` 30/30，覆盖率 1/76；本仓 fixture：代理过 `dotnet build`；`enable` 后答 7 |
| PowerShell | Tested | 本仓 fixture；`enable` 后 `Get-Twice 3` 答 7；`profile` 用 `Set-PSBreakpoint -Command` 记录函数入口时间戳 |
| C | **Verified** | zlib 的 `adler32.c`（`adler32_combine` / `adler32_combine64`）：`gate` 2,754/2,754，`check` 走 `portctl` 5,508/5,508，`bench` 9.94x slower（clang 内联 vs Go 通用端口），覆盖率 3.2%（28/879）；zlib 的 `crc32.c`（`crc32_combine_gen64` / `crc32_combine_gen` / `crc32_combine_op` / `crc32_combine64` / `crc32_combine`；3 个导出 Blocked）：`gate` 3,615/3,615，`check` 走 `portctl` 7,230/7,230，`bench` 9.94x slower，`report` 0.11x，`fuzz` 150/150，覆盖率 1.7%（46/2720）；`HKU-BAL/Clair3` 的 `src/levenshtein.c`（`levenshtein(const char*, const char*)`；`levenshtein_n` 的调用方长度参数可读越界，用 `--only` 排除）：`gate` 2,421/2,421，`check` 走 `portctl` 4,842/4,842，`bench` 25.92x slower，`report` 0.04x，覆盖率 76.3%（45/59），`fuzz` 30/30；本仓 fixture：sweep 每轮跑一次 |
| C++ | **Verified** | `fmtlib/fmt` 的 `test/static-export-test/library.cc`（`foo()` 无参，经 `fmt::format(FMT_COMPILE("foo bar {}"), 4242)` 返回 `"foo bar 4242"`）：`gate` 1/1，`check` 走 `portctl` 2/2，`bench` 5.95x faster，`report` 4.00x，覆盖率 3/4（75.0%），`fuzz` 30/30；`brookhong/kv` 的 `levenshtein.cpp`（`levenshtein(const char*, const char*)`，按字节的 Levenshtein + 相邻换位代价）：`gate` 2,421/2,421，`check` 走 `portctl` 4,842/4,842，`bench` 14.31x slower，`report` 0.09x，覆盖率 50.0%（29/58），`fuzz` 30/30；`f3d-app/f3d` 的 `library/src/levenshtein.cxx`（`f3d::detail::levenshtein(const std::string_view&, const std::string_view&)`，命名空间函数）：`gate` 2,421/2,421，`check` 走 `portctl` 4,842/4,842，`bench` 10.03x slower，`report` 0.10x，覆盖率 56.9%（37/65），`fuzz` 30/30。C++ record 现在会找 `include/`/`private/`/`inc/` 头目录，在 fmt 时加 `FMT_HEADER_ONLY`，在 unit 之前预包含标准头（unit 里的 `min` 宏不再破坏 libc++），提取 C++ 命名空间内函数时保留限定名并把 `std::string_view` 映射为 String；bench 用与 scaffold 相同的标识符清洗把限定导出名变成 Go 名，对 `std::string` 返回值用 `.size()`；fuzz 对 C++ 加 `-std=c++17` 与 `std::string` 版 `emit_str`。本仓 fixture；sweep 每轮跑一次；`profile` 可用 macOS `sample` 采样带 `-g` 的 C++ 原生可执行文件（按函数名回退到 unit） |
| Rust | **Verified** | `rapidfuzz/strsim-rs`（`jaro`、`jaro_winkler`、`levenshtein`、`normalized_levenshtein`、`osa_distance`、`damerau_levenshtein`、`normalized_damerau_levenshtein`、`sorensen_dice`）：`gate` 2,784/2,784，`check` 走 `portctl` 5,568/5,568，`bench` 320.85x faster，`report` 274.29x，覆盖率 27.7%（323/1166），`fuzz` 240/240；泛型函数与 `hamming`（enum 返回）保持 Blocked。`Noskcaj19/rust-levenshtein`（`distance(&str,&str)`）：`gate` 2,360/2,360，`check` 走 `portctl` 4,708/4,708，`bench` 391.75x faster，`report` 334.83x，覆盖率 23.0%（17/74），`fuzz` 30/30；原式用字节长度索引字符、多字节输入会 panic，端口复现该错误；Rust bench 现在对 panic 的生成调用 catch_unwind。`sophistic/fast-levenshtein`（`levenshtein(&str,&str)`）：`gate` 2,360/2,360，`check` 走 `portctl` 4,720/4,720，`bench` 126.47x faster，`report` 124.09x，覆盖率 16.3%（79/486），`fuzz` 30/30。本仓 fixture：`record` 用 `rustc`/cargo 把生成的 harness 和单元一起编，`gate` 比对答案。标量参数与 `bool`/数字/`String`/`char`/`Vec<u8>` 参数和 `bool`/数字/`String`/`Option`/`Result`/`Vec` 返回能录；`&self` 方法、结构体返回、没有字面量的参数会被**标 Blocked 并写明原因**（`rustBlockUnsupported`），引用了别的 crate 的单元也一样——405k 行的 Rust 工作区给出了 424 个可规划单元，这就是目前能录的那一类。顶层函数（Display 参数）通过内联 tab 协议模块接管；`&self`、结构体返回与其它 crate 保持 Blocked；`profile` 可用 macOS `sample` 采样带 `-g` 的 Rust 原生可执行文件 |
| Swift | **Verified** | `atacan/swift-string-similarity`（`Sources/StringSimilarity/StringSimilarity.swift`；`--only` 6 个函数：`levenshteinDistance`、`levenshteinSimilarity`、`damerauLevenshteinDistance`、`damerauLevenshteinSimilarity`、`tokenSimilarity`、`tokenSortSimilarity`）：`gate` 3,030/3,030，`check` 走 `portctl` 6,060/6,060，`bench` 1.44x faster，`report` 1.43x，覆盖率 26.3%（84/320），`fuzz` 180/180；optional 返回/枚举参数保持 Blocked，jaro 与 mostFreqK 系列因原式在长度 1 区间和负 prefix k 上会 trap 被 `--only` 排除。`arraypress/swift-text-diff` 的 `TextDiff/Core/JaroWinkler.swift`（Swift 第二个真实单元：`JaroWinkler.jaro` / `similarity`）：`gate` 2,542/2,542，`check` 走 `portctl` 5,084/5,084，`bench` 2.82x faster，`report` 2.88x，覆盖率 28.6%（6/21），`fuzz` 60/60；`TextDiff/Core/Levenshtein.swift`（Swift 第三个真实单元：`Levenshtein.distance` / `similarity`）：`gate` 2,542/2,542，`check` 走 `portctl` 5,084/5,084，`bench` 1.13x faster，`report` 1.24x，覆盖率 27.3%（6/22），`fuzz` 60/60；record/bench/fuzz 现在收集同一 SwiftPM 模块 `Sources/<Target>` 下的其它源文件。`record` 生成 `main.swift` 并按 Swift 外部标签调用，`swiftc` 编译运行；`enable` 接管顶层函数与单个类型内的 static/class 函数（`Port.swift` + `portctl`） |
| Lua | Tested | 顶层 `function` / `local function` 导出提取；本仓 fixture：`luajit` 下 `record` 两个函数 68 例（local 通过 appended return 加载），`fuzz` 走生成的 `LuaAnswersSource` runner，`bench` 用 `LuaBenchSource` 计时，record 通过 debug hook 收集 Lua 行覆盖，`profile` 用 Lua debug call/return hook；`enable` 在 chunk 末尾重定义函数（`port.lua` + `portctl`） |
| Scala | Tested | `object` 方法与 Scala 3 顶层 `def`；生成 Scala recorder 通过 scala-cli 录模块/顶层函数；`fuzz` 用 ScalaAnswersSource，`bench` 用 ScalaBenchSource，`profile` 用 JFR，`record` 用 ASM agent 收集行覆盖；`enable` 重命名 `def` 并用 `GoPort` 包装（`Port.scala` + `portctl`） |
| Bash | Tested | 顶层 `name() {}` / `function name {}` 提取；位置参数 `$1..$9` 推断为 `argN`；本仓 fixture：`record` 用生成 Bash harness 录 `twice` 19 例，`fuzz` 走 `BashAnswersSource`，`bench` 用 `BashBenchSource`，record 通过 Bash xtrace/BASH_XTRACEFD 收集行覆盖，`profile` 解析带时间戳的 xtrace；`enable` 重定义函数（`port.sh` + `portctl`） |
| Elixir | Tested | `defmodule` 的公开 `def`；生成 Elixir recorder 录模块函数；`fuzz` 用 ElixirAnswersSource，`bench` 用 ElixirBenchSource，`profile` 用 Erlang eprof，`record` 用 `:cover` 收集行覆盖；`enable` 用 `defoverridable` + `GoPort`（`port.exs` + `portctl`） |
| Go | analyze only | 包级导出的自由函数，标量参数/结果和可选 trailing error。P1 record/scaffold 基础已落地：包级 Go 录制（标量调用、trailing error、`--inputs`/`--only`、多文件指纹）与原生签名 scaffold 桩；gate/check CLI 闭环与 takeover 未接 |

**Verified** = 在别人写的真实代码上端到端跑通过；**Tested** = 由本仓的测试与九语言 sweep 覆盖；
**analyze only** = grammar 与导出提取已接、`analyze` 能读；Go 另外有 P1 record/scaffold 工作，但 gate/CLI 闭环与接管还没接。**Planned** = grammar 已在 `smacker/go-tree-sitter` 里，导出提取、录制器与接管还没做——**没有接线之前不写进下面这张表**。

### 已经能接管调用方的十四种

| 语言 | 状态 | 接管（`enable`） | 核对方式 |
| --- | --- | --- | --- |
| TypeScript / JavaScript | **Verified** | 有 | 真实库 `port-rs`：`gate` 报 `328/328 recorded cases match`，`enable`/`disable` 字节一致 |
| Python | Tested | 有（重绑模块属性） | 本仓 fixture；`record` 报 `19 cases for 1 functions`；启用时答 7、关闭后答 6 |
| Ruby | **Verified** | 有（重开类） | Ruby 4.0 `shellwords.rb` `gate` 2,484/2,484；本仓 fixture：`promote` 重开类原地加实例入口 |
| PHP | **Verified** | 有（重命名 + 包装） | PEAR `XML_Util` `gate` 3,112/3,112；本仓 fixture：`promote` 生成代理类并过 `php -l`；`enable` 字节一致 |
| Java | **Verified** | 有（保持原返回类型） | `apache/commons-lang` `CharUtils` `gate` 2,554/2,554；本仓 fixture：`promote` 代理过 `javac`；`enable` 后 `java` 答 7 |
| Kotlin | Tested | 有（顶层与 `object`） | 本仓 fixture；含 `object`/companion/`@JvmStatic`；`enable` 两条链 |
| C# | **Verified** | 有（类内块） | Newtonsoft.Json `MathUtils` `gate` 3,683/3,683；本仓 fixture：`promote` 代理过 `dotnet build`；`enable` 后 `dotnet run` 答 7 |
| C / C++ | Tested | — | 本仓 fixture（sweep 每轮九语言的 C/C++ 行） |
| PowerShell | Tested | 有（重新定义同名函数） | 本仓 fixture（sweep 里最快的一行）；`enable` 后 `Get-Twice 3` 答 7 |
| Swift | Tested | 有（顶层函数与单个类型内的 static/class func） | 本仓 fixture；`enable` 后 `swiftc` 编译调用 Go 端口答 7/8、`disable` 字节一致 |
| Rust | Tested | 有（顶层函数；内联 tab 协议模块） | 本仓 fixture；`enable` 后 `rustc` 编译调用 Go 端口答 7、`disable` 字节一致 |
| Bash | Tested | 有（重定义函数） | 本仓 fixture；`port.sh` + `portctl`（tab）；`enable` 后调用走 Go、`disable` 字节一致 |
| Lua | Tested | 有（chunk 末尾重新赋值） | 本仓 fixture；`port.lua` + `portctl`（tab）；`enable` 后调用走 Go、`disable` 字节一致 |
| Elixir | Tested | 有（`defoverridable` + `GoPort`） | 本仓 fixture；`port.exs` + `portctl`（JSON）；`enable` 后调用走 Go、`disable` 字节一致 |
| Scala | Tested | 有（重命名 + `GoPort`） | 本仓 fixture；`Port.scala` + `portctl`（tab）；`enable` 后调用走 Go、`disable` 字节一致 |

**Verified** = 在别人写的真实代码上端到端跑通过；**Tested** = 由本仓的测试与九语言 sweep 覆盖。
每一种语言的块长什么样、为什么那六种要先重命名、各自的限制：[docs/enable.md](../enable.md)。
Python 的端口为什么一半是「模拟 CPython 的报错」：[docs/python.md](../python.md)。

## 我们比一号任务多做的

同一套方法，Go 这一侧有六件东西是 [rust-anything](https://github.com/erkamyaman/rust-anything) 里没有的——
前四条是「Go 没有 napi/PyO3 对等物」逼出来的设计，后两条是把「证明」再往前推一步。

| 我们多做的 | 为什么需要 | 证据 |
| --- | --- | --- |
| **三套桥**：stdio / `c-shared` / wasm | Rust 用 napi-rs 直接进进程；Go 没有对等物，所以桥本身成了设计对象 | `bridge` 写长驻进程，`fast` 只编进程内桥，`wasm` 出第三种产物 |
| **`wasm` 的批量类型化直调 0.051 µs/次** | 单次调用在 4.0.0 基线上落后约 3 倍（0.215 对 0.073，cgo + 两次 napi 取串）；批量是唯一能压到它以下的形态 | 4.0.0 基线上四步实测：1.4–2.0 → 0.73 → 0.21–0.23 → **0.051**；批量 0.051 对 napi 0.073；6.3.0 未重测（口径见 [PERF.md](../../PERF.md)） |
| **`jswire` 保住 JSON 装不下的语义** | `-0`、UTF-16 代理对、`undefined` 在 JSON 里会变成 `0`、乱码、`null` | 线上格式带 `{"$number":"-0"}`、`{"$utf16":[…]}`、`{"$undefined":true}` |
| **`promote`：不碰状态的实例方法也能进端口** | 库里的方法常常是实例方法，而桥只搬函数 | Ruby 重开类、PHP/Java/Kotlin/C# 生成代理并各自过编译器；`--revert` 字节一致 |
| **`check`：从真 wrapper 复核** | `diff` 走的是替身；替身对了不等于真调用链对了 | 端口还是脚手架时逐例报 `want <nil>, got not implemented`；wrapper 自己退出才退化成「still the scaffold」 |
| **`shadow` / `shadow-report`：切之前先并行跑** | `enable` 是有风险的最后一米，Rust 那边没有这一步 | 并行跑两边、返回**原式**答案并记录差异，报告按函数汇总 |

另外三件是门禁形状上的差别：`scaffold` 直接生成**带类型化入口**的 Go 桩（`args []any` → `func(string) int`），
`--test-coverage` 用原式的测试找出「没人碰的导出」，`analyze` 对闭包/Promise/Map/Set/迭代器**直接拒绝**并说明理由。
Go 独有顶层入口共十条：`check` `fast` `promote` `scaffold` `shadow-report` `synth` `wasm` `front-door` `projects` `equiv`。`front-door` 替代上游 `app front-door`/`wire`/`lift`/`drift`，不是上游顶层命令。对 rust-anything 6.3.0，目前只有 `cases` 标为完整对齐，其余见 [PARITY.md](../../PARITY.md)。

## 命令

| 命令 | 做什么 |
| --- | --- |
| `golang-anything analyze <repo>` | 排序后的移植计划：单元、导出、可移植度、风险 |
| `golang-anything profile <repo> -- <workload>` | 真实负载下哪些函数热，该先移植谁 |
| `golang-anything scaffold --unit U <crate>` | 生成 crate 骨架与 `port.go` 桩（含类型化入口） |
| `golang-anything record --unit U <crate>` | 录制原式每一例的返回、异常、输出（`--inputs` 回放真实调用） |
| `golang-anything bridge <crate>` / `build <crate>` / `fast <crate>` | 写 `answer.go` / 编出 stdio 桥与进程内桥 / 只建进程内桥 |
| `golang-anything diff <crate>` / `bench <crate>` / `fuzz <crate>` | 逐例比对 / 计时 / 新种子找分歧 |
| `golang-anything gate <crate>` | 完成的定义 |
| `golang-anything enable` / `disable <crate>` | 把调用方切到 Go，或按字节回滚 |
| `golang-anything shadow` / `shadow-report <crate>` | 切之前先并行跑，返回原式答案并记差异 |
| `golang-anything promote --unit U [--revert] <repo>` | 给不碰状态的实例方法写入口（Ruby/PHP/Java/Kotlin/C#） |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md`+卡片 / `PORT-MAP.md` / 重生成绑定 / 打包给别人装 |
| `golang-anything cases <crate>` | 按函数汇总用例/错误率/错误类别（`--stats`、`--minimize`、`--json`） |
| `golang-anything projects <folder>...` | 扫描项目根并汇总 analyze 单元数（`--depth`、`--json`）；空目录或不存在的目录会报错 |
| `golang-anything coverage <crate>` | 查看 record 记录的行覆盖率和每个函数的用例数（`--json`）；会校验 `coverage.json` 自洽 |
| `golang-anything log <repo>` | 查看 enable/disable/gate 写入的审计条目（`--json`） |
| `golang-anything rules <root>` | 列出或追加 `RULES.md` 中的端口规则（`--add`、`--json`）；读取不创建文件，空规则被拒绝 |
| `golang-anything contract [crate]` | 校验录制完整性并打印 contract digest（`--check`、`--json`） |
| `golang-anything docs brief <crate>` / `docs explain [topic]` | 一屏 crate 摘要或文档主题 |
| `golang-anything next [crate]` | 建议下一次 record/gate 步骤（`--json`） |
| `golang-anything confidence [crate]` | 汇总已录制证据覆盖（`--json`）；会校验 `coverage.json` 自洽 |
| `golang-anything new <dir>` | 创建带 `spec/` 的 Go app 骨架；拒绝非法名称并固定生成文件顺序 |
| `golang-anything worth-it <repo> -- <workload>` | profile 后推荐可移植热点单元（`--target`、`--json`） |
| `golang-anything obligations [repo]` | 列出源码 exports 作为 obligations（`--json`、`--write`） |
| `golang-anything spec approve/check [dir]` | 审批/检查 `spec/cases/*.json`（`--case`、`--json`）；`check --json` 输出单个结构化文档（审批结果 + 可选运行结果），审批失败时不执行 cases |
| `golang-anything selftest` | 运行内建证据自检（`--json`）；临时目录错误会返回，不再把文件漏进工作目录 |
| `golang-anything result <id>` | 读取保存的 JSON 结果（`--pointer`、`--offset`、`--limit`、`--dir`）；拒绝路径穿越、尾随 JSON 和负切片，并正确处理 RFC 6901 空 key |
| `golang-anything explore [crate]` | 汇总不同的 args/outcome 状态（`--states`、`--dot`、`--json`）；拒绝负的 states 并稳定排序 |
| `golang-anything equiv <crate> --reference FILE` | 在 recorded cases 上比较当前端口与参考端口 |
| `golang-anything mutate <crate>` | 变异 `port.go` 整数字面量并用 cases 检查是否杀死（`--limit`、`--variant`、`--json`） |
| `golang-anything app record` / `replay` / `capture` / `inspect` / `shadow-replay` / `client-check` / `shadow` / `front-door` / `wire` / `lift` / `drift` | CLI 按 argv/stdin/env 录制/回放并比对退出码、stdout、stderr（不记录文件写入），`replay` 也可回放 captured HTTP 与 library cases / 环回 HTTP 抓包代理及 trace/fixture 检查 / 依赖调用 trace 回放 / 7 个 suite 或本地 client 检查 / 实时 HTTP shadow 并输出脱敏差异 / 最后四个委派到顶层 `front-door` |
| `golang-anything front-door new` / `wire` / `build` / `replay` / `lift` / `drift` / `serve` | 顶层 Go 替身，对应上游 `app front-door`/`wire`/`lift`/`drift`：CLI、HTTP 与 library 前门；未接管流量回落原式；`serve` 只代理环回原式；与上游相比仍部分实现 |
| `golang-anything go <repo> -- <workload>` | profile（或 `--unit`）→ 挑单元 → scaffold → record → synth → bridge → gate → build → check → report；gate 失败即停止 |
| `golang-anything check` / `wasm` / `clean <crate>` | 自检（走真 wrapper）/ wasm 产物 / 清构建产物 |
| `golang-anything setup` / `doctor` / `mcp` | 装给 agent / 查运行时 / MCP 服务器 |

> `map` 的 `Last diff` 与 `Built` 两列读的是**本机**留下的 diff 报告与 `portctl`，所以在跑过 `diff`/`build` 的机器上重跑 `map`
> 会让这两个提交过的文件变脏；干净的克隆读到的是 `not run` 与 `no`。判「过期」只比其余列（`doccheck` 规则 33 就是这么做的）。

全部命令：`analyze` `record` `scaffold` `diff` `gate` `build` `fast` `bridge` `bench` `map` `clean` `doctor` `wasm` `check`
`enable` `disable` `promote` `shadow` `shadow-report` `fuzz` `refresh` `report` `package` `app` `front-door` `profile` `go`
`mcp` `setup`。完整的参数与行为见 `golang-anything --help`，以及与 [rust-anything 6.3.0](https://github.com/erkamyaman/rust-anything) 的逐项对照 [PARITY.md](../../PARITY.md)：
Go 共 48 个顶层入口：37 个与上游同名，1 个 `docs` 合并承接上游 `brief`/`explain`，另有 10 个 Go 独有入口（`check` `fast` `promote` `scaffold` `shadow-report` `synth` `wasm` `front-door` `projects` `equiv`）；上游的 40 个含自动生成的 `help`，Go 的 `--help` 是标志位，不计入这 48 个入口。目前只有 `cases` 标为完整对齐，其余部分实现。`front-door` 替代上游 `app front-door`/`wire`/`lift`/`drift`，不是上游顶层命令。

`profile` 与 `go` 都接受两种 workload 写法：`--command CMD` 或 `-- <workload>`；两种都已实现。

顶层命令与 `app` 子命令的已知 flags 可以出现在位置参数前后；未知 flags 和 `--` 之后的参数保持原始顺序。

## 安全与隐私

`record` 会**真跑原式的代码**。请在副本上工作，把服务指向测试库。`record` 写到 crate 目录；`app record` 写到
`<repo>/golang-anything-cases/`，不是 crate 目录。`app capture` 的 `trace.jsonl` 只保留固定类别的元数据；`--save-cases` 只为通过跳过规则的交换写明文回放 fixture。`app shadow` 记录脱敏差异，`--keep` 保存的可回放请求会去掉凭据头。

golang-anything 跑在你的机器上：CLI 与 MCP 服务器不把代码、录制或结果发到任何地方，不收集遥测，也不需要账号。
会联网的是你自己或你的助手跑的东西——`go install`、原式需要的包管理器。

## 常见问题

**它能自动把我的代码改成 Go 吗？** 不能，也不打算。Go 由你的编码助手写；golang-anything 负责「录行为、证明端口」，
并把没证明的部分（返回对象的单元、标了 Blocked 的导出及原因）**明确说出来**。

**端口「完成」是什么意思？** 四条同时成立：每一例都对上、每个导出至少有一例、每个含抛错路径的函数至少有一条会失败的用例、
每个「留在原式」的导出都带理由。`gate` 打印的就是这四条。

**我的代码会被上传吗？** 不会。CLI 与 MCP 服务器不发任何东西出去，没有遥测、不需要账号；会联网的只有你自己跑的
`go install` 与原式需要的包管理器。

**支持哪些语言？** 路线图上的十七种语言已全部在 parse 接线（TypeScript/JavaScript、Python、Ruby、PHP、Java、Kotlin、C#、PowerShell、C、C++、Swift、Rust、Lua、Bash、Scala、Elixir、Go；Go 仍为 analyze-only，另有 P1 record/scaffold 基础，gate/check 完整闭环与 takeover 未接；Scala 与 Elixir 有 record、fuzz、bench、profile 与 takeover），见 [语言](#语言)。

**和 rust-anything 什么关系？** 同一套方法的二号任务，目标语言换成 Go；Go 没有 napi 对等物的地方给了自己的答案，
逐项对照见 [PARITY.md](../../PARITY.md)。

**记录会跑我的代码吗？** 会——`record` 真的执行原式。请在副本上工作，把服务指向测试库。

## 更多

- **官网**：[xiaobingan.github.io/golang-anything](https://xiaobingan.github.io/golang-anything/) —— 同一份产品页，做成了网页。

- [docs/rounds.md](../rounds.md)：从新到旧的开发日志——每一轮改了什么、拿什么命令验的、哪一步判断错了。
- [RECORD.md](../../RECORD.md)：修过什么、怎么发现的，每一条都见过红。
- [PARITY.md](../../PARITY.md)：与 rust-anything 的逐项对照；[PERF.md](../../PERF.md)：性能口径，数字只写在那里。
- [docs/manual.md](../manual.md)：操作手册——一个单元的完整生命周期、接管调用方、整程序、性能、交付、给 agent 用、常见坑。
- [docs/real-projects.md](../real-projects.md)：真实仓库的逐语言结果；[docs/enable.md](../enable.md)：接管机制；
  [docs/install.md](../install.md)：安装与卸载；[docs/python.md](../python.md)：动态语言的端口。
- [ROADMAP.md](../../ROADMAP.md)：还没做的与为什么；[CONTRACT.md](../../CONTRACT.md)：对外承诺；
  [CHANGELOG.md](../../CHANGELOG.md)：改了哪些用户看得见的东西；[EVAL.md](../../EVAL.md) 与 [FINAL.md](../../FINAL.md)：评测与结项材料。
- [CONTRIBUTING.md](../../CONTRIBUTING.md)：怎么跑门禁；[RELEASE.md](../../RELEASE.md)：怎么发版。

## License

MIT，见 [LICENSE](../../LICENSE)。你仓库里生成的端口与代码是你的。

## 社区

问题与想法走 [issues](https://github.com/XiaoBinGan/golang-anything/issues)；想先看别人的用法，
从 [docs/rounds.md](../rounds.md) 里挑一轮你关心的读。
