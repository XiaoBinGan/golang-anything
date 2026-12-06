<h1 align="center">golang-anything</h1>

<p align="center"><b>Eine Codebasis Stück für Stück nach Go portieren – jeder Schritt gegen das geprüft, was das Original wirklich tut. Kostenlos, Open Source, läuft auf deiner Maschine, ohne Konto.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Zehn Sprachen · elf Ports aus echten Repositories grün bei <code>gate</code> · jeder Schritt mit einem Befehl, den man wiederholen kann (Stand 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · **Deutsch** · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>Drei Befehle auf dem Beispiel-Crate: fertig ist ein Port, wenn die Antworten des Originals reproduziert sind — nicht wenn er kompiliert.</sub></p>

> In golang-anything steckt kein Übersetzer. Den Go-Code schreibt dein Coding-Agent. golang-anything zeichnet auf, was das Original tut, spielt jeden aufgezeichneten Fall gegen den Port ab und nennt ihn erst fertig, wenn alles übereinstimmt. [Doku](../install.md)
>
> Es ist das **zweite Projekt** von [rust-anything](https://github.com/erkamyaman/rust-anything): dieselbe Methode – Verhalten aufzeichnen, den Port beweisen – mit Go als Ziel. Wo Go kein Gegenstück hat, antwortet es anders. [PARITY.md](../../PARITY.md)

**Inhalt:** [Warum](#why) · [Installation](#install) · [Ausprobieren](#try-it) · [Ergebnisse](#results) · [Wie es funktioniert](#how-it-works) · [Sprachen](#languages) · [Was dieser Port kann und der Rust-Port nicht](#this-port-does-what-the-rust-one-cannot) · [Befehle](#commands) · [Sicherheit und Datenschutz](#security-and-privacy) · [Mehr](#more) · [Lizenz](#license) · [Community](#community)

## Why

Coding-Agents haben das Umschreiben billig gemacht. Schwer ist die Frage danach: Ist die Go-Version dasselbe? Gleiche Ausgabe, gleiche Fehler, gleiche Randfälle.

- **Fertig heißt Verhalten, nicht deine Tests.** `gate` besteht nur, wenn vier Dinge gelten: jeder Fall stimmt, jedes Export hat mindestens einen Fall, jeder Throw-Pfad hat einen fehlschlagenden Fall, jedes im Original belassene Export hat einen Grund.
- **Ein Unit nach dem anderen.** Aufrufer behalten ihre API, der Rest bleibt, `disable` rollt byteweise zurück.
- **Ganze Apps auch.** Ein Go-Frontdoor hält den Einstiegspunkt, alles Nicht-Portierte geht ans Original – das Programm läuft in jedem Schritt.
- **Läuft auf deiner Maschine.** Keine Telemetrie, kein Konto; `analyze` braucht kein Modell und keine Tokens.
- **An fremdem Code geprüft.** Pester 13/13, click 28/28 und 31/31, commons-lang 10/10 und 6/6, Newtonsoft.Json 16/16 und 17/17, rack 35/35 und 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # schreibt die MCP-Konfiguration installierter Agents; codex gibt TOML aus
golang-anything doctor     # prüft die Laufzeitumgebungen des Originals, mit Fix je Eintrag
```

Installation, die neun `doctor`-Prüfungen, Agent-Einrichtung, Entfernen und Upgrade: [docs/install.md](../install.md).
**Jeder Befehl, seine Argumente und die Fallstricke: [docs/manual.md](../manual.md).**

## Try it

Einmal in den Agenten einfügen:

```text
Installiere golang-anything mit `go install github.com/XiaoBinGan/golang-anything@latest`, führe `golang-anything setup` aus,
dann `golang-anything analyze .`, wähle ein Unit, `record` → `scaffold` → port.go ausfüllen → `gate`,
und erst `enable`, wenn gate durchläuft.
```

Oder von Hand:

```sh
golang-anything analyze testdata/sample                    # sortierter Plan: Units, Exporte, Reife, Risiken
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # die Definition von fertig
```

`go` erledigt „heißestes Unit wählen → Bridge → aufzeichnen → Port an den Agenten → bauen, vergleichen, gate“ in einem Befehl und **druckt nur den nächsten Schritt**; den Port schreibt es nicht.

## Results

Fremder Code, durch die ganze Kette (`record` → handgeschriebener Port → `gate`). Jede Zeile verlinkt Lauf, Datum, Befehle und die Semantik, die getroffen werden musste: [docs/real-projects.md](../real-projects.md).

| Projekt | Portiert | Verhalten | Getroffene Semantik |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | PowerShell `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")` iteriert **einmal**; `$true -eq "a b  c"` ist wahr |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | Zwei-Zeichen-Präfixe; eine Spalte der Breite **0** erscheint trotzdem |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` darf **null** sein: `negate(null)` ist null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` ist ein **16-Bit-unsigned**-Cast: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` liefert bei einem Element **`nil`** |
| [escape-string-regexp](../real-projects.md) | der Default-Export | 10/10 | `-` muss `\x2d` sein |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | abschließende Backslashes werden zu **gleich vielen NUL-Bytes**: `"x\" → "x\0"` |

Portierbarkeit derselben Repositories (`analyze`, keine Port-Zahlen): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` hat **0 Units** (UMD-Datei ohne ESM-Exporte).

Sprachübergreifende Aufrufe funktionieren wirklich:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Fertig heißt Verhalten.** `record` lässt das Original auf erzeugten und gegebenen Eingaben laufen und speichert Rückgabe, Ausnahme und Ausgabe jedes Aufrufs in `cases.jsonl`. `gate` verlangt vier Dinge; `check` ist der andere Weg und spielt die Fälle durch den **echten Wrapper** (`index.cjs`, `portctl`) statt durch den Stellvertreter von `diff`.

**Was es nicht tut:** `gate` führt weder deine Tests noch gofmt/vet aus – das ist `make check` dieses Repositories.

**Ein Unit nach dem anderen.** `analyze` berichtet nur; `go` macht Auswahl → scaffold → aufzeichnen → Bridge → Build und **druckt nur den nächsten Schritt**; `gate` läuft selbst, `enable` erst wenn alles stimmt. `disable` rollt byteweise zurück.

**Drei Bridges, die schnelle ohne cgo.** Ein dauerhafter stdio-Prozess, eine `c-shared`-Bridge im Prozess (`fast`) und `wasm`. Vier gemessene Stufen: JSON beidseitig 1.4–2.0 µs → getrennte Argumente 0.73 µs → einzelner String 0.21–0.23 µs → **gebündelter typisierter Aufruf 0.051 µs**. Ehrlich zur anderen Hälfte: **ein einzelner Aufruf ist rund 3x langsamer als rust-anything** (0.215 vs. 0.073 µs, strukturell), nur die **Bündelung** kommt darunter.

**Ganze Apps: CLIs und Server.** `app record` zeichnet einen Prozess auf (Exitcode, stdout, stderr, geschriebene Dateien), mit `--http` die Antworten eines Servers; `front-door new` erzeugt die Übernahme-Binary, `wire` verschiebt einen Request nach dem anderen, `lift` hinterlässt ein reines Go-Programm, sobald die Fallback-Rate null ist.

**Das Original ändert sich weiter?** `fuzz` sucht mit neuen Seeds, was die Aufzeichnung verpasst hat; `refresh` erzeugt die Bindings neu und sagt, ob sich Bytes geändert haben; `map` listet jedes Unit, seinen Crate, Fallzahl und letzten Diff.

## Languages

**Fünfzehn Sprachen stehen auf der Roadmap**: zehn sind verdrahtet (parse → record → gate läuft), fünf haben ihre Grammatik schon in der Abhängigkeit, sind aber nicht verdrahtet. Die erste Tabelle ist die Roadmap, die zweite sind die neun, die Aufrufer **übernehmen** können – `enable` ändert das Original, jede Zeile dieser Tabelle wird gegen den Code geprüft.

| Sprache | Status | Geprüft an |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | echtes Repository `port-rs`, `gate` 328/328; `enable`/`disable` byteidentisch |
| Python | Tested | Fixture dieses Repositories; `record` 19 Fälle |
| Ruby | Tested | dieselbe Fixture; `promote` öffnet die Klasse neu |
| PHP | Tested | dieselbe Fixture; Proxy besteht `php -l` |
| Java | Tested | dieselbe Fixture; Proxy besteht `javac` |
| Kotlin | Tested | dieselbe Fixture; inkl. `object`/companion/`@JvmStatic` |
| C# | Tested | dieselbe Fixture; Proxy besteht `dotnet build` |
| PowerShell | Tested | dieselbe Fixture; `Get-Twice 3` antwortet 7 nach `enable` |
| C | Tested | dieselbe Fixture; der Sweep läuft jede Runde |
| C++ | Tested | dieselbe Fixture; der Sweep läuft jede Runde |
| Swift | Planned | Grammatik in der Abhängigkeit; die drei Schritte stehen in [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | ebenso |
| Lua | Planned | ebenso |
| Bash | Planned | ebenso |
| Elixir | Planned | ebenso |

**Verified** = an fremdem echtem Code von Ende zu Ende gelaufen; **Tested** = von den Tests dieses Repositories und dem Neun-Sprachen-Sweep abgedeckt; **Planned** = Grammatik liegt in `smacker/go-tree-sitter`, Export-Extraktion, Recorder und Übernahme fehlen noch — **nichts Unverdrahtetes kommt in die Tabelle darunter**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Gleiche Methode, sechs Dinge auf der Go-Seite, die [rust-anything](https://github.com/erkamyaman/rust-anything) nicht hat:

| Was wir ergänzt haben | Warum nötig | Beleg |
| --- | --- | --- |
| **Drei Bridges**: stdio / `c-shared` / wasm | Rust geht mit napi-rs in den Prozess; Go hat kein Gegenstück, also wurde die Bridge selbst zum Entwurfsobjekt | `bridge` schreibt den dauerhaften Prozess, `fast` nur die Bridge im Prozess, `wasm` ein drittes Artefakt |
| **Gebündelter typisierter Aufruf 0.051 µs** | ein Einzelaufruf ist ~3x langsamer (0.215 vs. 0.073); nur Bündelung kommt darunter | vier Messstufen: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051** ([PERF.md](../../PERF.md)) |
| **`jswire` erhält, was JSON nicht trägt** | `-0`, UTF-16-Surrogatpaare und `undefined` werden in JSON zu `0`, Mojibake und `null` | Drahtformat mit `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: zustandslose Instanzmethoden sind portierbar** | Bibliotheksmethoden sind oft Instanzmethoden, Bridges bewegen Funktionen | Ruby öffnet die Klasse neu; PHP/Java/Kotlin/C# erzeugen einen Proxy, der den Compiler besteht; `--revert` byteidentisch |
| **`check`: Wiedergabe durch den echten Wrapper** | `diff` nutzt einen Stellvertreter; dessen Übereinstimmung ist nicht die des echten Aufrufs | im Gerüst meldet jeder Fall `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: vor dem Umschalten beide Seiten laufen lassen** | `enable` ist der riskante letzte Meter | beide Seiten laufen, die Antwort des **Originals** kommt zurück, Unterschiede werden je Funktion zusammengefasst |

Drei weitere Unterschiede in der Form des Gates: `scaffold` schreibt Go-Stubs **mit typisiertem Einstieg**, `--test-coverage` findet mit den Tests des Originals Exporte, die niemand berührt, und `analyze` **lehnt** Closures/Promises/Map/Set/Iteratoren mit Begründung ab. Sechs Befehle sind unsere (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); der Vergleich mit den 26 Upstream-Befehlen steht in [PARITY.md](../../PARITY.md).

## Commands

| Befehl | Was er tut |
| --- | --- |
| `golang-anything analyze <repo>` | Sortierter Migrationsplan: Units, Exporte, Reife, Risiken |
| `golang-anything profile <repo> -- <workload>` | Was unter echter Last heiß ist |
| `golang-anything scaffold --unit U <crate>` | Crate-Gerüst und `port.go`-Stubs, mit typisiertem Einstieg |
| `golang-anything record --unit U <crate>` | Zeichnet Rückgabe, Ausnahme und Ausgabe jedes Aufrufs auf (`--inputs` spielt echte Aufrufe ab) |
| `golang-anything bridge` / `build` / `fast <crate>` | `answer.go` schreiben / stdio- und In-Process-Bridge bauen / nur In-Process |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Fallweise vergleichen / messen / neue Seeds |
| `golang-anything gate <crate>` | Die Definition von fertig |
| `golang-anything enable` / `disable <crate>` | Aufrufer auf Go umstellen oder byteweise zurückrollen |
| `golang-anything shadow` / `shadow-report <crate>` | Vor dem Umschalten beide Seiten laufen lassen, Antworten des Originals zurückgeben, Unterschiede aufzeichnen |
| `golang-anything promote --unit U [--revert] <repo>` | Einstieg für eine zustandslose Instanzmethode (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + Karte / `PORT-MAP.md` / Bindings neu erzeugen / Paket bauen |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Ganzes Programm aufzeichnen, abspielen, Einstieg übernehmen |
| `golang-anything go <repo> -- <workload>` | Auswahl → Bridge → Aufzeichnung → Port übergeben → bauen, vergleichen, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Selbstprüfung durch den echten Wrapper / wasm-Artefakt / Build-Ausgabe löschen |
| `golang-anything setup` / `doctor` / `mcp` | Bei Agents registrieren / Laufzeiten prüfen / MCP-Server |

Die Spalten `Last diff` und `Built` von `map` lesen, was **diese Maschine** hinterlassen hat; ein erneutes `map` nach `diff`/`build` macht zwei committete Dateien schmutzig, ein sauberer Klon liest `not run` und `no`.

Alle Argumente: `golang-anything --help`. Vergleich mit [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **alle 26 Upstream-Befehle abgedeckt**, plus **6 eigene**.

## Security and privacy

`record` führt **echten Code des Originals aus**. Arbeite auf einer Kopie und richte Dienste auf eine Testdatenbank. `record` und `app record` schreiben nur unter `<repo>/<crate>/`; `clean` entfernt das.

golang-anything läuft auf deiner Maschine: CLI und MCP-Server senden weder Code noch Aufzeichnungen noch Ergebnisse irgendwohin, sammeln keine Telemetrie und brauchen kein Konto. Ins Netz geht, was du oder dein Agent ausführen.

## More

- [docs/manual.md](../manual.md): Handbuch – Lebenszyklus eines Units, Übernahme, ganze Apps, Performance, Auslieferung, Agents, Fallstricke.
- [docs/rounds.md](../rounds.md): Entwicklungslog, älteste zuerst.
- [RECORD.md](../../RECORD.md): was repariert wurde und wie es gefunden wurde.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (Leistungszahlen nur dort).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, siehe [LICENSE](../../LICENSE). Ports und generierter Code in deinem Repository gehören dir.

## Community

Fragen und Ideen in den [Issues](https://github.com/XiaoBinGan/golang-anything/issues). Zum Einstieg: lies eine Runde in [docs/rounds.md](../rounds.md), die zu dem passt, was du gerade tust.
