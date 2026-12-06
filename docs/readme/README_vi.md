<h1 align="center">golang-anything</h1>

<p align="center"><b>Chuyển một cơ sở mã sang Go từng phần một, mỗi bước đều được đối chiếu với điều mã gốc thực sự làm. Miễn phí, mã nguồn mở, chạy trên máy bạn, không cần tài khoản.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Mười ngôn ngữ · mười một cổng từ kho thật đạt <code>gate</code> xanh · mỗi bước có một lệnh bạn chạy lại được (đọc ngày 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · **Tiếng Việt** · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


<a href="../install.md"><img alt="Get started" src="https://img.shields.io/badge/Get%20started-4493F8?style=for-the-badge" height="40"></a> <a href="../manual.md"><img alt="Manual" src="https://img.shields.io/badge/Manual-111111?style=for-the-badge" height="40"></a> <a href="https://github.com/XiaoBinGan/golang-anything/issues"><img alt="Issues" src="https://img.shields.io/badge/Issues-000000?style=for-the-badge&logo=github&logoColor=white" height="40"></a>

<br />

```text
$ golang-anything analyze testdata/sample
| `src/text.ts` | 25 | 4 | 0 | 86 | 70 |
Start here: src/text.ts

$ golang-anything record --unit src/text.ts testdata/sample/port-rs
Recorded 636 cases for 4 functions (13d623b7382de4d1) from src/text.ts; 1 throw paths need a failing case each.

$ golang-anything gate testdata/sample/port-rs
636/636 recorded cases match.
gate: every case matches, every export is in the port, and every throw path has a failing case.
```

<p align="center"><sub>Ba lệnh trên crate mẫu: một cổng xong khi câu trả lời của mã gốc được tái hiện, không phải khi nó biên dịch được.</sub></p>

> Bên trong golang-anything không có trình dịch. Go do agent lập trình của bạn viết. golang-anything ghi lại mã gốc làm gì, phát lại từng ca đã ghi lên cổng, và chỉ gọi là xong khi mọi ca khớp. [Tài liệu](../install.md)
>
> Đây là **dự án thứ hai** của [rust-anything](https://github.com/erkamyaman/rust-anything): cùng phương pháp — ghi hành vi, chứng minh cổng — với Go là đích. Chỗ Go không có tương đương, nó tự trả lời. [PARITY.md](../../PARITY.md)

**Mục lục:** [Vì sao](#why) · [Cài đặt](#install) · [Thử](#try-it) · [Kết quả](#results) · [Cách hoạt động](#how-it-works) · [Ngôn ngữ](#languages) · [Điều bản Go làm được mà bản Rust không](#this-port-does-what-the-rust-one-cannot) · [Lệnh](#commands) · [An toàn và riêng tư](#security-and-privacy) · [Thêm](#more) · [Giấy phép](#license) · [Cộng đồng](#community)

## Why

Agent lập trình làm việc viết lại trở nên rẻ. Khó là câu hỏi sau đó: bản Go có là cùng một thứ? Cùng đầu ra, cùng lỗi, cùng biên.

- **Xong là hành vi, không phải bộ test của bạn.** `gate` chỉ qua khi bốn điều đúng: mọi ca khớp, mọi export có ít nhất một ca, mọi nhánh ném lỗi có một ca thất bại, mọi export để lại trong mã gốc đều có lý do.
- **Mỗi lần một đơn vị.** Nơi gọi giữ nguyên API, phần còn lại đứng yên, `disable` hoàn nguyên từng byte.
- **Cả ứng dụng cũng được.** Một cửa trước bằng Go giữ điểm vào và đẩy phần chưa chuyển sang mã gốc: chương trình chạy ở mọi bước.
- **Chạy trên máy bạn.** Không telemetry, không tài khoản; `analyze` không cần mô hình và không tốn token.
- **Đã kiểm trên mã người khác viết.** Pester 13/13, click 28/28 và 31/31, commons-lang 10/10 và 6/6, Newtonsoft.Json 16/16 và 17/17, rack 35/35 và 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # ghi cấu hình MCP của các agent đã cài; codex in TOML để bạn dán
golang-anything doctor     # kiểm môi trường mã gốc cần, kèm cách sửa cho từng mục
```

Cài đặt, chín mục của `doctor`, đăng ký với agent, gỡ và nâng cấp: [docs/install.md](../install.md).
**Từng lệnh, tham số và các cạm bẫy: [docs/manual.md](../manual.md).**

## Try it

Dán đoạn này vào agent một lần:

```text
Cài golang-anything bằng `go install github.com/XiaoBinGan/golang-anything@latest`, chạy `golang-anything setup`,
rồi `golang-anything analyze .`, chọn một đơn vị, `record` → `scaffold` → điền port.go → `gate`,
và chỉ `enable` khi gate qua.
```

Hoặc tự làm:

```sh
golang-anything analyze testdata/sample                    # kế hoạch đã sắp: đơn vị, export, độ chín, rủi ro
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # định nghĩa của xong
```

`go` làm “chọn đơn vị nóng nhất → cầu → ghi → giao cổng cho agent → build, so, gate” trong một lệnh và **chỉ in bước tiếp theo**; nó không viết cổng thay bạn.

## Results

Mã người khác viết, qua cả chuỗi (`record` → cổng viết tay → `gate`). Mỗi dòng dẫn tới lần chạy với ngày, lệnh và ngữ nghĩa phải khớp: [docs/real-projects.md](../real-projects.md).

| Dự án | Đã chuyển | Hành vi | Ngữ nghĩa phải khớp |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` của PowerShell | 13/13 | `foreach ($x in "abc")` lặp **một lần**; `$true -eq "a b  c"` là đúng |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | tiền tố hai ký tự; cột rộng **0** vẫn xuất hiện |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` có thể **null**: `negate(null)` là null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` là ép **16 bit không dấu**: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` cho **`nil`** khi chỉ một phần tử |
| [escape-string-regexp](../real-projects.md) | export mặc định | 10/10 | `-` phải viết `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | dấu gạch chéo ngược cuối thành **đúng số byte NUL**: `"x\" → "x\0"` |

Khả năng chuyển của cùng các kho đó (`analyze`, không phải số cổng): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` có **0 đơn vị** (một tệp UMD, không có export ESM).

Gọi xuyên ngôn ngữ thật sự chạy:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Xong là hành vi.** `record` chạy mã gốc trên đầu vào sinh ra và đầu vào bạn đưa, lưu vào `cases.jsonl` những gì mỗi lần gọi trả về, ném ra và in ra. `gate` đòi bốn điều; `check` là đường khác: phát lại các ca qua **wrapper thật** (`index.cjs`, `portctl`) chứ không qua bản thay thế của `diff`.

**Điều nó không làm:** `gate` không chạy test của bạn và không chạy gofmt/vet — đó là `make check` của chính kho này.

**Mỗi lần một đơn vị.** `analyze` chỉ báo cáo; `go` làm chọn → scaffold → ghi → cầu → build rồi **chỉ in bước tiếp theo**; `gate` bạn tự chạy, và `enable` chỉ khi mọi ca khớp. `disable` hoàn nguyên từng byte.

**Ba cầu, bản nhanh không cgo.** Tiến trình stdio thường trú, cầu `c-shared` trong tiến trình (`fast`) và `wasm`. Bốn mốc đo được: JSON hai chiều 1.4–2.0 µs → tham số tách rời 0.73 µs → một chuỗi 0.21–0.23 µs → **gọi có kiểu theo lô 0.051 µs**. Nói rõ nửa còn lại: **một lần gọi đơn chậm hơn rust-anything khoảng 3 lần** (0.215 so với 0.073 µs, do cấu trúc); chỉ dạng **theo lô** mới xuống dưới.

**Cả ứng dụng: CLI và máy chủ.** `app record` ghi cả tiến trình (mã thoát, stdout, stderr, tệp đã ghi) hoặc với `--http` ghi câu trả lời của máy chủ; `front-door new` tạo tệp nhị phân tiếp quản điểm vào, `wire` chuyển từng yêu cầu một, `lift` để lại chương trình Go thuần khi tỉ lệ dự phòng bằng không.

**Mã gốc vẫn đổi?** `fuzz` tìm bằng hạt mới những gì bản ghi bỏ sót; `refresh` tạo lại ràng buộc và nói byte có đổi không; `map` liệt kê từng đơn vị, crate của nó, số ca và lần diff gần nhất.

## Languages

**Mười lăm ngôn ngữ trên lộ trình**: mười đã nối (parse → record → gate chạy), năm có ngữ pháp trong phụ thuộc nhưng chưa nối. Bảng đầu là lộ trình, bảng thứ hai là chín ngôn ngữ đã **tiếp quản** được nơi gọi — `enable` sửa mã gốc, và mỗi dòng của bảng đó được đối chiếu với mã.

| Ngôn ngữ | Trạng thái | Kiểm trên |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | kho thật `port-rs`, `gate` 328/328; `enable`/`disable` giống từng byte |
| Python | Tested | fixture của kho; `record` 19 ca |
| Ruby | Tested | cùng fixture; `promote` mở lại lớp |
| PHP | Tested | cùng fixture; lớp uỷ nhiệm qua `php -l` |
| Java | Tested | cùng fixture; uỷ nhiệm qua `javac` |
| Kotlin | Tested | cùng fixture; gồm `object`/companion/`@JvmStatic` |
| C# | Tested | cùng fixture; uỷ nhiệm qua `dotnet build` |
| PowerShell | Tested | cùng fixture; sau `enable`, `Get-Twice 3` trả 7 |
| C | Tested | cùng fixture; sweep chạy mỗi vòng |
| C++ | Tested | cùng fixture; sweep chạy mỗi vòng |
| Swift | Planned | ngữ pháp có trong phụ thuộc; ba bước ở [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | như trên |
| Lua | Planned | như trên |
| Bash | Planned | như trên |
| Elixir | Planned | như trên |

**Verified** = chạy đầu-cuối trên mã thật của người khác; **Tested** = do test của kho và sweep chín ngôn ngữ phủ; **Planned** = ngữ pháp đã có trong `smacker/go-tree-sitter`, phần trích export, bộ ghi và tiếp quản chưa làm — **chưa nối thì không vào bảng dưới**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Cùng phương pháp, sáu thứ ở phía Go mà [rust-anything](https://github.com/erkamyaman/rust-anything) không có:

| Đã thêm | Vì sao cần | Bằng chứng |
| --- | --- | --- |
| **Ba cầu**: stdio / `c-shared` / wasm | Rust vào tiến trình bằng napi-rs; Go không có tương đương, nên bản thân cầu thành đối tượng thiết kế | `bridge` viết tiến trình thường trú, `fast` chỉ cầu trong tiến trình, `wasm` sản phẩm thứ ba |
| **Gọi có kiểu theo lô 0.051 µs** | gọi đơn chậm ~3 lần (0.215 so với 0.073); chỉ lô mới xuống dưới | bốn mốc đo: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051** ([PERF.md](../../PERF.md)) |
| **`jswire` giữ điều JSON không mang được** | `-0`, cặp thay thế UTF-16 và `undefined` thành `0`, chữ hỏng và `null` trong JSON | định dạng có `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: phương thức thực thể không giữ trạng thái cũng chuyển được** | phương thức thư viện thường là thực thể, cầu chỉ chuyển hàm | Ruby mở lại lớp; PHP/Java/Kotlin/C# sinh uỷ nhiệm qua trình biên dịch; `--revert` giống từng byte |
| **`check`: phát lại qua wrapper thật** | `diff` dùng bản thay thế; bản thay thế khớp không có nghĩa chuỗi gọi thật khớp | khi cổng còn là bộ khung, mỗi ca báo `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: chạy cả hai bên trước khi chuyển** | `enable` là mét cuối có rủi ro | hai bên cùng chạy, trả lời của **mã gốc**, khác biệt được tổng hợp theo hàm |

Ba khác biệt nữa về hình dạng gate: `scaffold` viết khung Go **có điểm vào có kiểu**, `--test-coverage` dùng test của mã gốc để tìm export không ai chạm, và `analyze` **từ chối** closure/Promise/Map/Set/iterator kèm lý do. Sáu lệnh là của chúng tôi (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); trạng thái so với 26 lệnh thượng nguồn ở [PARITY.md](../../PARITY.md).

## Commands

| Lệnh | Làm gì |
| --- | --- |
| `golang-anything analyze <repo>` | Kế hoạch chuyển đã sắp: đơn vị, export, độ chín, rủi ro |
| `golang-anything profile <repo> -- <workload>` | Thứ gì nóng dưới tải thật |
| `golang-anything scaffold --unit U <crate>` | Khung crate và stub `port.go`, có điểm vào có kiểu |
| `golang-anything record --unit U <crate>` | Ghi điều mỗi lần gọi trả về, ném ra, in ra (`--inputs` phát lại lời gọi thật) |
| `golang-anything bridge` / `build` / `fast <crate>` | Viết `answer.go` / dựng cầu stdio và trong tiến trình / chỉ trong tiến trình |
| `golang-anything diff` / `bench` / `fuzz <crate>` | So từng ca / đo thời gian / hạt mới |
| `golang-anything gate <crate>` | Định nghĩa của xong |
| `golang-anything enable` / `disable <crate>` | Chuyển nơi gọi sang Go, hoặc hoàn nguyên từng byte |
| `golang-anything shadow` / `shadow-report <crate>` | Chạy hai bên trước khi chuyển, trả lời của mã gốc, ghi khác biệt |
| `golang-anything promote --unit U [--revert] <repo>` | Điểm vào cho phương thức thực thể không trạng thái (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + thẻ / `PORT-MAP.md` / tạo lại ràng buộc / đóng gói |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Ghi và phát lại cả chương trình; tiếp quản điểm vào |
| `golang-anything go <repo> -- <workload>` | Chọn → cầu → ghi → giao cổng → build, so, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Tự kiểm qua wrapper thật / sản phẩm wasm / xoá đầu ra build |
| `golang-anything setup` / `doctor` / `mcp` | Đăng ký với agent / kiểm môi trường / máy chủ MCP |

Cột `Last diff` và `Built` của `map` đọc thứ **máy này** để lại: chạy lại `map` sau `diff`/`build` làm bẩn hai tệp đã commit; bản clone sạch đọc `not run` và `no`.

Đầy đủ tham số: `golang-anything --help`. So với [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **26 lệnh thượng nguồn đều khớp**, thêm **6 lệnh của chúng tôi**.

## Security and privacy

`record` **chạy mã thật của bản gốc**. Hãy làm việc trên bản sao và trỏ dịch vụ vào cơ sở dữ liệu thử. `record` và `app record` chỉ ghi dưới `<repo>/<crate>/`; `clean` xoá chúng.

golang-anything chạy trên máy bạn: CLI và máy chủ MCP không gửi mã, bản ghi hay kết quả đi đâu, không thu telemetry và không cần tài khoản. Chỉ những gì bạn hoặc agent chạy mới ra mạng.

## More

- [docs/manual.md](../manual.md): sổ tay — vòng đời một đơn vị, tiếp quản, cả ứng dụng, hiệu năng, giao hàng, agent, cạm bẫy.
- [docs/rounds.md](../rounds.md): nhật ký phát triển, cũ đến mới.
- [RECORD.md](../../RECORD.md): đã sửa gì và tìm ra thế nào.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (số hiệu năng chỉ ở đó).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, xem [LICENSE](../../LICENSE). Cổng và mã sinh ra trong kho của bạn là của bạn.

## Community

Câu hỏi và ý tưởng ở [issues](https://github.com/XiaoBinGan/golang-anything/issues). Để bắt đầu, đọc một vòng trong [docs/rounds.md](../rounds.md) gần với việc bạn đang làm.
