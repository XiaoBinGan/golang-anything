# 与 rust-anything 的能力对照

对照基线：**rust-anything v6.3.0**。它的帮助列出 **40 个顶层入口**（含 clap 自动生成的 `help`；`brief` 与 `explain` 属同一文档族）。Go 侧 `--help` 当前列出 **48 个顶层入口**：**37 个与上游同名**，**1 个 `docs` 合并承接上游 `brief` / `explain`**，另有 **10 个 Go 独有入口**（`check` `fast` `promote` `scaffold` `shadow-report` `synth` `wasm` `front-door` `projects` `equiv`）。上游的 40 个含自动生成的 `help`；Go 把帮助做成 `--help` 标志位，不计入这 48 个入口。

此前把上游 `app` 子命令与 Go 额外顶层混在同一套计数里的写法已作废。`front-door` 是 Go 用来承接上游 **app 子命令** `front-door` / `wire` / `lift` / `drift` 的顶层替身，**不是上游顶层命令**，因此单列为 Go 额外入口。

下表只有 `cases` 标为 ✅；其余全部按 🟡 记录，说明写的是 Go 当前实现及仍未对齐的范围。上游 `app` 有 **11 个子命令**（`record` `replay` `capture` `inspect` `client-check` `shadow-replay` `shadow` `front-door` `wire` `lift` `drift`）；Go `app` 已接入全部 11 个真实子命令：`record` / `replay`（CLI argv/stdin/env，`replay` 也回放 captured HTTP fixtures 与 library bindings）、`capture`（环回 HTTP/1.x 抓包代理与 trace 元数据，`--save-cases` 写通过跳过规则的可回放明文 fixture）、`inspect`（读 CLI cases 或 capture `trace.jsonl`）、`shadow-replay`（依赖调用 trace 回放）、`client-check`（7 个离线 suite 与 `--local`）、`shadow`（实时 HTTP shadow，输出脱敏差异），以及委派到顶层 `front-door` 的 `front-door` / `wire` / `lift` / `drift`；它们不是假别名，但后四个的完整语义仍随顶层实现标为部分对齐。`scripts/doccheck.sh` 从 `--help` 核对 Go 的顶层入口集合和本表行数；上游的 40 个顶层入口与 `app` 的 11 个子命令则按 v6.3.0 的 CLI 帮助/源码核对。它的 `invented` 输出按上游列做精确名字差集，因此还会列出 `docs`、`projects`、`equiv`：前一个是 `brief`/`explain` 的合并承接，后两个是 Go 独有入口。

图例：`✅` 已实现并测过 · `🟡` 部分（说明差在哪） · `⬜` 未做

| # | rust-anything | golang-anything | 状态 | 说明 |
| --- | --- | --- | --- | --- |
| 1 | `analyze` | `analyze` | 🟡 | 已接入十七种语言的解析与移植计划（含 Go 的 analyze；Go 录制仍为 P1），输出单元、导出、readiness 和风险；6.3.0 的 whole-app 计划、detail/package/include/exclude 等完整选项尚未对齐 |
| 2 | `bridge` | `bridge` | 🟡 | 为单元生成 Go 绑定、驱动和宿主包装器；与 6.3.0 的 napi/wasm/PyO3 等完整绑定形态和参数不一一对应 |
| 3 | `refresh` | `refresh` | 🟡 | 从 `port.go`/清单重生成 `wire.go`、驱动、清单和包装器，不动 `port.go`；6.3.0 的 batch/no-batch 等完整刷新语义尚未对齐 |
| 4 | `record` | `record` | 🟡 | 按声明类型生成边界值；`--inputs` 回放真实调用；`--test-coverage` 跑原式测试找没人碰的导出；记录源指纹；已接 `--sandbox`、`--allow-dropped N` 与逐例超时重放（Go/JS/TS/Python/Ruby/PHP/PowerShell/JVM/Rust/C/C++/Swift；Scala/Elixir/Bash/Lua 仍只有整轮超时）；6.3.0 的完整来源、筛选与采集语义尚未对齐 |
| 5 | `build` | `build` | 🟡 | `go build` 出 `portctl`；`--fast` 额外出 c-shared 库 + N-API addon；6.3.0 的完整 target/profile 构建矩阵未移植 |
| 6 | `diff` | `diff` | 🟡 | 按调用配对（不是行号）；键序无关、浮点容差、错误类型比较、panic 对应异常；驱动结果必须新鲜、录制快照私有且 known-diffs 冻结，避免过期答案或自批差异；6.3.0 的完整比较选项与报告语义尚未全部对齐 |
| 7 | `bench` | `bench` | 🟡 | 两侧同法计时，逐函数 + 几何平均；6.3.0 的桥/端口拆分口径与完整对比选项尚未全部对齐 |
| 8 | `fuzz` | `fuzz` | 🟡 | 新种子生成未录过的输入，两侧对比；`--seed` 可复现，`--keep` 把失败用例写进 `cases.jsonl`；已接 `--sandbox`、journal 重放、生成器命令校验与 held-out 新鲜/扰动用例；6.3.0 的完整生成与采集语义尚未对齐 |
| 9 | `profile` | `profile` | 🟡 | 用各语言运行时专用分析器跑真实负载并映射热点到单元；已接 `--hotpath` 重放/读取、pprof 导入、通用热点字段与调用者/循环建议；更广的运行时分析器/负载形态仍按部分对齐 |
| 10 | `go` | `go` | 🟡 | 当前一条命令实际运行 profile（未给 `--unit`）→ 选单元 → scaffold → record → synth → bridge → gate → build → check → report；synth 只生成它能翻译/建表的部分，gate 失败即停止；不等于 6.3.0 的完整 go/agent 流程 |
| 11 | `enable` | `enable` | 🟡 | 在原式末尾插入标记块，把导出重绑到 Go 端口；`--only`（可重复）、`--async`、`--partial`、`--force`；未构建/录制未验证或导出名写错直接拒绝（`--force` 覆盖录制守卫）；6.3.0 的接管语言、选项与完整校验未完全等价 |
| 12 | `disable` | `disable` | 🟡 | 精确移除该块，文件回到字节一致（有测试）；6.3.0 的完整校验与选项未完全等价 |
| 13 | `report` | `report` | 🟡 | `REPORT.md` + `card.svg`（840×240，不通过时换色），数字来自当场跑的 `diff`/`bench`；6.3.0 的 fallback/完整证据字段尚未对齐 |
| 14 | `clean` | `clean` | 🟡 | 删 crate 里的 `work/`、`portctl` 等本工具与 `go build` 留下的产物，不动源码；6.3.0 的共享缓存清理语义未完全等价 |
| 15 | `shadow` | `shadow` | 🟡 | 生成 `shadow.cjs`：同一调用跑原式与端口，比对后返回原式的答案，差异写 `shadow.jsonl`；驱动仍只覆盖 TS/JS，6.3.0 的其他形态未移植 |
| 16 | `gate` | `gate` | 🟡 | 每例匹配 + 每个 `throw` 必须有录到的失败用例 + 导出不缺 + 不许 panic，另有 known-diffs/held-out 等检查；held-out 报告时长/类型不符的左出项/重放与 JUnit 全检查结果已对齐；6.3.0 的完整 gate 配置与证据要求尚未对齐 |
| 17 | `package` | `package` | 🟡 | 三种形态（library / cli / service）的 npm 主包 + 平台子包 + Go module + Dockerfile + CI；6.3.0 的完整平台打包语义未完全等价 |
| 18 | `app` | `app` | 🟡 | 见上：上游 11 个子命令；Go 已接入全部 11 个：CLI `record`（含 `--sandbox`）/`replay`（`replay` 也回放 captured HTTP 与 library bindings）、HTTP capture 代理、CLI/capture `inspect`、依赖 trace `shadow-replay`、离线 7-suite `client-check`（含 `--local`）、实时 HTTP `shadow`（脱敏差异，`--keep` 去凭据头），以及委派到顶层 `front-door` 的 `front-door`/`wire`/`lift`/`drift`；后四个的完整语义仍随 `front-door` 标为部分对齐 |
| 19 | `setup` | `setup` | 🟡 | 把 MCP 服务器注册进已装 agent；6.3.0 的 agent/skill 完整注册、移除等流程尚未移植 |
| 20 | `mcp` | `mcp` | 🟡 | JSON-RPC over stdio：**42 个工具**——`analyze` `obligations` `map` `diff` `gate` `record` `fuzz` `doctor` `check` `bench` `shadow-report` `enable` `disable` `clean` `refresh` `profile` `result` `cases` `coverage` `confidence` `next` `rules` `log` `report` `package` `mutate` `new` `explore` `bridge` `build` `go` `shadow` `selftest` `app_record` `app_replay` `app_front_door` `app_wire` `obligations_check` `obligations_fallbacks` `app_lift` `app_drift` `spec_check`；其中诊断和写入工具通过捕获对应 CLI 的输出来回答，进度、取消、prompt/resource 与结果预算已按上游协议实现，整程序与其余工作流工具已带输入 schema 校验与判定映射；上游输入 schema 属性及 `record`/`fuzz`/`explore` 的 sandbox、node 参数转发已测，部分后端语义仍按下方对照表标为部分对齐 |
| 21 | `map` | `map` | 🟡 | 写 `PORT-MAP.md`：每个单元、crate、用例数、上次 diff 与构建状态；6.3.0 的 MCP/义务/地图诊断字段与完整选项尚未移植 |
| 22 | `doctor` | `doctor` | 🟡 | 24 项：go、node、cc、python3、ruby、php、java、javac、kotlinc、dotnet、pwsh、swiftc、rustc、cargo、adb、clang、Node 类型剥离/转换、编译程序、解析器位置、cgo、环境、PATH 与 MCP 握手；部分运行时仍为可选检查 |
| 23 | — | `check` | 🟡 | Go 额外入口。用真正被调用的那条桥（addon 或 stdio）回放全部用例，每个用例跑两遍：一遍传录制里的标记、一遍传解码后的值——只有第二遍会走到包装器的 `encode`；上游没有顶层同名命令 |
| 24 | — | `fast` | 🟡 | Go 额外入口。只构建进程内桥；上游没有顶层同名命令 |
| 25 | — | `promote` | 🟡 | Go 额外入口。给不碰状态的实例方法写代理/入口（Ruby/PHP/Java/Kotlin/C# 的编译校验见说明）；`--revert` 按标记删除；上游没有顶层同名命令 |
| 26 | — | `scaffold` | 🟡 | Go 额外入口。生成 `port.go` 骨架、驱动与清单；`--force` 覆盖已填实现；上游没有顶层同名命令 |
| 27 | — | `shadow-report` | 🟡 | Go 额外入口。汇总 `shadow.jsonl`：调用数、按函数的不一致、第一次出现的位置；上游没有顶层同名命令 |
| 28 | — | `synth` | 🟡 | Go 额外入口。从录到的用例生成 `port.go`（对可翻译的纯函数读原式源码，其余建决策表）；能力有限；上游没有顶层同名命令 |
| 29 | — | `wasm` | 🟡 | Go 额外入口。生成 wasm 包装（`index.wasm.mjs`）：类型化直调；不能承载时明确拒绝；上游没有顶层同名命令 |
| 30 | — | `front-door` | 🟡 | Go 独有顶层入口，承接上游 `app front-door`/`wire`/`lift`/`drift`，不是上游顶层命令。当前有 `new`（CLI/HTTP/library）、`wire`（命令/路由/library unit）、`build`/`replay`/`lift`/`drift` 与 `serve`（仅回环代理）；CLI 与 HTTP 前门可按录制命令/路由接管，未接管流量回落原式。library 单元 gate 支持列出的 known failure 并拒绝已修复项，`wire` 在写入前拒绝不支持的语言，`lift` 无 unit 时指向 `wire`，`drift`/`serve` 拒绝 library 前门。与上游 app 子命令的完整语义仍未对齐 |
| 31 | `cases` | `cases` | ✅ | 按函数汇总用例、错误率、错误类别；`--stats` 统计参数/结果/标记；`--minimize` 列出重复；`--write` 重写 `cases.jsonl` |
| 32 | — | `projects` | 🟡 | Go 侧补充（上游 6.3.0 无同名命令）。递归发现项目根并运行 analyze 统计 ready/caution/blocked/keep、exports、files、lines；`--depth`/`--json`/`--results` 支持；空/不存在目录报错（F1 加固）；完整 worth-it 缓存未对齐 |
| 33 | `coverage` | `coverage` | 🟡 | 读取 record 写出的 `coverage.json` 与 `cases.jsonl`，输出原式行覆盖率和每个函数的用例数；支持 `--json` 与基础 `--interval` 输入区间审计；校验 `coverage.json` 自洽（F1 加固）；上游完整区间/mutation 证据语义未对齐 |
| 34 | `log` | `log` | 🟡 | 读取 crate 的 `work/audit.jsonl`，支持 `--json`；当前基础审计覆盖 enable/disable/gate 与部分 build/front-door 动作；上游完整审计记录与字段未对齐 |
| 35 | `rules` | `rules` | 🟡 | 读写 `<root>/RULES.md`，`--add` 去重追加、`--json` 输出；读取不创建文件、空规则被拒绝（F1 加固）；agent prompt/gate 自动注入尚未移植 |
| 36 | `contract` | `contract` | 🟡 | 校验 manifest/cases 与 recorded-from 指纹，生成 contract digest（`--check` 校验、`--json`）；上游 bridge manifest/digest 语义尚未完全等价 |
| 37 | `brief` / `explain` | `docs` | 🟡 | Go 用 `docs brief <crate>` 输出 unit/files/exports/cases/recording/coverage 摘要，`docs explain [topic]` 输出内置主题；上游完整主题与 rust 诊断库尚未移植 |
| 38 | `next` | `next` | 🟡 | 读取 manifest/cases/coverage，建议下一次 `record` 或 `gate` 并给出原因；`--json` 支持；上游 evidence 诊断与区间建议尚未移植 |
| 39 | `confidence` | `confidence` | 🟡 | 汇总 exports 有用例比例、cases/errors、coverage measured/percent 及缺失证据笔记；`--json` 支持；校验 `coverage.json` 自洽（F1 加固）；replay/held-out/mutation 证据链尚未移植 |
| 40 | `new` | `new` | 🟡 | 创建 Go app 骨架：`go.mod`、`main.go`、`spec/SPEC.md`、`spec/cases/hello.json`；`--name`/`--json`；拒绝非法名称、固定文件顺序并生成兼容 go.mod（F1 加固）；上游 Rust app/spec 工作流尚未完整移植 |
| 41 | `worth-it` | `worth-it` | 🟡 | profile 后选最热可移植 unit 并给出 candidate/skip 判定；`--target`/`--json`/`--timeout`/`--top`；上游 token 成本与完整 verdict 模型尚未移植 |
| 42 | `obligations` | `obligations` | 🟡 | TS/Python 表面与证据、Python manifest 入口（setup.py/setup.cfg/pyproject/shebang 脚本）、standing/决定/ADR/豁免/fallbacks，CLI `obligations`/`--check`/`fallbacks`；非 TS/Python 语言按完整性缺口报告 |
| 43 | `spec` | `spec` | 🟡 | `spec approve/check [dir] [--case] [--json]` 记录/校验 `spec/cases/*.json` 指纹；`check --json` 输出单个结构化文档（审批结果 + 可选运行结果），审批失败时不执行 `--run`；检查已批准但缺失/未批准/变更的 case，并严格校验 case JSON 与 approved 字段（F1 加固）；完整 SPEC.md 检查、构建/测试阻断与 approve hash 语义尚未对齐 |
| 44 | `selftest` | `selftest` | 🟡 | 运行内建证据检查（contract 篡改拒绝、cases 去重、new+spec、rules 去重）；`--json` 支持；临时目录错误不再被吞掉或污染 CWD（F1 加固）；上游 planted-wrong-port 的 diff/gate 自测尚未移植 |
| 45 | `result` | `result` | 🟡 | 从 `work/results/<id>.json` 读取结果，支持 JSON pointer、offset/limit；`--dir`；拒绝路径穿越、尾随 JSON 和负切片，并修正 RFC 6901 空 key（F1 加固）；上游 delivery result_id store/分页预算尚未移植 |
| 46 | `explore` | `explore` | 🟡 | TS/JS 类状态机对原式做实时探索（`--class`/`--states`/`--depth`/`--dot`、`--resolve-from`、`--node-arg`、`--sandbox`），并保留 cases 汇总；Python 实时类探索仍未移植，非 TS/Python 语言拒绝，manifest 之外的路径仍从录制状态汇总；拒绝负 `--states` 并稳定排序（F1 加固） |
| 47 | — | `equiv` | 🟡 | Go 侧补充（上游 6.3.0 无同名命令）。复制 crate 并替换 `port.go` 为 reference，在 recorded cases 上运行 diff；`--reference`/`--json`；完整 base/commit reference 与新增输入尚未移植 |
| 48 | `mutate` | `mutate` | 🟡 | 复制 crate 并改写 `port.go` 整数字面量（或 `--variant`），用 recorded cases 跑 diff，报告 killed/survived/error；`--limit`/`--json`；上游保活输入 hunting 与完整变异算子尚未移植 |

**F1 加固已落地**：`selftest`、`result`、`rules`、`projects`、`explore`、`coverage`、`confidence`、`spec`、`new` 的输入校验与错误传播已补，详见各行。

**当前：48 行（48 个 Go 顶层入口：37 个同名 + `docs` 合并 `brief`/`explain` + 10 个 Go 独有入口；其中 `cases` 是唯一标为 ✅ 的命令，其余均有待对齐的部分）。**

## 性能（历史基线：rust-anything 4.0.0；6.3.0 CLI 基线另见 benchmarks）

> **以下是 4.0.0 的历史实测，不是对 6.3.0 的当前对比结论。** 当时环境是本机 macOS arm64、Node 22.22、Go 1.26，rust-anything 4.0.0 本地编出。6.3.0 的六命令 CLI 基线另见 [benchmarks/baseline.md](../../benchmarks/baseline.md)（基线提交 `2ce2fe6`，2026-12-27 测得），它不替换下面的历史数字；本轮只补启动/缓存优化与可重复 A/B 回归工具，尚未把新的 head-to-head 结果写回本页。复现方法与更早测量见 [PERF.md](PERF.md)，它也记录的是 4.0.0。

| 指标（4.0.0 历史） | rust-anything | golang-anything | 历史结果 |
| --- | ---: | ---: | --- |
| 桥接单次（wasm 直调） | 0.070 µs | **0.051 µs** | **快 27%** |
| 桥接单次（N-API 口径） | 0.070 µs | 0.201 µs | 慢 2.9 倍（cgo ABI 下限） |
| diff 吞吐 | 17,475 cases/s | **69,219 cases/s** | **快 4.0 倍** |
| record 一个单元（墙钟） | 142 ms | **66 ms** | **快 2.1 倍** |
| `analyze` 真实仓库（7,390 个 .ts） | 42.0 s | **8.46 s** | **快 5.0 倍** |
| 启动 `--help` | 2.03–2.21 ms | 2.14–2.28 ms | 点估计慢 0.07–0.11 ms，95% CI 跨零（**打平**） |

逐项方法与负向对照在 [PERF.md](PERF.md)。一条命令复现：`GOLANG_ANYTHING_PARSE=bin/golang-anything-cgo ./scripts/perf.sh`。

本轮性能改动（`b35898a`、`34f7893`、`480ad27`）：命令/目录表与标准库解码改为按需初始化，减少大仓 `analyze` 的重复工作，`record`/`bench` 复用缓存的 node flag 探测而不是每次运行 `node --help`。可重复的 `analyze` A/B 回归工具见 [benchmarks/analyze_ab.py](../../benchmarks/analyze_ab.py) 与 [benchmarks/README.md](../../benchmarks/README.md)；这些改动不改变上表的 4.0.0 历史数字。

### 启动这一轴（4.0.0 历史）：测量上打平，点估计略慢

三次独立采样，后两次的 bootstrap 95% CI 都跨过零（噪声底约 0.2 ms）。一个只打印 3 KB 静态串的
Go 程序启动 1.93 ms，比 rust-anything 还快——所以差距不在语言，在本工具引的 133 个包（`inittrace`
合计 0.156 ms，几乎全是 stdlib）。确定性赢它需要拆「分发器 + 引擎」，代价是每条真命令 +2 ms。

## 语言：十七种已全部在 analyze 接线，Go 仍在 P1（analyze/record/scaffold）

十七种路线图语言都已在 `analyze` 接线：十六种能端到端 `record → gate → check`；Go 仍未进入完整闭环，现有 analyze 与 P1 record/scaffold（包级类型/trailing error、`--inputs`/`--only`、多文件指纹、cgo 与模块路径），gate/check 完整闭环与 takeover 尚未接上。Scala 有 record/fuzz/bench/profile 与 takeover；Elixir 有 record/fuzz/bench/profile 与 takeover；`C`、`C++` 与 Go 没有 takeover（C/C++ 的原因见 [docs/enable.md](../enable.md#为什么-cc-没有)，Go 见同一页的 P1 状态说明）。当前 `enable` 覆盖十四种，`fuzz` 覆盖十六种（TS/JS 共用 node），`shadow` 仍只有 TypeScript/JavaScript 的驱动。`record` 的逐例超时重放已覆盖 Go、JS/TS、Python、Ruby、PHP、PowerShell、JVM、Rust、C/C++ 与 Swift；Scala、Elixir、Bash、Lua 仍只有整轮超时。`explore` 的实时类探索仅 TS/JS，Python 仍缺。表格按「分析 / 录制 / 比对 / 接管 / 覆盖率 / profile / fuzz」分开写。

| 语言 | rust-anything | golang-anything |
| --- | --- | --- |
| TypeScript / JavaScript | ✅ | 🟡 Go 侧链路已接（analyze → scaffold → record → gate → check → bench → fuzz → shadow → enable）；命令级对 6.3.0 的差距见上表 |
| **Python** | ✅ | 🟡 analyze / scaffold / record / gate / diff / check / bench / report / map ✅；`fuzz`（python3）✅；覆盖率 `sys.settrace`、`profile` cProfile ✅；obligations 已读 manifest 入口点；`shadow` 还是没有 Python 驱动 ；`enable` ✅ |
| **Ruby** | ✅ | 🟡 analyze / scaffold / record / gate / check / bench ✅（record 用 `ruby`）；`fuzz`（ruby）✅；覆盖率 TracePoint(:line)、`profile` TracePoint(:call/:return) ✅；`shadow` 无驱动 ；`enable` ✅ |
| **Java** | ✅ | 🟡 analyze / record / gate / check / bench ✅（record 生成 `Recorder.java`，`javac` 编一次）；`fuzz`（javac+java）✅；覆盖率内置 ASM `-javaagent`、`profile` JFR ✅；包声明含注释、嵌套类、lone surrogate 的 replay 与接口/enum/嵌套类型导出 parity 已补（更广 replay 面仍部分）；`enable` ✅ |
| **C** | ✅ | 🟡 analyze / record / gate / check / bench ✅（unity build：把原文件 include 进生成的 harness）；`fuzz` 走 clang-fuzz harness ✅；覆盖率 LLVM `-fprofile-instr-generate` + `llvm-profdata`/`llvm-cov` ✅；c 没有接管 |
| **C++** | ✅ | 🟡 同上，`clang++ -std=c++17`；`fuzz` 走 clang++-fuzz harness ✅；覆盖率 LLVM ✅；c++ 没有接管 |
| **PHP** | ✅ | 🟡 analyze / scaffold / record / gate / check ✅（record 用 `php`，值以 PHP 字面量生成）；`fuzz`（php）✅；覆盖率 phpdbg opcode log ✅；`profile` xhprof（`php` workload，xhprof 扩展 + 反射文件/行映射）✅；`enable` ✅ |
| **Kotlin** | ✅ | 🟡 analyze / record / gate / check / bench ✅（record 生成 `Recorder.kt`，`kotlinc` 编一次）；`fuzz`（kotlinc+java）✅；覆盖率 JVM ASM agent（`<File>Kt` facade）✅；`profile` 走 JFR（`java` workload，`MKt` facade 帧映回 `M.kt`）✅；`enable` ✅ |
| **C#** | ✅ | 🟡 analyze / record / gate / check / bench ✅（`dotnet build` 一个生成的 csproj）；`fuzz`（dotnet）✅；`profile` dotnet-trace（可选工具）✅；覆盖率 coverlet.console（可选工具；LCOV 的 `Unit.cs` 路径改回原单元）✅；`enable` ✅ |
| **PowerShell** | ✅ | 🟡 analyze / record / gate / check / bench ✅（record 用 `pwsh` 的 splatting）；`fuzz`（pwsh）✅；record parity 覆盖 `.psm1`、OrderedDictionary/PSCustomObject、typed numbers、JSON object inputs、按参数名绑定与 .NET 异常类型；覆盖率 `Set-PSBreakpoint` 逐行断点 ✅；`enable` ✅ |
| **Swift** | ✅ | 🟡 analyze / record / gate / check / bench / fuzz ✅（record/bench/fuzz 都生成 `main.swift`，`swiftc` 编译）；record parity 覆盖 async/throws 导出阻止、UInt64 超 i64 max 输入与逐例超时重放；trap 录制、数组/可选/JSON 返回、默认参数 enable、Swift→Go bridge/shadow 仍未移植；覆盖率 swiftc `-profile-generate -profile-coverage-mapping` + `xcrun llvm-profdata`/`llvm-cov` ✅；`profile` 走 macOS `sample`（需 `-g` 符号，解析 call graph 定位与 top-of-stack 自耗时）✅；`enable`（顶层函数与单个类型内 static/class func）✅ |
| **Rust** | ✅ | 🟡 analyze / record / gate / check / bench / fuzz ✅（`rustc`/`cargo` 生成的 harness）；覆盖率 rustc `-C instrument-coverage` + rustup `llvm-tools` ✅；`enable`（顶层函数，Display 参数）✅ |
| **Scala** | ✅ | 🟡 analyze / record / gate / check / fuzz / bench / profile / enable ✅（generated Scala harness，需 scala-cli） |
| **Elixir** | ✅ | 🟡 analyze / record / gate / check / fuzz / bench / profile / enable ✅（generated Elixir harness，需 `elixir`） |
| Bash | ✅ | 🟡 analyze / record / gate / check / bench / fuzz / profile ✅；覆盖率 Bash xtrace/BASH_XTRACEFD ✅；`enable` ✅ |
| Lua | ✅ | 🟡 analyze / record / gate / check / bench / fuzz / profile ✅；覆盖率 Lua debug hook ✅；`enable` ✅ |

Go 在上表的 16 行上游对应语言之外单独说明（本工具路线图的第 17 种语言）：状态仍为 **P1 analyze/record/scaffold**；包级 defined scalar/有界 struct 跨文件解析、cgo、internal 与版本化模块路径已补，完整 gate/check 闭环、takeover 与 `go_shadow` 仍未接。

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
| analyze / map / scaffold | 全部 17 种（Go 的 scaffold 为 P1；`map` 走 analyze） |
| record / diff / gate / check | 16 种（Go 仅 P1 record，未接 gate/check 闭环） |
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

**为什么不是一次写十六种语言**：每种语言的成本不在解析（tree-sitter 有现成语法），而在**录制器**——要能用*那种语言的
运行时*把原式跑起来并抓答案（Python 是 `python3`，Java 要 JVM 载体，C++ 要编译一次载体）。之后的驱动、桥、
`gate`/`diff`/`check` 全部与语言无关，因此可以从少数语言验证架构，再把同一套管道扩展到现在的十六种。
