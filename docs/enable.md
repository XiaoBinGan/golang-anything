# `enable`：把调用切到 Go，再按字节切回来

`enable` 在单元文件里写一段**块**，把原来的函数/方法接到 Go 端口上；`disable` 按标记删掉块，文件**逐字节**回到原样。
十四种语言各有各的写法，因为「重绑一个名字」在每种语言里是不同的动作。

| 语言 | 动作 | 谁在帮忙 |
| --- | --- | --- |
| TypeScript / JavaScript | 重绑定导出（`export const` 先放开成 `let`） | `index.cjs` + 进程内 addon |
| Python | 重绑模块属性，原名存进 `_go_anything_original_*` | `port.py` + `portctl`（JSON） |
| Ruby | 重开类，`class << self` 覆盖 | `port.rb` + `portctl`（JSON） |
| PHP | **重命名原声明**再定义同名包装 | `port.php` + `portctl`（JSON） |
| C# | 同上，块必须写在**类里面** | `Port.cs` + `portctl`（JSON） |
| Java | 同上，包装**保持原返回类型**（由 manifest 的 `returns` 生成） | `Port.java` + `portctl`（tab） |
| Kotlin | 顶层函数与 `object` 成员都覆盖；对象里要把块插在**对象的括号内** | `Port.kt` + `portctl`（tab） |
| PowerShell | **重新定义同名函数**（后定义的生效，所以不需要改名） | `port.ps1` + `portctl`（tab） |
| Swift | **重命名原声明**再定义同名包装（顶层函数与单个类型内的 static/class func；默认参数拒绝） | `Port.swift` + `portctl`（tab） |
| Rust | **重命名原声明**再定义同名顶层函数（块内自带 `std` 版 tab 协议模块） | `portctl`（tab） |
| Bash | **重新定义同名函数**（后者生效，所以不需要改名） | `port.sh` + `portctl`（tab） |
| Lua | 在 chunk 末尾重新赋值（local/global 都替换） | `port.lua` + `portctl`（tab） |
| Elixir | 在 `defmodule` 末尾插 `defoverridable` + 同名包装 | `port.exs` + `portctl`（JSON） |
| Scala | 重命名 `def` 后在 object/顶层同名包装 | `Port.scala` + `portctl`（tab） |

Java / Kotlin / PowerShell / Swift / Rust / Bash / Lua / Scala 走 **tab 协议**（`name\targ` 进、`ok\tvalue` 出）：这些运行时的标准库没有共用 JSON 解析器，用同一条线
是为了让包装共用一套实现（PowerShell 本有 `ConvertFrom-Json`，多写一份解析器只会多一处漂移）。其余六种（TS/JS、Python、Ruby、PHP、C#、Elixir）走 JSON。

## 为什么「重命名」这条对七种语言都成立

它们都不能把一个已存在的函数/方法原地改指向：名字被绑死在声明上。所以块先把声明改名（`twice` → `__go_anything_original_twice`），
再定义同名的新函数/方法去调端口。改名清单写在块里（`// golang-anything renamed: twice`），`disable` 读它、把名字改回去——
这也是为什么手工删掉那一行会让 `disable` **拒绝执行**而不是假装成功（对照 38）。

## 怎么验证（每条都是一条 smoke 链）

```sh
./scripts/smoke.sh | grep -E 'takes over through its own block|takes over too|takeover in (Swift|Rust|Ruby)'
```

前七条（Python / PHP / C# / Java / Kotlin 两个 / PowerShell）的测试名是 `…takes over through its own block` 或 `takes over too`；Swift、Rust、Ruby 在 `== takeover in Swift/Rust/Ruby ==` 小节里验证（三条 `try` 不叫这个名字）。第十种（TypeScript/JavaScript）的链在别处，名字不同：

```sh
./scripts/smoke.sh | grep -E '^ok +enable|^ok +disable \(byte for byte\)'
```

合起来覆盖全部十四种接管（TS/JS、Python、Ruby、PHP、Java、Kotlin、C#、PowerShell、Swift、Rust、Bash、Lua、Elixir、Scala）。

每条链都证明**可区分的答案**，而不是「两边都等于 6」：

1. 把端口的实现改成答 `n*2+1`；
2. `enable` 之后调用必须答 **7**（说明真的走了 Go）；
3. `disable` 之后必须答 **6**，且 `cmp` 与原文件**逐字节一致**。

## 为什么 C/C++ 没有

C 里一个函数名在链接时就被绑死了：既不能重定义（同一翻译单元里两个 `twice` 是编译错误），也没有「模块属性」可以重绑。
能被改的只有**调用方**（把 `twice(...)` 改成 `port_twice(...)`），而那不是「在单元里写一块」，是逐个改调用点——
`enable` 的模型（只动单元、`disable` 逐字节回滚）在这里不成立。所以 C/C++ 只做移植与 `gate`，不做接管。

Go 单独说明：当前只有 analyze 与 P1 的 record/scaffold 基础，gate/check 完整闭环和 takeover 都还没接上，所以也不在这十四种里。

## 限制（写出来，不藏）

- Kotlin 的块覆盖顶层函数、`object`/`class` 的成员，**以及嵌套对象**：块插在函数所在的那个括号里，`receiver` 现在带外层名字
  （`Outer.Inner`）。早期版本用文件最后一个括号、且 receiver 只有 `Inner`，会把包装写在错的层级——编译通过却什么也不做，比拒绝更糟。
- Java/Kotlin 的包装对**无法命名**的返回类型（例如 `tuple`）不会生成，该导出保持原样，不会被半吊子包装污染。
- C#/Java 的类型若把**右花括号写在有代码的那一行末尾**（`public class A { … }` 一行写完），`enable` **直接拒绝**并说明原因：
  块的起始标记会落在行中间，而 `disable` 只在行首找它——写进去就再也拿不出来。
- `enable` 只改单元所在的文件，不改调用方；调用方通过同名入口自然走到 Go。
- 动态语言的端口**一半是模拟 CPython 的报错**：`record` 会造字符串、`None`、布尔，Python 用 `TypeError` 拒绝它们，端口必须答同一句话。真实数字与三个决定性细节见 [python.md](python.md)。
