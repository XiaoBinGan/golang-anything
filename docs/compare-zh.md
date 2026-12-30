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
| `analyze` | 21.48 ms | 21.62 ms | 0.99 |
| `record` | 176.92 ms | 289.62 ms | 0.61 |
| `gate` | 284.66 ms | 1302.84 ms | 0.22 |
| `diff` | 19.45 ms | 234.13 ms | 0.08 |
| `bench` | 933.01 ms | 2981.24 ms | 0.31 |
| `fuzz` | 131.43 ms | 234.70 ms | 0.56 |

数值越低越好。6 个命令中位数都更快；`analyze` 在这个很小的 fixture 上以 0.99x 领先。在本仓库自身上，精简版 `analyze --json .` 实测为 golang-anything 60.9 ms 对 rust-anything 6.3.0 的 1145.2 ms（快 18.8x）。六命令表是一份小 fixture；仓库根目录那一行是另一个独立工作负载，不代表单次桥接调用性能。完整原始样本、RSS、方法和限制见[基准报告](https://github.com/XiaoBinGan/golang-anything/blob/main/benchmarks/final.md)。

## 验证

- `make check`：240 通过，0 失败
- `scripts/negative.sh`：136 个负向控制
- clean clone `make gate`：通过
- CI：main success

## 边界

本对比不宣称两个产品已达到严格的 100% 行为等价。详细清单保留在产品叙事之外，见 [parity ledger](https://github.com/XiaoBinGan/golang-anything/blob/main/PARITY-LEDGER.md)。基准数字只描述这一个 fixture，不代表所有语言、仓库或桥接调用。
