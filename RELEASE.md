# 发版清单（v0.1.0）

发版前在**要打标签的那个提交**上跑完，并把这些数字原样贴进 tag 说明。

## 1. 门禁（本机，实测）

```sh
export GOROOT=/opt/homebrew/Cellar/go/1.26.2/libexec
export PATH="$GOROOT/bin:$PATH"; export CGO_ENABLED=1

make check                      # gofmt + go vet + 单测 + 契约（内含矩阵）+ 证据 + 冒烟
make negative                   # 每条故意弄坏都必须红
./scripts/bench-all-languages.sh # 九语言各自 bench 自己的单元
```

`make check` 与 `make negative` 已在 CI 之外覆盖了「文档与工具一致」「生成物不过期」两件事；sweep 是性能口径的唯一来源。

## 2. 版本与标签

`main` 目前停在 `597079d`，`dev` 在它之后 **454 个提交**且**没有分叉**（`compare/main...dev`：`ahead_by 454, behind_by 0`），
所以 `git push origin dev:main` 会是一次**快进**——没有合并提交，也不会冲突。这一步之后才打标签。

```sh
git tag -a v0.1.0 -m "golang-anything v0.1.0"   # 在 dev 合入 main 之后的那个提交上
git push origin v0.1.0
```

- 版本号由 git tag 提供（`--version` 读 build info），没有另外的版本常量文件。
- **只给 `main` 上的提交打标签**：`dev` 上还在动的提交不打。

## 3. 发布说明（照抄本次实测）

```text
v0.1.0 — 第一个可发版

九种语言：TypeScript/JavaScript、Python、Ruby、PHP、Java、Kotlin、C#、C/C++、PowerShell。
流水线：analyze → scaffold → record → bridge/build → diff → gate → enable；另有 shadow/refresh/fuzz/report/package/promote/app。

证据（本机 macOS arm64，go1.26.2；下面这组是提交 73f3b20 上同一轮跑完的三项门禁，`make gate` 5m42s，11 个 crate）：
  make check        all checks passed，170 passed / 0 failed
  make negative     exit 0，62 行 ok（51 条对照，每条都红过）
  sweep             九语言全 ok，本轮的基准行：c 1.03x、cpp 1.27x（带内 0.90–1.30）
                    （同一份树的不同轮读到 c 1.06x / 1.20x、1.17x / 1.23x、1.23x / 1.23x——这些行每次都抖，引用时带上「某一轮」）

打标签前请在同一次提交上重跑这三条，并把上面的数字换成当次的——**这一块是唯一允许「照抄输出」的地方**。
```

## 3.5 读者路径（在干净克隆上走一遍，已实测）

```sh
git clone https://github.com/XiaoBinGan/golang-anything && cd golang-anything
go build -o golang-anything .
./golang-anything analyze testdata/sample      # 1 units with something a bridge can carry
./golang-anything gate    testdata/sample/port-rs  # every case matches … 328/328
./golang-anything doctor                        # 所有检查 ok 才继续
```

这三条就是 README 首屏给出的命令。clone 大约 **11 MB**（其中 `.git` 6 MB、`testdata` 4 MB），且不需要任何未跟踪文件；`go build` 出来的二进制另算。

**读者路径复跑（在干净克隆上，`2aa5c50`）**：

```sh
git clone <repo> && cd golang-anything
go build -o golang-anything .
./golang-anything analyze testdata/sample          # 1 units with something a bridge can carry
./golang-anything gate testdata/sample/port-rs     # every case matches … 328/328
./golang-anything doctor                           # 9 项全 ok（node transforms types 在这台机器上也 ok）
./golang-anything --version                        # golang-anything v0.0.0-… (go1.26.2)；打标签后是 v0.1.0
```

**整仓验证（在干净克隆上，`341f0b5`——这一块是当时的记录，数字属于那次提交；当前的数字看上面的证据块）**：

```sh
git clone <repo> && cd golang-anything
make check                              # all checks passed，154 passed / 0 failed
make negative                           # every check in this folder fails when it should
./scripts/bench-all-languages.sh        # 九语言全 ok；this run: c 1.07x, cpp 1.10x
```

三项门禁在**克隆出来的目录**里同样全绿——不只是在我这台机器的那个工作树里。

## 4. 发布后

- `go install github.com/XiaoBinGan/golang-anything@v0.1.0` 装一次，`golang-anything --version` 应报 `v0.1.0`。
- 在干净目录跑 `golang-anything doctor`，把 MISS 的项写进 issue，不要写进 README。
- 用浅克隆（`--depth 1`）验证过的：先 `git fetch --unshallow` 再 `make check`——`doccheck` 要把 RECORD 的每条与提交对上，历史被截断时它会直接这么说，而不是列出两百个「幽灵提交」。

## 已知边界（写进 release note，不藏）

- `record` 会真跑原式代码：请在副本上工作。
- cgo addon 单次调用仍慢 2.5–2.8x（cgo ABI 下限）；wasm 路线是主推路径。
- `analyze` 真实仓库快 5.0x，但小样本慢 1.7x（要起解析子进程）。
- 十一种语言里 Swift 未支持（rust-anything 标记为 Tested）。
- README 顶部的 CI 徽章指向**默认分支**（`main`）。`dev` 上最近 20 次运行是 10 次成功、10 次失败（失败都在浅克隆/缺二进制修复之前），
  而 `main` 上**一次都没跑过**——徽章会在 `dev → main` 合并之后才第一次变成真实的绿，之前它显示「没有状态」。
