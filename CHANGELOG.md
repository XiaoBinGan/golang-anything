# Changelog

按照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 的形式记录；版本按 [SemVer](https://semver.org/lang/zh-CN/)。

## [0.1.0] — 2026-11-29

第一个可发版：把代码移植到 Go 的完整流水线，每一步都能被原式的真实行为核对。

### 新增

- `analyze` / `profile`：排序后的移植计划与真实负载下的热函数。
- `scaffold` / `record` / `bridge` / `build` / `diff` / `bench` / `fuzz` / `gate`：从桩到「完成的定义」的整条链。
- `enable` / `disable` / `shadow` / `shadow-report`：把调用方切到 Go，切之前先并行对照，回滚**字节一致**。
- `promote`：给不碰状态的实例方法写入口，五条路线（Ruby 重开类、PHP/Java/Kotlin/C# 生成代理并各自过编译器），`--revert` 字节一致。
- `app record` / `app replay` / `front-door new|wire|lift`：整程序黑盒录制、回放与入口接管。
- `package` / `report` / `map` / `refresh` / `check` / `fast` / `wasm` / `clean`。
- `setup` / `doctor` / `mcp`：装给 agent、检查运行时、MCP 服务器。
- 九种语言的端到端支持：TypeScript/JavaScript、Python、Ruby、PHP、Java、Kotlin、C#、C/C++、PowerShell；其中**七种**有 `enable` 块（`C/C++` 与 `PowerShell` 没有）。
- 接管用的每种语言各自的进程包装：`port.py` / `port.rb` / `port.php` / `Port.cs` / `Port.java` / `Port.kt`；Java 与 Kotlin 走
  **tab 协议**（`portctl -tab`），因为它们的标准库没有 JSON 解析器。
- Kotlin 的 `object`、嵌套 `object`、以及顶层函数都能接管；PHP/C#/Java 的块写在类型里面，`disable` 按改名清单逐字节还原。

### 修掉

- `bench` 把框架开销算进比值：计时循环里每次 `toInt(args[0])`，写完的端口并不付这笔钱——C/C++ 从「慢 1.7–2.1x」变回 **1.03–1.17x（打平）**，kt/java/php 同步变快。
- 「代理造不出对象」整族：`private` 构造器、`abstract`、`interface`、`sealed`、Kotlin 泛型类。
- Python 的 `-> int` 此前被忽略（每个导出都是 `returns: ""`）；PHP 参数名曾退化成 `arg0`。
- 解析失败的文件里，来自损坏区域的导出现在**按节点**标 `blocked`（完好的函数照旧可搬）。
- `map` 在 crate 目录上不再给出「1 of 0」这种像坏数字的结论。
- `refresh` 会说明字节有没有变。

### 可信度

- `make check`：gofmt + `go vet` + 单测 + 契约 + 矩阵 + 证据 + 冒烟（项数以 `./scripts/smoke.sh` 的输出为准——每加一条用例它就会变，写死只会变成下一个漂移）。
- `make negative`：每条故意弄坏都必须红（条数与行数以 `./scripts/negative.sh` 的输出为准）。
- `doccheck`（规则数以它的输出为准）：`--help`↔PARITY↔README 三向、dispatch↔`--help`、`PORT-MAP`↔`cases.jsonl`、sweep 阈值↔`PERF.md`、文档里的本地链接必须存在、RECORD 与提交双向、RECORD 每节自计数、负向对照 grep 的句子仍在源码里。
- `scripts/hooks/pre-push`：gofmt → build → doccheck → contract（`make hooks` 安装）。
