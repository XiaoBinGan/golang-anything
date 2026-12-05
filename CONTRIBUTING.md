# 分支与合并

这个仓库只有一条规矩，写在这里是因为它不能被记性保证。

## 分支

| 分支 | 用途 | 谁能写 |
| --- | --- | --- |
| `main` | 发布用的快照。**只有 `dev` 上跑完全部检查之后**才合并 | 维护者，手动 |
| `dev` | 日常开发。每轮优化提交到这里 | 维护者 / 自动化 |

自动化与日常提交一律进 `dev`，**不直接推 `main`**。

## 合并到 `main` 之前必须发生的事

在本机、在要合并的那个提交上，把下面全部跑一遍，**全部通过**才合并：

```sh
export GOROOT=$(brew --prefix go)/libexec && export PATH="$GOROOT/bin:$PATH"
make gate           # 三条门禁按顺序一次跑完；这是合并决定，本机约 6–10 分钟（实测 6m13s–9m46s）
```

`make clean` 把 `testdata` 恢复到**克隆后的样子**（本机实测 **129 MB → 4.1 MB**）：先对每个 crate 跑 `golang-anything clean`，再删 `bin`，最后 `git clean -Xdfq testdata`（**只删被忽略的文件**，手工放进去的未跟踪文件不动）带走 `port.wasm`、`libport.dylib`、`package/`、`__pycache__` 这些忽略文件——tracked 文件一个不动。

`make gate` 展开成这三条，各自也能单独跑：

```sh
make check          # gofmt + go vet + 单测 + 契约（内含矩阵）+ 证据 + 冒烟；项数以脚本输出为准
make negative       # 每条故意弄坏都必须红（条数与行数以脚本输出为准）
./scripts/bench-all-languages.sh   # 九语言 sweep，打印 band 与本次读数
```

装一次推送前的闸（可选，但这条仓库自己踩过坑）：

```bash
make hooks                                 # 等同于 git config core.hooksPath scripts/hooks
```

它挡「红灯还推」「编不过还推」两类错误（`make vet` → go build → doccheck → contract，约 30–45 秒；gofmt 与 `go vet` 只写在 Makefile 一处）；`make check` 全跑太慢，属于合并门禁，不适合放进 hook。

**一个必要的例外**：RECORD 的条目要指向「已存在的提交」，而条目本身又在提交里，于是「这一轮新增的条目」在提交前必然指向一个还不存在的提交，钩子会红。标准做法是：

```sh
git commit --no-verify -F -      # 条目与本轮改动同一个提交，提交时它指向的提交还不存在
./scripts/doccheck.sh            # 提交后立刻复跑：绿了才算数
git push origin main:dev         # 走钩子
```

用 `--no-verify` 而**不**复跑 doccheck，等同于把这条规则关掉——那正是它存在的理由。

**推送连不上时，先试 SSH**：HTTPS 通道坏掉的时候（`Recv failure`、`expected flush after ref listing`、`Could not resolve host`），`git@github.com` 往往还是通的——
`git fetch git@github.com:<owner>/<repo>.git dev:refs/remotes/origin/dev` 与 `git push git@github.com:<owner>/<repo>.git HEAD:dev` 都用同一把已配好的密钥，不需要换工具。

**推送连不上时**（`Operation too slow` 或 `Failed to connect to github.com port 443`，本机见过两次）：钩子在**本地**，与网络无关，所以改用
GitHub 的 Git Data API 把同一份改动送上去即可——`blobs`（每个改动的文件）→ `trees`（`base_tree` 取远端 `dev` 的树）→ `commits`（父提交是远端 `dev`）→
`PATCH refs/heads/dev`。最简单的是直接跑 `scripts/push-api.sh`（它把下面这套流程做完了，并按 blob id 比对本地与远端树，所以**不需要共享历史**）。
要手工做（`R=repos/<owner>/<repo>`）：

```sh
BASE=$(gh api $R/git/ref/heads/dev -q .object.sha)
B64=$(base64 < <file> | tr -d '\n')                       # base64, not `-f content="$(cat …)"`:
BLOB=$(gh api -X POST $R/git/blobs -f content="$B64" -f encoding=base64 -q .sha)   # command substitution eats the trailing newline
TREE=$(gh api -X POST $R/git/trees -f base_tree="$BASE" \
        -f 'tree[][path]=<file>' -f 'tree[][mode]=100644' -f 'tree[][type]=blob' -f "tree[][sha]=$BLOB" -q .sha)
COMMIT=$(gh api -X POST $R/git/commits -f message="$(git log -1 --pretty=%B)" -f tree="$TREE" -f parents[]="$BASE" -q .sha)
gh api -X PATCH $R/git/refs/heads/dev -f sha="$COMMIT"
git fetch origin dev && git reset --hard origin/dev
```

**推完要 `git fetch` + `git reset --hard origin/dev`**：API 造的提交 id 与本地不同，且它保留了文件原本的结尾换行形态。

**但只在 `fetch` 真的成功之后**：`fetch` 失败时 `origin/dev` 还是**旧引用**，此时的 `reset --hard` 会把刚提交、刚推送的那一次**从工作树里冲掉**（本机踩过一次，
`93f61a3` 被 reset 回 `cc3860c`，只能靠 `git reset --hard 93f61a3` 找回来）。`fetch` 失败就什么都别做——远端已经对了，本地那一份也还在。

任何一条红，就不合并——**修到绿，或者把 `main` 留在上一个绿点**。

`make gate` **不碰网络**：`check` 跑的五个脚本（`build`/`contract`/`evidence`/`smoke`/`env`）里没有 `curl`、`wget`、`git clone`，
`npm-install-check` 用的是本地起的 registry。所以断网时门禁照跑，唯一要网络的是推送（见下）。

某条对照红了、想知道它到底改坏了什么：`KEEP=1 ./scripts/negative.sh`（备份留在 `$TMPDIR/negative.*`），
`KEEP=1 ./scripts/evidence.sh`（工作目录留在 `$TMPDIR/evidence.*`）。两者默认都在结束时删掉自己的目录。

在本机（go1.26.2 darwin/arm64）这三条的耗时大致是：

- `make check` **约 2–3 分钟**（实测 1m49s–3m00s；冒烟涨到 179 条后实测 2m10s）。其中冒烟单独跑 **1m24s–2m10s**（181 条用例）：贵的不是进程启动（每次约 3 ms），而是其中几十条用例**真的在编东西**——
  `scaffold` 出一个 crate、`record` 跑原式、`build` 编 Go，再让 `javac`/`kotlinc`/`dotnet`/`pwsh` 各编一次；连跑两次 `record` 的那条用例单独就占十几秒。
- **做变异验证之前，先确认新二进制真的写出来了**：`./bin/golang-anything --version` 必须出现**本次**的时间戳与 `+dirty`。今天有三次「变异后冒烟仍然绿」，三次都是 `go build … && build.sh` 短路或失败，跑的是旧二进制——那时的绿是假的，比没有验证更糟。
- `make negative` **约 2.5–5 分钟**（实测 2m34s–4m48s）。对照从 36 条涨到 **51 条**（64 行 ok），机器忙时会更久。
- sweep 九语言 **约 1 分钟**。
所以一次完整的合并决定大约 **6–10 分钟**（实测 6m13s–9m46s）——这个数字写在这里，是因为「要不要跑一遍」这个问题每次都会出现，而答案取决于它有多贵。

## 一条提交要说清什么

* 改了什么；
* **为什么当时要改**（通常是某个实验抓到的一件具体的事，带数字）；
* 怎么验证的（哪条命令、哪个数字、哪个负向对照）。

`RECORD.md` 就是从这些提交说明生成的总账，所以说明不是形式：它是这个项目唯一的历史。

## 四个反复踩到的 shell 坑

这四件事在本机各踩过不止一次，都会让「验证」看起来通过而其实没有：

* **`cmd | head` 之后的 `$?` 是 `head` 的**，不是 `cmd` 的。想读退出码就别接管道，或先 `cmd > log 2>&1` 再 `grep`。
* **`set -u` 下的 `before=$(ls)`**：在双引号 `bash -c "…"` 里，它由**外层** shell 先展开，报 `unbound variable`；把变量赋值放到被调用的脚本文件里，或整体用单引号 heredoc。
* **相对路径的层数**：crate 在 `go-ports/<unit>-go`，从 crate 里 `../x` 是 `go-ports/x`，不是测试目录下的 `x`；`cmp` 报「文件不存在」时先 `ls` 一下自己在哪。
* **`cmd | python3 - <<EOF`**：heredoc 占走了 stdin，脚本读到的是空字符串——检查因此「通过」而没有检查任何东西。要把输出喂给 heredoc 里的脚本，走环境变量或临时文件。

## 两个问题，两条命令

不知道答案时不要写散文，先跑：

```sh
./scripts/real-crates.sh            # 哪些 crate 来自真实仓库、是什么语言、来自哪个单元（读 manifest，不靠记忆）
./scripts/survey-real.sh <目录>      # 一批真实项目在这套工具眼里长什么样：单元、导出、拒绝移植的比例
```

这两个问题我都用手写过答案，两次都写错了。