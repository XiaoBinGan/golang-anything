# `enable`：把调用切到 Go，再按字节切回来

`enable` 在单元文件里写一段**块**，把原来的函数/方法接到 Go 端口上；`disable` 按标记删掉块，文件**逐字节**回到原样。
六种语言各有各的写法，因为「重绑一个名字」在每种语言里是不同的动作。

| 语言 | 动作 | 谁在帮忙 |
| --- | --- | --- |
| TypeScript / JavaScript | 重绑定导出（`export const` 先放开成 `let`） | `index.cjs` + 进程内 addon |
| Python | 重绑模块属性，原名存进 `_go_anything_original_*` | `port.py` + `portctl`（JSON） |
| Ruby | 重开类，`class << self` 覆盖 | `port.rb` + `portctl`（JSON） |
| PHP | **重命名原声明**再定义同名包装 | `port.php` + `portctl`（JSON） |
| C# | 同上，块必须写在**类里面** | `Port.cs` + `portctl`（JSON） |
| Java | 同上，包装**保持原返回类型**（由 manifest 的 `returns` 生成） | `Port.java` + `portctl`（tab） |
| Kotlin | 顶层函数与 `object` 成员都覆盖；对象里要把块插在**对象的括号内** | `Port.kt` + `portctl`（tab） |

Java/Kotlin 走 **tab 协议**（`name\targ` 进、`ok\tvalue` 出），因为这两门语言的标准库没有 JSON 解析器；其余语言走 JSON。

## 为什么「重命名」这条对四种语言都成立

它们都不能把一个已存在的函数/方法原地改指向：名字被绑死在声明上。所以块先把声明改名（`twice` → `__go_anything_original_twice`），
再定义同名的新函数/方法去调端口。改名清单写在块里（`// golang-anything renamed: twice`），`disable` 读它、把名字改回去——
这也是为什么手工删掉那一行会让 `disable` **拒绝执行**而不是假装成功（对照 38）。

## 怎么验证（每条都是一条 smoke 链）

```sh
./scripts/smoke.sh | grep -E 'takes over through its own block|takes over too'
```

每条链都证明**可区分的答案**，而不是「两边都等于 6」：

1. 把端口的实现改成答 `n*2+1`；
2. `enable` 之后调用必须答 **7**（说明真的走了 Go）；
3. `disable` 之后必须答 **6**，且 `cmp` 与原文件**逐字节一致**。

## 限制（写出来，不藏）

- Kotlin 的块覆盖顶层函数与 `object`/`class` 的成员。文件里对象/类多于一个时**拒绝**：块按「函数所在的那个括号」定位，但
  `analyze` 给嵌套对象的成员报的 receiver 只是内层名字（`Inner`，而不是 `Outer.Inner`），据此写出的包装会落到错的层级——
  那会编译通过却什么也不做，比拒绝更糟。等 receiver 带上外层名字，这条就能放开。
- Java/Kotlin 的包装对**无法命名**的返回类型（例如 `tuple`）不会生成，该导出保持原样，不会被半吊子包装污染。
- `activate` 只改单元所在的文件，不改调用方；调用方通过同名入口自然走到 Go。
