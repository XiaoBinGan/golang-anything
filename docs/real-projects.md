# 拿真实开源项目测：十六门语言的头部项目，多个端口跑绿

`analyze` 在任何仓库上都能出数；**能不能搬**要到 `record → gate` 才知道。最早这批九个仓库是
`git clone --depth 1`（SSH）拉到 `/tmp` 之后逐个跑出来的结果，日期 **2026-12-03 / 04**，本机 macOS arm64；
之后在 **2026-12-15 / 17** 又补了 CPython/Ruby/Java/C#/PHP/TypeScript 与 Google.Protobuf、zlib 的单节记录（见下文）。

## 一个仓库一句话

| 语言 | 仓库 | 单元 | 导出 | 可搬 |
| --- | --- | ---: | ---: | ---: |
| Python | `pallets/flask` | 16 | 57 | 56 |
| Ruby | `rack/rack`（2.2.8） | 22 | 77 | 65 |
| Java | `apache/commons-lang` | 115 | 1947 | 1947 |
| Kotlin + Java | `square/okio` | 189 | 2155 | 2066 |
| PHP | `symfony/console` | 126 | 546 | 163 |
| C# + PowerShell | `Pester/Pester` | 122 | 616 | 616 |
| C# | `JamesNK/Newtonsoft.Json` | 37 | 285 | 282 |
| TypeScript/JS | `date-fns/date-fns` | 555 | 591 | 414 |

这几个数字是**修完本轮那些缺陷之后**重测的：`Pester` 从 95 单元涨到 **122**、`Newtonsoft.Json` 从 36 涨到 **37**（C# 命名空间）、`rack` 从 20 涨到 **22**（Ruby 嵌套名）、`symfony/console` 从 125 涨到 **126**（PHP 命名空间）——同一个仓库，工具看清了以前看不见的东西。

`lodash` 是 **0 单元**：它是 UMD 单文件，没有 ESM 导出，工具按「找导出」的方式看过去，那份产物里没有目标。

## 早先跑绿的十一个端口（2026-12-03 / 04）

每一行都是**真实项目里的一个函数**，`record` 出用例、Go 端口写到 `gate` 绿。Python、C#、Ruby、Java 各两个，PHP 一个：

| 语言 | 单元 | 用例 | 端口脚下踩到的语义 |
| --- | --- | ---: | --- |
| PowerShell | `Pester` 的 `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")` **只迭代一次**；`$true -eq "a b  c"` 为真 |
| Python | `click` 的 `join_options` | 28/28 | `_split_opt` 的双字符前缀；数字参数抛 `TypeError` |
| Java | `commons-lang` 的 `CharUtils.isAsciiPrintable` | 10/10 | `char >= 32 && < 127` |
| C# | `Newtonsoft.Json` 的 `MathUtils.IntLength(ulong)` | 16/16 | `ulong` 的十进制位数 |
| Ruby | `rack` 的 `Rack::Utils.parse_query` | 35/35 | `split('=', 2)` 单元素时值为 **`nil`**；`(qs \|\| '')` 里 `false` 变空串而 `true` 仍抛 |
| JavaScript | `escape-string-regexp` 的默认导出 | 10/10 | `-` 要写成 `\x2d`，其余特殊字符反斜杠转义 |
| Python（第二个） | `click` 的 `measure_table` | 31/31 | 宽为 **0** 的列也要出现在结果里（`[['','']] → (0, 0)`） |
| C#（第二个） | `Newtonsoft.Json` 的 `MathUtils.IntToHex` | 17/17 | `(char)` 是 **16 位无符号**强转：`-13 → '#'`、`1048576 → 'W'` |
| Ruby（第二个） | `rack` 的 `Rack::Utils.escape_html` | 30/30 | `to_s` 的拼法：`-1000000` 不带指数、`["a"]` 带引号 → `[&quot;a&quot;]` |
| Java（第二个） | `commons-lang` 的 `BooleanUtils.negate` | 6/6 | `Boolean` 可为 **null**：`negate(null)` 是 null，而布尔参数表原先只有 true/false |
| PHP | `symfony/console` 的 `OutputFormatter::escapeTrailingBackslash` | 29/29 | 尾部的反斜杠变成**等量的 NUL 字节**：`"x\" → "x\0"` |

## 这些测试改掉的东西

真实项目不是「跑一遍就过」——它们一个接一个地把工具的**静默错误**照出来，全部已修并带负向验证：

- **命名空间**：Java 缺 `-sourcepath` 与 `import`、C# 缺 `using` 且完全不进 `namespace` 块（22 MB 的库出 **0 单元**）、Ruby 的 `module A; module B` 丢了外层、PHP 的 `\` 前缀丢了——四门语言，同一种错。
- **`--only`**：Java 与 C# 生成器完全忽略它；PHP/Ruby 的 `--inputs` 用裸名字被静默跳过。
- **重载**：Java 三个 `toChar` 生成三个同名 Go 函数，crate **根本编不过**。
- **空壳用例**：PowerShell 两个同类型参数永远拿到同一个值，`gate` 因此能被「忽略入参」的端口骗过；全部参数全是异常时也没有提示。
- **关键字**：PHP 的 `default()` 生成 `func default(...)`，Go 不解析。
- **默认导出**：`export default function f()` 在解析器里叫 `f`，在模块上是 `default`，一整个包的 API 录不到。

## CPython `colorsys`：一个文件、六个函数、3,828 例（2026-12-15）

`python3.14` 自带的 `colorsys.py`（166 行，6 个导出 `rgb_to_yiq` / `yiq_to_rgb` / `rgb_to_hls` / `hls_to_rgb` / `rgb_to_hsv` / `hsv_to_rgb`）：

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,400 条自写调用（每函数 400：随机浮点 + 边界 `0/1/0.5`）经 `record --inputs`，加上生成器自己的 1,428 条 → **3,828 例** |
| `gate` | **3,828 / 3,828** |
| `check`（走 `portctl`） | **6,288 / 6,288 calls** |
| `bench`（50 ms × 两侧） | 6 个函数，几何平均 **3.81x**；逐函数 2.92x–4.49x |
| `report` | 3,828/3,828，含桥 **3.65x**（2026-12-15 12:53 darwin/arm64） |

两处语义坑：

- **Python 的 `bool` 是 `int` 子类，`max`/`min` 返回原对象**：`rgb_to_hsv(True,True,True)` 的结果最后一项是 `true`（布尔），不是 `1`；`hls_to_rgb(False,False,False)` 直接返回 `[false,false,false]`。Go 端口若先把参数转成 `float64`，会得到 `[0,0,1]`——`gate` 把它逐例抓了出来（5 例）。
- **浮点一丝不差地复现不可靠**：Go arm64 会把 `0.74*(r-y) - 0.27*(b-y)` 融成 FMA，和 Python 的双精度分步舍入差 1 ulp。`gate` 用 1e-9 容差判过；`check` 原先用字符串精确比对，于是同一端口 643 例判错。现在 **`check` 与 `diff` 用同一套数值容差**（`-tolerance` 可改，-0 与 0 仍分开）。

## Ruby `shellwords`：一个模块、三个函数、2,484 例（2026-12-15）

Ruby 4.0 自带的 `shellwords.rb`（254 行，3 个导出 `shellsplit` / `shellescape` / `shelljoin`，都在 `Shellwords` 模块上）：

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,400 条自写调用（每函数 800：引号/反斜杠/换行/制表符/未闭合引号/NUL/Unicode 的随机字符串）经 `record --inputs`，加上生成器自己的 84 条 → **2,484 例** |
| `gate` | **2,484 / 2,484** |
| `check`（走 `portctl`） | **4,719 / 4,719 calls** |
| `bench`（50 ms × 两侧） | 3 个函数，几何平均 **15.72x**（11.83x–19.66x） |
| `report` | 2,484/2,484，含桥 **16.13x**（2026-12-15 14:06 darwin/arm64） |

三处语义坑：

- **反斜杠后跟换行不转义**：Ruby 的 `gsub(/\\(.)/, '\1')` 没有 `/m`，`.` 不匹配换行——`\` + 换行保留为两个字符；Go 版必须先判断下一个 rune 是不是 `\n`。
- **`Array#to_s` 是 `inspect`**：`shellescape(["a"])` 的输入是 `["a"]`（带引号）再转义，不是 `[a]`。
- **模块函数在 bench 里到不了**：记录/门禁走 `Shellwords.shellsplit`，旧 `bench.rb` 只对 `Object` 发 `send`，所以原式侧一行都没有——现在 bench 读 manifest 的 `receiver` 解析路径。另外 `analyze` 的 Ruby 状态检测旧版按文本找 `@`，把 `shellescape` 的正则字符类里的 `@` 当成实例变量而阻塞了它；改为按 AST 节点（`instance_variable` / `class_variable` / `self`）判断。

## Java `CharUtils`（apache/commons-lang）：8 个静态方法、2,554 例（2026-12-15）

`apache/commons-lang` 的 `CharUtils` 里挑出 8 个不重载的方法（`isAscii` / `isAsciiAlpha` / `isAsciiAlphaLower` /
`isAsciiAlphanumeric` / `isAsciiAlphaUpper` / `isAsciiControl` / `isAsciiPrintable` / `compare(char, char)`）：

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,454 条自写调用（每个字符判断 200 条：可打印 ASCII、控制字符、Unicode；`compare` 200 对）经 `record --inputs`，加上生成器 100 条 → **2,554 例** |
| `gate` | **2,554 / 2,554** |
| `check`（走 `portctl`） | **5,108 / 5,108 calls** |
| `bench`（50 ms × 两侧） | 8 个函数，几何平均 **4.14x**（1.57x–17.03x） |
| `report` | 2,554/2,554，含桥 **8.04x**（2026-12-15 15:35 darwin/arm64） |

为了能喂 2,454 条手工用例，这一轮补了 Java 的两处：

- **`record --inputs` 对 Java 接通**：`Recorder.java` 是生成源码、不是运行时读文件的 driver，所以输入在生成时写进同一份源码。
- **javac 的 64 KB 方法限制**：所有调用塞进 `main` 时 javac 报「try 语句的代码过长」——调用按 150 条一批拆进 `batchN()` 静态方法，`main` 依次调用。
- **`bench` 的 Java harness** 原来假设返回类型都是数值（`sink += (long) call`），遇到 `boolean` 返回的方法编译失败；现在按 manifest 的 `returns` 决定怎么保留结果（boolean → `if (call) sink++`，String → 长度）。

## C# `MathUtils`（Newtonsoft.Json）：3 个方法、3,683 例（2026-12-15）

第一个千级 C# 端点（此前 `MathUtils.IntLength` 只有 16 例）。`Src/Newtonsoft.Json/Utilities/MathUtils.cs` 里不重载的三个：
`IntLength(ulong)`、`IntToHex(int)`、`ApproxEquals(double, double)`：

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 3,600 条自写调用（`IntLength` 1,200 条十进制边界与随机值；`IntToHex` 1,200 条 int32 全域；`ApproxEquals` 1,200 对含容差边界）经 `record --inputs`，加上生成器 83 条 → **3,683 例** |
| `gate` | **3,683 / 3,683** |
| `check`（走 `portctl`） | **7,366 / 7,366 calls** |
| `bench`（50 ms × 两侧） | 3 个函数，几何平均 **1.02x**（`IntLength` 8.40x；`ApproxEquals`/`IntToHex` 的 JIT 很热） |
| `report` | 3,683/3,683，含桥 **1.13x**（2026-12-15 17:22 darwin/arm64） |

这一轮为 C# 补的：`record --inputs` 接通（输入写进 `Recorder.cs`）、调用按 150 条一批拆成静态方法（绕开 64KB 方法体上限）、`bench` 的 C# harness 加 `using` 命名空间、按返回类型保留结果、`javaPlan` 按 manifest 的导出过滤（`params.json` 里有未选中的 `Min`/`Max`，`int?` 收到 bool 参数编译失败）、`ulong` 从 `uint` 方言里独立出来（否则 `(uint)2^40` 是 CS0221）。`IntToHex` 的 `(char)` 是回绕 int32 后取低 16 位：`-1 → '/'`、`2147483647 → 'V'`。

## PHP `XML_Util`（PEAR）：5 个静态方法、3,112 例（2026-12-15）

PEAR 的 `XML/Util.php`（963 行）。选 5 个不依赖 PEAR_Error、不重载的静态方法：`apiVersion()`、
`createComment($content)`、`createCDataSection($data)`、`createEndElement($qname)`、`splitQualifiedName($qname, $defaultNs)`：

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 3,001 条自写调用（前三个各 750 条随机 XML 字符串，含 `]]>`、`<!--`、Unicode；`splitQualifiedName` 750 对 qname/defaultNs 含 `a:b:c`、`:`、`noColon`；`apiVersion` 1 条）经 `record --inputs`，加上生成器 111 条 → **3,112 例** |
| `gate` | **3,112 / 3,112** |
| `check`（走 `portctl`） | **6,224 / 6,224 calls** |
| `bench`（50 ms × 两侧） | 5 个函数，几何平均 **4.12x**（1.30x–44.51x） |
| `report` | 3,112/3,112，含桥 **3.91x**（2026-12-15 17:50 darwin/arm64） |

语义点：

- **PHP 的字符串转换**：`sprintf("%s")` / `strval` 对 `null → ""`、`true → "1"`、`false → ""`、`0 → "0"`；
  `createCDataSection` 里的 `preg_replace('/\]\]>/', …)` 把 `]]>` 断成 `]]]]><![CDATA[>`（再包一层 CDATA）。
- **`splitQualifiedName`**：`strstr($qname, ':')` 存在冒号才 `explode(':', …)`（`a:b:c` 只取前两段）；不存在时
  `namespace => $defaultNs`、`localPart => $qname`（保留原值类型：`0` 是 int、`true` 是 bool、`null` 仍是 null）。
- **bench 的 PHP driver** 原来只认全局函数（`function_exists`），类静态方法一行都测不到；现在读 manifest 的
  `receiver`，用 `XML_Util::createComment` 这样的可调用名。

## TypeScript `vercel/ms`：4 个导出、4,470 例（2026-12-15）

`vercel/ms` 的 `src/index.ts`（244 行）：`ms(value, options)`、`parse(str)`、`parseStrict(value)`、`format(ms, options)`：

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 4,800 条自写调用（`parse`/`parseStrict` 各 1,200 条：全部单位写法、`1foo`、`.5s`、`+5s`、空串、101 字符；`format` 1,200 条：边界毫秒值 + `{long:true/false}`/`null`/`{}`/`{long:1}`/`{long:""}` + 非数字触发 throw；`ms` 1,200 条字符串/数字分支）经 `record --inputs` → **4,470 例**（去重后） |
| `gate` | **4,470 / 4,470** |
| `check`（走 `portctl`） | **8,820 / 8,820 calls** |
| `bench`（50 ms × 两侧） | 4 个函数，几何平均 **1.48x slower**（`parse` 184→255 ns，正则大小写不敏感匹配在 Go 上比 V8 慢） |
| `report` | 4,470/4,470，含桥 0.73x（2026-12-15 18:17 darwin/arm64） |

语义点：

- **JS 数字转字符串**：`${0.1+0.2}` → `0.30000000000000004`、`${1e6}` → `1000000`、`${1e-7}` → `1e-7`、`${5e-324}` → `5e-324`——按 ECMAScript `Number::toString` 的位数规则手写，Go 的 `%g` 会给出 `1e+06` 与 `1e-07`。
- **`Math.round` 逢 .5 向 +∞**：`-2.5 → -2`（Go 的 `math.Round` 是 -3）。
- **长度按 UTF-16 码元**：`parse` 在空串或超过 100 个 UTF-16 单元时 `throw Error`。
- **`format` 的 throw 路径**：`number` 表里没有 NaN/Infinity，用 `--inputs format("x")` 这类非数字调用触发。

## TypeScript `Fuse.js` `typeGuards`：10 个导出、3,405 例（2026-12-15）

`Fuse.js` 的 `src/helpers/typeGuards.ts`（119 行）：`isArray`、`baseToString`、`toString`、`isString`、`isNumber`、`isBoolean`、`isObject`、`isObjectLike`、`isDefined`、`isBlank`：

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 3,320 条自写调用（每函数 30 个特殊值 + 300 个唯一随机字符串：含 NBSP、BOM、`\u2028`、中文、`\t\n`；另有数组、嵌套数组、对象、`null`、`-0`、`1e21`、`1e-7`）经 `record --inputs`，加上生成器 → 去重后 **3,405 例** |
| `gate` | **3,405 / 3,405** |
| `check`（走 `portctl`） | **6,788 / 6,788 calls** |
| `bench`（50 ms × 两侧） | 10 个函数，几何平均 **3.14x**（`isBlank` 27.05x；`baseToString`/`toString` 1.55x/1.62x slower） |
| `report` | 3,405/3,405，含桥 **3.11x**（2026-12-15 18:38 darwin/arm64） |

语义点：

- **`typeof null === "object"`**：`isObject(null)` 是 `true`，`isObjectLike(null)` 是 `false`。
- **`baseToString(-0)` 是 `"-0"`**：`value + ''` 得到 `"0"`，但源码里 `1 / value == -Infinity` 把它改回 `-0`；`toString(null)` 是 `""`。
- **数组转字符串**：`[null] + ''` 是 `""`（join 时 null/undefined 变空），`[[1,2],[3]] + ''` 是 `"1,2,3"`，`[{"a":1}] + ''` 是 `"[object Object]"`。
- **`isBlank`**：按 ECMAScript trim 规则（含 U+00A0 NBSP、U+FEFF BOM、U+3000 等），非字符串参数抛 `TypeError`（22 例）。
- `isDefined<T>` 是泛型，manifest 标 `stays in the original`（桥只带具体类型），但它的 332 例仍录到并 gate 通过。

## C# `CodedOutputStream.ComputeSize`（Google.Protobuf）：19 个可搬函数、2,682 例（2026-12-17）

`protocolbuffers/protobuf` 的 `csharp/src/Google.Protobuf/CodedOutputStream.ComputeSize.cs`（285 行）：
22 个 public static 导出，`ComputeGroupSize` / `ComputeMessageSize`（`IMessage` 参数）与 `ComputeBytesSize`
（`ByteString` 参数）被 `blockUnsupportedTypes` 标 Blocked，其余 19 个标量函数可搬。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写调用（19 个函数轮转；int/uint/long/ulong 边界与随机值、float/double 特殊值、空串/emoji/NUL/引号反斜杠字符串、bool）经 `record --inputs`，加上生成器 → **2,682 例** |
| `gate` | **2,682 / 2,682**；原式覆盖率 18.1%（47/260 非空行） |
| `check`（走 `portctl`） | **5,364 / 5,364 calls** |
| `bench`（100 ms × 两侧） | 19 个函数，几何平均 **3.27x faster** |
| `report` | 2,682/2,682，含 stdio 桥 **2.93x**（2026-12-17 darwin/arm64） |
| `fuzz` | `--count 30 --seed 7` → **570 / 570 fresh calls match** |

语义点：

- **`ComputeInt32Size` 的负数固定 10 字节**（符号扩展），非负走 `ComputeRawVarint32Size`；`ComputeEnumSize` 透传它。
- **varint 阈值**：32 位在 2^7/2^14/2^21/2^28 处从 1–4 跳到 5，64 位到 2^63 前是 9、否则 10。
- **zigzag**：`ComputeSInt32Size`/`ComputeSInt64Size` 先用 `(v<<1)^(v>>31|63)` 再算 varint 长度。
- **`ComputeStringSize`**：UTF-8 字节数 + 该长度的 varint 前缀（`ComputeLengthSize`），不是 UTF-16 长度。
- **`ComputeTagSize`**：`(fieldNumber << 3)` 按 int32 截断后转 uint 再算 varint。
- **固定宽度**：double/fixed64/sfixed64 为 8，float/fixed32/sfixed32 为 4，bool 为 1。

这一轮先修了工具的三个 C# 真问题（见 RECORD 与 CHANGELOG）：partial class 的文件名不是类名（Recorder 调
`CodedOutputStream.ComputeSize.ComputeDoubleSize`，CS0117）、sibling 只复制同目录扁平 `*.cs` 导致
`Collections/` 等子目录类型缺失（CS0234）且 `unsafe` 块未开（CS0227），以及 `float` 参数收到 1e300
时 C# 字面量 `1e+300f` 报 CS0594（`CsLiteral` 对 `float32` 超范围夹到 ±Infinity、下溢夹到 0.0f）。

## C `adler32_combine`（zlib）：2 个函数、2,754 例（2026-12-17）

`madler/zlib` 的 `adler32.c`：`adler32_z`/`adler32` 带可变 buffer 参数被 analyze 标 Blocked，`adler32_combine` 与
`adler32_combine64`（各 3 个整型参数：uLong adler1, uLong adler2, z_off_t len2）可搬。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写调用（两个函数轮转；adler 值包含 0/1/65520/65521/65522/0xffffffff/±2^31 等边界，len2 含负数）经 `record --inputs`，加生成器 454 例 → **2,754 例** |
| `gate` | **2,754 / 2,754**；原式覆盖率 3.2%（28/879 非空行，adler32.c 大部分代码在 SIMD/buffered 函数里） |
| `check`（走 `portctl`） | **5,508 / 5,508 calls** |
| `bench`（100 ms × 两侧） | 2 个函数，几何平均 **9.94x slower**（clang 把函数内联/无接口开销；Go 端口是通用 args→float64 接口） |
| `report` | 2,754/2,754，含 stdio 桥 **0.10x**（clang 太快；2026-12-17 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **60 / 60 fresh calls match** |

语义点：

- **`len2 < 0` 返回 `0xffffffff`**（invalid adler32 作为调试线索）。
- **`MOD63(len2)` 后再算 `rem = (unsigned)len2`**：`rem = len2 % 65521`；`sum1 = adler1 & 0xffff`；
  `sum2 = rem * sum1`，再 `% 65521`。
- **两次条件减法**：`sum1 += (adler2 & 0xffff) + 65521 - 1`，连续两次 `sum1 -= 65521`（若仍 >=）；
  `sum2 += ((adler1>>16)&0xffff) + ((adler2>>16)&0xffff) + 65521 - rem`，先 `>= 2*65521` 减一次、再 `>= 65521` 减一次。
- **返回值 `sum1 | (sum2 << 16)`**（结果始终在 32 位内；参数在 C 里是 `uLong`，负 literal 会按 unsigned 回绕——Go 端口用 `uint64(a1)` 模拟）。
- **两个 bug 在录制时暴露**：zlib 公共函数带 `ZEXPORT` 宏夹在返回类型与函数名之间，tree-sitter 把它放进 ERROR 子节点导致全部 Blocked
  （已加 `cOnlyExportMacroError`）；`--inputs` 的整型参数以 float64 解码、`CLiteral` 写成 `1.23456789e+08` 双精度字面量，
  负数 double 转 `uLong` 在 C 中是未定义行为，clang `-O1` 据此把后续调用全优化掉（2754 次 emit 只有 454 例）——
  已改为整数方言输出 `%dL`。

## Java `ClassPathUtils`（apache/commons-lang）：2 个函数、2,482 例（2026-12-17）

`src/main/java/org/apache/commons/lang3/ClassPathUtils.java`（213 行）：6 个 public static 导出，其中 4 个
`toFullyQualifiedName` / `toFullyQualifiedPath` 重载带 `Class<?>`/`Package` 参数，被 `blockUnsupportedTypes` 标 Blocked；
其余 `packageToPath(String)` 与 `pathToPackage(String)` 可搬。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串输入（含 `.`、`/`、`\`、空串、多重重叠分隔符、emoji/中文/引号换行）经 `record --inputs`，加生成器 182 例 → **2,482 例** |
| `gate` | **2,482 / 2,482**；原式覆盖率 1.0%（2/201 非空行，只执行了两个方法） |
| `check`（走 `portctl`） | **4,964 / 4,964 calls** |
| `bench`（100 ms × 两侧） | 2 个函数，几何平均 **1.11x faster** |
| `report` | 2,482/2,482，含 stdio 桥 **1.14x**（2026-12-17 12:30 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **60 / 60 fresh calls match** |

语义点：

- **`packageToPath` = `Objects.requireNonNull(path).replace('.', '/')`**：Java `String.replace(char, char)` 替换**所有**出现；
  Go 端口用 `strings.ReplaceAll(s, ".", "/")`，空串、多重点、`/` 原样保留。
- **`pathToPackage` = `Objects.requireNonNull(path).replace('/', '.')`**：只把 `/` 换成 `.`，`.`、`\` 与 Unicode 原样保留。
- 两个方法的 `null` 分支都抛 `NullPointerException`（`requireNonNull`）；生成器的 String 值表不含 null，`--inputs` 的字符串输入也没有 null。

## Rust `strsim-rs`：8 个字符串相似度函数、2,784 例（2026-12-17）

`rapidfuzz/strsim-rs` 的 `src/lib.rs`（1,373 行）：14 个导出；6 个泛型/枚举导出被 `rustBlockUnsupported` 标 Blocked
（`generic_hamming`/`generic_jaro`/`generic_jaro_winkler`/`generic_levenshtein`/`generic_damerau_levenshtein` 是泛型参数，
`hamming` 返回 `HammingResult` enum），其余 8 个 `&str,&str` 函数可搬。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,304 条自写字符串输入（边界对：空串、kitten/sitting、Friedrich Nietzsche/Jean-Paul Sartre、é/ß/😀/中文、空白/换行、重复字符；加随机字母表串）经 `record --inputs`，加生成器 480 例 → **2,784 例** |
| `gate` | **2,784 / 2,784**；原式覆盖率 27.7%（323/1,166 非空行） |
| `check`（走 `portctl`） | **5,568 / 5,568 calls** |
| `bench`（100 ms × 两侧） | 8 个函数，几何平均 **320.85x faster**（cargo harness 未开优化；`sorensen_dice` 117.55x） |
| `report` | 2,784/2,784，含 stdio 桥 **274.29x**（2026-12-17 12:54 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **240 / 240 fresh calls match** |

语义点：

- **Jaro**：搜索半径 `max(a,b)/2 - 1`（饱和到 0），匹配窗口内首次未用字符配成 match；转置数按 b 标志顺序数错配后 **`/= 2`**；匹配数为 0 返回 0，两边都空返回 1，仅一边空返回 0。
- **Jaro-Winkler**：仅当 Jaro `> 0.7` 时，取前 4 个 Unicode 标量共同前缀 `prefix`，返回 `sim + 0.1*prefix*(1-sim)`。
- **Levenshtein**：`a.chars()` 的 Unicode 标量距离（不是字节）；`normalized_levenshtein` 在两边空串时为 1，否则 `1 - dist / max(chars(a), chars(b))`。
- **OSA**：允许一次相邻换位的 DP；`osa_distance("ab","bca") == 3`。
- **Damerau-Levenshtein**：strsim 用线性空间 Zhao–Sahni 实现（非 OSA，可无限编辑），`damerau_levenshtein("ab","bca") == 2`；归一化同样两边空为 1。
- **Sørensen–Dice**：先去掉 `char::is_whitespace` 的空白再取 bigram 多重集，重复 bigram 用计数；任一边非空白长度 <2 时是“去空白后整串相等 ? 1 : 0”（含 b 长度 <2 返回 0）；否则 `2*intersection / (len1+len2-2)`。

## Kotlin `String.escaped()`（arrow-core）：1 个扩展函数、2,391 例（2026-12-17）

`arrow-kt/arrow` 的 `arrow-libs/core/arrow-core/src/commonMain/kotlin/arrow/core/string.kt`（6 行，package `arrow.core`）：
只有一个导出 `public fun String.escaped(): String`（扩展函数，receiver 作为第一个参数）。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串（空串、`\n\r\t\b`、双引号/单引号/反斜杠、NUL、é/中/😀、混合转义）经 `record --inputs`，加生成器 91 例 → **2,391 例** |
| `gate` | **2,391 / 2,391**；原式覆盖率 60.0%（3/5 非空行） |
| `check`（走 `portctl`） | **4,782 / 4,782 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**1.58x slower**（Kotlin 原式 vs Go 接口分发） |
| `report` | 2,391/2,391，含 stdio 桥 **0.64x**（2026-12-17 13:31 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义点：

- **替换顺序**：`\n`→`\\n`、`\r`→`\\r`、`"`→`\"`、`'`→`\'`、`\t`→`\\t`、`\b`→`\\b`，按原式顺序逐个 `replace`；
  **反斜杠本身不替换**（输入里的 `\` 原样留在输出），Unicode 标量原样保留。
- **扩展函数**：Kotlin 的扩展接收者是一个参数（`String`），调用写法是 `receiver.escaped()`；记录/bench/fuzz 生成器按此调用。
- **这次补的工具缺口**：Kotlin extractor 原先把第一个 user_type 当返回类型，把 `String.escaped()` 的 receiver 吃掉（变成无参
  `escaped()`，javac 式报 unresolved reference），现在按子节点顺序区分 receiver（name 前的 user_type）与返回类型（参数后的
  user_type），并把 receiver 作为 `Params[0]` + manifest `extension:true`；Kotlin 的 Recorder 导入单元 package，bench/fuzz harness
  也同样导入；Kotlin record/fuzz 在兄弟源文件编不过时回退到「单元 + harness」，并新增 `gaCallsN` 分批（每 100 调用一个方法，
  避免 2,300 条输入让 JVM 报 `Method too large: RecorderKt.main ()V`）。

## PHP `Validate`（PEAR）：4 个静态方法、2,361 例（2026-12-17）

`PEAR/Validate.php`（590 非空行的另一半来自 PEAR/Common.php）：导出 4 个静态方法——`validGroupName`、
`validState`、`getValidStates`、`validVersion`（参数未声明类型，analyze 给 `any`，返回类型为空/any）。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写调用（状态词大小写/变体、版本号格式、组名边界、数字/布尔/null 值；字符串含 emoji/中文/空白）经 `record --inputs`，加生成器 61 例 → **2,361 例** |
| `gate` | **2,361 / 2,361**；原式覆盖率 0.7%（4/590 非空行，只执行了 4 个方法） |
| `check`（走 `portctl`） | **4,722 / 4,722 calls** |
| `bench`（100 ms × 两侧） | 4 个函数，几何平均 **4.93x faster** |
| `report` | 2,361/2,361，含 stdio 桥 **4.85x**（2026-12-17 13:59 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **120 / 120 fresh calls match**（PHP 对 null 的 `preg_match` 打印 deprecation 到 stderr，不影响答案） |

语义点：

- **`validGroupName`**：`/^[A-Za-z][a-zA-Z0-9_]+\z/`（首字母后**至少**一个字母/数字/下划线，`"a"` 为 false，`"abc"` 为 true）；PHP 的 `preg_match` 对未类型化参数做字符串强转（null→`""`、true→`"1"`、false→`""`、数字→十进制）。
- **`validVersion`**：`/^\d+(?:\.\d+)*(?:[a-zA-Z]+\d*)?\z/i`（可带版本后缀 `1.2.3beta4`；`v1.2`、`1.`、`1..2` 为 false）。
- **`validState`**：`in_array` **非严格比较**——`true` 与任意非空字符串相等（所以 `validState(true)` 为 **true**）；数字与这些非数字字符串比较为 false；`false`/null 为 false；字符串大小写敏感。
- **`getValidStates`**：固定返回 `['snapshot','devel','alpha','beta','stable']`。

## C# `WireFormat.GetTagFieldNumber`（Google.Protobuf）：1 个函数、2,316 例（2026-12-17）

`csharp/src/Google.Protobuf/WireFormat.cs`：3 个 public static 导出，`GetTagWireType`（返回 `WireType` enum）与
`MakeTag`（第二参数是 enum）被 `blockUnsupportedTypes` 标 Blocked，仅 `GetTagFieldNumber(uint tag)`（返回 int）可搬。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写 uint 输入（0..2^32-1 随机值与 0/1/7/8/2^29/2^31 等边界）经 `record --inputs`，加生成器 16 例 → **2,316 例** |
| `gate` | **2,316 / 2,316**；原式覆盖率 1.3%（1/76 非空行） |
| `check`（走 `portctl`） | **4,632 / 4,632 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**30.90x faster** |
| `report` | 2,316/2,316，含 stdio 桥 **2.75x**（2026-12-17 15:13 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义：`GetTagFieldNumber` = `(int)(tag >> 3)`；tag 是 `uint`（0..2^32-1），结果落在 0..536,870,911，按 int 返回。Go 端口先
`uint32(f)` 再右移 3 位转 `int64`。

## Swift `StringSimilarity`（swift-string-similarity）：6 个函数、3,030 例（2026-12-17）

`atacan/swift-string-similarity` 的 `Sources/StringSimilarity/StringSimilarity.swift`（15 个 public func，零 import）。
用 `scaffold --only` 选 6 个可搬函数（Levenshtein/Damerau 距离与归一化、token 与 token-sort Jaccard/Levenshtein）：
`levenshteinDistance`、`levenshteinSimilarity`、`damerauLevenshteinDistance`、`damerauLevenshteinSimilarity`、
`tokenSimilarity`、`tokenSortSimilarity`。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,304 条自写字符串对（空串、kitten/sitting、词序互换、空格/制表符/换行、é/ß/中/😀、大小写、重复词）经 `record --inputs`，加生成器 726 例 → **3,030 例** |
| `gate` | **3,030 / 3,030**；原式覆盖率 26.3%（84/320 非空行） |
| `check`（走 `portctl`） | **6,060 / 6,060 calls** |
| `bench`（100 ms × 两侧） | 6 个函数，几何平均 **1.44x faster** |
| `report` | 3,030/3,030，含 stdio 桥 **1.43x**（2026-12-17 18:30 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **180 / 180 fresh calls match** |

语义与未搬部分：

- **Levenshtein**：按 Swift `Character`（这里用 Unicode 标量近似）的编辑距离；similarity = `1 - dist/max(count(a),count(b))`，两边空为 1。
- **Damerau**：swift-string-similarity 用矩阵 DP 的 OSA 变体，换位候选是 `matrix[i-2][j-2] + cost`（不是 +1）；similarity 同样归一化，两边空为 1。
- **tokenSimilarity**：Swift `lowercased().split(separator: " ")`——只按**空格**切分、丢弃空 token、制表符/换行保留在 token 内；Jaccard 交集/并集，两边无 token 为 1，任一边无 token 为 0。
- **tokenSortSimilarity**：空格 token 小写后排序、用单个空格拼回，再算 Levenshtein similarity。
- **被排除/Blocked**：`hammingDistance`/`hammingSimilarity` 返回 optional（`uses an optional type`）保持 Blocked；`similarity` 的 enum 参数 Blocked；`jaroSimilarity`/`jaroWinklerSimilarity`/`combinedSimilarity` 未选——原式在长度 1 的字符串上 `matchDistance = max/2 - 1 = -1`，`start..<end` 运行时 trap（录音进程 `trace/BPT trap`）；`mostFreqKDistance`/`mostFreqKSimilarity`/`normalizedMostFreqKSimilarity` 未选——默认 `k: Int` 被生成器的负值触发 `prefix(k)` fatal error。这是原库的真实边界，不是端口偏差。

## C++ `fmtlib/fmt`（`foo()`）：1 个无参函数、1 例（2026-12-17）

`fmtlib/fmt` 的 `test/static-export-test/library.cc`（5 行）：唯一的导出 `foo()` 无参数、返回 `std::string`，实现是
`fmt::format(FMT_COMPILE("foo bar {}"), 4242)`。整个 fmt 仓库的 `src/` 文件要么返回 enum/结构体、要么参数是
`buffer/char*/fmt_arg*`（被 Blocked），要么依赖 gtest；这个 5 行单元是唯一能用当前 C++ recorder 直接录制的可搬单元。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 无参数，`record` 生成 1 条调用 → **1 例**（`{"fn":"foo","args":[],"ok":"foo bar 4242"}`） |
| `gate` | **1 / 1**；原式覆盖率 75.0%（3/4 非空行） |
| `check`（走 `portctl`） | **2 / 2 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**5.95x faster** |
| `report` | 1/1，含 stdio 桥 **4.00x**（2026-12-17 18:41 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match**（无参调用重复 30 次） |

为了让它能录/测，工具补了三处通用 C++ 能力：

- **C++ 项目 include 路径**：`record.CXXProjectFlags` 从单元所在目录向上最多 6 层找最近的 `include/` 并加 `-I<abs>`；发现
  `<include>/fmt/base.h` 时加 `-DFMT_HEADER_ONLY`（fmt 头文件模式，否则链接缺 fmt 符号）。record/bench/fuzz 三处 C++ 编译共用。
- **C++ bench 返回值**：`cBenchSourceWithReturns` 对 `String` 返回生成 `foo(...).size()`，不再对 `std::string` 做 `(long long)` 强转。
- **C++ fuzz**：编译加 `-std=c++17`，并给 `emit_str` 增加 `const std::string &` 重载（fmt 的 `foo()` 返回 `std::string`）。

语义：Go 端口 `foo` 直接返回 `"foo bar 4242"`（原式的格式化常量）；原式格式化由 fmt 库完成，覆盖率 3/4 是 `foo` 函数体+符号行。

## C `crc32.c`（zlib）：5 个 combine 函数、3,615 例（2026-12-17）

`madler/zlib` 的 `crc32.c`（2,720 非空行）：8 个导出；`get_crc_table`、`crc32_z`、`crc32` 因解析恢复的签名被 Blocked，5 个
combine 函数可搬：`crc32_combine_gen64`、`crc32_combine_gen`、`crc32_combine_op`、`crc32_combine64`、`crc32_combine`。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写输入（len 含 0/1/2/3/-1/-2/7/255/65535；crc1/crc2/op 含 0/1/0xffffffff/0x80000000/随机 uint32），加生成器 1,315 例 → **3,615 例** |
| `gate` | **3,615 / 3,615**；原式覆盖率 1.7%（46/2,720 非空行） |
| `check`（走 `portctl`） | **7,230 / 7,230 calls** |
| `bench`（100 ms × 两侧） | 5 个函数，几何平均 **9.94x slower**（clang 内联 vs Go 通用端口） |
| `report` | 3,615/3,615，含 stdio 桥 **0.11x**（2026-12-17 18:53 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **150 / 150 fresh calls match** |

语义点：

- **GF(2) 乘法**：`multmodp(a,b)` 从 `m = 1<<31` 开始逐位，`a&m` 时 `p ^= b`，`b = b&1 ? (b>>1)^0xedb88320 : b>>1`；x2n 表由 `x2n_table[0]=1<<30` 起逐项 `multmodp(t,t)` 取低 32 位生成（32 项）。
- **`crc32_combine_gen64(len2)`**：`len2 < 0` 返回 0；否则 `x2nmodp(len2, 3)`（从 p=1<<31 起，按 len2 位循环、每步 k++、`x2n_table[k&31]` 参与乘法）。`crc32_combine_gen` 直接转调 gen64。
- **`crc32_combine_op(crc1,crc2,op)`**：`op == 0` 返回 0；否则 `multmodp(op, crc1 & 0xffffffff) ^ (crc2 & 0xffffffff)`；返回 uLong 低 32 位值。
- **`crc32_combine64` / `crc32_combine`**：`combine_op(crc1, crc2, combine_gen64(len2))`；Go 端口以 `uint64` 实现 multmodp/x2nmodp，返回 `int64`。

## Rust `distance`（rust-levenshtein）：1 个函数、2,360 例（2026-12-17）

`Noskcaj19/rust-levenshtein` 的 `src/lib.rs`（74 非空行，零依赖）：唯一导出 `pub fn distance(s: &str, t: &str) -> usize`。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写 ASCII 字符串对（空串、kitten/sitting、fool/foo、fo/food、随机字母串），加生成器 60 例（含 Unicode 触发 panic 的用例）→ **2,360 例** |
| `gate` | **2,360 / 2,360**（含 12 个 panic 错误用例）；原式覆盖率 23.0%（17/74 非空行） |
| `check`（走 `portctl`） | **4,708 / 4,708 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**391.75x faster** |
| `report` | 2,360/2,360，含 stdio 桥 **334.83x**（2026-12-17 19:14 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义与边界：

- **标准 Levenshtein**：`s0=chars(s)`、`s1=chars(t)`，两行滚动 DP，代价 1，返回 `usize`。
- **原库的 panic**：`m = s.len()`、`n = t.len()` 是 UTF-8 **字节数**，循环却用 `s0[i]`/`s1[j]` 索引 `Vec<char>`；多字节字符串会越界 panic（如 `distance("a","héllo")`：len 5，index 5）。Rust 录制器把这 12 例记成 `error`，Go 端口在相同位置返回同样的 `index out of bounds: the len is X but the index is Y`，gate 逐条比对通过。
- **Rust bench 修复**：生成的时间测试会对这些 Unicode 用例 panic；`RustTimingSource` 现将每次 call 包在 `std::panic::catch_unwind` 中、跳过 panic 的元组，并在 main 开头 `set_hook` 静默 panic 输出，bench/report 不再退出 101。

## Kotlin `CharSequence.levenshtein`（glureau/klevenshtein）：1 个扩展函数、2,421 例（2026-12-17）

`glureau/klevenshtein` 的 `src/main/kotlin/org/glureau/klevenshtein/StringExtensions.kt`（24 非空行）：
唯一导出 `fun CharSequence.levenshtein(rhs: CharSequence): Int`（扩展函数，receiver 作为第一个参数）。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、a/ab/abc、kitten/sitting、gumbo/gambol、空格制表符、é中😀、大小写），加生成器 121 例 → **2,421 例** |
| `gate` | **2,421 / 2,421**（含 `ArrayIndexOutOfBoundsException` 错误用例）；原式覆盖率 66.7%（16/24 非空行） |
| `check`（走 `portctl`） | **4,698 / 4,698 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**1.42x slower** |
| `report` | 2,421/2,421，含 stdio 桥 **0.68x**（2026-12-17 19:31 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义点（原库的 bug 也照搬）：

- 原式 `for (i in 1..rhsLength - 1)` 与 `for (j in 1..lhsLength - 1)` **漏掉两个字符串的最后一个字符**；`newCost[0]` 初始为 0，每轮设为 i。Go 端口逐行复现，不改「修好」。
- `lhsLength == 0`：若 rhs 长度 ≤1，循环不执行，最后 `cost[-1]` 抛 `ArrayIndexOutOfBoundsException: Index -1 out of bounds for length 0`；若 rhs 长度 ≥2，第一次 `newCost[0] = i` 抛 `Index 0 out of bounds for length 0`。端口按相同顺序返回同文案错误。
- Kotlin `CharSequence` 索引是 **UTF-16 code unit**：Go 端口用 `utf16.Encode([]rune(s))`，emoji 代理对按两个单元比较。
- 该单元走 Kotlin record 的扩展函数路径：`receiver.levenshtein(rhs)`；包的导入 `import org.glureau.klevenshtein.*` 与 `--only` 无关，recorder 直接编译单文件 + harness。

## Swift `JaroWinkler`（arraypress/swift-text-diff）：2 个静态函数、2,542 例（2026-12-17）

`arraypress/swift-text-diff` 的 `Sources/TextDiff/Core/JaroWinkler.swift`（21 非空行）是 `public enum JaroWinkler`，
2 个 static 函数：`jaro(_:_:)` / `similarity(_:_:)`（String,String → Double）；实现委托给同模块
`Sources/TextDiff/Support/JaroWinklerScoring.swift`（28 行，未单独导出）。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、MARTHA/MARHTA、DWAYNE/DUANE、dixon/dicksonx、café/cafe、😀/中、空格、随机字母），加生成器 242 例 → **2,542 例** |
| `gate` | **2,542 / 2,542**；原式覆盖率 28.6%（6/21 非空行） |
| `check`（走 `portctl`） | **5,084 / 5,084 calls** |
| `bench`（100 ms × 两侧） | 2 个函数，几何平均 **2.82x faster** |
| `report` | 2,542/2,542，含桥 **2.88x**（2026-12-17 19:52 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **60 / 60 fresh calls match** |

语义点：

- **Jaro**：`window = max(max(a.count,b.count)/2 - 1, 0)`（注意长度 1 时是 0 而不是 Swift 另一个库的 -1）；在 `[i-window, i+window]` 内找首个未匹配的相等字符；匹配后按顺序数转置，`t = Double(transpositions / 2)` 是**整数除法**后再转 Double；两边空为 1、一边空为 0、无匹配为 0。
- **Jaro-Winkler**：`base + Double(prefix) * 0.1 * (1 - base)`，`prefix` 最多 4 个相等 `Character`；该实现**无条件应用**前缀加成（不要求 base > 0.7）。
- **Swift 模块源文件**：record 原来只编译单元文件 + harness，报 `cannot find 'JaroWinklerScoring' in scope`（依赖在同模块 `Support/` 而非同目录）。新增 `record.SwiftModuleSources`：从单元路径向上找 `Sources/`，取 `Sources/<Target>/` 下递归的全部 `.swift`（排除 `.build`/隐藏目录），record/bench/fuzz 编译时都带上；record 在整模块编译失败时回退到单元 + recorder。测试 `TestSwiftModuleSourcesCollectsSupportFiles`。

## C++ `levenshtein`（brookhong/kv）：1 个函数、2,421 例（2026-12-17）

`brookhong/kv` 的 `levenshtein.cpp`（58 非空行）唯一导出 `unsigned int levenshtein(const char *word1, const char *word2)`。
C++ 提取器把 `const char*` 映射为 String 方言；默认构建未定义 `LEV_CASE_INSENSITIVE`，按字节比较。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、a/ab/abc、abc/acb、kitten/sitting、Saturday/Sunday、空格、é中😀、大小写），加生成器 121 例 → **2,421 例** |
| `gate` | **2,421 / 2,421**；原式覆盖率 50.0%（29/58 非空行） |
| `check`（走 `portctl`） | **4,842 / 4,842 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**14.31x slower**（13 ns vs 190 ns） |
| `report` | 2,421/2,421，含 stdio 桥 **0.09x**（2026-12-17 20:21 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义与工具修复：

- **算法**：先剥掉共同前缀；`len1==0` 返回 `len2`、`len2==0` 返回 `len1`；一维 `v[len2+1]` DP，`cost = 0` 当当前字符相等 **或** 当前与前一字符互换（`i>0 && j>0 && word1[i-1]==word2[j] && word1[i]==word2[j-1]`，即相邻换位），否则 1；每步 `min(v[j+1]+1, current+1, v[j]+cost)`；返回最后一个 `next`。按 C 字符串**字节**计算（Go 端口用 `[]byte`，Unicode 按 UTF-8 字节数）。
- **`#define min(x,y)` 泄漏**：unit 在 harness 顶部被 `#include`，其 `min` 宏改写了随后 libc++ `<string>`/`<char_traits>` 的声明，record 报 20 个编译错误。新增 `record.CXXPrelude(cpp)`（`<cstdio> <cstdlib> <cmath> <cstring> <string> <stdexcept>`），record/bench 在 `#include "unit"` 前先预包含；同一 unit 的 `record` 成功并给 121 个生成用例。测试 `TestCXXPreludeProtectsStandardHeadersFromUnitMacros`。

## Rust `levenshtein`（fast-levenshtein）：1 个函数、2,360 例（2026-12-17）

`sophistic/fast-levenshtein` 的 `src/lib.rs`（486 非空行，edition 2024）：唯一导出
`pub fn levenshtein(a: &str, b: &str) -> usize`；实现用 Myers 位并行 + banded 优化，文档与测试保证与
`strsim::levenshtein` 同答案（Unicode 标量值，不是字节）。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、kitten/sitting、Müller/Mueller、café/cafe、😀/é中、空格、随机字母），加生成器 60 例 → **2,360 例** |
| `gate` | **2,360 / 2,360**；原式覆盖率 16.3%（79/486 非空行） |
| `check`（走 `portctl`） | **4,720 / 4,720 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**126.47x faster**（35.75 µs vs 283 ns；cargo harness 未开 `--release`） |
| `report` | 2,360/2,360，含 stdio 桥 **124.09x**（2026-12-17 20:33 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义：Go 端口用标准 `[]rune` 两行 DP，与 `strsim::levenshtein` 同递推（替换代价 1、插入/删除代价 1）；原库的
前缀/后缀裁剪、Myers 位并行、banded 与 `chars_block` 都只是优化，不改答案；Unicode 标量按 `rune` 计数。

## Swift `Levenshtein`（arraypress/swift-text-diff）：2 个静态函数、2,542 例（2026-12-17）

`arraypress/swift-text-diff` 的 `Sources/TextDiff/Core/Levenshtein.swift`（22 非空行，`public enum Levenshtein`）：
2 个 static 函数 `distance(_:_:)` / `similarity(_:_:)`（String,String → Int/Double），算法在
`Sources/TextDiff/Support/EditDistance.swift`（同模块，靠 `SwiftModuleSources` 带入编译）。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、kitten/sitting、café/cafe、😀/é中、空格、MARTHA/MARHTA、随机字母），加生成器 242 例 → **2,542 例** |
| `gate` | **2,542 / 2,542**；原式覆盖率 27.3%（6/22 非空行） |
| `check`（走 `portctl`） | **5,084 / 5,084 calls** |
| `bench`（100 ms × 两侧） | 2 个函数，几何平均 **1.13x faster** |
| `report` | 2,542/2,542，含桥 **1.24x**（2026-12-17 20:52 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **60 / 60 fresh calls match** |

语义：`distance` 是两行滚动 Levenshtein DP（相等 0、替换/插入/删除 1）；`similarity` = `1 - distance / max(a.count, b.count)`，两边空返回 1；按 Swift `Character`（grapheme cluster）计数，Go 端口用 `[]rune` 近似生成输入的字符；`a == b` 短路返回 0。

## Kotlin `checkDistance`（doyaaaaaken/levenshtein-distance-sample）：1 个函数、2,421 例（2026-12-17）

`doyaaaaaken/levenshtein-distance-sample` 的 `src/main/kotlin/Library.kt`（32 非空行）：唯一导出顶层函数
`fun checkDistance(s1: String, s2: String): Int`。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、kitten/sitting、café/cafe、😀/é中、空格、Saturday/Sunday、随机字母），加生成器 121 例 → **2,421 例** |
| `gate` | **2,421 / 2,421**；原式覆盖率 53.1%（17/32 非空行） |
| `check`（走 `portctl`） | **4,842 / 4,842 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**2.80x slower**（116 ns vs 325 ns） |
| `report` | 2,421/2,421，含桥 **0.34x**（2026-12-17 21:10 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义：`s1.length` / `s2.length` 是 Kotlin **UTF-16 code unit** 数，`s1[row-1] == s2[col-1]` 比较的是 Char（UTF-16 单元）；
任一边长度为 0 返回 `max(n,m)`；其余是完整 `(n+1)×(m+1)` DP（insert/delete/replace 均 +1）。Go 端口用
`utf16.Encode([]rune(s))` 先转 UTF-16，保证 emoji 代理对按 2 个单元比较（与 Swift 的 grapheme 计数不同）。

## C `levenshtein`（HKU-BAL/Clair3）：1 个函数、2,421 例（2026-12-17）

`HKU-BAL/Clair3` 的 `src/levenshtein.c`（59 非空行，MIT，Titus Wormer 实现）：2 个导出，`levenshtein_n(const char*, size_t, const char*, size_t)`
调用方传长度，可越过缓冲区；`scaffold --only levenshtein` 只选安全包装 `levenshtein(const char*, const char*)`（内部用 `strlen`）。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、a/ab/ba、kitten/sitting、café/cafe、😀/é中、空格、Saturday/Sunday、随机字母），加生成器 121 例 → **2,421 例** |
| `gate` | **2,421 / 2,421**；原式覆盖率 76.3%（45/59 非空行） |
| `check`（走 `portctl`） | **4,842 / 4,842 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**25.92x slower**（5 ns vs 120 ns） |
| `report` | 2,421/2,421，含桥 **0.04x**（2026-12-17 21:31 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

语义：`levenshtein(a,b)` = `levenshtein_n(a, strlen(a), b, strlen(b))`；`levenshtein_n` 是单行 `cache[len(a)]` 初始化 1..n、按 b 的字节循环计算；Go 端口用 `[]byte`（UTF-8 字节数），空串 shortcut，同样的一维 DP 更新式；早先 `a==b` 的指针短路对应 Go 的相同字符串结果 0。`levenshtein_n` 未纳入——它信任调用方传入的 length，传入超过 `strlen` 的值会读越界，不能作为稳定安全单元。

## C++ `levenshtein`（f3d-app/f3d）：1 个命名空间函数、2,421 例（2026-12-17）

`f3d-app/f3d` 的 `library/src/levenshtein.cxx`（65 非空行）：`namespace f3d::detail` 内的
`size_t levenshtein(const std::string_view& a, const std::string_view& b)`，递归记忆化 DP，按字节比较。

| 步骤 | 实际数字 |
| --- | --- |
| 输入 | 2,300 条自写字符串对（空串、a/ab/ba、kitten/sitting、café/cafe、😀/é中、空格、Saturday/Sunday、随机字母），加生成器 121 例 → **2,421 例** |
| `gate` | **2,421 / 2,421**；原式覆盖率 56.9%（37/65 非空行） |
| `check`（走 `portctl`） | **4,842 / 4,842 calls** |
| `bench`（100 ms × 两侧） | 1 个函数，**10.03x slower**（36 ns vs 357 ns） |
| `report` | 2,421/2,421，含桥 **0.10x**（2026-12-17 21:55 darwin/arm64） |
| `fuzz` | `--count 30 --seed 5` → **30 / 30 fresh calls match** |

工具修复（真实 C++ 项目暴露）：

- **命名空间函数提取**：`cExports` 原来只读文件顶层 `function_definition`，把 `namespace f3d::detail { ... }` 整段丢掉，f3d `library/src/levenshtein.cxx` 分析为 0 个单元。现在递归 `namespace_definition` 的 body 并给函数名加前缀（`f3d::detail::levenshtein`）；匿名命名空间跳过（文件私有）；`cDialect` 把 `std::string_view`/`string_view` 映射为 `String`。测试 `TestCppNamespaceFunctionKeepsQualifiedNameAndStringView`。
- **头文件目录**：`CXXProjectFlags` 在 `include/` 之外也查 `private/`、`inc/`（f3d 的 `library/src` 引用 `library/private/levenshtein.h`）；`include/` 允许为空目录（fmt 的 include 只含 `fmt/` 子目录），`private/`/`inc/` 需可见 `.h`。测试 `TestCXXProjectFlagsFindsPrivateHeaderDir`。
- **bench 限定名**：`exportedBench` 原来只大写首字母，`f3d::detail::levenshtein` 生成 `port.F3d::detail::levenshtein`（Go 语法错误）。现在按 scaffold 同样规则转成驼峰 `F3dDetailLevenshtein`；测试 `TestExportedBenchSanitizesQualifiedNames`。
- **语义**：`levenshtein` 是 `std::string_view` 字节的递归记忆化 Levenshtein；Go 端口用 `[]byte` 标准两行 DP（结果相同）。

## 怎么重跑

```sh
cd /tmp && git clone --depth 1 git@github.com:<repo>.git r && cd r
printf 'module r\n\ngo 1.24\n' > go.mod
# PHP 项目要先装依赖：`record` 会从单元目录向上找第一个 vendor/autoload.php
command -v composer >/dev/null || { curl -sS -o c.php https://getcomposer.org/installer && php c.php --install-dir=/tmp --filename=composer.phar; }
[ -f composer.json ] && php /tmp/composer.phar install --no-interaction --no-progress --quiet
golang-anything analyze .                                  # 单元、导出、可搬率
golang-anything scaffold --unit <unit> --only <export> go-ports/x
golang-anything record   --unit <unit> --only <export> go-ports/x
# 写端口，然后：
golang-anything bridge go-ports/x && golang-anything build go-ports/x && golang-anything gate go-ports/x
```

`--only` 在 `scaffold` 与 `record` 上都要给：前者决定 crate 里有哪些导出，后者决定录哪些用例，两边不一致时 `gate` 会说「no recorded case for …」。

## 这些单元为什么没进仓库

试过一次：把 `escape-string-regexp` 的 crate（`cases.jsonl` + 端口，**不带上游源码**）拷进 `testdata/realworld6/`，
`gate` 照样 **10/10** ——端口只依赖用例，不需要原文件。但 `./scripts/contract.sh` 拒绝：

```
FAIL  generated files: stale committed copies in testdata/realworld6/go-ports/esre-go (cannot refresh)
```

`contract` 要求**每个 crate 都能重新生成**，而重新生成要原始单元在那里。所以真实单元要入库，就得**连源文件与许可一起 vendoring**——
那是许可与体积上的决定，不是技术上做不到。`testdata/sample` 里那几个单元能入库，正是因为它们由本仓自己写。

