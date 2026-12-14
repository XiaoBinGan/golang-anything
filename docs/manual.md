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
golang-anything gate    go-ports/text-go             # 完成的定义
```

| 命令 | 你要给它的 | 它会说什么 |
| --- | --- | --- |
| `analyze <repo>` | 仓库根 | 波次、readiness、priority、风险（带 `file:line`）、`start_here` |
| `scaffold --unit U <crate>` | 单元 id + crate 目录 | 写 `port.go` 桩、`wire.go`、`cmd/godriver`、`golang-anything.json` |
| `record --unit U <crate>` | 同上；可选 `--inputs f.jsonl`、`--test-coverage "npx jest"`、`--only a,b` | `Recorded N cases for M functions (fingerprint) from U` |
| `diff <crate>` | crate 目录 | 逐例比对，按**调用**配对（不是行号） |
| `gate <crate>` | crate 目录 | 四件事都成立才通过：每例对上 / 每个导出至少一例 / 每条抛错路径有失败用例 / 留在原式的导出带理由 |
| `check <crate>` | crate 目录 | 从**真 wrapper**（`index.cjs`、`portctl`）复核，而不是 `diff` 的替身 |
| `fuzz --count N --seed S <crate>` | 可选 `--keep` | 新种子找录不到的分歧；`--seed` 固定就能重放 |

```
$ golang-anything record --unit src/text.ts testdata/sample/port-rs
Recorded 636 cases for 4 functions (13d623b7382de4d1) from src/text.ts; 1 throw paths need a failing case each.
$ golang-anything gate testdata/sample/port-rs
636/636 recorded cases match.
gate: every case matches, every export is in the port, and every throw path has a failing case.
```

**`fuzz` 的 `--keep`** 把失败调用写进 `cases.jsonl`，从此它是一条常驻用例：

```
$ golang-anything fuzz --count 30 --seed 7 --keep testdata/sample/port-rs
116/120 fresh calls match (seed 7).
kept 4 failing call(s) in cases.jsonl: `diff` and `gate` now check them.
```

## 接管调用方

`enable` 在原式里插一段**有标记**的块，调用方拿到的签名不变；`disable` 删掉它，文件**按字节**回到原样。
切之前想先观察，用 `shadow`：同一调用跑两边，**返回原式的答案**，差异记进 `shadow.jsonl`。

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

各语言的块长什么样、为什么四种语言要先重命名、各自的限制：[enable.md](enable.md)。

## 整程序

```sh
# 黑盒录制整个 CLI：退出码、stdout、stderr、写了哪些文件
golang-anything app record --command /tmp/textcli --inputs cases.jsonl /tmp/appcli
golang-anything app replay --command /tmp/textcli /tmp/appcli

# 服务：--http 录每个请求的应答
golang-anything app record --http --command "./server --port 8080" /tmp/appsrv
```

每个用例跑两次；两次之间输出不同（时间戳、pid）就标 `noisy`，回放只比退出码并说明原因。程序路径规范成
`<prog>`，否则换个构建路径会被误判成行为变化。

接管入口：

```sh
golang-anything front-door new  /tmp/appcli --command /tmp/textcli
golang-anything front-door wire /tmp/appcli --command /tmp/textcli --call count
golang-anything front-door lift /tmp/appcli     # 回落率为零后留下纯 Go 程序
```

## 性能

按真实负载决定先移植谁：

```sh
golang-anything profile --command workload.mjs --top 5 .   # 按自身耗时排（不是总耗时）
golang-anything go      --command workload.mjs .           # profile → 选单元 → scaffold → record → 包装器
golang-anything bench   go-ports/text-go                   # 录下来的用例上，原式与端口各跑一遍
```

```
$ golang-anything profile --command workload.mjs --top 5 testdata/sample
| Function | Where | Share | Unit | Port? |
| `words` | `src/text.ts:8` | 15.7% | `src/text.ts` | yes |
| `count` | `src/text.ts:14` | 2.0% | `src/text.ts` | yes |

$ golang-anything go --command workload.mjs .
Hottest portable unit: `src/text.ts`
Scaffolded 4 file(s), recorded 609 cases, wrote 4 wrapper file(s) for `src/text.ts`.
Next: fill in go-ports/text-go/port.go, then `golang-anything gate go-ports/text-go`.
```

三种桥：默认 stdio 长驻进程；`build --fast` 额外编 c-shared 与 addon（进程内）；`wasm` 出第三种产物。
口径与四步优化（1.4–2.0 µs → 0.73 → 0.21–0.23 → 批量 0.051）只写在 [PERF](../PERF.md)。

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

## `synth`：按录到的行为生成 Go

```sh
golang-anything synth [--only a,b] <crate>
```

它**不从源码翻译**，而是从 `cases.jsonl` 生成 **决定表**：每条录到的调用对应一个分支，返回原式的答案；没录到的调用返回
`no recorded answer for this call`，而不是猜。生成的是真 Go，`gate` 逐例比对、`check` 走真 wrapper，错了就红。

| 情况 | 结果 |
| --- | --- |
| 有值答案（bool/数字/字符串/数组/对象） | 生成分支 |
| 有错误答案（原式抛错） | 生成同样的错误返回 |
| 答案是 `undefined`/`null` | **跳过**并说明（Go 没有 undefined） |
| 是方法（有接收者） | **跳过**并说明（先要有接收者） |
| 用例超过 4096 条 | **跳过**并说明（那不是端口，是查表） |

一条路上的真实数字：craft-anything 的 `wasm_plugin.rs`，`record` 66 例 → `synth` **自动生成 port.go** →
`gate` 66/66、`check` 132/132、`bench` **692.98x**（几何平均，生成的分支是查表，所以快）。

**它的诚实边界**：生成的分支只覆盖录到的输入；`gate` 绿等于「录到的都对」，不等于「行为完全一致」。要扩大覆盖靠
`record --inputs` 与（还没接完的）`fuzz`。

## Rust：能录什么，不能录什么

Rust 是第十一种语言。`analyze` 用依赖里已有的 grammar 读它，`record` 生成一个 harness 与单元**一起用 `rustc` 编**，
所以每个字面量都由编译器检查过；`gate`、`check` 与别的语言没有区别。

```sh
golang-anything analyze .
golang-anything scaffold --unit src/lib.rs go-ports/lib
golang-anything record   --unit src/lib.rs go-ports/lib
#   填 go-ports/lib/port.go（导出 Registry）
golang-anything gate     go-ports/lib
```

**能录**：参数是 `&str`/`String`/`bool`/`char`/整数/浮点/`&[u8]`，返回 `bool`/`String`/数字/`()`/`Result<T, E>`/
`Vec<T>`/`Option<T>`（后两者按 **JSON** 打印：`[1,2,3]`、`null` 或值，而不是 Rust 的 `Debug`）
（`Ok` 与 `Err` 都进用例；`panic!`、`unwrap()`、`expect()` 的行会被算成「会失败的路径」，其 panic 文本也录进用例）。

**在 crate 里也一样能录**：单元所在目录往上找到 `Cargo.toml` 时，`record` 会在 `<crate>/.golang-anything/` 里生成一个
小 cargo 包，**把该 crate 的 `[dependencies]` 抄进去**（`{ workspace = true }` 从工作区根 `<workspace.dependencies>` 取，
`path = "…"` 改写成绝对路径），于是 `use serde_json::Value` 这类导入按项目本来的方式解析。代价是首次编译要几分钟，
所以 Rust 的录制超时是 20 分钟而不是 2 分钟。`bench`/`report` 还没有 Rust 计时器，会明说。

**会点名跳过**（走 stderr，不写进 cases.jsonl）：

| 情况 | 为什么 |
| --- | --- |
| `&self` / `&mut self` 方法 | 端口得先拥有那个结构体；先做 `promote` 式的包装，或把状态搬进 Go |
| 返回结构体/未知类型 | Rust 打印 `Row { cells: [] }`，Go 复现不了这种 `Debug` 输出，录了也无法比对 |
| 返回 `Option<T>` | 同上（`Some(5)`），等一个 JSON 化的打印器 |
| 参数是 `&[u8]`、`&dyn Fn`、`Vec<T>` | 生成器还没有这些类型 |
| 单元所在的 crate 根本编不过 | cargo 会给出与项目相同的错误；这不是工具的问题，`analyze` 仍然规划这个单元 |

`ws_accept` 那种「纯函数但依赖 `sha1`/`base64`」的单元**已经能录**：harness 现在是一个真正的 cargo 包（见上）。

**`bench` / `report` 也能用**：每个导出生成一个计时 harness（同样的字面量、同样的 cargo 包），`report` 因此能给 Rust 单元出
「原式 per call / Go per call / 加速比」。**`fuzz` 还不行**：runner 能编出来并回答新输入，但两侧答案对不齐，所以它
**明说**「fuzz does not pair Rust answers yet」，让你先用 `record --inputs` 手工补用例——比给出一页没意义的红要好。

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

## 常见坑

- **`record` 会真跑原式**：在副本上工作，服务指向测试库。它只写 `<repo>/<crate>/`，`clean` 负责清掉。
- **`--inputs` 不是每种语言都读**：Python / Ruby / JavaScript 的驱动器在运行时读它；**Java 与 C# 的记录器还没接线，会明说**。
- **`--only` 拼错名字会报错**并列出真实导出名（`record --only` 会**重写** `cases.jsonl`，其他函数的用例会消失）。
- **PHP 单元要先装依赖**：记录器从单元目录向上找第一个 `vendor/autoload.php`；没有它，`symfony/console` 这种库连加载都过不去。
- **Java 单元要能解析兄弟类**：记录器用 `-sourcepath` 加 `import <pkg>.<Class>;`；C# 会先试兄弟文件。
- **`gate` 不跑你的测试、不跑 gofmt/vet**：那是这个仓库自己的 `make check`。
- **端口是脚手架时 `check` 会逐例报错**（`want <nil>, got not implemented`），只有 wrapper 连话都没说就退出时才退化成
  「the port is still the scaffold」。
- **动态语言的端口一半是「模拟原语言的报错」**：为什么、以及三个把它推到全绿的细节见 [python.md](python.md)。
- **crate 不在任何 Go module 里时要先建 `go.mod`**：仓库内的 crate 由根模块覆盖；放到 `/tmp` 这类地方，`gate`/`build` 会报 `go.mod file not found`，先 `printf 'module example.com/x\n\ngo 1.24\n' > go.mod`。
- **`analyze` 只报告，不动代码**；`go` 也不替你写端口，它只打印下一步。

---

想看真实项目跑到 `gate` 绿的样子、以及它们改掉了工具的哪些缺陷：[real-projects.md](real-projects.md)。
想看每一轮做过什么、拿什么验的：[rounds.md](rounds.md)。与上游 rust-anything 的逐项对照：[PARITY](../PARITY.md)。
