# 安装、验证、卸载

## 装

**一种二进制（最省事）**：

```sh
go install github.com/XiaoBinGan/golang-anything@v0.1.0
```

得到 `$(go env GOPATH)/bin/golang-anything`——整个工具，包含解析器。

> 若这条卡在 `dial tcp … :443: i/o timeout`（本机就是这样：`proxy.golang.org` 与 `sum.golang.org` 都不通），走直连：
> `GOPROXY=direct GOSUMDB=off go install github.com/XiaoBinGan/golang-anything@v0.1.0`。实测这条路装出来 **27.8 MB**，
> `--version` 报 `golang-anything v0.0.0-<时间>-<sha> (go1.26.2)`。`--help` 会加载引擎：本机实测中位数
**2.12 ms**，而下面那种前端是 **1.92 ms**（差 0.20 ms，20 次取中位数，量的是**子进程 CPU 时间**——墙钟会跟着机器负载动，`scripts/perf.sh` 里有这条注释；`time -p` 的 10 ms 分辨率看不见这个差别）。

**三种二进制（这仓库自己的门禁用的形状）**：

```sh
git clone https://github.com/XiaoBinGan/golang-anything && cd golang-anything
./scripts/build.sh bin     # bin/golang-anything（前端）、bin/golang-anything-engine、bin/golang-anything-cgo、bin/golang-anything-analyze
```

前端在 `--version`/`--help` 时不加载引擎（`--help` 因此不付整份命令表的代价）；`-cgo` 那个回答 `__parse`，
只有勉强要读 TypeScript 的命令会启动它。

> 用 `go install ./cmd/front` **不会**得到 `golang-anything`：目标目录名就是二进制名，装出来叫 `front`。想换名字用
> `go build -o golang-anything ./cmd/front`。

需要 **Go 1.24+**（CI 在 **1.24.x 与 1.26.x** 上都跑一遍，所以「下限能用」不是只在本机成立）；单二进制那条路要 cgo（解析器是 C 库），
`scripts/build.sh` 会分别按需开关。

## 验证

```sh
golang-anything --version     # golang-anything v0.1.0 (go1.26.x)
golang-anything doctor        # 九项：go、node、python3、clang、node 能否做类型转换、能否真的编出程序、解析器在哪、cgo…
```

`doctor` 每一项都给修法；有一项 MISS 就说明某个命令会在你这里失败，而不是「可能有点问题」。

每条命令的 flags 以 `golang-anything <command> --help` 为准（`app record --help`、`build --help`、`enable --help` 等都列全已接线的选项）。`record --sandbox`、`fuzz --sandbox` 与 `app record --sandbox` 还需要宿主机沙箱：Linux 上是 PATH 里的 `bubblewrap`（`bwrap`），macOS 上是系统自带的 `/usr/bin/sandbox-exec`；缺少时对应命令会报出安装/平台原因，其余录制不受影响。Linux 沙箱不共享 loopback，带本地 HTTP/effects 的 app 录制要关掉 `--sandbox`。

## 给 agent 用

```sh
golang-anything setup                 # 已经装了的 agent 才写：claude (~/.claude.json)、cursor (~/.cursor/mcp.json)
golang-anything setup --agent claude  # 只装一个；指定了就写，不管它装没装
golang-anything setup --print         # 只打印配置，不写任何文件
golang-anything setup --agent codex   # 不写文件：把打印出来的 TOML 自己贴进 ~/.codex/config.toml
golang-anything mcp                   # 直接起 MCP 服务器（任何 MCP 客户端都能接）
```

`--agent` 只认 `claude` 与 `cursor` 两条写文件的路径；`codex` 打印 TOML；**其它任何名字**（`gemini`、`opencode`…）都会打印
配置块让你自己贴，不写文件——`--help` 的说明也是这么写的。

`setup` 写的是 `mcpServers` 条目，**重复运行只会有一个条目**。`--agent all`（默认）只碰**已经存在**的配置目录——
给没装的工具写配置是垃圾不是安装；一个都没找到时它会把 JSON 打出来让你自己贴。

## 卸载

```sh
rm "$(go env GOPATH)/bin/golang-anything"     # go install 那条路
rm -rf bin                                     # 仓库内 ./scripts/build.sh 那条路
```

再按 `setup` 写过的路径删掉 `mcpServers` 里那一条即可；`golang-anything setup --print` 打出来的就是它。

## 升级

`go install …@latest`；升完重跑 `doctor`。若 `doctor` 报 `MISS node transforms types`，说明你的 Node 太新（26 起移除了
`--experimental-transform-types`）：只有需要 parameter property 的 TypeScript 单元会受影响，其余照常。
