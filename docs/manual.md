# 操作手册

README 说「它是什么、跑出什么结果」；这一页说「每条命令怎么用」。按任务分节，每节都给能直接粘的命令，
以及**实测过**的输出片段（括号里注明是在什么上测的）。

先读 [README](../README.md) 的「一分钟看懂」与 [安装](install.md)，再按这里做。

**Contents:** [一个单元的完整生命周期](#一个单元的完整生命周期) · [接管调用方](#接管调用方) · [整程序](#整程序) ·
[性能](#性能) · [交付](#交付) · [给 agent 用](#给-agent-用) · [常见坑](#常见坑)

## 一个单元的完整生命周期

```sh
golang-anything analyze .                            # 排序后的计划：单元、导出、可移植度、风险
golang-anything scaffold --unit src/text.ts go-ports/text-go
golang-anything record  --unit src/text.ts go-ports/text-go
#   填 go-ports/text-go/port.go
golang-anything bridge  go-ports/text-go             # 写 answer.go（gate 的 driver 需要它）
golang-anything gate    go-ports/text-go             # 完成的定义
```

| 命令 | 你要给它的 | 它会说什么 |
| --- | --- | --- |
| `analyze <repo>` | 仓库根 | 波次、readiness、priority、风险（带 `file:line`）、`start_here` |
| `scaffold --unit U <crate>` | 单元 id + crate 目录；未传 `--crate` 时优先从最近 `go.mod` 推导模块路径 + 相对目录，否则 `example.com/<base>` | 写 `port.go` 桩、`wire.go`、`cmd/godriver`、`golang-anything.json` |
| `record --unit U <crate>` | 同上；可选 `--inputs f.jsonl`、`--test-coverage "npx jest"`、`--only a,b`、`--sandbox`、`--allow-dropped N` | `Recorded N cases for M functions (fingerprint) from U`；逐例超时或丢例时另报；丢例超过 `--allow-dropped N` 就拒绝安装新录制；record 先核对 manifest 的 crate/unit 非空、crate 与最近 go.mod 计算的模块路径一致、unit/files 路径必须相对且不越界、files 不含重复项、exports 名称非空、无首尾空白且不重复、unit/files/exports（unit 必须在 files 中）及每个 export 的参数/返回/行号/Blocked/Receiver 与当前分析出的 unit 一致 |
| `diff <crate>` | crate 目录 | 逐例比对，按**调用**配对（不是行号） |
| `gate <crate>` | crate 目录；可选 `--held-out-cases N --held-out-seed S`（默认 50；0 关闭）、`--accept-dropped N`、`--junit-out FILE`，或 `--junit-from FILE` 只转换已存 gate/diff JSON；crate 根可放 `known-diffs.json` | 四件事都成立才通过；record 在 `recorded-from.json` 记录原式 unit 指纹、cases.jsonl 与 golang-anything.json 的 sha256，gate 在 diff 前核对：有 cases 但缺 `recorded-from.json` 报 `missing recorded-from`；原式改了或 recorded-from.unit 是绝对/越界路径报 `stale recording`、cases 被改报 `stale cases`、manifest 被改、无 crate、crate 与 go.mod 模块路径不一致、unit 与 recorded-from 不一致、unit/files 含绝对/越界路径、files 或 exports 重复、export 名为空/有首尾空白或不含 unit 报 `stale manifest`、`cmd/godriver/main.go` 与生成模板不一致或哈希不符报 `stale driver`、`answer.go`/`wire.go`/`cmd/portctl/main.go`/`wasm_support.go`/`cmd/portwasm/main.go`/`index.wasm.mjs`/`index.cjs`/`port.py`/`port.rb`/`port.sh`/`port.lua`/`port.php`/`Port.cs`/`Port.java`/`Port.kt`/`port.ps1`/`Port.swift`/`port.exs`/`Port.scala`/`cmd/gobench/main.go`/`cmd/portlib/main.go`/`work/addon.c` 与生成模板不一致报 `stale generated file`：每例对上 / 每个导出至少一例 / 每个含抛错路径的函数至少有一条失败用例 / 留在原式的导出带理由；另外 cheat guard 递归拒绝在端口及其本地子包里 `import "os/exec"` / 调 `os.StartProcess`、`syscall.Exec`/`ForkExec`、读 `cases.jsonl`、运行时 `os.ReadFile`/`os.Open`/`ioutil.ReadFile` 等文件读取，以及 `//go:embed`/`//go:linkname`/`//go:cgo_*` 指令；`os.DirFS`/`os.OpenRoot` 与 `io/fs.ReadFile`/`ReadDir`/`WalkDir`/`Glob` 同样被拒绝；`.s`/`.S`/`.syso` 原生汇编/目标文件也直接拒绝（可绕过所有 Go import 检查直接发 syscall）；端口只允许标准库（经 `go/build` 确认为 GOROOT 包）与自身 crate 路径的 import，外部模块 import（含无点本地 replace 模块）直接拒绝；gate 的 diff 驱动始终从 `cmd/godriver` 源码用 `go run` 编译，不执行可能被替换的 `work/godriver` 预编译二进制；低层 `syscall.Open`/`Openat`/`Read`/`Syscall`/`RawSyscall`/`Socket`/`Connect` 等系列与 `golang.org/x/sys/...` 导入也被拒绝；导入别名会解析回原包（`import o "os"` 的 `o.ReadFile` 仍被拦截，`import . "os"` 直接拒绝）；网络包 `net`/`net/http`/`net/rpc`/`net/smtp`/`golang.org/x/net/...` 的 import、`import "C"`（cgo 可调 libc 的 system/open 绕过 Go 规则）与 `os.Getenv`/`LookupEnv`/`Environ`/`ExpandEnv` 与 `syscall.Getenv`/`Environ` 读取、`syscall.Setenv`/`Unsetenv` 修改环境也被拒绝（端口只由参数计算）（用 `go/parser` 带注释扫端口与生成文件 `answer.go`/`wire.go`/`wasm_support.go`，仅跳过 `cmd/`、`work/`、`vendor/`、`.git/` 与 `_test.go`）；`--heldout N` 再从新种子向原式与端口各问 N 次/导出，分歧即红，全部被原式跳过（0 个可比较调用）也报 `no fresh call was compared` 失败，没有 fresh-input runner 的语言打印 `held-out: skipped`；node 单元录制时收集 V8 覆盖、Python 单元与 Ruby 单元走行 tracer、PHP 单元走 phpdbg 的 opcode log、C/C++ 单元走 clang `-fprofile-instr-generate -fcoverage-mapping` 加 `llvm-profdata`/`llvm-cov export -format=lcov`，Java 单元与 Kotlin 单元共用内置 ASM 的 `-javaagent`（`GaCoverageAgent` 的 `visitLineNumber` 插桩 + 关闭钩子导出），PowerShell 单元走 `Set-PSBreakpoint` 逐行断点（`GetNewClosure` 捕获行号、含 BOM/CRLF 解析），Rust 单元走 rustc `-C instrument-coverage`（standalone 用 `rustc`，cargo crate 用 `RUSTFLAGS`）+ 与 rustc 匹配的 rustup `llvm-tools` 的 `llvm-profdata`/`llvm-cov`，Lua 单元走 `debug.sethook(...,"l")` 且只记 unit chunk，Bash 单元走 `BASH_XTRACEFD` 的 xtrace（`PS4` 带 `BASH_SOURCE` 与 `LINENO`），`coverage.json` 记录源文件 sha256（不写绝对路径以保证快照可复现）；原式改动后 hash 不符，或 manifest 的 unit 找不到/读不了时 gate 都报 `stale coverage` 失败，没有 sha256 的旧文件保持兼容；`coverage.json` 存在且 measured 时 gate 打印 `original coverage: X% (N/M non-blank lines)`；`known-diffs.json` 列出接受的差异（`fn`/`args`/`why`，三项必填，未知字段/缺 args/重复 JSON 键在匹配前报错；零参调用写 `[]`；端口的 panic 不能被 known-diff 接受），命中的 mismatch 计为 accepted 并打印数量，条目不再失配则报 `stale known-diff` 失败 |
| `check <crate>` | crate 目录 | 从**真 wrapper**（`index.cjs`、`portctl`）复核，而不是 `diff` 的替身 |
| `fuzz --count N --seed S <crate>` | 可选 `--keep` | 新种子找录不到的分歧；`--seed` 固定就能重放；原式 runner 支持 node、ruby、python3、php、java、c#、kotlin、c/c++、powershell、swift；Rust 独立 `.rs` 走 `rustc` 生成源码 harness，cargo crate 里的单元走 `record.RustHarnessManifest` 生成的 cargo 包（`.golang-anything/fuzz`） |

```
$ golang-anything record --unit src/text.ts testdata/sample/port-rs
Recorded 636 cases for 4 functions (13d623b7382de4d1) from src/text.ts; 1 throw paths need a failing case each.
$ golang-anything gate testdata/sample/port-rs
636/636 recorded cases match.
gate: every case matches, every export is in the port, and every function with a throw path has a failing case.
```

**`fuzz` 的 `--keep`** 把失败调用写进 `cases.jsonl`，从此它是一条常驻用例：

```
$ golang-anything fuzz --count 30 --seed 7 --keep testdata/sample/port-rs
116/120 fresh calls match (seed 7).
kept 4 failing call(s) in cases.jsonl: `diff` and `gate` now check them.
```

### 录制保护、丢例与重试

`record` 给每个输入单独计时（默认 10 秒，`GOLANG_ANYTHING_CASE_TIMEOUT`，也认上游拼写 `RUST_ANYTHING_CASE_TIMEOUT`）。某条输入超时不会作废整次录制：保留此前已完成的用例，停掉当前进程，换一个新进程先不打印地重放之前的调用以恢复原式状态，再从下一条继续。重试路径覆盖 Python、Go、JS/TS、Ruby、PHP、PowerShell、Java、Kotlin、C#、Swift、Rust（standalone 与 cargo）与 C/C++；Scala、Bash、Elixir、Lua 仍只有整次录制的时钟，没有逐例重试。

被跳过、无法编码、原式提前退出、超时或参数类型不匹配的输入会按函数与输入摘要记账（不写输入值），结果里的 `generated`/`dropped`/inapplicable 数量写进 `recorded-from.json`。丢例数超过 `--allow-dropped N` 时，新录制不安装，`cases.jsonl` 保持旧内容；允许的丢例仍需在 `gate` 用 `--accept-dropped N` 明确接受。只报告进度或写丢例清单的录制器才有实测计数；没有这些信息的录制器不虚构计数。

`--sandbox` 把原式放进宿主机沙箱：仓库只读、无网络，临时目录和一个私有可写 scratch 供原式使用。Linux 用 bubblewrap，macOS 用 `sandbox-exec`；不支持的平台或缺少工具会直接报出原因。

### 探索类状态（explore）

manifest 有 `root` 与 `unit` 时，TS/JS crate 的 `explore` 直接运行原式探索导出的类：`--states`（默认 100）、`--depth`（默认 8）、`--class`、`--dot FILE`（文件必须尚不存在）、`--json`、`--resolve-from DIR`（Node 的模块解析目录）、可重复的 `--node-arg ARG`、`--sandbox`。`--node-arg` 和 `--resolve-from` 是 Node/TS 选项，传给别的语言会报错；`--states 0`、负数 states/depth、未知类、manifest 无类或语言不支持都会在写文件前报错。Python manifest 通过校验后、缺少 `root`/`unit` 的 TS/JS manifest、以及没有 manifest 的旧夹具都回落到已录类图。

这是有界的实现：构造参数池最多 3 组、每个方法参数池最多 6 组，状态数与深度由参数封顶，另有一次运行 30,000 次调用的上限与 180 秒批次上限；没有上游的分离式状态识别计划，也不写草稿录制。探索的是原式的真实类行为，不是对录到的用例做回放。

## 接管调用方

`enable` 在原式里插一段**有标记**的块，调用方拿到的签名不变；`disable` 删掉它，文件**按字节**回到原样。
切之前想先观察，用 `shadow`：同一调用跑两边，**返回原式的答案**，差异记进 `shadow.jsonl`。

`--only NAME` 可重复（`--only a --only b`）也可用逗号分隔，只切列出的导出；名字不存在会报错并列出真实导出。`--partial` 在完整 diff 后只切「录到的用例全部匹配」的导出，其余留在原式并逐条说明原因；一个都不匹配时报错且不改源文件。`--partial` 与 `--only`、`--force` 都不能同时给。`--force` 跳过 diff，把 `forced: the recorded cases were not diffed first` 写进输出、审计条目的 notes，并标记 `Forced`；与 `--only` 同用时只校验名字并按选择切换，也不跑 diff。

```sh
golang-anything shadow testdata/sample/port-rs        # 切之前：并行跑，返回原式答案
golang-anything shadow-report testdata/sample/port-rs # 差异按函数汇总
golang-anything enable  testdata/sample/port-rs       # 切：原式末尾插入标记块
golang-anything disable testdata/sample/port-rs       # 切回来：字节一致
```

```
$ golang-anything shadow-report testdata/sample/port-rs
1 mismatch(es) recorded: count ×1
| `count` | `["pad  "]` | `2` | `1` | the answers differ |
```

**实例方法**（不碰状态的那种）用 `promote`：Ruby 重开类、PHP/Java/Kotlin/C# 生成代理并各自过编译器，
`--revert` 后字节一致。

```sh
golang-anything promote --unit f go-ports/x-go        # 写入口
golang-anything promote --unit f --revert go-ports/x-go
```

各语言的块长什么样、为什么七种语言要先重命名、各自的限制：[enable.md](enable.md)。

## 整程序

CLI 录制/回放仍是 argv/stdin/env 进、退出码/stdout/stderr 出，不记录写入的文件；HTTP 有单独的 capture/shadow。

```sh
# CLI 用例
golang-anything app record --command /tmp/textcli --inputs cases.jsonl /tmp/appcli
golang-anything app replay --command /tmp/textcli /tmp/appcli

# HTTP/1.x 环回代理抓包：trace.jsonl 只写固定元数据；--save-cases 才写通过跳过规则的明文 fixture
golang-anything app capture --upstream 127.0.0.1:3000 --out /tmp/capture --listen 0 --save-cases
golang-anything app inspect /tmp/capture --method GET --status 200 --limit 20 --json
golang-anything app inspect /tmp/appcli --name login --exit 0 --json
```

`app record --sandbox` 只约束原式进程，录制器、HTTP 驱动、effect sink 与数据库辅助命令留在沙箱外；原式看到的仓库只读，可写的是本次私有临时目录。Linux 的 sandbox 不共享 loopback，所以带 `--http` 或 localhost effect sink 的 app 录制不能加 `--sandbox`，macOS 则保留 loopback。平台不支持或缺少 bubblewrap/`sandbox-exec` 时命令直接说明原因。

每个 CLI 用例跑两次；两次之间输出不同（时间戳、pid）就标 `noisy`，回放只比退出码并说明原因。程序路径规范成
`<prog>`，否则换个构建路径会被误判成行为变化。

`app capture` 只接受数字环回 upstream 且有非零端口，`--out` 必须是新目录；`--requests 0` 表示直到被中断。`app inspect`
按根目录自动分流：有 `trace.jsonl` 就是 capture 报告，否则读 CLI cases。`app record` 不记录 HTTP，`app capture`
不录制 CLI。

其余 `app` 子命令是真实后端，不是别名：

| 子命令 | 做什么 |
| --- | --- |
| `app shadow-replay --build CMD [--inputs FILE] [--expected N] [--timeout D]` | 从 JSONL trace（默认 stdin）回放依赖调用/检查点，交给 `--build` 启动的适配器，逐例比对并报告结构化 failure |
| `app client-check <suite> [--original FILE --candidate FILE]` | 7 个离线 suite：`sse` `retry` `cancel` `schema` `credentials` `memory` `transport`；或比对两份 evidence JSON |
| `app client-check --local` | 跑本地 HTTP 传输检查 |
| `app shadow --build CMD [--upstream ADDR] [--listen PORT] [--path-prefix P] [--sample-every N] [--requests N] [--timeout D] [--keep] [--json]` | 实时 HTTP shadow：构建和原式两路跑同一请求；差异只记脱敏字段，`--keep` 保存可回放请求（去掉凭据头）；`--path-prefix` 或 `--sample-every` 一给就启用只读采样（GET/HEAD/OPTIONS） |

`app replay` 已能按仓库类型回放 CLI cases、`app capture` 录下的 HTTP fixtures 与 library front-door 的 units；
`app front-door` / `app wire` / `app lift` / `app drift` 与顶层 `front-door` 委派到同一实现。
`front-door` 现在同时支持 CLI、HTTP 与 library 前门：`new` 建前门，`wire` 接命令/路由/unit，`build`/`replay` 构建并回放
library，`lift` 去掉回落，`serve` 只做环回代理（不接 unit）。未接管的命令或路由仍回落原式，与上游 app 子命令还不完全等价。

接管入口：

```sh
golang-anything front-door new  /tmp/appcli --command /tmp/textcli
golang-anything front-door wire /tmp/appcli --command /tmp/textcli --call count
golang-anything front-door lift /tmp/appcli     # 回落率为零后留下纯 Go 程序
```

## 各语言运行时能力一览

| 语言 | record / gate | fuzz | bench | 覆盖率（`coverage.json`） | profile | enable（接管） |
| --- | --- | --- | --- | --- | --- | --- |
| TypeScript / JavaScript | 有 | 有（node） | 有 | V8（`NODE_V8_COVERAGE`） | `node --cpu-prof` | 有 |
| Python | 有 | 有（python3） | 有 | `sys.settrace` 行 tracer | cProfile | 有 |
| Ruby | 有 | 有（ruby） | 有 | `TracePoint(:line)` 行 tracer | `TracePoint(:call/:return)` 计时 | 有 |
| PHP | 有 | 有（php） | 有 | phpdbg opcode log | xhprof（`php` workload；xhprof 扩展 + 函数/方法 xhprof 边聚合为 self 时间） | 有 |
| Java | 有 | 有（javac+java） | 有 | 内置 ASM `-javaagent` | JFR `jdk.ExecutionSample` | 有 |
| Kotlin | 有 | 有（kotlinc+java） | 有 | 内置 ASM `-javaagent`（`<File>Kt` facade） | JFR（`java` workload；`MKt` facade 帧映回 `M.kt`） | 有 |
| C# | 有 | 有（dotnet） | 有 | coverlet.console（可选工具：`dotnet tool install --global coverlet.console` 或 `GOLANG_ANYTHING_COVERLET`；recorder 再跑一次取 LCOV，`Unit.cs` 路径改回原单元） | 有（dotnet-trace，可选工具） | 有 |
| PowerShell | 有 | 有（pwsh） | 有 | `Set-PSBreakpoint` 逐行断点 | `Set-PSBreakpoint -Command` 入口时间戳（pwsh） | 有 |
| C / C++ | 有 | 有（clang/clang++） | 有 | `-fprofile-instr-generate -fcoverage-mapping` + `llvm-profdata`/`llvm-cov` | macOS `sample`（需 `-g`；C++ 无源码行时按函数名回退到 unit） | — |
| Rust | 有（含 cargo crate） | 有（rustc/cargo） | 有（需 Cargo.toml） | rustc `-C instrument-coverage` + rustup `llvm-tools`（与 rustc 的 LLVM 版本匹配） | macOS `sample`（原生 `-g` 可执行文件；Rust 符号为 mangled） | 有（顶层函数，Display 参数） |
| Swift | 有 | 有（swiftc） | 有 | swiftc `-profile-generate -profile-coverage-mapping` + `xcrun llvm-profdata`/`llvm-cov export -format=lcov` | `sample`（macOS：call graph 定位 + Sort by top of stack 自耗时，仅 `(in app)` 的仓库内帧） | 有（顶层函数与单个类型内 static/class func） |
| Lua | 有（generated harness） | 有（LuaAnswersSource） | 有（LuaBenchSource） | `debug.sethook` line event（按 unit chunk 过滤） | Lua `debug.sethook` call/return hook 计时 | 有（chunk 末尾重定义） |
| Bash | 有（generated harness） | 有（BashAnswersSource） | 有（BashBenchSource） | Bash xtrace/BASH_XTRACEFD（`PS4` 带源文件与行号） | 带 `EPOCHREALTIME` 的 xtrace 时间差归因到函数 | 有（重定义同名函数） |
| Scala | 有（generated harness，scala-cli） | 有（ScalaAnswersSource） | 有（ScalaBenchSource） | Java ASM coverage agent（external ASM） | JFR（scala-cli --java-opt -Xint） | 有（重命名 + `GoPort`） |
| Elixir | 有（generated harness，elixir） | 有（ElixirAnswersSource） | 有（ElixirBenchSource） | `:cover` 行覆盖（elixirc beam + compile_beam） | Erlang `eprof` | 有（`defoverridable` + `GoPort`） |
| Go | P1 录制（未接 gate/check 闭环） | — | — | — | — | — |

**覆盖率缺失 = 未测量，不是 0%**：`record` 只在对应工具可用时写 `coverage.json`，`gate` 不会把缺失的覆盖当成通过或失败。`profile` 的工具（dotnet-trace、xhprof、`sample`）与 `coverage` 的工具（llvm-profdata/llvm-cov、phpdbg、java/javac、dotnet、coverlet）都在本机检查，缺失时命令给出安装提示或跳过测量。

## 性能

按真实负载决定先移植谁：

```sh
golang-anything profile --command workload.mjs --top 5 .   # 按自身耗时排（不是总耗时）
golang-anything profile --command "python3 workload.py" .  # Python 原式走 cProfile（脚本、python3 script.py 都认）
golang-anything profile --command "ruby workload.rb" .      # Ruby 原式走 TracePoint :call/:return 计时
golang-anything profile --command "java Work" .              # Java 原式走 JFR（jdk.ExecutionSample 栈顶帧）
golang-anything profile --command "dotnet out/App.dll" .      # C# 原式走 dotnet-trace（需要 PATH 或 GOLANG_ANYTHING_DOTNET_TRACE 里的 dotnet-trace；只接受编译好的 .dll，dotnet run 会被立即拒绝）
golang-anything go      --command workload.mjs .           # profile → 选单元 → scaffold → record → synth → bridge → gate → build → check → report
golang-anything bench   go-ports/text-go                   # 录下来的用例上，原式与端口各跑一遍
```

`profile` 与 `go` 也接受 README 的 `-- <workload>` 写法；`--command CMD` 保留。
`go` 不再只打印下一步：它实际生成 `synth` 能证明的端口，并继续运行 gate/build/check/report；gate 失败时停止，未覆盖的端口仍需编码助手完成。

```
$ golang-anything profile --command workload.mjs --top 5 testdata/sample
| Function | Where | Share | Unit | Port? |
| `words` | `src/text.ts:8` | 15.7% | `src/text.ts` | yes |
| `count` | `src/text.ts:14` | 2.0% | `src/text.ts` | yes |

```

三种桥：默认 stdio 长驻进程；`build --fast` 额外编 c-shared 与 addon（进程内）；`wasm` 出第三种产物。
口径与四步优化（1.4–2.0 µs → 0.73 → 0.21–0.23 → 批量 0.051）只写在 [PERF](project/PERF.md)。

已量到的启动与缓存改善（方法、样本和注意事项在 [benchmarks/README](../benchmarks/README.md)）：在这台机器的仓库根工作负载上，精简 `golang-anything-analyze` 的 `analyze --json .` 中位数是 60.9 ms（13 次交替测量，56.8–76.8 ms），rust-anything 6.3.0 是 1145.2 ms（1023.8–1145.2 ms）；当时主机负载约 8。同一精简二进制把 GOGC 从 400 改回 100 测得 88.8 ms，说明该工作负载上 GOGC=400 约省 31% 墙钟时间。小夹具上精简 analyze 启动 7.32 ms，对完整引擎 8.53 ms，但用户入口会多一次 exec（9.16 ms），所以已发布的六命令表仍采用完整引擎的保守数字。`record`、`bench`、`fuzz` 共用 `<crate>/work/nodeflags.json`：冷缓存或 node 可执行文件路径/大小/mtime 变化时才跑一次 `node --help` 选 TypeScript flag，热缓存直接读；benchmark 的 `record` 每次都换新夹具（冷），`bench`/`fuzz` 沿用同一 crate（热），不要把它们当成同一缓存状态对比。`analyze` 不用这个缓存。

## obligations：源码导出与 Python 清单入口点

`golang-anything obligations [repo] [--json] [--write FILE]` 把源码 exports 列为 obligations。Python 仓库除了源码里的定义，还会读 `setup.py` 的 `scripts`/`entry_points`、`setup.cfg` 的 `[options] scripts`/`[options.entry_points]`，以及 `pyproject.toml` 的 `[project.scripts]`、`[project.gui-scripts]`、`[project.entry-points.*]`、`[tool.poetry.scripts]`、`[tool.setuptools] script-files` 声明的命令入口点；无扩展名但首行是 Python shebang 的文件与 `.pyw` 也会被读。入口点指向的文件会进入命令/参数/环境变量 obligations 的扫描；指向不存在模块、非 Python 文件、仓库外路径或无法静态读取的声明（变量、`file:`、`attr:`、非字符串）会变成带位置与原因的 unresolved site，不猜测内容。指向仓库外的符号链接不会被打开。

## 交付

报告、打包、地图：

```sh
golang-anything report  go-ports/text-go            # REPORT.md + PR 卡片
golang-anything package --name port-rs --version 1.2.3 go-ports/text-go   # library | cli | service
golang-anything map     .                            # PORT-MAP.md：每个单元、crate、用例数、上次 diff
golang-anything refresh go-ports/text-go             # 重生成绑定，并说明字节有没有变
golang-anything clean   go-ports/text-go             # 清掉它写下的东西
```

`package` 三种形态：`library`（npm 主包 + 每平台子包 + `go.mod`）、`cli`（每平台二进制 + 回落到原包）、
`service`（Dockerfile）。**工作流不会替你发布**；换形态重跑会删掉上次写、这次不写的文件。

`map` 的 `Last diff` 与 `Built` 两列读的是**本机**留下的报告，所以跑过 `diff`/`build` 之后重跑 `map` 会让
这两个提交过的文件变脏；干净克隆读到的是 `not run` 与 `no`。

Go app 的 spec 用例用 `spec approve` / `spec check` 处理；`spec check --json` 输出单个结构化文档（审批结果 + 可选的
`--run` 结果），审批不通过时不会执行 cases。

证据辅助命令的输入校验已加固：`selftest` 返回临时目录错误而不把文件漏进 CWD；`result` 拒绝路径穿越、尾随 JSON 和
负切片，并修正 RFC 6901 空 key；`rules` 读取不创建文件且拒绝空规则；`projects` 对空/不存在目录报错；`explore`
拒绝负 `--states` 并稳定排序；`coverage`/`confidence` 校验 `coverage.json` 自洽；`new` 拒绝非法名称并固定文件顺序。

## `synth`：从源码翻译，翻不动就查表

```sh
golang-anything synth [--only a,b] <crate>
```

两条路，先试第一条：

1. **源码翻译**（Rust 与 Python 的一个子集）：读单元自己的源码，写出**能在没录过的输入上也答对的 Go**。
   带类型的签名（`func count(text string) int`）、字符串方法、Rust 的 `format!`（含命名参数）、集合成员、
   `re.fullmatch`、`if/else` 表达式、闭包——都在子集里；f-string 不在。**翻译不了的构造会拒绝并说原因**，该导出退回第二条路。
2. **决定表**（兜底）：从 `cases.jsonl` 生成 —— 每条录到的调用一个分支，没录到的调用返回
   `no recorded answer for this call`。它是「录到的都对」，不是「行为一致」。

| 情况 | 结果 |
| --- | --- |
| 导出能翻译（Rust/Python 子集） | 写成 `wrap_<name>` + 强类型 Go 函数，`Registry` 指向包装器 |
| 翻译不了的构造 | 只用决定表；`synth` 列出被跳过的导出与原因 |
| 答案是 `undefined`/`null`（查表路径） | **跳过**并说明 |
| 是方法（有接收者） | **跳过**并说明（先要有接收者） |
| 用例超过 4096 条（查表路径） | **跳过**并说明 |

**实测（craft-anything 的 `wasm_plugin.rs`）**：`record` 66 例 → `synth` 3 个导出**全部从源码翻译** →
`gate` **66/66**；随后用 `--inputs` 加了 6 条**录制时不存在**的新调用再 `gate`，仍全绿——查表端口过不了这一步。
`check` 走真 `portctl` 144/144。Python 的 `count`/`is_blank` 同样从源码翻译，`go --unit …` 一条命令跑完
`scaffold → record → synth → gate → build → check → report`（56 例，5.66x）。

**它的诚实边界**：可翻译的是**纯函数子集**；有状态的类、循环、泛型实例化、trait 对象、模块间调用都不在子集里，
会被拒绝并说原因。

## Rust：能录什么，不能录什么

Rust 是第十一种语言。`analyze` 用依赖里已有的 grammar 读它，`record` 生成一个 harness 与单元**一起用 `rustc` 编**，
所以每个字面量都由编译器检查过；`gate`、`check` 与别的语言没有区别。

```sh
golang-anything analyze .
golang-anything scaffold --unit src/lib.rs go-ports/lib
golang-anything record   --unit src/lib.rs go-ports/lib
#   填 go-ports/lib/port.go（导出 Registry）
golang-anything bridge   go-ports/lib
golang-anything gate     go-ports/lib
```

**能录**：参数是 `&str`/`String`/`bool`/`char`/整数/浮点/`&[u8]`，返回 `bool`/`String`/数字/`()`/`Result<T, E>`/
`Vec<T>`/`Option<T>`（后两者按 **JSON** 打印：`[1,2,3]`、`null` 或值，而不是 Rust 的 `Debug`）
（`Ok` 与 `Err` 都进用例；`panic!`、`unwrap()`、`expect()` 的行会被算成「会失败的路径」，其 panic 文本也录进用例）。

**在 crate 里也一样能录**：单元所在目录往上找到 `Cargo.toml` 时，`record` 会在 `<crate>/.golang-anything/` 里生成一个
小 cargo 包，**把该 crate 的 `[dependencies]` 抄进去**（`{ workspace = true }` 从工作区根 `<workspace.dependencies>` 取，
`path = "…"` 改写成绝对路径），于是 `use serde_json::Value` 这类导入按项目本来的方式解析。代价是首次编译要几分钟，
所以 Rust 的录制超时是 20 分钟而不是 2 分钟。`bench`/`report` 也有 Rust 计时器：独立 `.rs` 用 `rustc`，crate 内单元用同一套 cargo 包，`report` 因此能算加速比。

**会标 Blocked**（`analyze` 显示「stays in the original」并写原因、manifest 带 `blocked`，`record` 跳过它们，不会留下 0 例导出）：

| 情况 | 为什么 |
| --- | --- |
| `&self` / `&mut self` 方法 | 端口得先拥有那个结构体；先做 `promote` 式的包装，或把状态搬进 Go（原因 `takes &self: …`） |
| 返回结构体/未知类型 | Rust 打印 `Row { cells: [] }`，Go 复现不了这种 `Debug` 输出，录了也无法比对（原因 `returns a type the recorder cannot print (Row)`） |
| 参数没有字面量（`&dyn Fn`、泛型、结构体参数等） | 生成器写不出对应字面量（原因 `has a parameter type the Rust recorder has no literal for (…)`；`&[u8]`/`Vec<u8>` 参数和 `Option`/`Result`/`Vec` 返回已支持） |
| 单元所在的 crate 根本编不过 | 这不是 Blocked：cargo 会给出与项目相同的错误，`analyze` 仍然规划这个单元 |

`ws_accept` 那种「纯函数但依赖 `sha1`/`base64`」的单元**已经能录**：harness 现在是一个真正的 cargo 包（见上）。

**`bench` / `report` 也能用**：每个导出生成一个计时 harness（同样的字面量、同样的 cargo 包），`report` 因此能给 Rust 单元出
「原式 per call / Go per call / 加速比」。**`fuzz` 对独立 `.rs` 与 cargo crate 单元都可以**：独立 `.rs` 用 `RustAnswersSource` + `rustc` 编译运行原式 harness；crate 内单元走 `record.RustHarnessManifest` 生成的 cargo 包（`.golang-anything/fuzz`）。

## Go 源语言：analyze 与 P1 record/scaffold

Go 在路线图里的状态仍是 **analyze only**。P1 已落地包级录制与 scaffold 基础：标量参数/结果和可选 trailing
error 的调用、`--inputs`/`--only`、多文件组合源指纹，以及保留原签名的 Go 原生 scaffold 桩。gate/check 的完整
CLI 闭环与 Go takeover 还没接上，因此不要把 Go 原式按完整 record → gate → enable 链路使用。

## 给 agent 用

```sh
golang-anything setup            # 注册进已安装 agent 的配置（只碰自己的键，重复执行幂等）
golang-anything setup --print    # 只打印，不写
golang-anything mcp              # stdio 上的 Model Context Protocol 服务器
golang-anything doctor           # 九项：go、node、python3、clang、node 两问、能否编出程序、解析器、cgo
```

```
$ printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | golang-anything mcp
initialize → {'name': 'golang-anything', 'version': '…'}
tools → ['analyze', 'map', 'diff', 'gate', 'record', 'fuzz', 'profile']
```

协议按规范：通知不回包、未知方法回 `-32601`、非 JSON 回 `-32700`、**工具自己出错**回 `isError` 内容
（agent 读得到原因，而不是一个协议错误）。

MCP 的参数转发与上游对齐：`record` 在省略 `unit` 时读 crate manifest 的 unit，并转发 `count`、`module`、`resolve_from`、`node_args`、`sandbox`；`diff` 转发 `all`、`messages`、`fn` 等选项；`enable` 转发 `only`/`partial`/`force`；`explore` 转发 `class`/`depth`/`resolve_from`/`sandbox`/`node_args`；`fuzz` 转发 `keep: "all"`、`explore_states`、`explore_depth`、`resolve_from`、`node_args`、`sandbox`；`analyze` 应用 `lang`/`package`/`include`/`exclude`，`profile` 支持 `pprof` 导入，`next` 支持重复 `intervals`，`bench`、`package`、`rules` 也转发各自的选项。上游拒绝的参数组合（如 `partial` 与 `only`/`force`、`sandbox` 与 `test_command`、`device` 非 Android、`pprof` 与 `command`、`profile` 的 `pprof` 与 `strip_prefix` 等）在任何工作开始前返回 `invalid_arguments`，不再静默忽略。

## 常见坑

- **`record` 会真跑原式**：在副本上工作，服务指向测试库。它只写 `<repo>/<crate>/`，`clean` 负责清掉。`record --sandbox` 需要 Linux 的 bubblewrap 或 macOS 的 `sandbox-exec`；Linux 沙箱没有 loopback，带本地 HTTP/effect 的 app 录制不要加。
- **逐例超时只丢掉那一条输入**：默认 10 秒，`GOLANG_ANYTHING_CASE_TIMEOUT`/`RUST_ANYTHING_CASE_TIMEOUT` 可调；Scala、Bash、Elixir、Lua 没有逐例重试。丢例被 `--allow-dropped N` 允许后，`gate` 仍需 `--accept-dropped N`；不要为了变绿把这两个数随手加大。
- **`gate` 的 held-out 默认是每导出 50 条**：`--held-out-cases 0` 才关闭，`--held-out-seed S` 精确重放一次抽取；`--held-out-cases 0` 与 seed 同时给会报错。`gate --junit-out FILE` 正常跑并写 JUnit；`gate --junit-from FILE` 只转换已存 gate/diff JSON 到 stdout，不重跑、不碰 crate 状态，拒绝不完整或自相矛盾的报告，带 gate 失败结论的完整 JSON 仍能成功转换。`gate` 的 JUnit 只写检查名与通过/失败/skipped 状态，不复制 detail/fix 中的私有输入或命令。
- **已知 flags 可以混排**：顶层命令与 `app` 子命令的已知 flags 可以出现在位置参数前后；未知 flags 和 `--` 之后的参数保持原顺序（workload 参数放 `--` 后）。
- **`--inputs` 所有已接线的录制器都读**：驱动器式（Python / Ruby / JavaScript 等）在运行时读 `inputs.jsonl`，生成源码式（Java / C# / Kotlin / Swift / Rust / C / C++ / PowerShell 等）在生成时把调用写进 harness。
- **`--only` 拼错名字会报错**并列出真实导出名（`record --only` 会**重写** `cases.jsonl`，其他函数的用例会消失）。
- **PHP 单元要先装依赖**：记录器从单元目录向上找第一个 `vendor/autoload.php`；没有它，`symfony/console` 这种库连加载都过不去。
- **Java 单元要能解析兄弟类**：记录器用 `-sourcepath` 加 `import <pkg>.<Class>;`；C# 会先试兄弟文件。
- **`gate` 不跑你的测试、不跑 gofmt/vet**：那是这个仓库自己的 `make check`。
- **端口是脚手架时 `check` 会逐例报错**（`want <nil>, got not implemented`），只有 wrapper 连话都没说就退出时才退化成
  「the port is still the scaffold」。
- **动态语言的端口一半是「模拟原语言的报错」**：为什么、以及三个把它推到全绿的细节见 [python.md](python.md)。
- **crate 不在任何 Go module 里时要先建 `go.mod`**：仓库内的 crate 由根模块覆盖；放到 `/tmp` 这类地方，`gate`/`build` 会报 `go.mod file not found`，先 `printf 'module example.com/x\n\ngo 1.24\n' > go.mod`。
- **`analyze` 只报告，不动代码**；`go` 会生成 `synth` 能证明的端口并实际运行 gate/build/check/report，但覆盖不到的部分仍要编码助手完成，gate 失败即停止。

---

想看真实项目跑到 `gate` 绿的样子、以及它们改掉了工具的哪些缺陷：[real-projects.md](real-projects.md)。
想看每一轮做过什么、拿什么验的：[rounds.md](rounds.md)。与 rust-anything 6.3.0 的对比报告：[Compare](compare.md)。
