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

合并前先自己问一次，不要照抄这里的数字（它随每个提交变）：

```sh
gh api repos/XiaoBinGan/golang-anything/compare/main...dev -q '.ahead_by, .behind_by'
```

**`behind_by 0` 才是关键**——那说明 `main` 上没有 `dev` 缺的提交，于是 `git push origin dev:main` 会是一次**快进**，没有合并提交，也不会冲突。
`ahead_by` 只是「要跨过多少个提交」。（写这份文档时读到的是 `491 / 0`；2026-12-05 再读是 `581 / 0`——**关键永远是后面那个 0**。）这一步之后才打标签。

顺序不能颠倒：**先**把日期提交进 `dev`，**再**合并，**最后**打标签——否则 `main` 上那个提交的 CHANGELOG 仍写着「未发布」。

```sh
# 1) 改日期，提交进 dev（这一步要在合并之前）
sed -i '' 's/^## \[0.1.0\] — 未发布.*/## [0.1.0] — '"$(date +%F)"'/' CHANGELOG.md
git commit -F - <<'MSG'
docs: date the 0.1.0 entry
MSG
git push origin main:dev

# 2) 合并（快进），main 上就带上了那行日期
git push origin dev:main

# 3) 打标签，指向上面的提交
git tag -a v0.1.0 -m "golang-anything v0.1.0"
git push origin v0.1.0
```

- 版本号由 git tag 提供（`--version` 读 build info），没有另外的版本常量文件。
- **只给 `main` 上的提交打标签**：`dev` 上还在动的提交不打。

## 3. 发布说明（照抄本次实测）

```text
v0.1.0 — 第一个可发版

九种语言：TypeScript/JavaScript、Python、Ruby、PHP、Java、Kotlin、C#、C/C++、PowerShell。
流水线：analyze → scaffold → record → bridge/build → diff → gate → enable；另有 shadow/refresh/fuzz/report/package/promote/app。

证据（本机 macOS arm64，go1.26.2）。**打标签时按当次输出填**，这一块是唯一允许「照抄」的地方；下面括号里是上一次的样子（提交 `79fcbd0`，`make gate` 7m23s）：

```
  make check        all checks passed，<冒烟项数> passed / 0 failed      （那次：172 passed）
  make negative     exit 0，<ok 行数> 行 ok（<对照条数> 条对照）          （那次：62 行 ok / 51 条对照）
  sweep             九语言全 ok，this run: c <x>、cpp <y>                （那次：c 1.09x、cpp 1.07x）
```

那三条每次都会变：冒烟与对照随规则增加而涨，`c`/`cpp` 两行每次抖 10–20%（同一棵树另一轮读到 `c 1.03x / cpp 1.27x`）。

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

这三条就是 README 首屏给出的命令。在新克隆上实测过一次：`.git` **7.3 MB**、tracked 全仓 **5.7 MB**（其中 `testdata` **4.1 MB**），合计约 **13 MB**；2026-12-05 在本工作树上按字节重量一次 tracked 是 **5.21 MB**（`testdata` **3.81 MB**），增量来自 `docs/rounds.md` 那 1440 行，且不需要任何未跟踪文件；`go build` 出来的二进制另算。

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
