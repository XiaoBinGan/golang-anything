# 移植一个 Python 单元：真正的成本在异常，不在数学

`record` 会**随机造参数**（数字、字符串、布尔、`None`、列表），所以一门动态语言的单元被记录下来时，**大部分用例是异常**。
下面这份数据来自本机标准库的 `colorsys.py`（166 行、6 个导出），在 `/tmp` 里跑完整条链：

```
analyze   1 units, readiness 96, priority 58
record    1428 cases for 6 functions
gate      1428/1428 match
```

**1368 / 1428 是异常**，正常数值只有 60 例。异常共六族：

| 例数 | 报错原文 |
| ---: | --- |
| 681 | `TypeError: can't multiply sequence by non-int of type 'float'` |
| 448 | `TypeError: unsupported operand type(s) for -: 'str' and 'str'` |
| 224 | `TypeError: '<=' not supported between instances of 'str' and 'float'` |
| 6 | `TypeError: unsupported operand type(s) for -: 'list' and 'list'` |
| 3 | `TypeError: '<=' not supported between instances of 'list' and 'float'` |
| 2 | `TypeError: '>' not supported between instances of 'NoneType' and 'NoneType'` |
| 2 | `TypeError: unsupported operand type(s) for *: 'float' and 'NoneType'` |
| 1 | `TypeError: '<=' not supported between instances of 'NoneType' and 'float'` |
| 1 | `TypeError: unsupported operand type(s) for *: 'NoneType' and 'float'` |

所以端口 = **公式 + 一个 CPython 运算符语义层**：`*`、`-`、`+`、`/`、`%`、`<=`、`>` 在 `str`/`list`/`None` 上的原文报错，
按 CPython 的求值顺序触发（`max()`/`min()` 内部也走 `>`，所以第一次坏比较就是报出来的那条）。

## 三个把它从 13 例推到 0 例的细节

1. **`TypeError: ` 前缀要带上**。录下来的是整句，`gate` 按整句比较；只写消息体会全红。
2. **`bool` 在算术里是 1/0，但有些分支原样返回入参**。`if s == 0.0: return l, l, l` 返回的是**传进来的那个对象**，
   于是 `hls_to_rgb(false, false, false)` 的答案是三个 `False`，不是三个 `0`。只把 `bool` 折成 `float64` 会差这三例。
3. **Python 的 `%` 非负**。`int(-0.5 * 6.0) % 6` 是 `3`；Go 的 `-3 % 6` 是 `-3`，于是 `hsv_to_rgb(-0.5, …)` 整条分支走错。

## 仓库里就有一个

`testdata/sample/src/strings.py` + `testdata/sample/go-ports/strings-py` 是同一条路线上的**小而完整**的例子：20 行、**116 例**、`gate` **116/116**，
`contract` 因此第一次走到 Python 那条路；同在 `testdata/sample` 的 `strings.rb` 让它也走到 Ruby 那条（现在十一个 crate）。它的 `pysem.go` 只覆盖这个单元真正触发的几种拒绝——想照着写，从那里抄比从这篇文章抄更省事。

## 什么时候值得这样移植

值得：单元是**纯函数**、参数类型窄（只有数字），异常少，`gate` 一旦绿就是长期资产。
不值得：单元大量依赖鸭子类型、返回对象、或在字符串与数字之间反复转换——那时端口里会有一半是**模拟 CPython 的报错**，
而这份模拟本身就是需要维护的代码。

先跑 `analyze` 看 `readiness`，再用 `record --only <fn>` 只录一个函数：`colorsys` 的六个函数一共 176 KB 用例，
单个函数约 30 KB——小单元更容易长期留在仓库里。**注意 `--only` 会重写 `cases.jsonl`**：其它函数的用例不会保留（`-help` 里也是这么写的）。


## 怎么重跑这一页的数字

```sh
mkdir -p /tmp/realpy/src && cd /tmp/realpy
cp "$(python3 -c 'import colorsys; print(colorsys.__file__)')" src/colorsys.py
printf 'module realpy\n\ngo 1.24\n' > go.mod

golang-anything analyze .
golang-anything scaffold --unit src/colorsys.py go-ports/colorsys-go
# scaffold 写的是 example.com/…；本机模块名要先改过来，否则 build 找不到包
sed -i '' 's|example.com/colorsys-go|realpy/go-ports/colorsys-go|g' \
  go-ports/colorsys-go/*.go go-ports/colorsys-go/golang-anything.json go-ports/colorsys-go/cmd/*/main.go

golang-anything record --unit src/colorsys.py go-ports/colorsys-go   # 1428 例
golang-anything bridge go-ports/colorsys-go
golang-anything build  go-ports/colorsys-go
golang-anything gate   go-ports/colorsys-go                          # 1428/1428
```

**上面这一串只到「有了 crate」为止**：`scaffold` 写的 `port.go` 是空壳，直接 `gate` 会得到

```
1428 of 1428 cases do not match; no port for hls_to_rgb, hsv_to_rgb, rgb_to_hls, rgb_to_hsv, rgb_to_yiq, yiq_to_rgb
```

本页那些数字是**端口写完以后**的。中间那一步才是真正的工作：六段公式 + 前面那个 CPython 运算符层。`gate` 的每一行不匹配都会写出函数名、参数与两侧答案，
所以从最后一行往前修即可。
