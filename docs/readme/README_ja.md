<h1 align="center">golang-anything</h1>

<p align="center"><b>コードをひと塊ずつ Go へ移植し、その各段階を「元のコードが実際にどう振る舞うか」で検証します。無料・オープンソース、あなたのマシンで動き、アカウント不要。</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>10 言語 · 実在のリポジトリから 11 個のポートが <code>gate</code> 緑 · どの段階にも再実行できるコマンドがある（2026-12-05 時点）</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · **日本語** · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>サンプルの crate でこの 3 つを実行：ポートの「完了」は元の答えを再現できたことであり、コンパイルが通ったことではありません。</sub></p>

> golang-anything の中に翻訳器はありません。Go を書くのはあなたのコーディングエージェントです。golang-anything は元のコードの振る舞いを記録し、記録した全ケースをポートに対して再生し、すべて一致したときだけ「完了」と言います。[ドキュメント](../install.md)
>
> これは [rust-anything](https://github.com/erkamyaman/rust-anything) の**第二プロジェクト**です。同じ方法（振る舞いを記録し、ポートを証明する）で、対象言語が Go。Go に対応物がない部分は独自の答えを持っています（[このポートが Rust 版にできないこと](#this-port-does-what-the-rust-one-cannot)）。[PARITY.md](../../PARITY.md)

**目次：** [なぜ](#why) · [インストール](#install) · [はじめかた](#try-it) · [結果](#results) · [仕組み](#how-it-works) · [言語](#languages) · [このポートが Rust 版にできないこと](#this-port-does-what-the-rust-one-cannot) · [コマンド](#commands) · [安全性とプライバシー](#security-and-privacy) · [さらに](#more) · [ライセンス](#license) · [コミュニティ](#community)

## Why

コーディングエージェントのおかげで「書き直す」ことは安くなりました。難しいのはその次の問いです。Go 版は同じものなのか。同じ出力、同じエラー、同じ境界条件か。

- **完了は振る舞いで決まる。あなたのテストではない。** `gate` は四つが揃ったときだけ通ります。全ケース一致、各エクスポートに最低 1 ケース、各 throw 経路に失敗するケース、元に残したエクスポートには理由。
- **一度に一ユニット。** 呼び出し側の API はそのまま、残りのコードはそのまま、`disable` はバイト単位で戻します。
- **アプリ全体も。** Go のフロントドアが入口を持ち、未移植の要求は元のコードへ。どの段階でもアプリは動きます。
- **あなたのマシンで動く。** テレメトリなし、アカウント不要。`analyze` はモデルを使わずトークンも消費しません。
- **他人が書いた実コードで検証済み。** Pester 13/13、click 28/28 と 31/31、commons-lang 10/10 と 6/6、Newtonsoft.Json 16/16 と 17/17、rack 35/35 と 30/30、escape-string-regexp 10/10、symfony/console 29/29。

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # 入れているエージェントの MCP 設定を書く（codex は TOML を表示）
golang-anything doctor     # 元のコードが必要とするランタイムを点検し、直し方を出す
```

インストール、`doctor` の 9 項目、エージェントへの登録、削除と更新：[docs/install.md](../install.md)。
**各コマンドの引数と落とし穴：[docs/manual.md](../manual.md)。**

## Try it

エージェントに一度だけこれを渡します。

```text
`go install github.com/XiaoBinGan/golang-anything@latest` で入れ、`golang-anything setup` を実行し、
`golang-anything analyze .` でユニットを一つ選び、`record` → `scaffold` → port.go を書く → `gate`。
gate が通るまで `enable` しないこと。
```

手でやる場合：

```sh
golang-anything analyze testdata/sample                    # 優先順位付きの計画
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # 完了の定義
```

`go` は「一番熱いユニットを選ぶ → ブリッジ → 記録 → ポートをエージェントへ → ビルド・差分・gate」を一度に実行し、**次の一手だけ**を表示します。ポートは書きません。

## Results

他人が書いた実コードを、鎖の全体（`record` → 手書きポート → `gate`）に通した結果です。各行は日付・コマンド・一致させた意味論へのリンク：[docs/real-projects.md](../real-projects.md)。

| プロジェクト | 移植したもの | 振る舞い | 一致させた意味論 |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | PowerShell の `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")` は**一度だけ**反復；`$true -eq "a b  c"` は真 |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28、31/31 | 2 文字プレフィックス；幅 **0** の列も結果に出る |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10、6/6 | `Boolean` は **null** になりうる：`negate(null)` は null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16、17/17 | `(char)` は **16 ビット符号なし**への変換：`-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35、30/30 | `split('=', 2)` の要素が 1 つなら値は **`nil`** |
| [escape-string-regexp](../real-projects.md) | デフォルトエクスポート | 10/10 | `-` は `\x2d` と書く必要がある |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | 末尾のバックスラッシュは**同数の NUL バイト**に：`"x\" → "x\0"` |

同じリポジトリの**移植可能性**（`analyze` の数、ポート数ではない）：commons-lang 1947/1947、Pester 616/616、date-fns 414/591、okio 2066/2155、Newtonsoft.Json 282/285、symfony/console 163/546、rack 65/77、flask 56/57。`lodash` は **0 ユニット**（UMD 単一ファイルで ESM エクスポートなし）。

言語をまたいだ呼び出しは本当に動きます。

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**完了は振る舞いで決まる。あなたのテストではない。** `record` は生成した入力と与えた入力で元のコードを走らせ、各呼び出しの戻り値・例外・出力を `cases.jsonl` に保存します。`gate` は四つを要求します。`check` は別の道で、`diff` の代役ではなく**本物のラッパー**（`index.cjs`、`portctl`）を通してケースを再生します。

**やらないこと：** `gate` はあなたのテストを走らせず、gofmt/vet も走らせません。それはこのリポジトリ自身の `make check` です。

**一度に一ユニット。** `analyze` は報告だけ。`go` は選択 → scaffold → 記録 → ブリッジ → ビルドまでをやり、**次の一手だけ**を表示します。`gate` は自分で走らせ、全一致してから `enable`。`disable` はバイト単位で戻します。

**ブリッジは三種、速いものは cgo なし。** 常駐 stdio プロセス、`c-shared` のプロセス内ブリッジ（`fast`）、`wasm`。実測四段階：JSON 双方向 1.4–2.0 µs → 引数分離 0.73 µs → 単一文字列 0.21–0.23 µs → **バッチの型付き直呼び 0.051 µs**。正直に言うと、**単発呼び出しは rust-anything より約 3 倍遅い**（0.215 対 napi の 0.073、構造的）。**バッチ**だけがそれを下回ります。

**アプリ全体：CLI とサーバー。** `app record` はプロセス全体（終了コード、stdout、stderr、書いたファイル）を、`--http` はサーバーの応答を記録します。`front-door new` が入口を生成し、`wire` が一つずつ要求を移し、`lift` がフォールバック率ゼロで純 Go のプログラムを残します。

**元のコードが変わり続ける？** `fuzz` は新しい種で記録外の相違を探し、`refresh` はバインディングを再生成してバイトが変わったかを言い、`map` は全ユニット・crate・ケース数・前回の diff を一覧します。

## Languages

**このツールのロードマップには 15 言語**：10 言語は配線済み（parse → record → gate が動く）、5 言語は文法が依存に入っているが未配線。最初の表がロードマップ、二番目が**呼び出し側を引き継げる** 9 言語です（`enable` は元のコードを編集するので、その表の各行はコードと照合されます）。

| 言語 | 状態 | 検証の対象 |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | 実リポジトリ `port-rs`、`gate` 328/328、`enable`/`disable` バイト一致 |
| Python | Tested | このリポジトリの fixture；`record` 19 例 |
| Ruby | Tested | 同 fixture；`promote` がクラスを開き直す |
| PHP | Tested | 同 fixture；代理クラスが `php -l` を通る |
| Java | Tested | 同 fixture；代理が `javac` を通る |
| Kotlin | Tested | 同 fixture；`object`/companion/`@JvmStatic` を含む |
| C# | Tested | 同 fixture；代理が `dotnet build` を通る |
| PowerShell | Tested | 同 fixture；`enable` 後 `Get-Twice 3` は 7 |
| C | Tested | 同 fixture；sweep が毎回通す |
| C++ | Tested | 同 fixture；sweep が毎回通す |
| Swift | Planned | 文法は依存内；配線の 3 手順は [ROADMAP](../../ROADMAP.md) 第 6 節 |
| Scala | Planned | 同上 |
| Lua | Planned | 同上 |
| Bash | Planned | 同上 |
| Elixir | Planned | 同上 |

**Verified** = 他人の実コードで端から端まで通した；**Tested** = このリポジトリのテストと 9 言語 sweep が覆う；**Planned** = 文法は `smacker/go-tree-sitter` にあるが、エクスポート抽出・記録器・引き継ぎは未実装（**配線前に下の表へは書かない**）。各言語のブロックと制限は [docs/enable.md](../enable.md)、動的言語のポートの半分が「元の言語のエラーを再現する」理由は [docs/python.md](../python.md)。

## This port does what the Rust one cannot

同じ方法で、Go 側にしかないものが六つあります（[rust-anything](https://github.com/erkamyaman/rust-anything) にはありません）。

| 追加したもの | なぜ必要か | 根拠 |
| --- | --- | --- |
| **三つのブリッジ**：stdio / `c-shared` / wasm | Rust は napi-rs でプロセスに入る。Go に対応物がないので、ブリッジ自体が設計対象になった | `bridge` は常駐プロセス、`fast` はプロセス内のみ、`wasm` は第三の成果物 |
| **バッチ型付き直呼び 0.051 µs** | 単発は約 3 倍遅い（0.215 対 0.073）。下回れるのはバッチだけ | 実測四段階：1.4–2.0 → 0.73 → 0.21–0.23 → **0.051**（[PERF.md](../../PERF.md)） |
| **`jswire` が JSON で表せない意味を保つ** | `-0`、UTF-16 サロゲート対、`undefined` は JSON で `0`・文字化け・`null` になる | ワイヤ形式は `{"$number":"-0"}`、`{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`：状態を持たないインスタンスメソッドも移植できる** | ライブラリのメソッドは多くがインスタンスメソッドで、ブリッジは関数しか運べない | Ruby はクラスを開き直し、PHP/Java/Kotlin/C# は代理を生成して各コンパイラを通す。`--revert` はバイト一致 |
| **`check`：本物のラッパーで再生** | `diff` は代役を使う。代役の一致は実呼び出しの一致ではない | 足場の間は 1 ケースごとに `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`：切り替える前に両方を走らせる** | `enable` は最後の一メートルの危険 | 両方を走らせ、**元のコード**の答えを返し、差分を関数ごとに要約 |

さらに三つはゲートの形の違い：`scaffold` は**型付き入口**を持つ Go の雛形を書き、`--test-coverage` は元のテストで誰も触らないエクスポートを見つけ、`analyze` はクロージャ/Promise/Map/Set/イテレータを**理由付きで断ります**。自前のコマンドは六つ（`check` `fast` `scaffold` `shadow-report` `wasm` `promote`）。上流 26 コマンドとの対応は [PARITY.md](../../PARITY.md)。

## Commands

| コマンド | すること |
| --- | --- |
| `golang-anything analyze <repo>` | 優先順位付きの移植計画：ユニット、エクスポート、移植可能性、リスク |
| `golang-anything profile <repo> -- <workload>` | 実際の負荷で熱い関数はどれか |
| `golang-anything scaffold --unit U <crate>` | crate の骨組みと `port.go` の雛形（型付き入口つき） |
| `golang-anything record --unit U <crate>` | 各呼び出しの戻り値・例外・出力を記録（`--inputs` で実呼び出しを再生） |
| `golang-anything bridge` / `build` / `fast <crate>` | `answer.go` を書く／stdio とプロセス内のブリッジを建てる／プロセス内のみ |
| `golang-anything diff` / `bench` / `fuzz <crate>` | ケースごとの比較／時間計測／新しい種 |
| `golang-anything gate <crate>` | 完了の定義 |
| `golang-anything enable` / `disable <crate>` | 呼び出し側を Go へ、またはバイト単位で戻す |
| `golang-anything shadow` / `shadow-report <crate>` | 切る前に両方を走らせ、元の答えを返し、差分を記録 |
| `golang-anything promote --unit U [--revert] <repo>` | 状態を持たないインスタンスメソッドの入口（Ruby/PHP/Java/Kotlin/C#） |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` とカード／`PORT-MAP.md`／バインディング再生成／配布物 |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | アプリ全体の記録と再生、入口の引き継ぎ |
| `golang-anything go <repo> -- <workload>` | 選択 → ブリッジ → 記録 → ポートを渡す → ビルド・差分・gate |
| `golang-anything check` / `wasm` / `clean <crate>` | 本物のラッパーでの自己点検／wasm 成果物／ビルド生成物の削除 |
| `golang-anything setup` / `doctor` / `mcp` | エージェントへの登録／ランタイム点検／MCP サーバー |

`map` の `Last diff` と `Built` の列は**このマシン**が残した報告を読むので、`diff`/`build` の後に `map` を再実行するとコミット済みの 2 ファイルが汚れます。きれいな clone では `not run` と `no` になります。

引数の全体は `golang-anything --help`。rust-anything との対応は [PARITY.md](../../PARITY.md)——**上流 26 コマンドはすべて整合**、加えて**自前 6 コマンド**。

## Security and privacy

`record` は**元のコードを実際に走らせます**。コピーで作業し、サービスはテスト用データベースに向けてください。`record` と `app record` は `<repo>/<crate>/` の下にしか書きません。`clean` がそれを消します。

golang-anything はあなたのマシンで動きます。CLI と MCP サーバーはコード・記録・結果をどこにも送らず、テレメトリも集めず、アカウントも不要です。通信するのはあなたかエージェントが実行するもの（`go install` と元のコードが必要とするパッケージマネージャ）だけです。

## More

- [docs/manual.md](../manual.md)：操作マニュアル（ユニットの一生、引き継ぎ、アプリ全体、性能、配布、エージェント、落とし穴）。
- [docs/rounds.md](../rounds.md)：開発ログ（古い順）。
- [RECORD.md](../../RECORD.md)：何を直し、どう見つけたか。各項目はまず赤くなるのを確認しています。
- [PARITY.md](../../PARITY.md) と [PERF.md](../../PERF.md)（性能の数字はここだけ）。
- [docs/real-projects.md](../real-projects.md)、[docs/enable.md](../enable.md)、[docs/install.md](../install.md)、[docs/python.md](../python.md)。
- [ROADMAP.md](../../ROADMAP.md)、[CONTRACT.md](../../CONTRACT.md)、[CHANGELOG.md](../../CHANGELOG.md)、[CONTRIBUTING.md](../../CONTRIBUTING.md)、[RELEASE.md](../../RELEASE.md)。

## License

MIT。[LICENSE](../../LICENSE) を参照。あなたのリポジトリで生成されたポートとコードはあなたのものです。

## Community

質問や提案は [issues](https://github.com/XiaoBinGan/golang-anything/issues) へ。まずは [docs/rounds.md](../rounds.md) から、今やっていることに近い回を読んでください。
