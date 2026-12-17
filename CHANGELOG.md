# Changelog

按照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 的形式记录；版本按 [SemVer](https://semver.org/lang/zh-CN/)。

## [0.1.0] — 2026-12-07

第一个可发版：把代码移植到 Go 的完整流水线，每一步都能被原式的真实行为核对。

### 新增
- **zlib `adler32_combine`（C 真实项目端口）**：`adler32.c` 的 `adler32_combine`/`adler32_combine64` 两个纯函数，2,300 条自写输入 + 生成器 → **2,754 例**；`gate` 2,754/2,754、`check` 5,508/5,508、`bench` 9.94x slower（clang 快）、`report` 0.10x（含桥）、覆盖率 28/879（3.2%）。Go 端口实现 len2<0 → 0xffffffff、rem=len2%65521、两次条件减法、sum1|(sum2<<16)，并用 uint64 模拟 uLong 回绕。README 中/英文 C 行改为 **Verified**，`docs/real-projects.md` 新增一节及 C 工具两处修复说明。
- **Google.Protobuf `CodedOutputStream.ComputeSize`（C# 真实项目端口）**：19 个标量函数（3 个 IMessage/ByteString 导出 Blocked），手写 2,300 条输入 + 生成器共 **2,682 例**；`gate` 2,682/2,682、`check` 5,364/5,364、`bench` 19 函数几何平均 3.27x faster、`report` 2.93x（含桥）、原式覆盖率 47/260（18.1%）。Go 端口按 C# 语义实现 int32 负数固定 10 字节、varint 阈值、zigzag、UTF-8 字节数+长度前缀、tag 左移截断、固定宽度常量。README 英文/中文 C# 行、`docs/real-projects.md` 新增一节。
- **C# 覆盖率（coverlet.console）**：`record` 在正常跑完 recorder 后（若找得到 coverlet：`GOLANG_ANYTHING_COVERLET`、PATH、`~/.dotnet/tools/coverlet`）再执行一次 `coverlet <outDir> --target dotnet --targetargs <recorder.dll> --format lcov --include-test-assembly`，把 LCOV 中 `SF:…/work/csproj/Unit.cs` 改回真实单元路径再交给 `writeLCOVCoverage` 写 `coverage.json`；`/tmp/covcs` 实测 `covered:2, total:4, percent:50, measured:true`。提示：`dotnet-coverage` 18.12.0 与直接传 dll 给 coverlet 都输出空结果，传**应用目录**并加 `--include-test-assembly` 才生效；本机已 `dotnet tool install --global coverlet.console`（10.1.1）。smoke 增加条件断言（有 coverlet 才跑），manual 能力矩阵与 PARITY 的 C# 行更新。
- **Swift profile（macOS `sample`）**：`profile --command "/path/app" .` 识别链接 `libswiftCore` 的 Mach-O 可执行文件，启动工作负载后用 `sample <pid> 1 -file …` 采样，解析 call graph 中 `(in App)` 的 `file:line` 得到符号位置、解析 Sort by top of stack 的自采样数并换算份额，只保留仓库内帧；`/tmp/swprof2`（`lib.swift` 的递归 fib，`main.swift` 驱动）输出 `fib | lib.swift:4 | 23.4% | Unit lib.swift`。manual 能力矩阵与 PARITY 的 Swift 行补上 profile。
- **Swift record 覆盖**：`record` 编译 Swift harness 时加 `-profile-generate -profile-coverage-mapping`，运行时设 `LLVM_PROFILE_FILE=<work>/swift.profraw`；新增 `writeSwiftCoverage` 用 `xcrun llvm-profdata`/`llvm-cov`（CommandLineTools 里与 swiftc 同版本的 LLVM，避免 rustup LLVM 23 的 raw profile v11 不认 Swift v10）导出 LCOV 并写 `coverage.json`；`/tmp/swfcov` 实测 covered 2/total 2/100% measured=true；smoke 增加 `swift: record measures coverage`（225→226 条），manual 能力矩阵与 PARITY 的 Swift 行更新。
- **PHP profile（xhprof）**：`profile --command "php workload.php" .` 生成 xhprof 包装脚本（`XHPROF_FLAGS_CPU|MEMORY|NO_BUILTINS`、`register_shutdown_function` 采集 + 反射写函数/方法的文件与行），Go 侧把 xhprof 的 `parent==>child` 边聚合成 inclusive、减 outgoing 得 self time，按仓库相对路径映射到单元；缺扩展时提示 `pecl install xhprof`（PHP 8.6 + Homebrew pcre2 需 `CFLAGS=-I/opt/homebrew/include`，本机实测安装成功）。真实探针 `/tmp/phpprof` 的 `run` 56.3%、`twice` 43.7%，Unit 均为 `workload.php`。manual 能力矩阵与 PARITY 的 PHP profile 行已更新。
- **Kotlin profile（JFR）**：`profile --command "java -jar app.jar" .` 现在把 Kotlin 顶层函数的文件 facade 类帧（`MKt.java`）映回 `M.kt` 单元，报表里的 `Unit` 不再是「—」；Kotlin 类与文件同名的帧沿用 Java 的 base 匹配。manual 能力矩阵与 PARITY 的 Kotlin 行更新为 `JFR（java workload；MKt facade 帧映回 M.kt）`。
- **Rust 覆盖率**：rustc 加 `-C instrument-coverage`（standalone 直接给 rustc，cargo crate 经 `RUSTFLAGS`），recorder 运行设 `LLVM_PROFILE_FILE=rust.profraw`；`writeRustCoverage` 优先用 `rustc --print target-libdir` 旁的 rustup `llvm-tools`（`llvm-profdata`/`llvm-cov` 的 profile 格式必须匹配 rustc 的 LLVM 版本），缺失时退回 `llvmTool`，导出 LCOV 后写 `coverage.json`。
- **PowerShell 覆盖率**：`record` 给 `record.ps1` 传第 6 个参数 `$CovPath`，驱动对单元的每个可执行行设 `Set-PSBreakpoint -Script … -Line N -Action { …Add($lineNo) }.GetNewClosure()`（跳过空行/花括号/注释/`function`/`param` 行；逐行设断点在无语句行会绑定到下一语句造成假命中，先过滤），运行完移除断点写 `powershell-lines.txt`；`writePowerShellCoverage` 解析行号（含 BOM/CRLF）折成非空行写 `coverage.json`。
- **Kotlin 覆盖率**：`record` 的 Kotlin 分支复用 Java 的 `GaCoverageAgent`（`-javaagent` + `--add-exports` 跑 `recorder.jar`），`writeKotlinCoverage` 按 Kotlin 顶层 facade `<FileBase>Kt` 与同名类（含 `$` 嵌套）匹配单元并写 `coverage.json`。
- **`profile` 支持 C#**：`dotnet <dll>` 命令经 `dotnet-trace collect --profile dotnet-sampled-thread-time --format Speedscope` 采样，解析 evented SpeedScope：`CPU_TIME` 帧的时长归给它最近的非合成父帧，`Assembly!Class.Method(...)` 拆成类名/方法名，按 `<Class>.cs` 映射单元；工具按 `GOLANG_ANYTHING_DOTNET_TRACE`、PATH、`~/.dotnet/tools/dotnet-trace` 查找，缺失时明确提示安装。
- **Java 覆盖率**：`record` 的 Java 分支编译并打包 `GaCoverageAgent`（`java.lang.instrument` + `jdk.internal.org.objectweb.asm`，`visitLineNumber` 插 `hit(className,line)`、关闭钩子写 `java-lines.txt`），用 `--add-exports java.base/jdk.internal.org.objectweb.asm=ALL-UNNAMED -javaagent:...` 跑 Recorder；`writeJavaCoverage` 按类名（含 `Base$*` 嵌套类）匹配单元并写 `coverage.json`。
- **C/C++ 覆盖率**：`record` 的 c/cpp 分支给 `clang`/`clang++` 加 `-fprofile-instr-generate -fcoverage-mapping`，recorder 运行时设 `LLVM_PROFILE_FILE=<work>/c.profraw`；录完用 `xcrun -f`/PATH 找 `llvm-profdata merge -sparse` 与 `llvm-cov export -format=lcov`，`writeLCOVCoverage` 按 `SF:`/`DA:line,count` 统计单元非空行写 `coverage.json`（工具缺失时静默跳过）。
- **Rust 接管（`enable`/`disable`）**：`takeover(".rs")`，把顶层 `fn` 重命名为 `__go_anything_original_<fn>`，在文件末尾插入自带 `std` 版 tab 协议模块（`Command`/`Pipe`/`BufReader`）的块并按原签名生成 `format!("{}", arg)` 包装；仅接受 Display 参数与 `i*/u*/f*/bool/String/char/()` 返回，`&self`、结构体参数/返回或 `where` 被拒绝。
- **Swift 接管扩到单个类型内的 `static`/`class func`**：`Enable` 按 `static func`/`class func` 两种声明分别改名，`swiftCheck` 不再拒绝带类型修饰的函数；`renderSwift` 读回参数标签与可见性生成 `public static func <fn>(…)`；块由 `swiftOwnerClose` 找最近的外层类型括号插入，跨多个类型或顶层与成员混用会被拒绝；默认参数仍拒绝。
- **Swift 接管（`enable`/`disable`）**：`bridge` 写 `Port.swift`（tab 协议、`Port.call(name, args)`、`Process`+`Pipe` 子进程）；`switched.takeover` 认 `.swift`，`renderSwift` 把顶层函数重命名为 `__go_anything_original_<fn>` 并按原签名（外部标签、返回类型转换 `Int(s)!`/`Double(s)!`/`s == "true"`/`Character(s)`）写同名包装；类型成员（`static`/`class func`）与默认参数明确拒绝。
- **`bench` 支持 Swift**：`internal/bench/swift_bench.go` 从 `work/params.json` 读 `path`/`types`/`labels` 并按 manifest 过滤，生成 `main.swift`（`DispatchTime` 计时循环、`record.SwiftLiteral` + 外部标签调用、输出与 Kotlin 相同的 `{"name","cases","ns"}` 行），`swiftc -O` 编译运行；`scripts/bench-all-languages.sh` 加入 Swift 单元。
- **`fuzz` 的 Swift runner**：生成 `main.swift`（`record.SwiftLiteral` 字面量、`record.SwiftQuote` 字符串、`jq`/`jd`/`emit` 助手），外部标签从 `analyze.Run(root)` 的单元参数重读；`swiftc -O` 与单元一起编译运行；`.swift` 加入 typed 参数列表。
- **Swift 录制器**：`record` 增加 `.swift` 分支——`swiftRecorder` 生成 `main.swift`（`jq`/`jd`/`emit` 助手、`swiftLiteral` 字面量、按参数的 Swift 外部标签调用 `label:`），`swiftc -O` 与源文件一起编译后运行；`planEntry` 新增 `Labels`（来自 `ts.Param.Label`），并支持 `--only`/`--inputs`。
- **Swift 接线（analyze only）**：`internal/ts` 新增 `Swift` 常量、`.swift` 的 `LangOf`、`swift` grammar 与 `swiftExports`（顶层 public func、类型里的 public static func；`Int`/`Double`/`Bool`/`String`/`Character` 映射为 dialect）；`planned.go` 与 ROADMAP §6 去掉 Swift，README 状态改为 `analyze only`，doccheck 规则 37 认可该状态。
- **PHP 覆盖率**：`record` 发现 `phpdbg` 时用 `phpdbg -qrr record.php ... <cov.json>` 运行记录器，驱动在调用前 `phpdbg_start_oplog()`、结束后 `phpdbg_end_oplog()` 写 `{file: {line: count}}`，Go 侧按单元非空行折算 `coverage.json`。
- **`profile` 支持 Java**：`java ...` 命令自动加 `-XX:StartFlightRecording=filename=...settings=profile`，用 `jfr print --json --events jdk.ExecutionSample` 取每条事件栈顶帧（`method.type.name` + `method.name` + `lineNumber`）聚合 share，按 `<Class>.java` 基名映射到 analyze 单元。
- **`profile` 支持 Ruby**：`--command "ruby workload.rb"` 或 `script.rb` 时用 `TracePoint.new(:call, :return)` 按方法累计 self 时间（用调用栈把子方法时间从父方法里减掉，`File.realpath` 判断是否在仓库内），写出与 Python 相同的 rows JSON，Go 侧共用 `summarisePython`。
- **`fuzz` 的 PowerShell runner**：`internal/fuzz/powershell_driver.go` 的脚本 dot-source 单元、`ConvertFrom-Json` 读 calls、解码 `$number`/`$bigint`/`$undefined` 标记，用 `& $name @args` splatting 调用，`Wire` 打印与 recorder 相同的 JSON 行。
- **`fuzz` 的 C/C++ runner**：生成包含单元的 `fuzz.c`/`fuzz.cpp`（`record.CLiteral`、`emit_int/float/str/bool/error`，C++ 带 try/catch），`clang`/`clang++ -O1` 编译运行；参数 JSON 用 `json.Marshal` 写进 C 字符串字面量。
- **`fuzz` 的 Kotlin runner**：生成 `FuzzRunner.kt`（`record.KotlinLiteral`、内嵌 `emit`/`fail`/`json`/`quote`，`$` 模板字符转义），与单元及兄弟 `.kt` 一起 `kotlinc -include-runtime -d fuzzkotlin.jar` 后 `java -jar`；Receiver 路径按 `TimerPromoted.doubled` 调用。
- **`fuzz` 的 Rust cargo 单元**：cargo crate 里的 `.rs` 单元不再报「needs a cargo harness」——用 `record.RustHarnessManifest` 在 `<crate>/.golang-anything/fuzz` 建 harness 包（`src/main.rs` 为 `RustAnswersSource`），`cargo run --quiet` 得到原式答案；独立 `.rs` 仍走 `rustc`。
- **`fuzz` 的 C# runner**：生成 `Program.cs`（`record.CsLiteral` + `ArgsJSONLiteral`，内嵌 `Json`/`Emit`/`Fail`），配 `Unit.cs` 与 csproj 用 `dotnet build` 后 `dotnet fuzzrun.dll` 运行；`valueOf` 新增 `uint`/`ulong`/`ushort`/`byte`/`size_t`/`short`/`sbyte`/`ssize_t` 的整数生成。
- **`fuzz` 的 Java runner**：生成字面量版 `FuzzRunner.java`（`record.JavaLiteral` + `ArgsJSONLiteral`，带 `json()`/`quote()` 打印器）并用 `javac` 编译、`java` 运行原式；类型化语言（Java/C#/C/C++/Kotlin/PowerShell/Rust）的 fuzz 参数改用 `record.DialectType` 生成并把 `int`/`long` 截成整数、`char` 非 BMP 值换成 U+FFFD。
- **`fuzz` 的 PHP runner**：`internal/fuzz/php_driver.go` 用 `require` 加载原式，按 `XML_Util.method` 解析静态方法与函数，解码 wire 标记并标记答案（NaN/Infinity/-0），异常记 `类名: 消息`。
- **Ruby 覆盖率**：录制 Ruby 时在 recorder 外包一层 `TracePoint.new(:line)` 包装器（只记单元文件的行，`File.realpath` 比较并 rescue 内部路径），写同样的 `coverage.json`；gate 的 `original coverage:` 对 Ruby 生效。
- **Python 覆盖率**：录制 Python 时在 recorder 外包一层行 tracer（只看单元文件的行），把执行过的行号写入 `coverage.json` 同样的格式；gate 同样打印 `original coverage`。
- **`known-diffs.json`**：gate 读取 crate 根下的已知差异（`fn`/`args`/`why`，按 `diff.CallKey` 匹配），命中的 mismatch 计入 accepted 并打印数量；没有 `why`、重复条目或条目已不再失配（stale）都会失败。
- **recording 时量原式覆盖率**：node 录制时设置 `NODE_V8_COVERAGE`，`writeNodeCoverage` 把单元文件的 V8 ranges 映射到非空行（每行取包含其首个非空白字符的最小 range 的 count），写 `coverage.json`；gate 在通过前打印 `original coverage: X% (N/M non-blank lines)`。
- **`fuzz` 的 Rust 配对（独立 `.rs`）**：按 manifest 的原始 Rust 类型（`&str`/`bool`/`i64`…）用 `record.DialectType` 生成参数，`i64`/`int` 参数先被截成整数以匹配 `rustLiteral` 写出的字面量，再用 `RustAnswersSource` + `rustc` 编译并运行原式 harness，两侧按调用对齐。
- **`profile` 支持 Python**：`--command "python3 workload.py"` 或 `script.py` 时用 `cProfile` 采样（包装脚本写出每函数 self 秒数与调用数），映射回仓库相对路径并按 share 排序；脚本目录会加入 `sys.path`（`runpy.run_path` 默认不加）。
- **`fuzz` 有 Python runner 了**：`internal/fuzz/python_driver.go` 用 `importlib` 加载原式模块、按 wire 标记解码参数并标记答案（NaN/Infinity/-0/大整数/UTF-16）；`fuzz` 对 `.py` 不再说「没有 runner」。
- **gate 的 cheat guard**：用 Go 源码解析器扫描端口手写 Go 源，拒绝 `os/exec` / `plugin` / `os.StartProcess` / `syscall.Exec` 以及 `cases.jsonl` 字面量——端口不能借原式或录制文件作答；生成的 `answer.go`、`wire.go`、`cmd/`、`work/` 与测试文件除外。
- **`gate --heldout N [--heldout-seed S]`**：录到的用例全对上后再用新种子的 fresh 调用问原式和端口（`fuzz` 的同一套生成器），分歧即 gate 红并打印可重放的 `--seed`；没有 fresh-input runner 的语言打印 `held-out: skipped` 而不冒充跑过。
- **`synth` 从源码翻译**：在 Python 与 Rust 的纯函数子集上，`synth` 读原式源码写出强类型 Go（`format!` 命名参数、
  字符串方法、集合成员、`re.fullmatch`、`if/else` 表达式、闭包；f-string 不在子集里），翻不动的构造**拒绝并说原因**，该导出退回决定表。
  `golang-anything go --unit <id> <repo>` 现在自动跑完 `scaffold → record → synth → gate → build → check → report`。Rust 的 `record --inputs`
  也接上了（craft-anything 的 `wasm_plugin.rs`：源码翻译 → 66/66 → 加 6 条新输入再 gate 仍绿）。
- **`synth`：从录到的用例生成 Go**。`golang-anything synth <crate>` 读 `cases.jsonl`，为每个导出写一张决定表：
录到的调用返回原式的答案（值或同样的错误），没录到的调用报「未证明」。值为 `undefined`/`null` 的、带接收者的方法与超过
4096 条的导出**跳过并说明理由**。生成的是真 Go：`gate` 逐例比对、`check` 走真 wrapper。craft-anything 的
`wasm_plugin.rs` 用它是 66/66、`check` 132/132、`bench` 692.98x。
- **Rust 成为第十一种语言**：`analyze` 读 `.rs`（`pub fn`、`impl` 里的公开方法与关联函数、`panic!`/`unwrap()` 记为会失败的路径），
  `record` 用 `rustc` 把生成的 harness 与单元一起编，`gate`/`check` 与别的语言同一条链。标量参数与
  `bool`/数字/`String`/`Result` 能录；`&self` 方法、结构体与 `Option` 返回值、`&[u8]`/`Vec<T>`/`&dyn Fn` 参数、
  引用别的 crate 的单元会**点名跳过**（stderr，不进 cases.jsonl）。

- `analyze` / `profile`：排序后的移植计划与真实负载下的热函数；`go` 把「挑单元 → scaffold → 录制 → 建桥 → build」一次做完，然后只打印下一步。
- `scaffold` / `record` / `bridge` / `build` / `diff` / `bench` / `fuzz` / `gate`：从桩到「完成的定义」的整条链。
- `enable` / `disable` / `shadow` / `shadow-report`：把调用方切到 Go，切之前先并行对照，回滚**字节一致**。
- `promote`：给不碰状态的实例方法写入口，五条路线（Ruby 重开类、PHP/Java/Kotlin/C# 生成代理并各自过编译器），`--revert` 字节一致。
- `app record` / `app replay` / `front-door new|wire|lift`：整程序黑盒录制、回放与入口接管。
- `package` / `report` / `map` / `refresh` / `check` / `fast` / `wasm` / `clean`。
- `setup` / `doctor` / `mcp`：装给 agent、检查运行时、MCP 服务器。
- 九种语言的端到端支持：TypeScript/JavaScript、Python、Ruby、PHP、Java、Kotlin、C#、C/C++、PowerShell；其中**八种**有 `enable` 块（只有 `C/C++` 没有）。
- 接管用的每种语言各自的进程包装：`port.py` / `port.rb` / `port.php` / `Port.cs` / `Port.java` / `Port.kt`；Java 与 Kotlin 走
  **tab 协议**（`portctl -tab`），因为它们的标准库没有 JSON 解析器。
- Kotlin 的 `object`、嵌套 `object`、以及顶层函数都能接管；C#/Java/Kotlin 的块写在**类型里面**，PHP 的写在同一文件顶层函数之后，`disable` 按改名清单逐字节还原。

### 工具与文档
- **ROADMAP §五 与 docs/real-projects 引言补记 protobuf/zlib 真实端口**：§五「下一步」去掉已完成的 zlib，写明 `adler32_combine`/`adler32_combine64` 2,754 例与 Google.Protobuf `CodedOutputStream.ComputeSize.cs` 2,682 例均已完成，仍剩 Kotlin-arrow、fmt；real-projects 引言不再只说「下面这九个仓库」，补 2026-12-15/17 新增各节。
- **enable.md 的接管验证命令与 README 的 Rust 多 crate 说法**：`docs/enable.md` 让读者 grep `takes over through its own block|takes over too` 并说会列出九条含 Swift/Rust，实际 smoke 只有 7 条这个命名的调用（Python/PHP/C#/Java/Kotlin×2/PowerShell），Swift/Rust/Ruby 是小节 `== takeover in Swift/Rust/Ruby ==`，且该列表还漏了 Ruby；README 的 Rust 行仍说「引用别的 crate 的单元会标 Blocked / other crates stay Blocked」，而真实 cargo crate 里的单元走 `record.RustHarnessManifest` 可录（ROADMAP/manual 已改）。现在 enable.md 给出正确的 grep（加 `takeover in (Swift|Rust|Ruby)`）并写明覆盖全部十种接管，README Rust 行改为「cargo crate 内可录、独立文件编不过仍是报错（不是 Blocked）」并补上 `&[u8]` 参数；站点重建（`docs/index.html`、`docs/enable.html` 更新）。
- **manual 的 Rust 与 `--inputs` 旧说法**：Rust 一节还写「`bench`/`report` 还没有 Rust 计时器」「`Option` 返回没做」「`&[u8]`/`Vec<T>` 参数没做」「不支持情况点名跳过、走 stderr 不写 cases」「cargo crate 的 fuzz 明说 needs a cargo harness」；`常见坑` 还写「`--inputs` 不是每种语言都读，Java 与 C# 没接线」。现在改为：Rust bench/report 有 rustc/cargo 计时器；不支持形状由 `rustBlockUnsupported` 标 Blocked 并写原因（`&self`、结构体/未知返回、无字面量参数），`Option`/`Result`/`Vec` 返回与 `&[u8]`/`Vec<u8>` 参数可录；`fuzz` 独立 `.rs` 与 cargo crate 都走对应 harness；`--inputs` 所有已接线录制器都读（驱动器式运行时读 `inputs.jsonl`，生成源码式写进 harness）。站点重建（`docs/manual.html` 更新）。
- **ROADMAP 的 Rust/Swift 状态与剩余语言计数**：§7 仍写 `Option` 返回值没做、`&[u8]` 参数没做、引用别的 crate 的单元需要一个 cargo 包——实测 `/tmp/probe_rsopt`（Option<i64>）10 例、`/tmp/probe_rsbytes`（&[u8]）4 例都能录，cargo 路径也已接入；Swift 段仍写「接管仍未做」；§6 标题与候选仍写「十种到十五种」「加到 15 种」。更新为 Option/Result/Vec 返回与 `&[u8]`/cargo 可用、`&self`/结构体/无字面量参数由 `rustBlockUnsupported` 标 Blocked，Swift 接管已接（含 `blockUnsupportedTypes`/optional 规则），§6 改为「十二种到十六种，还剩四种（Scala、Lua、Bash、Elixir）」。
- **README 语言表里 Rust/Swift 的旧状态与 sweep 计数**：英文/中文表 Rust 行仍写 `Option` 返回「会点名跳过」、Swift 中文行仍写「接管未做」、英文 `Tested` 说明仍写「nine-language sweep」、`bench-all-languages.sh` 注释仍写 nine toy units；现在 Rust 行列出可录的 `Option`/`Result`/`Vec` 与 `char`/`Vec<u8>` 参数、`rustBlockUnsupported` 的 Blocked 原因与顶层接管，Swift 中文行更新为 `enable` 接管顶层与单个类型的 static/class 函数，`Tested` 改为语言 sweep（bench-all-languages 加 smoke 里的 node/Rust bench），bench 注释改为 ten；站点重建（index/zh 页更新）。
- **两份 README 的「支持哪些语言」与 PARITY 的小结同步**：英文/中文 FAQ 仍写「十种已接线（…C、C++）」「另有五种未接线」，漏了 Swift 与 Rust，更新为十二种已接线（含 Swift、Rust）、四种未接线（Scala、Lua、Bash、Elixir）；PARITY 第 47 行仍写「31 行（6 条自创）」、语言节标题仍写「十种已接线…五种在路线图上」，改为 32 行（7 条自创）与十二种已接线；站点重建（`docs/index.html`、`docs/zh.html` 更新）。
- **PARITY 的逐语言表同步到当前状态**：原文仍写「五种语言落后、analyze 十种、fuzz 只有 TS/JS、Python/Ruby 没有 fuzz 驱动、Swift 接管只两层」；现在写清剩下四种（Scala/Bash/Lua/Elixir）、十二行 analyze/record/gate/check、十种 enable、十一种 fuzz、各语言覆盖率/profile 的实测状态（C# dotnet-coverage 空结果、PHP/Swift profile 缺工具都如实标注）。
- **manual 增加各语言能力矩阵**：列出 11 种语言的 record/gate、fuzz runner、bench、覆盖率手段、profile 手段与 enable 状态，并写明未测量项及当前阻塞（C# dotnet-coverage 空结果、Rust LLVM 版本不匹配、macOS 无 xctrace）。
- **修正 README 的「没有转译器」说法**：`synth` 已能对 Rust/Python 子集做源码翻译或按录到的调用建决定表，English README、中文及 13 份翻译里的「golang-anything 里没有转译器」改为如实描述 `synth` 的范围，其余仍由编码助手写。

- `make gate`：三条合并门禁（`check` → `negative` → sweep）一条命令跑完，本机约 6–10 分钟；分开跑也仍然可以。
- `docs/install.md`（装、验证、卸载、升级、给 agent 装）、`docs/enable.md`（每种语言的接管机制、为什么 C/C++ 没有、怎么核对）、
  `docs/python.md`（移植一个 Python 单元的真实成本：1428 例里 1368 例是异常，端口 = 公式 + 一个 CPython 运算符层）。
- `testdata/sample` 里除了 TypeScript 还有 **Python 与 Ruby 两个单元**（`src/strings.py`、`src/strings.rb`，各 116 例），于是 `matrix`/`contract` 会真的走过这两条路（十一个 crate）。
- `scripts/real-crates.sh`：哪些 crate 来自真实仓库、什么语言、来自哪个单元——读 manifest，不靠记忆。
- `scripts/doccheck.sh` 现在是一整套一致性规则（条数以脚本输出为准），含「README 的接管列 / 两张机制表 / `PARITY` 的标记都要与代码一致」
  与「`gofmt` 只许写在 Makefile 一处」；每条新规则都先把东西弄坏、看到它红，再加进对照。

### 修掉
- **Java `--inputs` 的整型值写成 double 字面量**：`JavaLiteral` 的 float64 分支未按 dialect 处理整型，`{"fn":"twice","args":[123456789]}` 生成 `1.23456789e+08` 传给 `int` 参数，javac 报 double→int 不兼容；现在 `int/long/short/byte` dialect 的 float64 走 `javaIntLiteral`（与 int64 表共用：`123456789`、`123456789L`、`(short)7`、`(byte)7`，越 int32 加 `(int)` 转换），测试 `TestJavaLiteralWritesIntegerDialectInputsAsIntegers`；实测 `/tmp/jvin` 的 `record --inputs` 从编译失败变为 18 例（含 123456789 的调用）。
- **C `--inputs` 的整型参数写成 double 字面量**：`CLiteral` 对 float64 一律 `%v`，`123456789` 变成 `1.23456789e+08`；负数 double 转 `uLong` 是 C 的未定义行为，clang `-O1` 把之后所有调用当不可达优化掉（zlib adler32 的 2754 次 emit 只录到 454 例）。现在整数方言（int/long/short/byte/sbyte/uint/ulong/ushort/size_t/ssize_t）先转成 `%dL` 整数字面量；测试 `TestCLiteralWritesIntegerDialectInputsAsIntegers`。
- **C 导出函数的 API 宏不再让整个函数被 Blocked**：tree-sitter 的 C grammar 没有宏表，`uLong ZEXPORT compressBound(uLong)` 解析成 `(function_definition type: (type_identifier) (ERROR (identifier)) declarator: …)`，`n.HasError()` 为真让 zlib 的 `compressBound`/`compressBound_z` 全部报「sits inside a parse error». 新增 `cOnlyExportMacroError`：仅当函数节点的唯一 ERROR 是一个纯标识符子节点（`ZEXPORT`/`ZEXTERN` 之类的导出宏）时放行，其余错误（缺大括号、参数列表坏了）照旧 Block；实测 zlib compress.c 的 `compressBound`/`compressBound_z` 变成可搬，`adler32.c` 的 `adler32_combine`/`adler32_combine64` 也可搬。
- **C# `float32` 参数的超范围字面量**：`CsLiteral` 对 `float32` 只处理了 NaN/Infinity；`record --inputs` 传入 1e300 时生成 `1e+300f`，dotnet 报 CS0594 浮点常量超出 float 范围，整个录制失败。现在 |x| > MaxFloat32 夹到 `float.PositiveInfinity`/`float.NegativeInfinity`，非零且 < SmallestNonzeroFloat32 夹到 `0.0f`/`-0.0f`；测试 `TestCSharpFloat32ClampsOutOfRangeConstants`。
- **C# partial class 与嵌套子目录源文件**：`record`/`fuzz`/`bench` 都拿单元文件基名当类名，`CodedOutputStream.ComputeSize.cs`（partial class `CodedOutputStream`）生成 `CodedOutputStream.ComputeSize.ComputeDoubleSize(...)`，dotnet 报 CS0117；现在三处都优先用 manifest 的 `receiver`（`csharpClassForUnit` 等，bench 的 export 结构补 `Receiver` 字段）。另外 C# 的 sibling 只复制同目录扁平 `*.cs`，真实项目的 `Collections/`、`WellKnownTypes/`、`Reflection/` 等子目录类型缺失报 CS0234，且 `unsafe` 代码报 CS0227；新增 `record.CopyCSharpSiblings`（递归复制到 `Sib/` 保留相对路径，跳过 bin/obj/go-ports/work/.git 等，上限 2000 文件），record/fuzz/bench 统一调用，生成的 csproj 全部加 `<AllowUnsafeBlocks>true</AllowUnsafeBlocks>`；record 的 fallback 改为删除整个 `Sib` 目录。实测 Google.Protobuf `CodedOutputStream.ComputeSize.cs`（19 个可搬导出）：record 382 例、coverage coverlet 45/260（17.3%，measured）。
- **`answer.go` 提示不再写死「before gate」**：同一个 `diff.runDriver` 检查也被 `fuzz` 与 `report` 走到，它们缺 bridge 时也显示「once before gate」；文案改为 `run \`golang-anything bridge <crate>\` once (it writes the driver's helpers)`，测试断言不再含 before gate。
- **`build` 缺 `cmd/portctl` 时也直接提示 `bridge`**：未跑 `bridge` 的 crate 执行 `build` 原来报 `stat …/cmd/portctl: directory not found` 加 `building the port: exit status 1`；`runBuild` 现在先检查 `cmd/portctl`，缺失返回 `build: <crate> has no cmd/portctl yet: run \`golang-anything bridge <crate>\` once before build (it writes the bridge source and answer.go)`。
- **`check` 缺 `index.cjs` 时也直接提示 `bridge`**：未跑 `bridge` 的 crate 执行 `check` 原来报 `Cannot find module '…/index.cjs'`，没说是缺哪条命令；`runCheck` 现在先检查 `index.cjs`，缺失返回 `check: <crate> has no index.cjs yet: run \`golang-anything bridge <crate>\` once before check (it writes the wrappers and answer.go)`。
- **`gate` 在缺 `answer.go` 时给出可执行的下一步，文档生命周期补上 `bridge`**：按 manual/README 的 `scaffold → record → 填 port.go → gate` 走，`gate` 会报 `undefined: port.DecodeArgs/port.Undefined`（这些助手在 `bridge` 生成的 `answer.go` 里），用户看不出缺了哪一步；`diff.runDriver` 现在在 `port.go` 检查后检查 `answer.go`，缺失时直接报 `has no answer.go yet: run \`golang-anything bridge <crate>\` once before gate (it writes the driver's helpers)`。同时 manual 的生命周期与 Rust 示例、两份 README 的快速上手都补上 `bridge` 一步并修正 `record → scaffold` 的笔误顺序。
- **Swift 的 optional 参数/返回**：`swiftFn` 只看 `user_type` 返回节点，`-> String?` 的 `optional_type` 没被读到，Returns 为空后被当成 Void 报错原因；`String?` 参数里的 `?` 也被 `swiftType` 静默剥掉，recorder 打印 `Optional("…")` 而非值。现在 `swiftFn` 识别 `optional_type` 与参数里的 `?`，以 `uses an optional type (String?/Int?): the recorder prints plain values, not Optionals` 标记 Blocked（不再是错误原因的 Void）。
- **`fuzz` 的窄整数取值收敛到方言范围**：`valueOf("byte"/"ushort"/"short"/"sbyte")` 原来直接用 ±999000 的随机数，C# 的 `(byte)999999`（CS0031）与 Swift 的 Int8 字面量溢出（integer literal overflows）会让 fuzz harness 编译失败；现在用 `randomIntBetween` 按 0..255、0..65535、-32768..32767、-128..127 取值（`uint/ulong/size_t` 仍非负随机、`ssize_t` 有符号）。
- **C/C++ 的 `struct` 等未知类型改为 Blocked**：`cDialect` 对 `struct Row` 返回 `any`，recorder 为 `any` 写字面量，clang++ 对 `get(Row r)` / `make() -> Row` 报 20 个错误导致整个单元录不了；`cExports` 现在在 append 前调 `blockUnsupportedTypes(&fn)`（参数类型无字面量/返回类型不可打印两类原因），同文件的 `twice(int)` 照常录制。
- **Rust 的不支持导出改为 Blocked**：`&self` 方法、非字面量参数（`Vec<i64>` 等）、无打印器的返回（`struct Row`）以前仍算「可搬运导出」，`record` 只跳过它们的调用、留下 0 例导出；`rustBlockUnsupported` 现在在 `rsExports` 给它们写 Blocked 原因（`takes &self…` / `has a parameter type the Rust recorder has no literal for` / `returns a type the recorder cannot print`），`Result<Row,E>`、`Option<Row>`、`Vec<i64>` 这类可打印的内层仍放行，`&str`/`Option<i64>`/`Option` 等常用类型不受影响。
- **Swift 的不受支持类型同样改为 Blocked**：Swift 的数组/自定义类参数映射到 `any`、无返回值函数 Returns 为空，之前 recorder 会静默跳过它们的调用，导出仍在计划里却 0 例；现在 `swiftExports` 调 `blockUnsupportedTypes`（Swift 导出函数），无返回值的再加 `returns Void: the recorder prints a value per call…` 的 Blocked 原因，`good(_ n: Int)` 照常录制。
- **Java/C#/Kotlin 的不受支持类型改为 Blocked 而不是让整单元录制编译失败**：数组、集合、未知类和 Java `void` 返回被压缩成 `any`，typed recorder 为它写的字面量编不过（Java `int[]` 参数 19 个 javac 错误），整个 record 失败；`blockUnsupportedTypes` 现在把参数或返回为 `any` 的导出标记 Blocked（`has a parameter type the recorder has no literal for…` / `returns a type the recorder cannot print…`），analyze 以「stays in the original」列出原因、record 跳过它们继续录其它导出。
- **Java `BigDecimal` 与 C# `decimal` 参数**：此前分别折成 float 并写 double 字面量（Java 19 个编译错误、dotnet 报不能从 double 转 decimal）；现在各自有 `decimal` dialect（有限值表，不含 NaN/Inf；`dialectType` 白名单加 `decimal`，`fuzz.valueOf` 也认），`JavaLiteral` 写 `new java.math.BigDecimal("0.5")`（全限定名，generated Recorder 没有 import java.math），`CsLiteral` 写 `0.5m`/`1000m`（无指数，strconv FormatFloat 'f'）；Java bench 对 `decimal` 返回用 `.toString().length()` 计入 sink（原来是 `(long)` 强转，编不过）。
- **Java 与 C# 的 `float` 参数**：两个 extractor 都把 `float`/`double` 映成同一个 `float` dialect，字面量写 `0.5`（double）；Java 报 possible lossy conversion、C# 报 double 不能隐式转 float。现在 `float`/`Float`/`Single` → `float32`，`JavaLiteral`/`CsLiteral` 写 `0.5f`/`2.0f`/`Float.NaN`/`float.NaN`/±Infinity，Java 还会把小于 `Float.MIN_VALUE` 的 double 值夹到 `0.0f`（`5e-324f` 是 javac 的「浮点数过小」），`LiteralValues("float32")` 与 `fuzz.valueOf("float32")` 已就位。
- **Rust 窄整数越界字面量与 `char` 返回**：`rustLiteral` 把共享的 int 值表按 raw 类型加后缀，`-1_u8`/`1000000_i8` 被 rustc 拒（E0600 / literal out of range）；现在按 raw（i8/i16/i32/u8/u16/u32/u64/usize/isize）检查范围，越界则拒写该调用；`rustReturnKind` 认 `char` 并在 emit/Result/直接返回路径用 `.to_string()` 走 `emit_str`（之前 `char` 返回被标 unknown、整函数被跳过）。
- **Kotlin 的 `Float` 参数**：`ktDialect` 把 `Float`/`Double` 都映成 `float`，`KotlinLiteral` 写 `0.5`/`Double.NaN` 这样的 Double 字面量，kotlinc 报 `actual type is Double, but Float was expected`；现在 `Float→float32`、`Double→float`，`float32` 字面量写 `0.5f`、`2.0f`、`Float.NaN`、`Float.POSITIVE_INFINITY`，`LiteralValues("float32")` 与 `fuzz.valueOf("float32")` 同步。
- **Java/C#/Swift 的窄整数与 Float 宽度**：`javaDialect` 把 short/byte/Long 折成 `int`（short/byte 收到 2147483647 类字面量报「从int转换到short可能会有损失」），`csDialect` 把 short/byte 折成 int/uint（CS0221 类），`swiftType` 把 Int8/UInt8/Int16/Int32/Int64 与 Float 全折成 `int`/`float`（Int8 溢出；Float 参数收到 `Double.nan`/`1e+06` 报 cannot convert Double to Float）。现在各自有 `short`/`byte`/`sbyte`/`ushort`/`long`/`uint`/`float32` 等 dialect（`LiteralValues("ushort")` 从与 uint 共享的 4294967295 表拆出 0..65535）；`JavaLiteral` 写 `(short)7`/`(byte)7`/`7L`/`Long.MIN_VALUE`；`SwiftLiteral` 接受全部整数 dialect 并写 `Int64.min`，`float32` 包成 `Float(...)`；`swiftSupported`/`swiftOK`/fuzz 的 Swift 打印机支持这些返回类型，`dialectType` 放行 `float32`。
- **Kotlin 的整数宽度**：`ktDialect` 原先把 `Long`/`Short` 都折成 `int`（`Byte` 落到 `any`），`KotlinLiteral` 只写裸整数——`wide(7)` 对 `Long` 参数被 kotlinc 拒（actual type is Int, but Long was expected），`Byte` 参数甚至收到 `Boolean`/`String`；现在 `Long`/`Short`/`Byte` 有各自 dialect（`long`/`short`/`byte`），字面量写 `7L`、`(7).toShort()`、`(7).toByte()`，`Long.MIN_VALUE` 特判（Kotlin 里 `-9223372036854775808L` 越界）；`LiteralValues("byte")`/`"sbyte"` 拆成单字节表（原来和 `uint` 共用，含 4294967295，`(4294967295).toByte()` 报 value out of range），`short` 新增 [-32768,32767] 表并加入 `dialectType` 白名单。
- **Java fuzz 与 `stringJSON` 的非 BMP 字符**：`fuzz` 的 Java runner 调 `record.JavaLiteral(v)` 没传 dialect（String 参数的单字符值又变成 char 字面量），改成 `JavaLiteral(v, ts[i])`；`stringJSON` 对 `r > 0x7e` 一律写 `\u%04x`，BMP 之外的 rune（😀 U+1F600）变成 5 位 `\u1f600`，Go 的 JSON 解码读成 `\u1f60` 加 `0`（「ὠ0」），录制用例的参数被改坏而原式答案还是 emoji；现在只转义 `<0x20` 控制字符，其余保留 UTF-8。
- **C 的 `const char *` 返回类型识别为 String**：`cExports` 只看 `type` 节点得到 `char`，指针在 `declarator` 链上，导致 recorder 生成 `emit_int(..., echo("a"))` 把 `const char *` 传给 `long`；现在沿 declarator 链记录 `pointerReturn`，`char` 指针返回改为 `String`。
- **C++ 的 `std::string` 返回值有 `emit_str` 重载**：C++ 单元的 `std::string echo(...)` 返回类型是 String，但 `emit_str` 只收 `const char *`，clang++ 报 no matching function；C++ harness 现在加 `emit_str(const char *, const char *, const std::string &)` 重载转 `.c_str()`。
- **Rust 的 NaN/±Infinity 写成合法字面量**：`rustLiteral` 原先把 float 用 `%v` 写，得到 `NaN_f64`/`+Inf_f64`/`-Inf_f64`（rustc E0425 / expected expression found `+`）；现在写 `f64::NAN`/`f32::NAN`、`f64::INFINITY`/`f64::NEG_INFINITY`（按 raw 宽度），JSON 侧写 `{"$number":...}` 标记；普通整值浮点补 `.0`。
- **布尔参数不再把 `null` 塞给非空 `boolean` 并拆出 `boolean?` dialect**：`LiteralValues("boolean")` 去掉 `nil`（C# `bool`、Kotlin `Boolean`、Java primitive `boolean` 收到 `flag(null)` 会编译失败：kotlinc「null cannot be a value of a non-null type Boolean」、dotnet CS1503），新增 `boolean?` 表保留 `true/false/nil`，由 Java `Boolean`、Kotlin `Boolean?`、C# `bool?`/`Boolean?` 映射得到；`fuzz` 的 `valueOf` 也认 `boolean?`。
- **Kotlin 整数值 float 字面量写成 `2.0`（且按 dialect 区分 int）**：`KotlinLiteral` 原来 `%v` 把 2.0 写成 `2`，`half(2)` 被 kotlinc 拒（actual type is Int, but Double was expected）；现在 float/double dialect 的整值补 `.0`，而 int/long/short dialect 收到 `--inputs` 解出的 float64 时仍写成 `5`（否则 `twice(5.0)` 对 Int 参数报 Double≠Int；smoke 的 Kotlin `--inputs` 用例立刻抓到）。另补 Kotlin/C# 的 `String?`/`string?` → `String` 映射。
- **Java 的 `String` 参数不再被写成 char 字面量**：`JavaLiteral` 原来对单字符字符串一律写 `'a'`，Java 单元只要有 `String` 参数，录制器生成的 `M.echo('a')` 就让 javac 报「char 无法转换为 String」，整个 record 失败；现在 `JavaLiteral(v, dialect...)` 按 dialect 决定：`char` 写 char、`String` 写字符串字面量、无 dialect 保持旧启发式的兼容行为，`java_recorder` 与 bench 的 Java harness 都传入参数类型。
- **`profile` 丢弃仓库外文件的 node 帧**：V8 采样里来自仓库外脚本（例如放在临时目录的 workload）的帧会显示成 `<outside>`，Python summariser 早已跳过而 node summariser 没跳；这会让「未触达仓库代码」的 profile 偶尔出现 `(top level) 9%` 行（CI 1.24 的 `TestRunNeedsAWorkloadAndSaysSoWhenNothingRan` 因此偶发失败）。现补上跳过，并让该测试的 noop 脚本真正放在仓库外（原来放在 repo 里，采样器偶尔抓到其顶层执行）。
- **`.hpp` / `.hh` 单元在 `bench` 与 `fuzz` 走 C++ 分支**：`analyze` 与 `record` 早已接受头文件里的 `inline` C++ 函数，但 bench 的编译计时分支和 fuzz 的 C/C++ 分支只列了 `.c/.cc/.cpp/.cxx`，`.hpp/.hh` 会落到 node 默认分支；两处补齐，typed 参数列表也加上这两个扩展名。
- **`profile` 不再把 `dotnet run` 交给 dotnet-trace**：`isDotnetWorkload` 现在要求第二个参数是 `.dll`/`.exe`，`profile.Run` 对其它 dotnet 调用立即报错并提示传编译好的 `dotnet path/to/App.dll`；之前 `dotnet run -c Release` 会包住 CLI 进程一直等到 5 分钟超时。
- **`.jsx` / `.mts` / `.cts` 的 `record` 不再报 no recorder**：`runtimeFor` 漏了 `LangOf` 接受的这三个扩展名，合法的 JS/TS 单元在 record 前就被拒；现在都映射到 node，并把过时的「只有 TS/JS/Python/Ruby/Java」错误文案改成当前全部有录制器的语言清单（含 PHP/Kotlin/C#/PowerShell/C/C++/Rust/Swift）。
- **Rust 的 `--only` 接通**：`rustRecorder` 之前收了 `extras` 却从不收 `only`，`record --only` 对 `.rs` 静默录了所有导出；现在函数签名新增 `only map[string]bool`，计划调用循环与 `--inputs` 循环都按它过滤，`record.go` 的独立 `.rs` 分支与 cargo 分支传 `onlySet(opts.Only)`。
- **C/C++ 与 Kotlin 的 `--inputs`、`--only` 接通**：`cRecorder`/`kotlinRecorder` 之前既不收 `only` 也不收 extras，`record --only` / `--inputs` 被静默无视；现在两者都按 `only` 过滤计划调用，并把输入调用按字面量写进生成的 harness（C/C++ 用 `CLiteral`/`cArgsLiteral`，Kotlin 用 `KotlinLiteral`/`wireArgsJSON`）。
- **PowerShell 的 `--inputs` 接通**：`record.ps1` 之前收了 `$ExtraPath` 参数却从不读取，输入调用被静默丢弃；现在在计划调用之后逐行 `ConvertFrom-Json`、按 `--only` 过滤、用 `& $name @call` splatting 调用并按 `Wire` 写同一行 JSON。
- **flag 顺序提示不再把 flag 的值当路径**：`misplacedFlag` 现在跳过 `--unit src/a.ts` 这类带值 flag 的值，`--unit X --only f` 在命令失败时不再误报 `--only came after an argument`；`cli_test.go` 加用例。
- **PHP bench 能测类静态方法**：`bench.php` 原来只走 `function_exists()`，`XML_Util::createComment` 这类静态方法的原式侧返回空表、bench 报「not implemented」；现在读 manifest 的 `receiver` 解析成 `Class::method` 可调用名。
- **C# 的 `--inputs`、分批、bench 命名空间与返回类型**：`record --inputs` 写进 `Recorder.cs`（原来只说「未接线」）；调用按 150 条一批拆成静态方法；`bench` 的 C# harness 补 `using`，并按 manifest 过滤 `params.json` 中未被 `--only` 选中的导出；C# `ulong` 从 `uint` 方言里独立（否则 `(uint)2^40` 是 CS0221）。
- **Java 的 `--inputs` 接通、大录制器分批、Java bench 按返回类型保留结果**：`record --inputs` 的调用写进同一份 `Recorder.java`（原来对 Java/C# 只说一句「未接线」）；2,454 条调用让 javac 报「try 语句的代码过长」，现在按 150 条一批拆成静态方法；`bench` 的 Java harness 原来把每个返回值都转成 `long`，boolean/String 返回的方法编译不过，现在按 manifest 的 `returns` 处理。
- **Ruby 模块函数（`Shellwords.*`）的三个修**：`analyze` 的 Ruby 状态检测从「文本里找 `@`」改成按 AST 节点（`instance_variable` / `class_variable` / `self`）——`shellescape` 的正则字符类里有 `@`，曾被误判为有状态而阻塞；`bench.rb` 读 manifest 的 `receiver` 解析 `Shellwords.shellsplit`；`check` 用与 `diff` 相同的数值容差。
- **`check` 用与 `diff` 一致的数值容差**（默认 1e-9，`-tolerance` 可改；`-0` 与 `0` 仍分开）：Go arm64 的 FMA 会让浮点端口与 Python 的双精度分步舍入差 1 ulp，`gate` 放过 3,828/3,828 而旧 `check` 用字符串精确比较误报 643 例。

- `bench` 把框架开销算进比值：计时循环里每次 `toInt(args[0])`，写完的端口并不付这笔钱——C/C++ 从「慢 1.7–2.1x」变回 **1.03–1.17x（打平）**，kt/java/php 同步变快。
- 「代理造不出对象」整族：`private` 构造器、`abstract`、`interface`、`sealed`、Kotlin 泛型类。
- Python 的 `-> int` 此前被忽略（每个导出都是 `returns: ""`）；PHP 参数名曾退化成 `arg0`。
- 解析失败的文件里，来自损坏区域的导出现在**按节点**标 `blocked`（完好的函数照旧可搬）。
- `map` 在 crate 目录上不再给出「1 of 0」这种像坏数字的结论。
- `map --dry-run` 的提示打到 **stderr**：这样 `map --dry-run ROOT | diff - ROOT/PORT-MAP.md` 只剩两列随机器变的内容（`Last diff`、`Built`），不再多出一行。
- `check` 报的是**调用次数**而不是用例数（每条用例走两次：先线上的标记，再类型化入口），所以它会比 `diff` 的数字大——现在两者各说各的单位。
- 参数顺序放错时（`bench <crate> --count 5`）会多一行提示「flags 放在路径之前，看 `--help`」，不再把「flag 放错位置」报成「你给了两个路径」。
- `record --only` 的帮助写明它会**重写** `cases.jsonl`（其它函数的用例会消失）。
- `refresh` 会说明字节有没有变。
- `analyze --json` 在没有可读单元的仓库上返回 `"units": []` 与 `"start_here": []`，不再是 `null`——一半的语言读这份 JSON 会把 `null` 当类型错误。
- `analyze` 与 `map` 在遇到「路线图上但还没接线」的语言（Swift / Scala / Lua / Bash / Go）时不再只说「读不了」：`analyze` 印 `on the roadmap, grammar already in the parser: Swift`，`--json` 里多一个 `planned` 字段给 agent 用，`map` 那张会被留下来的页也会解释空的单元表。
- README 按姊妹项目 rust-anything 的排版给出**十五种语言的路线图**（十种已接线、五种 grammar 已有但未接线，逐行标 `Verified` / `Tested` / `Planned`），并把「我们比一号任务多做的」单列一节：三套桥、`wasm` 类型化直调、`jswire` 的 `-0`/`$utf16`/`$undefined`、`promote`、`check`、`shadow`——每条都给出证据。
- README 变成产品页（为什么、安装、上手、结果、语言、命令），1543 行开发日志原文搬进 `docs/rounds.md`；新规则 35 守着「README 是产品页」这件事（九个读者要的标题齐全、不超过 400 行），并有对应的负向对照。
- `scaffold --only a,b`：只把选中的导出生成到 crate 里，其余留在原处——从真实类里拎一个方法不再需要手改 manifest 与 `port.go`。
- 三门语言的**命名空间**此前是丢的：Java 缺 `-sourcepath` 与 `import`、C# 完全不进 `namespace` 块（22 MB 的库报 0 单元）、Ruby 的 `module A; module B` 与 PHP 的 `\` 前缀。修好后同一个仓库分别从 0 涨到 36 单元、从 95 涨到 122 单元。
- `record --only` 在 Java/C# 上此前被**忽略**（411 例照录 16 个函数）；`--inputs` 在 Java/C# 上收下就丢，现在会明说没接线。
- `record --only <不认识的名字>` 以前「0 例、退出 0」，现在报错并列出真实导出名。
- `gate` 在**每条用例都是异常**时会提示「端口只需重复这句话」，不再让它悄悄绿。
- 导出的名字是 Go 关键字（PHP 的 `default()`）或参数名撞上预声明标识符（`bool`）时，生成的名字会加后缀，不再产生编不过的 Go。

### 可信度
- **smoke 覆盖 Java 整型 `--inputs` 的字面量**：`$WORK/jvin`（`public static int twice(int n)`）输入 `[123456789]`，`record --inputs` 后 cases 必须含 `"ok":246913578`；旧 `JavaLiteral` 会把参数写成 `1.23456789e+08` double 字面量导致 javac 失败（smoke 计数 232→233）。
- **smoke 覆盖 C 整型 `--inputs` 的浮点指数问题**：新 fixture `$WORK/cuint`（`unsigned long echo(unsigned long n)`）传两条输入 `[-987654321]` 与 `[424242]`，`record --inputs` 后 cases 必须包含 `[424242]`——旧的 `CLiteral` 会把第一个写成 `-9.87654321e+08` 双精度字面量，负 double 转 unsigned 的 UB 让 clang `-O1` 丢掉后续调用；smoke 230→231 之外本轮再加一条（231→232）。同时把 stale 注释「--inputs 只有 Python/Ruby/JS 读、Java/C# 会警告」改为所有已接线录制器都读；`docs/real-projects.md` 的 zlib 表补 `fuzz --count 30 --seed 5 → 60/60`。
- **smoke 覆盖 C# partial class + 嵌套子目录 + unsafe**：新 fixture `Calc.Part.cs`（partial class `Calc`，文件名与类名不同）调用 `Sub/Helper.cs` 的 `unsafe` 方法 `Helper.Inc`，`record` 必须成功；防住 receiver 类名、递归 sibling 复制与 AllowUnsafeBlocks 三处回归（smoke 230→231）。`docs/real-projects.md` 的 protobuf 表补 `fuzz --count 30 --seed 7 → 570/570`。
- **smoke 增加 PHP/Kotlin/Swift profile 回归**：三条条件 `try`（工具/扩展缺失时打印 skipped 并通过）——`php: profile finds the hot function`（`php -m` 有 xhprof 才跑，断言输出含 `workload.php`）；`kotlin: profile maps MKt back to M.kt`（kotlinc+jfr+java 才跑，断言输出含 `M.kt`）；`swift: profile maps lib.swift frames`（`sample`+编译出的 app 才跑，断言输出含 `lib.swift`）。smoke 断言数 227→230。

- `make check`：gofmt + `go vet` + 单测 + 契约 + 矩阵 + 证据 + 冒烟（项数以 `./scripts/smoke.sh` 的输出为准——每加一条用例它就会变，写死只会变成下一个漂移）。
- `make negative`：每条故意弄坏都必须红（条数与行数以 `./scripts/negative.sh` 的输出为准）。
- `doccheck`（规则数以它的输出为准）：`--help`↔PARITY↔README 三向、dispatch↔`--help`、`PORT-MAP`↔`cases.jsonl`、sweep 阈值↔`PERF.md`、文档里的本地链接必须存在、RECORD 与提交双向、RECORD 每节自计数、负向对照 grep 的句子仍在源码里。
- `scripts/hooks/pre-push`：gofmt → build → doccheck → contract（`make hooks` 安装）。
