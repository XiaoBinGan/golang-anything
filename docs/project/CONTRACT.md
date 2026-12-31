# 共享契约：哪些逻辑必须只有一份实现

这份文档不是愿望清单，是一次次 bug 换来的。每条都写清楚：**曾经出过什么事**，以及**现在由什么守住**。

规则只有一条：**同一份判断，如果它在两个地方被写第二遍，第二遍迟早会漏掉第一遍后来学到的知识。**

## 一、必须单点实现的东西

| 逻辑 | 唯一实现 | 曾经漂移出的 bug |
| --- | --- | --- |
| 生成器能产生哪些字符 | `internal/pool` | `record` 学会了引号、结构字符、斜杠，`fuzz` 三次都没跟上；每次都是「A 能抓、B 抓不到」 |
| 线协议的 `decode` / `encode` / `canon` | `internal/jswire` | `check` 判 `-0 == 0`，`shadow` 判不等——返回 0 而不是 -0 的端口过了一个、挂在另一个 |
| 一次调用的身份（配对键） | `diff.CallKey` | `fuzz` 有一份拷贝；零参数函数录制写 `"args":[]`、驱动省略该字段，两边 key 一个 `[]` 一个 `null`，永远配不上 |
| 错误类型的比较 | `diff.same` + `shadow.cjs` 的 `errorKind` | `shadow` 的包装把原式调用放在 try 外面，原式一抛错包装就炸，**抛错路径从未被比对** |
| 单元能否过桥的判断 | `analyze` 的 `unbridgeableKind` / `isFunctionType` | 函数参数、`Promise`、`Map`/`Set`、`Iterator`、流：436 个导出曾被标成 ready 而实际不可移植 |

## 二、必须被生成器覆盖的东西

| 形状 | 为什么 | 守住它的是什么 |
| --- | --- | --- |
| 会改变函数行为的标点 `' " \ / ` \| ; & < > ( ) [ ] { } * ? ~ # % ! . , : = @ + $` | `shellQuote` 的转义、JSON Pointer 的 `~`/`/`——删掉转义仍然全绿过 | `pool_test.go` 里**独立写死**的清单（不是读同一个常量） |
| `-0`、`NaN`、`±Infinity`、`undefined`、孤立代理项、`bigint` | JSON 装不下，端口若返回「看起来一样」的值就没人发现 | `testdata/markers`：每个值一个函数，三个桥都跑 |
| `Uint8Array` / `AbortSignal` / 日期 / Map / Set | 平台对象没有自有可枚举字段，`{}` 会让「会抛错的端口」看起来「永不抛错」 | `record` 的方言表 + `fuzz` 的同一个池 + `jswire.Encode` |
| 零参数、多参数、对象返回、可选参数、抛错 | 每种都出过一次「用例录到了但证明不了任何东西」 | 十一个 crate，其中五个来自真实仓库，另两个是手写的 Python 与 Ruby 单元 |

## 三、必须被两条路径都验证的东西

`gate` 走驱动，`check` 走调用方真正用的桥。**两者必须同时绿**，否则就是「驱动对、桥错」：

```
gate    → 驱动（cmd/godriver）
check   → index.cjs（addon 或 stdio）
shadow  → 真实调用，原式与端口并排
```

`scripts/matrix.sh` 强制三列全过；落回 stdio 会标 `stdio!` 并计为失败。

## 四、已被证明的「不能靠人肉记住」

这些规则都曾经在**我修好一次之后又出现**：

- 标点：第 21 轮修 `record`，第 32 轮发现 `fuzz` 没有，第 42 轮又发现 `fuzz` 缺 `/`
- 假绿灯：第 16 轮加「导出必须有录制用例」，但只看 blocked 导出 → 第 29 轮空录制仍然通过
- 陈旧证据：`diff` 复用旧的 driver 二进制 → 编不过的端口报「every case matches」
- 文档里的命令名：`docs/enable.md` 最后一句话把 `enable` 写成 `activate`，而 `--help` 里没有这个命令。规则 1 只查「`--help`
  里的命令都要被文档提到」，反方向（文档里写的命令是否真的存在）没有守卫——**散文里写错一个名字，检查不会响**

**结论**：靠记忆和自觉不够，靠测试和单一实现才够。

## 五、每个结论都要能被推翻（`scripts/negative.sh`）

一份不能变红的检查是装饰。`make negative` 逐条把下面这些弄坏，**每一条都必须返回非零**（脚本末尾打印
`N controls` 与结论，**是那个数而不是这张表**决定「现在几条」；`ok` 行数看输出里以 `ok` 开头的行——这张表只说机制，说清去哪看数）：

| # | 弄坏什么 | 谁必须抓到 |
| ---: | --- | --- |
| 1 | 端口原样返回输入 | `matrix` |
| 2 | 把 `canon` 抄回 `shadow.go` | `contract` |
| 3 | 往 `cases.jsonl` 塞一条不成立的用例 | `evidence` |
| 4 | 桥的 `encode` 丢掉 `-0` | `check`——并且 `gate` 必须**仍然通过**，否则两条路径是一条 |
| 5 | 驱动的 `mark` 丢掉 `-0` | `gate` |
| 6 | wasm 包装的 `encode` 丢 `-0` | `allbridges` |
| 7 | pipe 二进制把参数丢掉 | `allbridges` |
| 8 | addon 里编译进去的 `mark` 丢符号 | `allbridges` |
| 9 | 端口答错（shadow 在跑） | `shadow-report` |
| 10 | 端口不再抛错 | `shadow-report` |
| 11 | README 里少写一个命令 | `doccheck` |
| 12 | PARITY 里的数字改成旧值 | `doccheck` |
| 13 | 用「快路径已死」的工具生成 wasm | `bridge-ab.mjs`（探针必须拒绝算它赢） |
| 14 | 缺 rust-anything 一侧的 rig | `perf`（拒绝测量） |
| 15 | loader 返回写死的错答案 | `npm-install-check` |
| 16 | 路线图语言只从代码里删掉一处 | `doccheck`（规则 36，报出两边的清单） |
| 17 | README 路线图里删掉一种已接线语言 | `doccheck`（规则 37，报出两个计数） |

**用法**：改完任何一处共享逻辑，先跑 `make negative`——它比 `make check` 更能说明你没改坏东西。

## 六、环境也算前提

`scripts/env.sh` 每个检查脚本都会先 source 它：找出真正可用的 Go（这台机器上 1.22 与 1.26 并存，
`go` 与 `GOROOT` 不一致时报的是「compile: version does not match」，看起来像仓库坏了），并在缺 node
时**直接停下并说明**——有一次缺 node，三条控制「通过」是因为什么也没跑。
