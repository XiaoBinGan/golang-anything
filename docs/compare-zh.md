# golang-anything 与 rust-anything 6.3.0 对比

这是官网的专门对比页。golang-anything 是独立的 Go 代码转换工具；除本页外，产品文档只围绕自己的转换流程和目标语言展开。

## 范围对比

| | golang-anything | rust-anything 6.3.0 |
| --- | --- | --- |
| 目标语言 | **Go** | **Rust** |
| 顶层入口数量 | **48** 个：37 个同名入口、1 个合并承接 `brief`/`explain` 的 `docs`，以及 10 个 Go 侧入口 | **40** 个，包含自动生成的 `help` |
| Go 侧入口 | `check`、`fast`、`promote`、`scaffold`、`shadow-report`、`synth`、`wasm`、`front-door`、`projects`、`equiv` | — |
| 语言解析 | 17 种语言已接入 parse；端到端深度按语言不同，详见 README 的语言表 | 见 rust-anything 自身文档 |
| Go 桥接形态 | stdio、`c-shared`、wasm | 见 rust-anything 自身文档 |
| 验证闭环 | `record`、`check`、`gate`、held-out 输入、`shadow` / `shadow-report`、`enable` / `disable` | 见 rust-anything 自身文档 |

下表是仓库内可复现 CLI 基准的实测结果。两边共享同一份 16 行 TypeScript 源文件；每个工具使用各自的 crate 与录制格式。

## CLI 性能实测

| 命令 | golang-anything 中位数 | rust-anything 6.3.0 中位数 | Go / Rust |
| --- | ---: | ---: | ---: |
| `analyze` | 19.31 ms | 9.90 ms | 1.95 |
| `record` | 127.52 ms | 233.31 ms | 0.55 |
| `gate` | 233.18 ms | 1243.63 ms | 0.19 |
| `diff` | 19.38 ms | 180.32 ms | 0.11 |
| `bench` | 925.76 ms | 2958.71 ms | 0.31 |
| `fuzz` | 176.15 ms | 235.16 ms | 0.75 |

数值越低越好。该 fixture 上 6 个命令有 5 个更快；`analyze` 仍是下一步优化项。这是一份小 fixture，不代表大仓库或单次桥接调用性能。完整原始样本、RSS、方法和限制见[基准报告](https://github.com/XiaoBinGan/golang-anything/blob/main/benchmarks/final.md)。

## 验证

- `make check`：240 通过，0 失败
- `scripts/negative.sh`：136 个负向控制
- clean clone `make gate`：通过
- CI：main success

## 边界

本对比不宣称两个产品已达到严格的 100% 行为等价。详细清单保留在产品叙事之外，见 [parity ledger](https://github.com/XiaoBinGan/golang-anything/blob/main/PARITY-LEDGER.md)。基准数字只描述这一个 fixture，不代表所有语言、仓库或桥接调用。
