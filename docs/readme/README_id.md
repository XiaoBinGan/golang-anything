<h1 align="center">golang-anything</h1>

<p align="center"><b>Porting basis kode ke Go sepotong demi sepotong, setiap langkah diperiksa terhadap apa yang benar-benar dilakukan kode aslinya. Gratis dan open source, berjalan di mesin Anda, tanpa akun.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Sepuluh bahasa · sebelas port dari repositori nyata hijau di <code>gate</code> · setiap langkah punya perintah yang bisa diulang (dibaca 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · **Bahasa Indonesia**</sub>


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

<p align="center"><sub>Tiga perintah pada crate contoh: sebuah port selesai ketika jawaban kode asli direproduksi, bukan ketika ia terkompilasi.</sub></p>

> Tidak ada penerjemah di dalam golang-anything. Kode Go ditulis oleh agen koding Anda. golang-anything merekam apa yang dilakukan kode asli, memutar ulang setiap kasus terekam terhadap port, dan baru menyebutnya selesai ketika semuanya cocok. [Dokumentasi](../install.md)
>
> Ini adalah **proyek kedua** dari [rust-anything](https://github.com/erkamyaman/rust-anything): metode yang sama — rekam perilaku, buktikan port — dengan Go sebagai target. Di tempat Go tidak punya padanan, jawabannya sendiri. [PARITY.md](../../PARITY.md)

**Daftar isi:** [Mengapa](#why) · [Instalasi](#install) · [Coba](#try-it) · [Hasil](#results) · [Cara kerjanya](#how-it-works) · [Bahasa](#languages) · [Yang bisa dilakukan port ini dan port Rust tidak](#this-port-does-what-the-rust-one-cannot) · [Perintah](#commands) · [Keamanan dan privasi](#security-and-privacy) · [Lainnya](#more) · [Lisensi](#license) · [Komunitas](#community)

## Why

Agen koding membuat penulisan ulang jadi murah. Yang sulit adalah pertanyaan sesudahnya: apakah versi Go itu barang yang sama? Keluaran sama, galat sama, kasus batas sama.

- **Selesai itu perilaku, bukan tes Anda.** `gate` lulus hanya bila empat hal berlaku: setiap kasus cocok, setiap ekspor punya minimal satu kasus, setiap jalur lempar punya kasus yang gagal, dan setiap ekspor yang ditinggal di kode asli membawa alasan.
- **Satu unit setiap kali.** Pemanggil tetap memakai API yang sama, sisanya tidak bergerak, dan `disable` mengembalikan byte demi byte.
- **Aplikasi utuh juga.** Pintu depan Go memegang titik masuk dan meneruskan yang belum diporting ke kode asli: program berjalan di setiap langkah.
- **Berjalan di mesin Anda.** Tanpa telemetri, tanpa akun; `analyze` tidak butuh model dan tidak memakan token.
- **Diperiksa pada kode orang lain.** Pester 13/13, click 28/28 dan 31/31, commons-lang 10/10 dan 6/6, Newtonsoft.Json 16/16 dan 17/17, rack 35/35 dan 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # menulis konfigurasi MCP agen yang terpasang; codex mencetak TOML
golang-anything doctor     # memeriksa runtime yang dibutuhkan kode asli, dengan perbaikannya
```

Instalasi, sembilan pemeriksaan `doctor`, pendaftaran ke agen, penghapusan dan pembaruan: [docs/install.md](../install.md).
**Setiap perintah, argumennya dan jebakannya: [docs/manual.md](../manual.md).**

## Try it

Tempelkan ini sekali ke agen Anda:

```text
Pasang golang-anything dengan `go install github.com/XiaoBinGan/golang-anything@latest`, jalankan `golang-anything setup`,
lalu `golang-anything analyze .`, pilih satu unit, `record` → `scaffold` → isi port.go → `gate`,
dan lakukan `enable` hanya setelah gate lulus.
```

Atau manual:

```sh
golang-anything analyze testdata/sample                    # rencana terurut: unit, ekspor, kesiapan, risiko
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # definisi selesai
```

`go` menjalankan “pilih unit terpanas → jembatan → rekam → serahkan port ke agen → build, banding, gate” dalam satu perintah dan **hanya mencetak langkah berikutnya**; portnya tidak ditulis untuk Anda.

## Results

Kode orang lain melalui seluruh rantai (`record` → port tulisan tangan → `gate`). Setiap baris menautkan ke eksekusi beserta tanggal, perintah dan semantik yang harus ditiru: [docs/real-projects.md](../real-projects.md).

| Proyek | Yang diporting | Perilaku | Semantik yang ditiru |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` PowerShell | 13/13 | `foreach ($x in "abc")` beriterasi **sekali**; `$true -eq "a b  c"` benar |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | prefiks dua karakter; kolom lebar **0** tetap muncul |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` bisa **null**: `negate(null)` bernilai null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` adalah cast **16 bit tanpa tanda**: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` memberi **`nil`** bila hanya satu unsur |
| [escape-string-regexp](../real-projects.md) | ekspor default | 10/10 | `-` harus ditulis `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | garis miring terbalik di akhir menjadi **byte NUL sebanyak yang sama**: `"x\" → "x\0"` |

Portabilitas repositori yang sama (angka `analyze`, bukan jumlah port): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` punya **0 unit** (satu berkas UMD tanpa ekspor ESM).

Panggilan antar bahasa benar-benar jalan:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Selesai itu perilaku.** `record` menjalankan kode asli pada masukan yang dihasilkan dan yang diberikan, lalu menyimpan ke `cases.jsonl` apa yang setiap panggilan kembalikan, lemparkan dan cetak. `gate` menuntut empat hal; `check` adalah jalan lain: memutar kasus melalui **pembungkus sungguhan** (`index.cjs`, `portctl`), bukan pengganti milik `diff`.

**Yang tidak dilakukannya:** `gate` tidak menjalankan tes Anda dan tidak menjalankan gofmt/vet — itu `make check` repositori ini sendiri.

**Satu unit setiap kali.** `analyze` hanya melaporkan; `go` melakukan pilih → scaffold → rekam → jembatan → build lalu **hanya mencetak langkah berikutnya**; `gate` Anda jalankan sendiri, dan `enable` hanya setelah semua cocok. `disable` mengembalikan byte demi byte.

**Tiga jembatan, yang cepat tanpa cgo.** Proses stdio berumur panjang, jembatan `c-shared` dalam proses (`fast`), dan `wasm`. Empat tahap terukur: JSON dua arah 1,4–2,0 µs → argumen terpisah 0,73 µs → masukan satu string 0,21–0,23 µs → **panggilan bertipe berkelompok 0,051 µs**. Dan separuh lainnya, dikatakan jelas: **panggilan tunggal sekitar 3x lebih lambat daripada rust-anything** (0,215 versus 0,073 µs, struktural); hanya bentuk **berkelompok** yang turun di bawahnya.

**Aplikasi utuh: CLI dan server.** `app record` merekam seluruh proses (kode keluar, stdout, stderr, berkas yang ditulis) atau dengan `--http` merekam jawaban server; `front-door new` membuat biner yang mengambil alih titik masuk, `wire` memindahkan satu permintaan sekali, `lift` meninggalkan program Go murni ketika laju fallback nol.

**Kode asli terus berubah?** `fuzz` mencari dengan benih baru apa yang terlewat oleh rekaman; `refresh` membuat ulang binding dan mengatakan apakah byte berubah; `map` mendaftar setiap unit, crate-nya, jumlah kasus dan diff terakhir.

## Languages

**Lima belas bahasa ada di peta jalan**: sepuluh sudah terhubung (parse → record → gate berjalan), lima tata bahasanya sudah ada di dependensi tetapi belum terhubung. Tabel pertama peta jalan, tabel kedua sembilan bahasa yang sudah bisa **mengambil alih** pemanggil — `enable` mengubah kode asli, dan setiap baris tabel itu diperiksa terhadap kode.

| Bahasa | Status | Diperiksa pada |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | repositori nyata `port-rs`, `gate` 328/328; `enable`/`disable` identik byte demi byte |
| Python | Tested | fixture repositori ini; `record` 19 kasus |
| Ruby | Tested | fixture sama; `promote` membuka ulang kelas |
| PHP | Tested | fixture sama; kelas proksi lolos `php -l` |
| Java | Tested | fixture sama; proksi lolos `javac` |
| Kotlin | Tested | fixture sama; termasuk `object`/companion/`@JvmStatic` |
| C# | Tested | fixture sama; proksi lolos `dotnet build` |
| PowerShell | Tested | fixture sama; setelah `enable` `Get-Twice 3` menjawab 7 |
| C | Tested | fixture sama; sweep menjalankannya setiap putaran |
| C++ | Tested | fixture sama; sweep menjalankannya setiap putaran |
| Swift | Planned | tata bahasa ada di dependensi; tiga langkahnya di [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | sama |
| Lua | Planned | sama |
| Bash | Planned | sama |
| Elixir | Planned | sama |

**Verified** = berjalan ujung ke ujung pada kode nyata orang lain; **Tested** = dicakup tes repositori dan sweep sembilan bahasa; **Planned** = tata bahasa sudah ada di `smacker/go-tree-sitter`, ekstraksi ekspor, perekam dan pengambilalihan belum dibuat — **yang belum terhubung tidak masuk tabel di bawah**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Metode sama, enam hal di sisi Go yang tidak dimiliki [rust-anything](https://github.com/erkamyaman/rust-anything):

| Yang kami tambahkan | Mengapa perlu | Bukti |
| --- | --- | --- |
| **Tiga jembatan**: stdio / `c-shared` / wasm | Rust masuk ke proses dengan napi-rs; Go tidak punya padanan, jadi jembatannya sendiri menjadi objek desain | `bridge` menulis proses berumur panjang, `fast` hanya jembatan dalam proses, `wasm` artefak ketiga |
| **Panggilan bertipe berkelompok 0,051 µs** | panggilan tunggal ~3x lebih lambat (0,215 versus 0,073); hanya kelompok yang turun di bawahnya | empat tahap terukur: 1,4–2,0 → 0,73 → 0,21–0,23 → **0,051** ([PERF.md](../../PERF.md)) |
| **`jswire` menjaga yang tidak bisa dibawa JSON** | `-0`, pasangan surrogate UTF-16 dan `undefined` menjadi `0`, teks rusak dan `null` | format kawat membawa `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: metode instans tanpa status pun bisa diporting** | metode pustaka sering metode instans, sedangkan jembatan memindahkan fungsi | Ruby membuka ulang kelas; PHP/Java/Kotlin/C# membuat proksi yang lolos kompilernya; `--revert` identik byte demi byte |
| **`check`: memutar ulang lewat pembungkus sungguhan** | `diff` memakai pengganti; pengganti cocok bukan berarti rantai panggilan nyata cocok | saat port masih kerangka, setiap kasus melaporkan `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: jalankan kedua sisi sebelum beralih** | `enable` adalah meter terakhir yang berisiko | kedua sisi berjalan, jawaban **kode asli** dikembalikan, perbedaan diringkas per fungsi |

Tiga lagi perbedaan bentuk gate: `scaffold` menulis kerangka Go **dengan titik masuk bertipe**, `--test-coverage` memakai tes kode asli untuk menemukan ekspor yang tak tersentuh, dan `analyze` **menolak** closure/Promise/Map/Set/iterator dengan alasan. Enam perintah milik kami (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); status terhadap 26 perintah hulu ada di [PARITY.md](../../PARITY.md).

## Commands

| Perintah | Yang dilakukannya |
| --- | --- |
| `golang-anything analyze <repo>` | Rencana migrasi terurut: unit, ekspor, kesiapan, risiko |
| `golang-anything profile <repo> -- <workload>` | Apa yang panas di bawah beban nyata |
| `golang-anything scaffold --unit U <crate>` | Kerangka crate dan stub `port.go`, dengan titik masuk bertipe |
| `golang-anything record --unit U <crate>` | Merekam apa yang setiap panggilan kembalikan, lemparkan dan cetak (`--inputs` memutar panggilan nyata) |
| `golang-anything bridge` / `build` / `fast <crate>` | Menulis `answer.go` / membangun jembatan stdio dan dalam proses / hanya dalam proses |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Banding per kasus / ukur waktu / benih baru |
| `golang-anything gate <crate>` | Definisi selesai |
| `golang-anything enable` / `disable <crate>` | Beralihkan pemanggil ke Go, atau kembalikan byte demi byte |
| `golang-anything shadow` / `shadow-report <crate>` | Jalankan kedua sisi sebelum beralih, kembalikan jawaban kode asli, catat perbedaan |
| `golang-anything promote --unit U [--revert] <repo>` | Titik masuk untuk metode instans tanpa status (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + kartu / `PORT-MAP.md` / buat ulang binding / paketkan |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Rekam dan putar seluruh program; ambil alih titik masuk |
| `golang-anything go <repo> -- <workload>` | Pilih → jembatan → rekam → serahkan port → build, banding, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Pemeriksaan diri lewat pembungkus nyata / artefak wasm / hapus keluaran build |
| `golang-anything setup` / `doctor` / `mcp` | Daftarkan ke agen / periksa runtime / server MCP |

Kolom `Last diff` dan `Built` pada `map` membaca apa yang **mesin ini** tinggalkan: menjalankan `map` lagi setelah `diff`/`build` membuat dua berkas ter-commit jadi kotor, sedangkan klon bersih membaca `not run` dan `no`.

Argumen lengkap: `golang-anything --help`. Perbandingan dengan [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **26 perintah hulu semuanya selaras**, ditambah **6 milik kami**.

## Security and privacy

`record` menjalankan **kode asli yang sungguhan**. Bekerjalah pada salinan dan arahkan layanan ke basis data uji. `record` dan `app record` hanya menulis di bawah `<repo>/<crate>/`; `clean` menghapusnya.

golang-anything berjalan di mesin Anda: CLI dan server MCP tidak mengirim kode, rekaman, atau hasil ke mana pun, tidak mengumpulkan telemetri dan tidak perlu akun. Yang keluar ke jaringan hanyalah yang Anda atau agen Anda jalankan.

## More

- [docs/manual.md](../manual.md): buku panduan — siklus hidup satu unit, pengambilalihan, aplikasi utuh, kinerja, pengiriman, agen, dan jebakan.
- [docs/rounds.md](../rounds.md): catatan pengembangan, dari terlama ke terbaru.
- [RECORD.md](../../RECORD.md): apa yang diperbaiki dan bagaimana ditemukan.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (angka kinerja hanya di sana).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, lihat [LICENSE](../../LICENSE). Port dan kode yang dihasilkan di repositori Anda adalah milik Anda.

## Community

Pertanyaan dan ide di [issues](https://github.com/XiaoBinGan/golang-anything/issues). Untuk memulai, baca satu putaran di [docs/rounds.md](../rounds.md) yang dekat dengan pekerjaan Anda.
