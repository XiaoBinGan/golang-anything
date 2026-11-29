# 安装、验证、卸载

## 装

```sh
go install github.com/XiaoBinGan/golang-anything@v0.1.0
```

`go install` 会把两个二进制放进 `$(go env GOPATH)/bin`：`golang-anything`（前端）与 `golang-anything-engine`（引擎）。
前者在 `--version`、`--help` 这类请求上不加载引擎，`--help` 因此不付 27 条命令描述的代价。

需要 **Go 1.24+**，以及 cgo（解析器是一个 C 库）：`CGO_ENABLED=1` 是默认值，交叉编译时例外。

## 验证

```sh
golang-anything --version     # golang-anything v0.1.0 (go1.26.x)
golang-anything doctor        # 九项：go、node、python3、clang、node 能否做类型转换、能否真的编出程序、解析器在哪、cgo…
```

`doctor` 每一项都给修法；有一项 MISS 就说明某个命令会在你这里失败，而不是「可能有点问题」。

## 给 agent 用

```sh
golang-anything setup                 # 装进 Claude Code / Codex / Cursor / Gemini CLI / OpenCode
golang-anything setup --agent claude  # 只装一个
golang-anything setup --print         # 只打印配置，不写任何文件
golang-anything mcp                   # 直接起 MCP 服务器（任何 MCP 客户端都能接）
```

`setup` 写的是各家的配置文件（例如 `~/.claude.json` 的 `mcpServers` 条目），**重复运行只会有一个条目**。
不想让它写文件时，用 `--print` 拿走 JSON 自己放。

## 卸载

```sh
rm "$(go env GOPATH)/bin/golang-anything" "$(go env GOPATH)/bin/golang-anything-engine"
```

再按 `setup` 写过的路径删掉 `mcpServers` 里那一条即可；`golang-anything setup --print` 打出来的就是它。

## 升级

`go install …@latest`；升完重跑 `doctor`。若 `doctor` 报 `MISS node transforms types`，说明你的 Node 太新（26 起移除了
`--experimental-transform-types`）：只有需要 parameter property 的 TypeScript 单元会受影响，其余照常。
