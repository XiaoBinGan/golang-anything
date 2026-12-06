<h1 align="center">golang-anything</h1>

<p align="center"><b>ย้ายโค้ดไปเป็น Go ทีละส่วน โดยทุกขั้นถูกตรวจกับสิ่งที่โค้ดต้นฉบับทำจริง ฟรีและโอเพนซอร์ส รันบนเครื่องคุณ ไม่ต้องมีบัญชี</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>สิบภาษา · สิบเอ็ดพอร์ตจากรีโปจริงผ่าน <code>gate</code> · ทุกขั้นมีคำสั่งที่รันซ้ำได้ (อ่านเมื่อ 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · **ไทย** · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>สามคำสั่งบน crate ตัวอย่าง: พอร์ตเสร็จเมื่อคำตอบของต้นฉบับถูกทำให้ตรงกัน ไม่ใช่เมื่อคอมไพล์ผ่าน</sub></p>

> ใน golang-anything ไม่มีตัวแปลภาษา Go ถูกเขียนโดยเอเจนต์เขียนโค้ดของคุณ golang-anything บันทึกว่าโค้ดต้นฉบับทำอะไร เล่นเคสที่บันทึกไว้ทั้งหมดซ้ำกับพอร์ต และบอกว่าเสร็จก็ต่อเมื่อทุกเคสตรงกัน [เอกสาร](../install.md)
>
> นี่คือ **โครงการที่สอง** ของ [rust-anything](https://github.com/erkamyaman/rust-anything): วิธีเดียวกัน — บันทึกพฤติกรรม พิสูจน์พอร์ต — โดยมี Go เป็นเป้าหมาย ส่วนที่ Go ไม่มีของเทียบเท่า ก็ตอบด้วยวิธีของตัวเอง [PARITY.md](../../PARITY.md)

**สารบัญ:** [ทำไม](#why) · [ติดตั้ง](#install) · [ลองใช้](#try-it) · [ผลลัพธ์](#results) · [ทำงานอย่างไร](#how-it-works) · [ภาษา](#languages) · [สิ่งที่พอร์ตนี้ทำได้และพอร์ต Rust ทำไม่ได้](#this-port-does-what-the-rust-one-cannot) · [คำสั่ง](#commands) · [ความปลอดภัยและความเป็นส่วนตัว](#security-and-privacy) · [เพิ่มเติม](#more) · [สัญญาอนุญาต](#license) · [ชุมชน](#community)

## Why

เอเจนต์เขียนโค้ดทำให้การเขียนใหม่ถูกลง สิ่งที่ยากคือคำถามถัดมา: เวอร์ชัน Go เป็นสิ่งเดียวกันหรือไม่ ผลลัพธ์เดียวกัน ข้อผิดพลาดเดียวกัน เคสขอบเดียวกัน

- **เสร็จหมายถึงพฤติกรรม ไม่ใช่ชุดทดสอบของคุณ** `gate` ผ่านก็ต่อเมื่อสี่อย่างเป็นจริง: ทุกเคสตรงกัน ทุก export มีอย่างน้อยหนึ่งเคส ทุกเส้นทางที่โยนข้อผิดพลาดมีเคสที่ล้มเหลว และทุก export ที่เก็บไว้ในต้นฉบับมีเหตุผล
- **ทีละหน่วย** ผู้เรียกยังใช้ API เดิม ส่วนที่เหลือไม่ขยับ และ `disable` ย้อนกลับทีละไบต์
- **ทั้งแอปก็ได้** ประตูหน้าด้วย Go ถือจุดเข้า และส่งส่วนที่ยังไม่ย้ายไปยังต้นฉบับ โปรแกรมทำงานได้ทุกขั้น
- **รันบนเครื่องคุณ** ไม่มีเทเลเมทรี ไม่ต้องมีบัญชี `analyze` ไม่ใช้โมเดลและไม่เปลืองโทเคน
- **ตรวจบนโค้ดที่คนอื่นเขียน** Pester 13/13, click 28/28 และ 31/31, commons-lang 10/10 และ 6/6, Newtonsoft.Json 16/16 และ 17/17, rack 35/35 และ 30/30, escape-string-regexp 10/10, symfony/console 29/29

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # เขียนการตั้งค่า MCP ของเอเจนต์ที่ติดตั้งไว้; codex พิมพ์ TOML ให้วางเอง
golang-anything doctor     # ตรวจรันไทม์ที่ต้นฉบับต้องใช้ พร้อมวิธีแก้ของแต่ละข้อ
```

การติดตั้ง การตรวจเก้าข้อของ `doctor` การติดตั้งให้เอเจนต์ การถอนและการอัปเกรด: [docs/install.md](../install.md)
**ทุกคำสั่ง อาร์กิวเมนต์ และกับดัก: [docs/manual.md](../manual.md)**

## Try it

วางข้อความนี้ให้เอเจนต์ครั้งเดียว:

```text
ติดตั้ง golang-anything ด้วย `go install github.com/XiaoBinGan/golang-anything@latest` แล้วรัน `golang-anything setup`
จากนั้น `golang-anything analyze .` เลือกหนึ่งหน่วย `record` → `scaffold` → เติม port.go → `gate`
และทำ `enable` ก็ต่อเมื่อ gate ผ่านแล้ว
```

หรือทำเอง:

```sh
golang-anything analyze testdata/sample                    # แผนที่เรียงตามลำดับ: หน่วย, export, ความพร้อม, ความเสี่ยง
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # นิยามของคำว่าเสร็จ
```

`go` ทำ «เลือกหน่วยที่ร้อนที่สุด → บริดจ์ → บันทึก → ส่งพอร์ตให้เอเจนต์ → บิลด์, เทียบ, gate» ในคำสั่งเดียว และ **พิมพ์แค่ขั้นถัดไป** ไม่ได้เขียนพอร์ตให้

## Results

โค้ดของคนอื่นผ่านทั้งสาย (`record` → พอร์ตที่เขียนเอง → `gate`) ทุกแถวลิงก์ไปยังการรันพร้อมวันที่ คำสั่ง และความหมายที่ต้องทำให้ตรง: [docs/real-projects.md](../real-projects.md)

| โครงการ | สิ่งที่ย้าย | พฤติกรรม | ความหมายที่ต้องตรง |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` ของ PowerShell | 13/13 | `foreach ($x in "abc")` วน **ครั้งเดียว**; `$true -eq "a b  c"` เป็นจริง |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | คำนำหน้าสองอักขระ; คอลัมน์กว้าง **0** ก็ยังปรากฏ |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` เป็น **null** ได้: `negate(null)` เป็น null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` เป็นการแปลง **16 บิตไม่มีเครื่องหมาย**: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` ให้ **`nil`** เมื่อมีองค์ประกอบเดียว |
| [escape-string-regexp](../real-projects.md) | export ค่าเริ่มต้น | 10/10 | `-` ต้องเขียนเป็น `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | แบ็กสแลชท้ายกลายเป็น **ไบต์ NUL จำนวนเท่ากัน**: `"x\" → "x\0"` |

ความสามารถในการย้ายของรีโปเดียวกัน (`analyze` ไม่ใช่จำนวนพอร์ต): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57 `lodash` มี **0 หน่วย** (ไฟล์ UMD เดียว ไม่มี export แบบ ESM)

การเรียกข้ามภาษาทำงานจริง:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**เสร็จหมายถึงพฤติกรรม** `record` รันต้นฉบับบนอินพุตที่สร้างขึ้นและที่ให้ไว้ แล้วเก็บสิ่งที่แต่ละครั้งคืนค่า โยน และพิมพ์ ลงใน `cases.jsonl` `gate` ต้องการสี่อย่าง; `check` เป็นอีกเส้นทาง เล่นเคสผ่าน **wrapper จริง** (`index.cjs`, `portctl`) ไม่ใช่ตัวแทนของ `diff`

**สิ่งที่ไม่ทำ:** `gate` ไม่รันชุดทดสอบของคุณ และไม่รัน gofmt/vet — นั่นคือ `make check` ของรีโปนี้เอง

**ทีละหน่วย** `analyze` แค่รายงาน; `go` ทำ เลือก → scaffold → บันทึก → บริดจ์ → บิลด์ แล้ว **พิมพ์แค่ขั้นถัดไป**; `gate` คุณรันเอง และ `enable` เมื่อทุกเคสตรงกัน `disable` ย้อนกลับทีละไบต์

**สามบริดจ์ ตัวเร็วไม่มี cgo** โปรเซส stdio ที่อยู่ยาว บริดจ์ `c-shared` ในโปรเซส (`fast`) และ `wasm` สี่ขั้นที่วัดได้: JSON สองทาง 1.4–2.0 µs → แยกอาร์กิวเมนต์ 0.73 µs → อินพุตสตริงเดียว 0.21–0.23 µs → **เรียกแบบมีชนิดเป็นชุด 0.051 µs** และอีกครึ่งที่ต้องบอกให้ชัด: **การเรียกเดี่ยวช้ากว่า rust-anything ราว 3 เท่า** (0.215 เทียบ 0.073 µs เป็นเชิงโครงสร้าง) มีแต่แบบ **เป็นชุด** ที่ลงไปต่ำกว่านั้น

**ทั้งแอป: CLI และเซิร์ฟเวอร์** `app record` บันทึกทั้งโปรเซส (รหัสออก, stdout, stderr, ไฟล์ที่เขียน) หรือด้วย `--http` บันทึกคำตอบของเซิร์ฟเวอร์; `front-door new` สร้างไบนารีที่รับช่วงจุดเข้า, `wire` ย้ายทีละคำขอ, `lift` เหลือโปรแกรม Go ล้วนเมื่ออัตราการตกกลับเป็นศูนย์

**ต้นฉบับยังเปลี่ยนอยู่?** `fuzz` หาด้วยเมล็ดใหม่ในสิ่งบันทึกที่พลาดไป; `refresh` สร้างไบนดิ้งใหม่และบอกว่าไบต์เปลี่ยนหรือไม่; `map` แสดงทุกหน่วย crate ของมัน จำนวนเคส และ diff ล่าสุด

## Languages

**สิบห้าภาษีอยู่ในโรดแมป**: สิบเชื่อมต่อแล้ว (parse → record → gate ทำงาน), ห้ามีไวยากรณ์อยู่ในดีเพนเดนซีแต่ยังไม่เชื่อม ตารางแรกคือโรดแมป ตารางที่สองคือเก้าภาษาที่ **รับช่วงผู้เรียก** ได้แล้ว — `enable` แก้ต้นฉบับ และทุกแถวของตารางนั้นถูกตรวจกับโค้ด

| ภาษา | สถานะ | ตรวจบนอะไร |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | รีโปจริง `port-rs`, `gate` 328/328; `enable`/`disable` เหมือนกันทุกไบต์ |
| Python | Tested | fixture ของรีโป; `record` 19 เคส |
| Ruby | Tested | fixture เดียวกัน; `promote` เปิดคลาสใหม่ |
| PHP | Tested | fixture เดียวกัน; คลาสตัวแทนผ่าน `php -l` |
| Java | Tested | fixture เดียวกัน; ตัวแทนผ่าน `javac` |
| Kotlin | Tested | fixture เดียวกัน; รวม `object`/companion/`@JvmStatic` |
| C# | Tested | fixture เดียวกัน; ตัวแทนผ่าน `dotnet build` |
| PowerShell | Tested | fixture เดียวกัน; หลัง `enable` `Get-Twice 3` ตอบ 7 |
| C | Tested | fixture เดียวกัน; sweep รันทุกรอบ |
| C++ | Tested | fixture เดียวกัน; sweep รันทุกรอบ |
| Swift | Planned | ไวยากรณ์อยู่ในดีเพนเดนซี; สามขั้นอยู่ที่ [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | เช่นเดียวกัน |
| Lua | Planned | เช่นเดียวกัน |
| Bash | Planned | เช่นเดียวกัน |
| Elixir | Planned | เช่นเดียวกัน |

**Verified** = รันครบสายบนโค้ดจริงของคนอื่น; **Tested** = ชุดทดสอบของรีโปและ sweep เก้าภาษาครอบ; **Planned** = ไวยากรณ์อยู่ใน `smacker/go-tree-sitter` แต่การดึง export ตัวบันทึก และการรับช่วงยังไม่ได้ทำ — **ยังไม่เชื่อมก็ไม่เขียนลงตารางข้างล่าง** [docs/enable.md](../enable.md), [docs/python.md](../python.md)

## This port does what the Rust one cannot

วิธีเดียวกัน แต่ฝั่ง Go มีหกอย่างที่ [rust-anything](https://github.com/erkamyaman/rust-anything) ไม่มี:

| สิ่งที่เพิ่ม | ทำไมต้องมี | หลักฐาน |
| --- | --- | --- |
| **สามบริดจ์**: stdio / `c-shared` / wasm | Rust เข้าโปรเซสด้วย napi-rs; Go ไม่มีของเทียบเท่า บริดจ์จึงกลายเป็นสิ่งที่ต้องออกแบบเอง | `bridge` เขียนโปรเซสที่อยู่ยาว, `fast` บิลด์เฉพาะบริดจ์ในโปรเซส, `wasm` ผลผลิตที่สาม |
| **เรียกแบบมีชนิดเป็นชุด 0.051 µs** | เรียกเดี่ยวช้ากว่า ~3 เท่า (0.215 เทียบ 0.073); มีแต่แบบชุดที่ลงไปต่ำกว่า | สี่ขั้นที่วัดได้: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051** ([PERF.md](../../PERF.md)) |
| **`jswire` เก็บสิ่งที่ JSON พาไม่ได้** | `-0`, คู่ surrogate UTF-16 และ `undefined` กลายเป็น `0`, ตัวอักษรเพี้ยน และ `null` ใน JSON | รูปแบบส่งมี `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: เมธอดอินสแตนซ์ที่ไม่ถือสถานะก็ย้ายได้** | เมธอดของไลบรารีมักเป็นอินสแตนซ์ แต่บริดจ์ย้ายได้แต่ฟังก์ชัน | Ruby เปิดคลาสใหม่; PHP/Java/Kotlin/C# สร้างตัวแทนที่ผ่านคอมไพเลอร์ของตัวเอง; `--revert` เหมือนทุกไบต์ |
| **`check`: เล่นซ้ำผ่าน wrapper จริง** | `diff` ใช้ตัวแทน; ตัวแทนตรงไม่เท่ากับสายเรียกจริงตรง | ตอนพอร์ตยังเป็นโครง ทุกเคสจะบอก `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: รันทั้งสองข้างก่อนสลับ** | `enable` คือเมตรสุดท้ายที่มีความเสี่ยง | ทั้งสองข้างรัน คำตอบของ **ต้นฉบับ** ถูกคืนกลับ และความต่างถูกรวบตามฟังก์ชัน |

อีกสามข้อเป็นเรื่องรูปร่างของ gate: `scaffold` เขียนโครง Go **ที่มีจุดเข้าแบบมีชนิด**, `--test-coverage` ใช้ชุดทดสอบของต้นฉบับหา export ที่ไม่มีใครแตะ และ `analyze` **ปฏิเสธ** closure/Promise/Map/Set/iterator พร้อมเหตุผล หกคำสั่งเป็นของเรา (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`) สถานะเทียบกับ 26 คำสั่งต้นน้ำอยู่ที่ [PARITY.md](../../PARITY.md)

## Commands

| คำสั่ง | ทำอะไร |
| --- | --- |
| `golang-anything analyze <repo>` | แผนย้ายที่เรียงลำดับ: หน่วย, export, ความพร้อม, ความเสี่ยง |
| `golang-anything profile <repo> -- <workload>` | อะไรที่ร้อนภายใต้โหลดจริง |
| `golang-anything scaffold --unit U <crate>` | โครง crate และสตับ `port.go` พร้อมจุดเข้าแบบมีชนิด |
| `golang-anything record --unit U <crate>` | บันทึกสิ่งที่แต่ละครั้งคืนค่า โยน และพิมพ์ (`--inputs` เล่นการเรียกจริง) |
| `golang-anything bridge` / `build` / `fast <crate>` | เขียน `answer.go` / บิลด์บริดจ์ stdio และในโปรเซส / เฉพาะในโปรเซส |
| `golang-anything diff` / `bench` / `fuzz <crate>` | เทียบทีละเคส / จับเวลา / เมล็ดใหม่ |
| `golang-anything gate <crate>` | นิยามของคำว่าเสร็จ |
| `golang-anything enable` / `disable <crate>` | สลับผู้เรียกไปที่ Go หรือย้อนกลับทีละไบต์ |
| `golang-anything shadow` / `shadow-report <crate>` | รันสองข้างก่อนสลับ คืนคำตอบของต้นฉบับ บันทึกความต่าง |
| `golang-anything promote --unit U [--revert] <repo>` | จุดเข้าของเมธอดอินสแตนซ์ที่ไม่ถือสถานะ (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + การ์ด / `PORT-MAP.md` / สร้างไบนดิ้งใหม่ / จัดแพ็กเกจ |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | บันทึกและเล่นทั้งโปรแกรม; รับช่วงจุดเข้า |
| `golang-anything go <repo> -- <workload>` | เลือก → บริดจ์ → บันทึก → ส่งพอร์ต → บิลด์, เทียบ, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | ตรวจตัวเองผ่าน wrapper จริง / ผลผลิต wasm / ลบผลบิลด์ |
| `golang-anything setup` / `doctor` / `mcp` | ลงทะเบียนกับเอเจนต์ / ตรวจรันไทม์ / เซิร์ฟเวอร์ MCP |

คอลัมน์ `Last diff` และ `Built` ของ `map` อ่านสิ่งที่ **เครื่องนี้** ทิ้งไว้ การรัน `map` ซ้ำหลัง `diff`/`build` จะทำให้สองไฟล์ที่คอมมิตไว้สกปรก ส่วนโคลนสะอาดจะอ่าน `not run` และ `no`

อาร์กิวเมนต์ทั้งหมด: `golang-anything --help` เทียบกับ [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **คำสั่งต้นน้ำทั้ง 26 ตรงกันทั้งหมด** บวก **6 คำสั่งของเรา**

## Security and privacy

`record` **รันโค้ดจริงของต้นฉบับ** ทำงานบนสำเนา และชี้เซอร์วิสไปที่ฐานข้อมูลทดสอบ `record` และ `app record` เขียนเฉพาะใต้ `<repo>/<crate>/` และ `clean` ลบทิ้ง

golang-anything รันบนเครื่องคุณ: CLI และเซิร์ฟเวอร์ MCP ไม่ส่งโค้ด การบันทึก หรือผลลัพธ์ไปที่ใด ไม่เก็บเทเลเมทรี และไม่ต้องมีบัญชี สิ่งที่ออกเครือข่ายคือสิ่งที่คุณหรือเอเจนต์รัน

## More

- [docs/manual.md](../manual.md): คู่มือ — วงจรชีวิตของหนึ่งหน่วย การรับช่วง ทั้งแอป ประสิทธิภาพ การส่งมอบ เอเจนต์ และกับดัก
- [docs/rounds.md](../rounds.md): บันทึกการพัฒนา จากเก่าไปใหม่
- [RECORD.md](../../RECORD.md): แก้อะไรและพบได้อย่างไร
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (ตัวเลขประสิทธิภาพอยู่ที่นั่นเท่านั้น)
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md)
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md)

## License

MIT ดู [LICENSE](../../LICENSE) พอร์ตและโค้ดที่สร้างในรีโปของคุณเป็นของคุณ

## Community

คำถามและไอเดียที่ [issues](https://github.com/XiaoBinGan/golang-anything/issues) เริ่มต้นด้วยการอ่านหนึ่งรอบใน [docs/rounds.md](../rounds.md) ที่ใกล้กับสิ่งที่คุณกำลังทำ
