# 接下来做什么

按「值不值」排序，每条都写清楚**现状**、**要做什么**、**怎么算做完**。

## 一、功能：让类库也能移植（已完成，五路）

**现状**：实例方法**已经能进 plan**——`analyze` 数出 `instance_methods` / `instance_free` / `instance_promotable`，
`promote` 在**原文件一侧**补一个能拿到实例的入口，于是这些方法像自由函数一样进入 scaffold → record → gate。
四条路，都有端到端 smoke 用例：

| 语言 | 入口怎么写 | 前置条件 | 实测 |
| --- | --- | --- | --- |
| Ruby | 就地重开类，`def self.x(*args)` → `allocate.x(*args)` | 方法不碰 `@ivar`/`self.` | `promote → record → gate` 绿 |
| PHP | `promoted.php` 里的代理类，带方法自己的类型 + `require_once` | 方法不碰 `$this` | record **0 → 15 例**，gate 绿 |
| Java | `MathsPromoted.java`，`new Maths().doubled(n)` | 无实例字段 + 有无参构造 | `javac` 通过，gate 绿 |
| Kotlin | `object TimerPromoted { fun doubled(...) }` | 无属性（类体/主构造器）+ 主构造器无参 | `kotlinc` 通过，record 17 例，gate 绿 |
| C# | `MathsPromoted.cs` 静态类，`new Maths().Doubled(n)` | 无实例字段 + 有无参构造 | `dotnet build` 0 警示 0 错误，record 17 例，gate 绿 |

**拒绝的理由分三种，逐条说清**（对照 30/31 盯着）：没有实例方法；方法全部读状态；不碰状态但住在 module 里
（module 不能实例化）。

**怎么加一门新语言**（下一门照这个做）：① 解析器把 `Fn.Receiver` 填对、并给出 `Promotable{Owner,Name,Params,Returns}`；
② `promote` 新增渲染器（标记用该语言的注释符）与 `Insert*`；③ 录制器能按 plan 的 `path` 调 `Owner.name(...)`，
并把同类兄弟文件一起编译；④ smoke 加四步：写出代理 → 编译 → record → gate。

## 一之二、写死的取舍（不是缺口，别「修」它）

- **C# 不生成类型化入口**：C# 的方法本身已经是导出名（`Twice`），再写一个同名包装会撞标识符，所以只留泛型桩
  `func Twice(args []any) (any, error)`。代价是 C# 的 bench 走泛型路径（付 `[]any` 的钱）；收益是同一个 crate 里不会出现
  两个 `Twice`。若将来要改，得先给包装改名——那是接口变更，不是修 bug。
- **`analyze` 不读 `.go`**：读 `.go` 会让工具把自己的产物当成待移植单元。`ReadableExtensions` 与 `unsupported` 两处
  现在互斥，并且有测试从两个方向钉住（见 RECORD）。
- **`record` 真跑原式**：这是它的定义，不是缺陷；要在副本上工作，`clean` 负责收尾。

## 二、功能：`enable` 覆盖更多语言

**现状**：下面表里的每一种语言都有块，每一种都有 `enable → 调用 → disable → 字节一致` 的 smoke 链，且证明的是**可区分的答案**
（端口答 `n*2+1`，所以「走 Go」读 7、「原式」读 6）：

| 语言 | 机制 | 谁来帮忙 |
| --- | --- | --- |
| TS/JS | 重绑定导出（`export const` 先放开成 `let`） | `index.cjs` + `index.node` |
| Ruby | 重开类，`class << self` 覆盖 | `port.rb` + `portctl` |
| Python | 重绑模块属性，原名存进 `_go_anything_original_*` | `port.py` + `portctl` |
| PHP | **重命名原声明**再定义同名包装 | `port.php` + `portctl` |
| C# | 同上，且块要写在**类里面**（成员不能在文件末尾） | `Port.cs` + `portctl` |
| Java | 同上，包装**保持原返回类型**（由 manifest 的 `returns` 生成） | `Port.java` + `portctl`（tab 协议） |
| Kotlin | 顶层函数与 `object` 成员都覆盖；对象里要把块插在**对象的括号内** | `Port.kt` + `portctl`（tab 协议） |
| PowerShell | **重新定义同名函数**（PS 里后者生效，所以不需要改名） | `port.ps1` + `portctl`（tab 协议） |
| Swift | **重命名原声明**再定义同名包装（顶层函数与单个类型内的 static/class func） | `Port.swift` + `portctl`（tab 协议） |
| Rust | **重命名原声明**再定义同名顶层函数；块内自带 `std` 版 tab 协议模块 | `portctl`（tab 协议） |
| Bash | **重新定义同名函数**（后者生效，所以不需要改名） | `port.sh` + `portctl`（tab 协议） |
| Lua | 在 chunk 末尾重新赋值（local 或全局都替换）；`disable` 移除块 | `port.lua` + `portctl`（tab 协议） |
| Elixir | 在 `defmodule` 末尾插 `defoverridable` + 同名包装 | `port.exs` + `portctl`（JSON） |
| Scala | 重命名 `def` 后在 object/顶层同名包装 | `Port.scala` + `portctl`（tab 协议） |

其余语言**直接拒绝**，报 `enable has no takeover for …`，不写任何字节（对照 22）。在这之前它会把 JS 块写进 `.rs`
文件并报成功——那个文件只是不再能编译。

**除 C/C++ 与 Go 外都有块**（C 的函数名链接期绑定，重定义即编译错误，也没有可重绑的模块属性；只能改调用方，而那不是 `enable` 的模型；Go 当前只有 analyze 与 P1 record/scaffold 基础）：十四种语言都有块，且**顶层与容器内**两种形态都验过（PHP 的顶层函数、Java 的类、Kotlin 的 `object`）。
除 Ruby/Python 用各自的重绑定手法外，其余四门都是 PHP 那一招（重命名原声明 + 同名转发），而**真正的门槛是线的格式**：

`portctl` 说的是 JSON（`{"name": …, "args": […]}` 进、`{"ok": …}` 出）。Python/Ruby/PHP 的标准库自带 JSON，
所以那三个包装只有几十行；而：

- **Java 21 / Kotlin**：标准库**没有** JSON 解析器，要么引一个依赖，要么在包装里手写一个（那就是在别人的仓库里塞一个不完整的
  JSON 解析器，比不做更糟）。
- **C#**：`System.Text.Json` 是 BCL 的一部分，已经做完（`Port.cs` + 块）。
- **Java / Kotlin**：标准库没有 JSON，所以 `portctl` 增加了 `-tab`（`name\targ` 进、`ok\tvalue` 出），两门都已做完。

结论：不需要依赖，也不需要再改线格式——`-tab` 就是那条路（见
`	` 分隔），后者是协议变更，值得单独一轮讨论。**没有做是因为这个取舍没定，不是因为写不出来。**

**怎么算做完**：每种语言一条 `enable → 调用走 Go（7）→ disable → 字节一致 → 原式（6）` 的 smoke 链，
并把扩展加进 `takeover`；在加进去之前，对照 22 必须一直是绿的。

### 设计草稿：Java/Kotlin 的块需要「返回类型」，而 `Options` 里没有

Java/Kotlin 不能用 `String` 包装糊过去：原方法签名是 `public static int twice(int n)`，包装必须是 `int`。所以块要按
**每个导出的返回类型**生成 `Integer.parseInt(Port.call("twice", n))`、`Port.call(...)`（字符串）或怎样的转换。

返回类型**已经存在**于 `golang-anything.json`（`exports[].returns`），但 `switched.Options` 只带名字（`Exports []string`）。
下一步是把类型传进去（`Returns []Owned` 之类），让 `renderJava` 按类型生成；在那之前不写块，否则生成的是编译不过的代码。

一个小问题：`returns` 有时是 JVM 方言（`int32`）有时是源语言写法（`int`），转换表要只看 `javaDialect` 处理过的那一列。

### 设计草稿：`enable` 的下一种语言（Python）

机制（照 Ruby 那路的形状，不另发明）：`takeover()` 多认 `.py`，块写成

```python
# >>> golang-anything: <crate> is on. `golang-anything disable` removes this block.
import json, subprocess
_bridge = json.loads(subprocess.run([...], capture_output=True, text=True).stdout)  # 与 JS 块同一个 stdio 桥
_original_twice = twice
def twice(*args, **kwargs):
    return _bridge["twice"](list(args))
# <<< golang-anything: <crate>
```

关键是三件已被证明过的事：

1. **块必须写在单元自己的语言里**（这条是 `takeover()` 存在的理由，写错语言的后果对照 22 抓过）；
2. **`disable` 要字节一致**——块由标记行界定，删除后 `cmp` 必须与原件相同（现在有五种语言的 `cmp` 用例）；
3. **签名不能变**：`*args, **kwargs` 包一层，调用方不用改；返回值由桥决定，`shadow` 仍是切之前的安全网。

要加的用例：一条 `enable → 调用走 Go → disable → 字节一致` 的 smoke 链（照 Ruby 两条的形状），
外加一条「块写不进 `.pyi` 之类的非单元文件」的拒绝。

## 三、性能：两处「没赢」都已查清，其中一处是测量错误

| 轴 | 现状 | 计划 |
| --- | --- | --- |
| 桥（wasm） | 已赢 1.3–1.5x | 保持；`perf.sh` 已在输掉时返回非零 |
| diff / record | 已赢 5–7x / 1.4x | 保持 |
| 启动 | 已赢（拆 front/engine 之后） | 保持 |
| **N-API addon 单次调用** | 慢 2.5–2.8x | cgo ABI 下限；**不再追**，文档写明 wasm 是主推路径 |
| **C 的 bench** | 已修：字面量参数是编译期常量，clang 把整次调用折叠掉，量到的是循环不是函数（本机 `int magic(int n){return 42;}` 旧 harness 报 1 ns/13.46x slower） | 每个数值实参走 `volatile`（`__typeof__` 取类型，不另建类型表）；同一 crate 实测 1 ns→3 ns、13.46x→6.99x |
| **`bench-all-languages.sh` 量的是脚手架桩** | 那个脚本 scaffold 之后只 `record`，不实现端口，于是 `bench` 比的是「原式 vs `return nil, fmt.Errorf("not implemented: port …")`」。同一个 C crate（`int twice(int n){return n*2;}`）实测：桩 17 ns / **8.83x slower**，把端口写成 `return int(args[0].(float64)) * 2, nil` 后 5 ns / **3.10x slower**。9 个语言的 ok 行都是这个桩比原式 | 已修：驱动在预备轮里把 `not implemented: port …` 记成 `unported`，整行都是桩就丢掉；一行不剩时 `bench` 直接报错（对照 25）。脚本里的九个玩具端口也真的写出来了 |
| **bench 的端口侧读数是噪声** | 原来整段循环只取一次 `time.Now()`，一个调度抖动就改答案：同一个 C crate 五次跑出 4/5/5/7/9 ns（±40%）。改成「每轮单独取样、取中位数」后同一 crate 五次都是 5 ns/5 ns/5 ns/5 ns/5 ns；九语言复测 kt 11.40x、cs 8.42x、ps 7674.07x、php 9.55x、rb 12.67x、py 6.50x、java 4.75x faster，c 2.69x、cpp 3.52x slower | 已同样改：按 256 轮一段取样取中位数（macOS 的 `clock_gettime` 粒度约 41.67 ns，按单轮取样会读出 0）；并把 `sink` 改成 `volatile`，否则 clang 会把整段循环向量化（`twice` 读成 0.23 ns/call，比一个周期还快）。改后同一 crate 连跑三次都是 1 ns / 4.25x slower |
| **c/cpp 的 3.5–3.8x slower** | 已排除两个猜测，都有数字：① 注册表派发不是原因（空循环 0.73 ns、typed 调用 0.74 ns、端口 body 1.05 ns，差 0.3 ns）；② 参数切片的局部性**在隔离实验里**是原因（17 个各自分配的 `[]any` 7.69 ns/call，共用一个 2.48 ns/call），但把驱动改成「每个函数一个连续底层数组、每个用例取子切片」后，同一个 crate 五次跑仍是 5 ns/5 ns/5 ns/5 ns/5 ns（改前 5/5/7/5/5）——没有可测收益，改动已回退 | 已定因：端口侧一个样本原来只有 17 次调用（约 85 ns 工作），两次 `time.Now()` 就占了三分之一——同一 crate 同一循环，17 次/样本读 4.882 ns，4352 次/样本读 3.973 ns。改成每样本 64 轮后 bench 稳定读 4 ns、比值 4x（原来 4.88 ns / 5x）。剩下的差距是结构性的：`[]any` 断言 + 装箱 + 接口调用（拆开测：调用本身 ~2.1 ns，逐个切片追指针 ~1.8 ns，空循环 0.33 ns；C 侧 1 ns 是 17 个内联常量调用）。已做到：`bench` 走 scaffold 生成的类型化入口后，c **3.28x → 1.72–2.10x**、cpp **3.31x → 1.72–2.17x**；随后发现剩下的那 0.7–1.1x **是 bench 自己的开销**（计时循环里每次 `toInt(args[0])` 的类型开关 + `float64→int`），把它提到循环外后 c/cpp 四次读数 **1.03–1.17x（打平）**，kt/java/php 的比值同时抬到 34x / 15–17x / 17–21x。所以这一格的结论不是「签名下界」，而是**测量里混进了框架开销时，下一步会被指错**，细节见 [PERF.md](PERF.md) |

**已完成（按节点判定）**：解析失败的文件里，来自损坏区域的导出现在**单独标 `blocked`**，判据是「函数节点自身
`HasError()`」，比整文件的「partial」告警更准——完好的函数照旧可搬。六个 exporter 都已接上（Ruby/Python/Go/Java/
Kotlin/C#/PHP 里用到的那六处），并有单元测试与 smoke 端到端覆盖。

## 三之二、已解决的坑：sweep 每行的读数要经 crate 目录里的文件，不要经变量

三次尝试才做对，前两次的失败原因值得留着：

- 在 `run` 的**子 shell 之外**读 `$out` → `out: unbound`（子 shell 用 `" ) || bad=$((bad + 1))` 收尾，`out` 只在里面）；
- 在子 shell 里写 `$W/$name.read` → 后续语言的 `record` 拿不到 cases（`record` 的错误被 `>/dev/null 2>&1` 吞掉，只有
  `bench` 报 `no cases to time` 露出来）；
- 做对的方式：在子 shell **内**写 `bench.json`（紧挨 crate 的已有目录），父 shell 循环后读 `$W/<lang>/bench.json`。

现在 sweep 会打印 `band: …`（文档区间）与 `this run: c …x slower` / `this run: cpp …x slower`，两者相邻即可对照。

## 四、可信度：继续加负向对照

`make negative` 的条数与行数以脚本输出为准（这里不再钉数字：每加一条对照就过期一次）。已销账：
* `enable` 在非 TS/JS/Ruby 语言上不能静默成功 —— 对照 22，坏版本会把 JS 块写进 `.rs` 且 exit 0；
* 类方法被误判为可移植 —— 对照 23 盯住 `$this`（和 `self::` 不是同一个 token），同一文件里的纯方法必须仍然通过；
* `bench` 的折叠 —— 对照 24 断言生成的计时循环里没有任何字面量实参（查 harness 源码，不查纳秒：本机字面量
  harness 是 1 ns / 13.46x slower，`volatile` harness 是 3 ns / 6.99x slower）。

后来补的（都在这份文档之外落地）：对照 8b–8f 让**文档类**规则也有证明——README 的接管列（规则 20）、两张机制表（19）、
`PARITY` 的标记（22）、第二份 `gofmt`（18）、未闭合的围栏（23）——每条都先把东西弄坏、看到它红，再还原。

还要补的：无（第四节与「文档类」都已销账）。**剩下唯一一件**在第五节：真实项目每语言 3 个。

## 四之二、`refresh` 会改到 `contract` 不看的三类文件

`golang-anything refresh` 在九个 crate 上跑一遍会改动 **23 个文件**：`wire.go`、`cmd/godriver/main.go`、`golang-anything.json`（新增 `$abortSignal` 解码、
manifest 多出 `"receiver":""`）。`contract` 的「重新生成后 `git diff` 必须为空」只跑 `bridge` 与 `build --fast`，**这三类不在它视野里**，
于是提交的副本落后于当前生成器而无人发现。

### 已完成：`testdata/sample` 有了 Python 单元

仓库里的已提交 crate 原本**全是 TypeScript**（`scripts/real-crates.sh` 五行都是 `typescript`），`testdata/sample` 也只有 `src/text.ts`，
所以 `matrix`/`contract` 从没跑过 Python 那条路——冒烟跑过，但用的是跑完就删的临时目录。

现在是 `testdata/sample/src/strings.py`（20 行，`pad`/`truncate`）+ `testdata/sample/go-ports/strings-py`：**116 例、2 导出、1 条抛错路径**，
`gate` **116/116**，`contract` 打印 `matrix: every crate gates, checks through the addon, and can be timed`。

同一招后来用在 Ruby 上：`testdata/sample/src/strings.rb` + `go-ports/strings-rb`，同样 **116 例**、`gate` **116/116**，
于是 crate 总数从十个变成**十一个**——`matrix` 现在会走过 TypeScript、Python、Ruby 三条路。

端口的实质是两个助手 + **CPython 的拒绝语句**，按单元触发顺序：`'<=' not supported between instances of 'str' and 'int'`（44 例）、
`object of type 'int' has no len()`（2）、`'int' object is not subscriptable`（3）、`ValueError: limit must not be negative`（3），
以及 `list`/`NoneType`/`bool` 变体。第一次跑就 116/116——说明那个「运算符语义层」的形状是对的，不是这活容易。

### 探测：JDK 的源码当不了真单元（模块边界），但试出了一个人包级 bug

`java.base/java/util/Objects.java`（495 行、21 导出，`readiness 88`）在 `record` 阶段就停下：

```
src/Objects.java:26: 程序包已存在于另一个模块中: java.base
src/Objects.java:28: 程序包 jdk.internal.util 不可见
```

JDK 的类引用 `jdk.internal.*`，**离开它自己的模块就编不过**——所以 Java 的真单元要来自**普通库**，不是 JDK。

本机上能拿到的两个「普通库」Java 文件也都不合适：Maven wrapper 的 `MavenWrapperDownloader`（117 行）只有 `main` 与私有方法，
protobuf 的 `ListPeople` 同样只有一个 `main`——两处 `analyze` 都给 **0 units**，这是对的（`main` 不算导出、私有方法不进端口）。
所以 Java 那一条要等**一个有公共静态方法的库**，本机没有现成的。

C# 同样：本机唯一的普通库源码是 darknet 的 `YoloCSharpWrapper.cs`（89 行），里面是 `IDisposable` 包装与 `P/Invoke`，
没有静态方法，`analyze` 也给 **0 units**——`record` 需要一个**能静态调用**的导出，这类包装类不给。
四条（Java / Kotlin / C# / PowerShell）本机都缺合格源码，这是**环境限制**，不是工具限制。这一趟没白跑：生成出来的 recorder 里
`Objects.toString("x y z", '\\')` 让 `javac` 报「未结束的字符文字」，`javaCharOrString` 对 `'` 与 `\` **转义了两次**，已修（见 RECORD 一）。

### 探测：PHP 也一样，异常同样是「类型化参数」这一种

`php` 8.6 自带 PEAR，`Console/Getopt.php`（365 行、4 个导出）直接能跑：

```
analyze  1 units, readiness 91, priority 55
record   43 cases for 4 functions, 0 throw paths need a failing case each
```

拒绝形态是 PHP 8 的类型化参数：`TypeError: sort(): Argument #1 ($array) must be of type array, string given`——**43 例里 30 例是这一族**
（`string` 21、`int` 6、`true` 3），正常值 13 例。比 Python 便宜，比 Ruby 更便宜；代价仍然在「复刻报错文本」，而不是公式。

### 探测：Ruby 的真单元也只要本机的标准库，而且更便宜

`/usr/bin/ruby` 自带标准库，`shellwords.rb`（231 行、3 个导出）直接能跑：

```
analyze  1 units, readiness 94, priority 57
record   56 cases for 2 functions, 0 throw paths need a failing case each
```

异常形态和 Python **不同**：Ruby 抛的是 `NoMethodError: undefined method 'map' for "":String`（连 `Did you mean? tap` 的建议都在里面），
不是 `TypeError`，所以 `pysem.go` 那套照搬不了；但**量小得多**——56 例里 44 例是同一种 `NoMethodError`，正常值 15 例。
按这个形状，Ruby 那条比 Python 那条便宜一个量级。**已经做完并绿了**（同样在 `/tmp`）：

```
record   56 cases for 2 functions
gate     56/56 match；shellescape 留在原处（它碰参数之外的状态，桥只搬函数不搬对象）
```

端口里真正花时间的是 `shellsplit` 的词法（单引号、双引号、反斜杠转义）与 `shelljoin` 的转义规则，加上 `NoMethodError` 那两句原文——
**没有一处在模拟 Python**。把它搬进 `testdata/` 仍然要先定 vendoring（Ruby 标准库是 BSD-2-Clause），所以和 Python 那条一样，结论留在这里、文件不进仓库。

### 探测：Python 的真单元不必下载，而且已经跑通

本机的 Python 标准库就是真实代码。拿 `colorsys.py`（166 行、6 个导出）走完整条链，在 `/tmp` 里做的：

```
analyze   1 units, readiness 96, priority 58
record    1428 cases for 6 functions
gate      1428/1428 match — every export in the port, every throw path has a failing case
```

**代价不在数学，在异常**：1428 例里 1368 例是异常，只有 60 例是正常数值。

```
681  TypeError: can't multiply sequence by non-int of type 'float'
448  TypeError: unsupported operand type(s) for -: 'str' and 'str'
224  TypeError: '<=' not supported between instances of 'str' and 'float'
  6  … for -: 'list' and 'list'      3  '<=' list/float
  2  '>' NoneType/NoneType           2  for *: 'float' and 'NoneType'
```

所以端口 = 六段公式 **+ 一个 CPython 运算符语义层**（`*`/`-`/`+`/`/`/`%`/`<=`/`>` 在 `str`/`list`/`None` 上的原文报错）。三个把它从 13 例改成 0 例的细节：

- **`TypeError: ` 前缀要带上**——录下来的是整句，不是消息体；
- **`bool` 在算术里是 1/0**，但 `s == 0` 那条分支**原样返回传入的对象**，于是 `hls_to_rgb(false,false,false)` 是三个 `False` 而不是三个 `0`；
- **Python 的 `%` 非负**：`int(-0.5 * 6.0) % 6` 是 3，Go 的 `-3 % 6` 是 -3（那一例的整段都错了）。

探针留在 `/tmp`：`testdata/` 里的真 crate 都是**十来行手写单元**，而 `colorsys.py` 是 CPython 的源文件（PSF 许可），要不要把它连同许可头一起搬进仓库，是**需要决定的事**，不是顺手能定的。

**已修**：九个 crate 已刷新并提交，`contract` 的循环现在也跑 `refresh`，冒烟里那条用例改成断言**幂等**（跑两次，第二次说 `content unchanged`）——
它原来依赖「提交副本是旧的」，修完必然反向。三条一起动才不会红。

## 五、真实项目：扩大到每语言 3 个

`scripts/survey-real.sh` 已能跑任意目录。2026-12-17 已补齐：zlib `adler32.c` 2,754 例与 `crc32.c` combine 3,615 例、Google.Protobuf C#
`CodedOutputStream.ComputeSize.cs` 2,682 例与 `WireFormat.GetTagFieldNumber` 2,316 例、commons-lang `ClassPathUtils` 2,482 例、
strsim-rs 2,784 例、Kotlin-arrow `String.escaped()` 2,391 例、PEAR `Validate` 2,361 例、swift-string-similarity 3,030 例、
fmtlib/fmt `test/static-export-test/library.cc`（`foo()`，1 例，无参）——数字与语义见 docs/real-projects.md。
2026-12-17 又补：Noskcaj19/rust-levenshtein 的 `distance`（2,360 例，含原库多字节 panic 复现与 Rust bench catch_unwind）、
glureau/klevenshtein 的 `CharSequence.levenshtein`（2,421 例，含原库 off-by-one/UTF-16/越界错误逐条匹配）。
2026-12-17 又补：swift-text-diff 的 `JaroWinkler.jaro/similarity`（2,542 例；新增 SwiftPM 模块源文件收集 `SwiftModuleSources`）。
2026-12-17 又补：brookhong/kv 的 `levenshtein.cpp`（2,421 例；新增 `record.CXXPrelude` 在 unit 前预包含 C++ 标准头，修 `#define min` 宏泄漏）。
至此每门有真实端口的语言都至少 2 个单元（C/Rust/Kotlin/Swift/C++ 各 2 个；Java/PHP/C# 等 3 个）。
2026-12-17 又补 Rust 第三个单元：sophistic/fast-levenshtein 的 `levenshtein`（2,360 例）、
Swift 第三个单元：swift-text-diff 的 `Levenshtein.distance/similarity`（2,542 例）、
Kotlin 第三个单元：doyaaaaaken/levenshtein-distance-sample 的 `checkDistance`（2,421 例）、
C 第三个单元：HKU-BAL/Clair3 的 `levenshtein`（2,421 例，`--only` 排除可越界的 `levenshtein_n`）、
C++ 第三个单元：f3d-app/f3d 的 `f3d::detail::levenshtein`（2,421 例，命名空间 + string_view + 私有头目录）。
至此每门已接线的语言都达到 3 个真实项目/单元（按 docs/real-projects.md 记录）。下一步转向 gate 深度：cheat guard、held-out、known-diffs。

**现在有几份真实的**（`ls testdata/realworld*/go-ports` 可核对）：`byteToHex-go`、`shellQuote-go`（realworld）、`uleb-go`、
`jadx-go`、`jp-go`——五个**已入库**的 crate 来自真实仓库，其余在 `sample/`、`waves/`、`markers/`。这份清单不要手写——跑 `./scripts/real-crates.sh`，它从每个 crate 的 manifest 里读出
语言与单元（手写的那一版就写成过「TS/Java/JS」，而实际全是 `.ts`）。

**2026-12-03 补记：六门语言都已有真实单元跑到了 `gate` 绿**，但它们**留在 `/tmp`，没有入库**（入库要连带源文件与许可，是另一个决定）。
仓库、单元与用例数见 [docs/real-projects.md](../real-projects.md)：PowerShell（Pester）、Python（click，两个）、Java（commons-lang，两个）、
C#（Newtonsoft.Json，两个）、Ruby（rack 2.2.8，两个）、JavaScript（escape-string-regexp）、**PHP（`symfony/console`）**。

PHP 一度被判「找不到能搬的单元」，其中两个判断后来被推翻：`OutputFormatter::escapeTrailingBackslash` 有参数、有返回值、不读环境，
**29 例、端口 29/29**。真正挡住它的是驱动器里的两个 bug——从不加载项目的 `vendor/autoload.php`，以及 `--inputs` 的条目少了一个字段。
仍然不能用的形状留下了记录：返回 `self` 的（`TreeStyle::default`）、依赖闭包的，以及答案取决于 `GITHUB_ACTIONS` 的
`isGithubActionEnvironment()`（1 例，且这一例编码的是本机环境）。
## 七、Rust（已完成第一步）

Rust 从「不读」变成「读 + 能录标量函数」：`LangOf` 认 `.rs`，extractor 读 `pub fn` 与 `impl` 里的公开方法，
`record` 生成 harness 与单元一起用 `rustc` 编，`panic!`/`unwrap()` 的行记为会失败的路径（panic 文本进用例）。
405k 行的 craft-anything 因此从「916 个文件读不了」变成 **424 个可规划单元**。

现在能录的：`&[u8]` 参数，`Option`/`Result`/`Vec` 返回，以及真实 cargo 包里的单元（harness 用 `record.RustHarnessManifest`
走 cargo 路径，单文件 `#[path]` 不支持的多 crate 引用在包内可以录）。仍然没做的：`&self` 方法（要先有接收者）、
结构体返回值、无字面量的参数（`&dyn Fn` 等）——这些导出现在由 `rustBlockUnsupported` 标 Blocked 并写明原因，不再留在计划里当 0 例。
见 [docs/manual.md](../manual.md) 的 Rust 一节。

## 六、十七种语言都已在 analyze 接线：grammar 已经在依赖里

`smacker/go-tree-sitter` 这个依赖**自带**下面这些 grammar（`ls $(go env GOMODCACHE)/github.com/smacker/go-tree-sitter@*/`）：
bash、c、cpp、csharp、css、cue、dockerfile、elixir、elm、golang、groovy、hcl、html、java、javascript、kotlin、lua、
markdown、ocaml、php、protobuf、python、ruby、rust、scala、sql、svelte、swift、toml、typescript、yaml。

所以「再多种语言」不是等谁写出 parser，而是三门活，按语言各做一遍：

1. **接线**（约 10 行/语言）：`Lang` 常量、`LangOf` 的扩展名、`language()` 的 switch。做完这步，`analyze` 就能**看见**这种文件。
2. **导出与参数**（真正的活）：每种 grammar 的节点名都不一样——`export_statement`、`function_declaration`、`function_item`、
   `method_declaration` 各有各的形状，参数与返回类型也要逐个对齐。今天的 Java / C# / Ruby / PHP 就是这样一项项对出来的。
3. **录制器**（跑原式）：一个能 spawn 该语言运行时的 driver，加一张把记录值变成该语言字面量的表。JS / Python / Ruby 是 driver 式，
   Java / C# / PHP / PowerShell 是生成源码式——两种骨架都已存在，新语言二选一。

Swift、Rust 已接线，Lua 已接 analyze+record+fuzz+bench+enable，Scala 已接 analyze+record+fuzz+bench+profile+coverage+enable（object 方法与顶层 def 提取；record/fuzz/bench 用 scala-cli harness，profile 用 JFR，coverage 用外部 ASM agent），Bash 已接 analyze+record+fuzz+bench+enable，Elixir 已接 analyze+record+fuzz+bench+profile+enable（`defmodule` 的公开 `def`；record/fuzz/bench 用生成 Elixir harness，profile 用 Erlang eprof，record 收集 `:cover` 行覆盖）；C/C++ 无 takeover；已无剩余计划候选。Scala 的可搬单元形状最接近 Java（类里的静态方法），
预期最快；Lua 与 Bash 的导出面很窄（全局函数、脚本里的函数），可搬的多是纯函数，适合当第一块试验田。

**探过的第四步（录制器这一层）**：这台机器有 `swiftc`（Apple Swift 6.1.2，`/usr/bin/swiftc`），一个「读计划、调原式、
打印 JSONL」的 harness **编译 + 运行只要 0.5 s**，三条调用一次跑完，输出与工具要求的形状一致：
`{"fn":"twice","ok":6}` / `{"fn":"twice","ok":-26}` / `{"fn":"pad","ok":"ab  "}`。
踩到的一个真实细节：`pad(text s: String, width w: Int = 3)` 的**调用点写 `text:` 与 `width:`**（外部标签），
不是 `width w:`——写成内部名字会得到 `extra argument 'w' in call`。录制器生成调用时要用外部标签，这是 Swift 版的
「参数名」问题，和 Java 的形参名、C# 的命名实参是同一类坑。

**探过的第三步**：默认参数会**把默认值提到 `function_declaration` 的子节点里**——`pad(text s: String, width w: Int = 3)`
的树是 `parameter "text s: String"` / `parameter "width w: Int"` / **`integer_literal "3"`** 平铺在同一个父节点下，
所以「参数 = 所有 `parameter` 子节点」这个写法在带默认值时**会漏掉一个默认值也不能算参数**——它确实不是参数，
但顺序上夹在两个 `parameter` 之间，写提取器的人要么按子节点顺序配对，要么直接忽略非 `parameter` 的子节点。
标签形式（`text s: String`）第一段是外部标签、第二段才是名字；`async`/`throws` 不产生参数节点。

**探过的第二步**（同样是一支几十行的探针，不是猜）：`public struct Math { public static func twice(...) }` 在树里是
`class_declaration` → `modifiers` / `type_identifier`（类型名）/ `class_body`，**方法不提到顶层**——所以「静态方法」
要像 Java/C# 那样下钻到 `class_body` 里找 `function_declaration`，并用 `modifiers` 里的 `static` 判断是否无实例。
返回可选值是 `optional_type`（`String?`），数组参数写成 `parameter "_ xs: [String]"`（类型在 `parameter` 的
`user_type`/`array_type` 子节点上）。这三条决定了提取器要不要「像 Java 一样深一层」，答案是**要**。

**已经探过的一步**：Swift 的 grammar 在 `smacker/go-tree-sitter/swift` 里，`ParseCtx` 对
`public func twice(_ n: Int) -> Int { n * 2 }` 给出的树是 `function_declaration` → `modifiers`（`public`）、
`simple_identifier`（名字）、`parameter`（`_ n: Int` 或 `a: String`）、`user_type`（返回类型）、`function_body`。
也就是说「导出提取」这一层对 Swift 是**看得见、取得出**的：可见性在 `modifiers`，参数类型在 `parameter` 的
`user_type` 子节点上，返回类型是 `function_body` 之前最后一个 `user_type`。接线时要写的正是把
`Int` / `String` / `Bool` / `Double` 映射到本工具的 dialect 名，其余照 Java 那一套（静态方法形状最接近）。

**已定**：Swift 已按「甲」接线，`record` 生成 `main.swift` 按外部标签调用、`swiftc` 编译运行，状态 Tested；`enable` 接管也已接（顶层函数与单个类型内 static/class func，`Port.swift` + `portctl`），数组/自定义类/optional/Void 等不支持形状由 `blockUnsupportedTypes` 与 optional 规则标 Blocked。

**接一个语言前要先定的口径**：只做「接线 + 导出提取」时，
`analyze` 能列出单元但 `record` 跑不了（没有该语言的驱动器）。这时 README 那张表该给什么状态？

- **甲：`analyze only` 也算已接线。** 规则 37 认三种状态（`Verified` / `Tested` / `analyze only`）。
  好处是如实反映「能看不能搬」；代价是要改规则 37 与它的负向对照，否则表一改就红。
- **乙：留在 `Planned`，直到 `record → gate` 能跑。** 规则不用动；代价是那段时间里 `analyze` 明明能看见
  Swift 的导出，README 却说它「未接线」——读者会以为看不到。

倾向**甲**：表描述的是「工具现在能对它做什么」，不是「离完成还有多远」。但**决定前不要动代码**，
因为两种走法对规则 37 的要求相反。

**开工清单**（照这个顺序做，每步都能在本机验）：

| # | 动哪个文件 | 做什么 | 做完怎么验 |
| ---: | --- | --- | --- |
| 1 | `internal/ts/types.go` | `Swift` 常量、`LangOf` 加 `.swift` | `analyze` 对 `.swift` 不再报「读不了」 |
| 2 | `internal/ts/parse_cgo.go` | `language()` 返回 `swift.GetLanguage()` | 同一文件能出单元 |
| 3 | 提取器（同文件或新文件） | 顶层 `function_declaration` + `class_body` 里的 `static func`；参数取 `parameter` 子节点、跳过默认值兄弟节点；返回取 `function_body` 前最后一个类型节点 | 单测：三条函数 → 三个导出，参数名与类型对 |
| 4 | `internal/record/` | Swift 驱动器：生成 harness（外部标签！）、`swiftc` 编、跑、读 JSONL | 一个 fixture 录出 ≥3 例 |
| 5 | `internal/analyze/planned.go` | 删掉 `.swift` 那一行 | 规则 36 会因此要求 README 与 ROADMAP 同步改 |
| 6 | `README.md` + `ROADMAP.md` §6 | 语言表把 Swift 从 `Planned` 挪到已接线（状态按上面定的口径） | 规则 36/37 绿 |
| 7 | `scripts/smoke.sh` | 沙箱加一个 `.swift`，断言路线图那句不再列 Swift | 冒烟绿；把 5 步回退会红 |
| 8 | `docs/real-projects.md` | 找一个真实 Swift 库跑一个单元到 `gate` | 只有这一步做完才能叫 `Verified` |

**没接线之前不写进 [README](../../README.md) 的语言表**：那张表的 9 行由 doccheck 规则 20 对着 `internal/switched` 核，
多写一行就整条门禁红；这也是它该红的原因。
