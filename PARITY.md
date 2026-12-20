# 与 rust-anything 的能力对照

目标：**全部 44 条命令对齐**，并在性能上超过它（桥接单次调用、diff/record 吞吐、工具启动）。

**当前：50 行——43 行对应上游命令（44 个上游命令：`setup` 与 `mcp` 共用一行），7 行自创（`check` `fast` `promote` `scaffold` `shadow-report` `synth` `wasm`）。**

这个数字由 `scripts/doccheck.sh` 算出来并核对，不是记着的：它取 `--help` 的命令集合减去 PARITY 左列的集合。
性能五项里四项赢、一项（`--help` 冷启动）慢 0.1 ms，原因与实测见 [PERF.md](PERF.md) 的「启动的下限」一节。

图例：`✅` 已实现并测过 · `🟡` 部分（说明差在哪） · `⬜` 未做

| # | rust-anything | golang-anything | 状态 | 说明 |
| --- | --- | --- | --- | --- |
| 1 | `analyze` | `analyze` | ✅ | tree-sitter 解析 TS/TSX/JS：导出、参数与返回类型、`throw` 行、导入、风险；波次、readiness、priority、start_here 用同一套公式 |
| 2 | `bridge` | `bridge` | ✅ | 生成 `index.cjs`、`port.py`、stdio 桥 |
| 3 | `refresh` | `refresh` | ✅ | 从清单重生成 `wire.go`/驱动/清单/包装器，**不动 `port.go`**（有测试） |
| 4 | `record` | `record` | ✅ | 按声明类型生成边界值；`--inputs` 回放真实调用；`--test-coverage` 跑原式测试找没人碰的导出；源指纹 |
| 5 | `build` | `build` | ✅ | `go build` 出 `portctl`；`--fast` 额外出 c-shared 库 + N-API addon |
| 6 | `diff` | `diff` | ✅ | 按调用配对（不是行号）；键序无关、浮点容差、错误类型比较、panic 对应异常 |
| 7 | `bench` | `bench` | ✅ | 两侧同法计时，逐函数 + 几何平均 |
| 8 | `fuzz` | `fuzz` | ✅ | 新种子生成未录过的输入，两侧对比；`--seed` 可复现，`--keep` 把失败用例写进 `cases.jsonl` 让 `gate` 从此盯住 |
| 9 | `profile` | `profile` | ✅ | `node --cpu-prof` 跑真实负载，按**自身耗时**排热点函数并映射到单元；runtime 帧与 `node_modules` 剔除 |
| 10 | `go` | `go` | ✅ | 一条命令：profile → 选最热的可移植单元 → scaffold + record + 包装器，并打印下一步 |
| 11 | `enable` | `enable` | ✅ | 在原式末尾插一段标记块，把导出重绑到 Go 端口；`--only` 选函数，`--async` 走 stdio；未构建或导出名写错直接拒绝 |
| 12 | `disable` | `disable` | ✅ | 精确移除该块，文件回到**字节一致**（有测试断言） |
| 13 | `report` | `report` | ✅ | `REPORT.md` + `card.svg`（840×240，不通过时换色），数字全部来自当场跑的 `diff`/`bench` |
| 14 | `clean` | `clean` | ✅ | 删 `work/`、`portctl`、`cmd/gobench`，不动源码 |
| 15 | `shadow` | `shadow` | ✅ | 生成 `shadow.cjs`：同一调用跑原式与端口，比对后**返回原式的答案**，差异写 `shadow.jsonl` |
| 16 | `gate` | `gate` | ✅ | 每例匹配 + 每个 `throw` 必须有录到的失败用例 + 导出不缺 + 不许 panic |
| 17 | `package` | `package` | ✅ | 三种形态（library / cli / service）：npm 主包 + 每平台子包 + Go module + Dockerfile + GitHub Actions；重跑只替换上次写的文件 |
| 18 | `app record` | `app record` | ✅ | 黑盒跑整程序（argv/stdin/env 进，stdout/stderr/exit 出），每例跑两次以识别不稳定输出 |
| 19 | `app replay` | `app replay` | ✅ | 任意构建回放；自动把程序路径替换成 `<prog>`，所以换路径不等于是行为变化 |
| 20 | `front-door new` | `front-door new` | ✅ | 生成接管入口的 Go 二进制：录制到的命令按 argv 分发，接管的走 Go，其余原样转给原程序（可 `GOLANG_ANYTHING_TRACE` 计数） |
| 21 | `front-door wire` | `front-door wire` | ✅ | 把某条录制命令接到端口的某个函数；未录制的命令拒绝（没有证据） |
| 22 | `front-door lift` | `front-door lift` | ✅ | 全部命令接管后才允许：删掉 fallback 分支与其 import，变成纯 Go 应用 |
| 23 | `setup` / `mcp` | `setup` + `mcp` | ✅ | `mcp` 是 JSON-RPC over stdio：**15 个工具**——CLI 已经实现的命令全部委托过去（`check`/`doctor`/`bench`/`shadow-report`/`enable`/`disable`/`clean`/`refresh` 通过捕获命令输出来回答，不写第二份实现），加上原本就有的 7 个；`setup` 把服务器注册进已装 agent。用官方 MCP SDK 客户端核对过（`scripts/mcp-client.mjs`） 的配置，只加自己的键 |
| 24 | `map` | `map` | ✅ | 写 `PORT-MAP.md`：每个单元、它的 crate、用例数、上次 diff、是否已构建 |
| 25 | `doctor` | `doctor` | ✅ | 九项：go、node、python3、`clang`（`bench` 计时 C/C++ 单元要编译它）、Node 是否自带类型剥离、**Node 能否真做类型转换**（parameter property 需要，node 26 已移除该 flag）、**能否真的编译一个程序**、**解析器在哪**（问 `ts.ParserPath` 而不是自己再搜一遍）、cgo；每项给修复命令 |
| 26 | — | `check` | ✅ 额外 | 用真正被调用的那条桥（addon 或 stdio）回放全部用例，**每个用例跑两遍**：一遍传录制里的标记、一遍传解码后的值——只有第二遍会走到包装器的 `encode` |
| 27 | — | `fast` | ✅ 额外 | 只构建进程内桥 |
| 28 | — | `promote` | ✅ 额外 | 给**不碰状态**的实例方法写一条能拿到实例的入口，让它们进得了 plan：Ruby 就地重开类（`def self.x(*args)` → `allocate.x(*args)`，跳过 `initialize`）；PHP 不能重开类，写 `promoted.php` 代理类（带方法自己的类型、`require_once` 原文件），`analyze` 把它当独立单元读；Java `MathsPromoted.java`、Kotlin `object TimerPromoted`、C# `MathsPromoted.cs` 同为静态/单例代理（`new Owner().name(args)`，需类无字段、有无参构造），分别用 `javac`/`kotlinc`/`dotnet build` 校验。`--revert` 按标记删除、文件**字节一致**，PHP 只剩代理时整文件删除。module 的方法不提供——module 不能实例化；读 `$this`/`@ivar` 的方法也不提供；代理调不动的类型同样不提供：`private` 构造器、`abstract`、`interface`、`sealed`、以及 Kotlin 的泛型类（五种都靠编译器发现，见 RECORD）|
| 29 | — | `scaffold` | ✅ 额外 | 生成 `port.go` 骨架、驱动与清单；`--force` 覆盖已填的实现 |
| 30 | — | `shadow-report` | ✅ 额外 | 汇总 `shadow.jsonl`：调用数、按函数的不一致、第一次出现的位置 |
| 31 | — | `wasm` | ✅ 额外 | 生成 wasm 包装（`index.wasm.mjs`）：类型化直调，比 JSON 桥快；不能承载时明确拒绝 |
| 32 | — | `synth` | ✅ | 从录到的用例**生成** port.go（决定表：录到的调用返回原式答案，其余报未证明）；`gate`/`check`/`bench` 全走 |
| 33 | `cases` | `cases` | ✅ | 按函数汇总用例、错误率、错误类别；`--stats` 统计参数/结果/标记；`--minimize` 列出重复；`--write` 重写 cases.jsonl |
| 34 | `projects` | `projects` | 🟡 | 递归发现项目根并运行 analyze 统计 ready/caution/blocked/keep、exports、files、lines；`--depth`/`--json` 支持；`--results`/worth-it 缓存尚未实现 |
| 35 | `coverage` | `coverage` | 🟡 | 读取 record 写出的 `coverage.json` 与 `cases.jsonl`，输出原式行覆盖率和每个函数的用例数；`--json` 支持；输入区间审计与 mutation 证据尚未移植 |
| 36 | `log` | `log` | 🟡 | 读取 crate `work/audit.jsonl`（enable/disable/gate 写入）；`--json` 支持；switch/wire/lift 全量审计尚未移植 |
| 37 | `rules` | `rules` | 🟡 | 读写 `<root>/RULES.md`，`--add` 去重追加、`--json` 输出；agent prompt/gate 自动注入尚未移植 |
| 38 | `contract` | `contract` | 🟡 | 校验 manifest/cases 与 recorded-from 指纹，生成 contract digest（`--check` 校验、`--json`）；上游 bridge manifest/digest 语义尚未完全等价 |
| 39 | `docs` | `docs` | 🟡 | `docs brief <crate>` 输出 unit/files/exports/cases/recording/coverage 摘要；`docs explain [topic]` 输出内置主题；上游完整主题与 rust 诊断库尚未移植 |
| 40 | `next` | `next` | 🟡 | 读取 manifest/cases/coverage，建议下一次 `record` 或 `gate` 并给出原因；`--json` 支持；上游 evidence 诊断与区间建议尚未移植 |
| 41 | `confidence` | `confidence` | 🟡 | 汇总 exports 有用例比例、cases/errors、coverage measured/percent 及缺失证据笔记；`--json` 支持；replay/held-out/mutation 证据链尚未移植 |
| 42 | `new` | `new` | 🟡 | 创建 Go app 骨架：`go.mod`、`main.go`、`spec/SPEC.md`、`spec/cases/hello.json`；`--name`/`--json`；上游 Rust app/spec 工作流尚未完整移植 |
| 43 | `worth-it` | `worth-it` | 🟡 | profile 后选最热可移植 unit 并给出 candidate/skip 判定；`--target`/`--json`/`--timeout`/`--top`；上游 token 成本与完整 verdict 模型尚未移植 |
| 44 | `obligations` | `obligations` | 🟡 | 通过 analyze 列出 source exports/blocked，支持 `--json`/`--write`；commands/flags/routes/env/waive/attest/check 等完整 obligation 系统尚未移植 |
| 45 | `spec` | `spec` | 🟡 | `spec approve/check [dir] [--case] [--json]` 对 `spec/cases/*.json` 记录/校验指纹；完整 SPEC.md 检查、构建/测试阻断与 approve hash 语义尚未移植 |
| 46 | `selftest` | `selftest` | 🟡 | 运行内建证据检查（contract 篡改拒绝、cases 去重、new+spec、rules 去重）；`--json` 支持；上游 planted-wrong-port 的 diff/gate 自测尚未移植 |
| 47 | `result` | `result` | 🟡 | 从 `work/results/<id>.json` 读取结果，支持 JSON pointer、offset/limit；`--dir`；上游 delivery result_id store/分页预算尚未移植 |
| 48 | `explore` | `explore` | 🟡 | 汇总 cases 中不同 args/outcome 状态，支持 `--states`/`--dot`/`--json`；上游 class 状态机探索与最短调用序列尚未移植 |
| 49 | `equiv` | `equiv` | 🟡 | 复制 crate 并替换 `port.go` 为 reference，在 recorded cases 上运行 diff；`--reference`/`--json`；上游 base/commit reference 与新增输入尚未移植 |
| 50 | `mutate` | `mutate` | 🟡 | 复制 crate 并改写 `port.go` 整数字面量（或 `--variant`），用 recorded cases 跑 diff，报告 killed/survived/error；`--limit`/`--json`；上游保活输入 hunting 与完整变异算子尚未移植 |

**当前：50 行（含 7 条自创）；多数新增命令为部分实现，`mutate` 为基础版（数值变异），完整上游语义待补。**

## 性能（本机 macOS arm64，Node 22.22，Go 1.26，rust-anything 4.0.0 本地编出）

| 指标 | rust-anything | golang-anything | 结果 |
| --- | ---: | ---: | --- |
| 桥接单次（wasm 直调） | 0.070 µs | **0.051 µs** | **快 27%** |
| 桥接单次（N-API 口径） | 0.070 µs | 0.201 µs | 慢 2.9 倍（cgo ABI 下限） |
| diff 吞吐 | 17,475 cases/s | **69,219 cases/s** | **快 4.0 倍** |
| record 一个单元（墙钟） | 142 ms | **66 ms** | **快 2.1 倍** |
| `analyze` 真实仓库（7,390 个 .ts） | 42.0 s | **8.46 s** | **快 5.0 倍** |
| 启动 `--help` | 2.03–2.21 ms | 2.14–2.28 ms | 点估计慢 0.07–0.11 ms，95% CI 跨零（**打平**） |

逐项方法与负向对照在 [PERF.md](PERF.md)。一条命令复现：`GOLANG_ANYTHING_PARSE=bin/golang-anything-cgo ./scripts/perf.sh`。

### 启动这一轴：测量上打平，点估计略慢

三次独立采样，后两次的 bootstrap 95% CI 都跨过零（噪声底约 0.2 ms）。一个只打印 3 KB 静态串的
Go 程序启动 1.93 ms，比 rust-anything 还快——所以差距不在语言，在本工具引的 133 个包（`inittrace`
合计 0.156 ms，几乎全是 stdlib）。确定性赢它需要拆「分发器 + 引擎」，代价是每条真命令 +2 ms。

## 语言：十六种已全部接线，一种「完整」

十六种路线图语言都已经在 `analyze` 接线：十六种都能 `record → gate → check`，Scala 有 record/fuzz/bench/profile 与 takeover；Elixir 有 record/fuzz/bench/profile 与 takeover；`C`、`C++` 没有 takeover（原因见 [docs/enable.md](docs/enable.md#为什么-cc-没有)），Scala 也还没有 takeover。当前 `enable` 覆盖十四种，`fuzz` 覆盖十六种（TS/JS 共用 node），`shadow` 仍只有 TypeScript/JavaScript 的驱动。表格按「分析 / 录制 / 比对 / 接管 / 覆盖率 / profile / fuzz」分开写。

| 语言 | rust-anything | golang-anything |
| --- | --- | --- |
| TypeScript / JavaScript | ✅ | ✅ 完整（analyze → scaffold → record → gate → check → bench → fuzz → shadow → enable） |
| **Python** | ✅ | 🟡 analyze / scaffold / record / gate / diff / check / bench / report / map ✅；`fuzz`（python3）✅；覆盖率 `sys.settrace`、`profile` cProfile ✅；`shadow` 还是没有 Python 驱动 ；`enable` ✅ |
| **Ruby** | ✅ | 🟡 analyze / scaffold / record / gate / check / bench ✅（record 用 `ruby`）；`fuzz`（ruby）✅；覆盖率 TracePoint(:line)、`profile` TracePoint(:call/:return) ✅；`shadow` 无驱动 ；`enable` ✅ |
| **Java** | ✅ | 🟡 analyze / record / gate / check / bench ✅（record 生成 `Recorder.java`，`javac` 编一次）；`fuzz`（javac+java）✅；覆盖率内置 ASM `-javaagent`、`profile` JFR ✅；`enable` ✅ |
| **C** | ✅ | 🟡 analyze / record / gate / check / bench ✅（unity build：把原文件 include 进生成的 harness）；`fuzz` 走 clang-fuzz harness ✅；覆盖率 LLVM `-fprofile-instr-generate` + `llvm-profdata`/`llvm-cov` ✅；c 没有接管 |
| **C++** | ✅ | 🟡 同上，`clang++ -std=c++17`；`fuzz` 走 clang++-fuzz harness ✅；覆盖率 LLVM ✅；c++ 没有接管 |
| **PHP** | ✅ | 🟡 analyze / scaffold / record / gate / check ✅（record 用 `php`，值以 PHP 字面量生成）；`fuzz`（php）✅；覆盖率 phpdbg opcode log ✅；`profile` xhprof（`php` workload，xhprof 扩展 + 反射文件/行映射）✅；`enable` ✅ |
| **Kotlin** | ✅ | 🟡 analyze / record / gate / check / bench ✅（record 生成 `Recorder.kt`，`kotlinc` 编一次）；`fuzz`（kotlinc+java）✅；覆盖率 JVM ASM agent（`<File>Kt` facade）✅；`profile` 走 JFR（`java` workload，`MKt` facade 帧映回 `M.kt`）✅；`enable` ✅ |
| **C#** | ✅ | 🟡 analyze / record / gate / check / bench ✅（`dotnet build` 一个生成的 csproj）；`fuzz`（dotnet）✅；`profile` dotnet-trace（可选工具）✅；覆盖率 coverlet.console（可选工具；LCOV 的 `Unit.cs` 路径改回原单元）✅；`enable` ✅ |
| **PowerShell** | ✅ | 🟡 analyze / record / gate / check / bench ✅（record 用 `pwsh` 的 splatting）；`fuzz`（pwsh）✅；覆盖率 `Set-PSBreakpoint` 逐行断点 ✅；`enable` ✅ |
| **Swift** | ✅ | 🟡 analyze / record / gate / check / bench / fuzz ✅（record/bench/fuzz 都生成 `main.swift`，`swiftc` 编译）；覆盖率 swiftc `-profile-generate -profile-coverage-mapping` + `xcrun llvm-profdata`/`llvm-cov` ✅；`profile` 走 macOS `sample`（需 `-g` 符号，解析 call graph 定位与 top-of-stack 自耗时）✅；`enable`（顶层函数与单个类型内 static/class func）✅ |
| **Rust** | ✅ | 🟡 analyze / record / gate / check / bench / fuzz ✅（`rustc`/`cargo` 生成的 harness）；覆盖率 rustc `-C instrument-coverage` + rustup `llvm-tools` ✅；`enable`（顶层函数，Display 参数）✅ |
| **Scala** | ✅ | 🟡 analyze / record / gate / check / fuzz / bench / profile / enable ✅（generated Scala harness，需 scala-cli） |
| **Elixir** | ✅ | 🟡 analyze / record / gate / check / fuzz / bench / profile / enable ✅（generated Elixir harness，需 `elixir`） |
| Bash | ✅ | 🟡 analyze / record / gate / check / bench / fuzz / profile ✅；覆盖率 Bash xtrace/BASH_XTRACEFD ✅；`enable` ✅ |
| Lua | ✅ | 🟡 analyze / record / gate / check / bench / fuzz / profile ✅；覆盖率 Lua debug hook ✅；`enable` ✅ |

### 每种语言的实测（本机，`make smoke` 每次都会重跑）

| 语言 | 用例数 | gate | check | bench（原式 → Go） |
| --- | ---: | --- | --- | --- |
| TypeScript（port-rs 样例） | 328 | ✅ | 656/656 | 1.5–3.5x 更快 |
| Python（mathx.py） | 116 | ✅ | 181/181 | 1.31x 更快 |
| Ruby（strings.rb） | 114 | ✅ | 170/170 | **13.3x 更快** |
| Java（MathX.java） | 96 | ✅ | 185/185 | 2.21x 更快 |
| C++（mathx.cpp） | 96 | ✅ | 185/185 | — |
| C（strs.c） | 91 | ✅ | 182/182 | 6.5x 更慢（2 ns 的原式赢不了跨界成本） |
| PHP（strings.php） | 82 | ✅ | 164/164 | — |
| Kotlin（Strings.kt） | 212 | ✅ | 368/368 | — |
| C#（Strings.cs） | 212 | ✅ | 424/424 | — |
| PowerShell（Strings.ps1） | 28 | ✅ | 50/50 | — |

| PHP（strings.php） | 82 | ✅ | 139/139 | 2.41x 更快 |
| PHP static methods（Carbon 真实源码） | 506 导出 / 199 可移植 | — | — | 307 个被拒：`touches state outside its arguments` |
| Ruby module functions（真实源码） | 55 导出 / 47 可移植 | — | — | 8 个被拒：碰实例变量 |
| Kotlin（Strings.kt） | 212 | ✅ | 368/368 | 7.11x 更快 |
| C#（Strings.cs） | 212 | ✅ | 368/368 | 9.91x 更快 |
| PowerShell（Strings.ps1） | 28 | ✅ | 50/50 | 779x 更快 |

### 每种语言现在支持哪些命令

| 命令 | 覆盖 |
| --- | --- |
| analyze / map / scaffold | 全部 16 种 |
| record / diff / gate / check | 16 种 |
| bench | 16 种 |
| fuzz | 16 种（TS/JS 共用 node） |
| shadow / shadow-report | TS/JS |
| enable / disable | 14 种（C/C++ 无） |

`fuzz` 与 `shadow` 需要把**原式**跑起来并注入包装；TS/JS 走 node，其它有 fuzz 的语言各用自己的
runner。`enable` 现在覆盖 TS/JS、Python、Ruby、PHP、Java、Kotlin、C#、PowerShell、Swift、Rust、Bash、Lua
共十四种，`C/C++` 没有 takeover。实测（`make smoke` 里每次重跑）：

```
$ golang-anything enable go-ports/u-go && ruby -I. -e 'require "util"; puts Util.double(21)'
42
$ golang-anything disable go-ports/u-go && cmp util.rb util.before   # 字节一致
```

没有 takeover 的语言会明确拒绝并说明，不是 node 的报错。


一条命令验证全部十种语言的 bench：`./scripts/bench-all-languages.sh`。

一条命令看出差别：

```
$ golang-anything analyze /path/to/java-repo
# Port plan: java-repo (nothing this tool reads)

812 source file(s) in languages this tool does not read: .java ×812
  it reads TypeScript, TSX, JavaScript and Python.
```

Python 的实测（`make smoke` 里也有）：`analyze` 认得出、`record` 用 python3 跑原式、`gate` 116/116 通过，
而且它抓到了我写 Go 端口时想当然的两处 Python 语义——`list + list` 是拼接、`bool` 是 `int`
（`False/False` 抛 `ZeroDivisionError`）。

**为什么只做了两种语言**：每种语言的成本不在解析（tree-sitter 有现成语法），而在**录制器**——要能用*那种语言的
运行时*把原式跑起来并抓答案（Python 是 `python3`，Java 要 JVM 载体，C++ 要编译一次载体）。之后的驱动、桥、
`gate`/`diff`/`check` 全部与语言无关，所以第二种语言验证了架构能扩展；剩下的七种是同一套管道再写七遍。
