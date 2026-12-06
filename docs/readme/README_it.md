<h1 align="center">golang-anything</h1>

<p align="center"><b>Porta un codice verso Go un pezzo alla volta, ogni passo verificato contro ciò che l'originale fa davvero. Libero e open source, gira sulla tua macchina, senza account.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Dieci linguaggi · undici porte da repository reali verdi su <code>gate</code> · ogni passo ha un comando che puoi ripetere (letto il 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · **Italiano** · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>Tre comandi sul crate di esempio: una porta è finita quando le risposte dell’originale sono riprodotte, non quando compila.</sub></p>

> Dentro golang-anything non c'è nessun traduttore. Il Go lo scrive il tuo agente di codice. golang-anything registra cosa fa l'originale, riproduce ogni caso registrato contro la porta e la dichiara finita solo quando tutto combacia. [Documentazione](../install.md)
>
> È il **secondo progetto** di [rust-anything](https://github.com/erkamyaman/rust-anything): stesso metodo — registrare il comportamento, dimostrare la porta — con Go come bersaglio. Dove Go non ha un equivalente, risponde a modo suo. [PARITY.md](../../PARITY.md)

**Contenuto:** [Perché](#why) · [Installazione](#install) · [Provare](#try-it) · [Risultati](#results) · [Come funziona](#how-it-works) · [Linguaggi](#languages) · [Cosa fa questa porta e non quella in Rust](#this-port-does-what-the-rust-one-cannot) · [Comandi](#commands) · [Sicurezza e privacy](#security-and-privacy) · [Altro](#more) · [Licenza](#license) · [Comunità](#community)

## Why

Gli agenti di codice hanno reso economico riscrivere. Difficile è la domanda dopo: la versione Go è la stessa cosa? Stesso output, stessi errori, stessi casi limite.

- **Finito è il comportamento, non i tuoi test.** `gate` passa solo se valgono quattro cose: ogni caso combacia, ogni export ha almeno un caso, ogni percorso di eccezione ha un caso che fallisce, ogni export lasciato nell'originale porta una ragione.
- **Un'unità alla volta.** Chi chiama tiene la stessa API, il resto non si muove, `disable` torna indietro byte per byte.
- **Anche applicazioni intere.** Una porta d'ingresso in Go prende il punto d'ingresso e passa all'originale ciò che non è ancora portato: il programma funziona a ogni passo.
- **Gira sulla tua macchina.** Niente telemetria, niente account; `analyze` non usa modelli né consuma token.
- **Verificato su codice altrui.** Pester 13/13, click 28/28 e 31/31, commons-lang 10/10 e 6/6, Newtonsoft.Json 16/16 e 17/17, rack 35/35 e 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # scrive la configurazione MCP degli agenti installati; codex stampa TOML
golang-anything doctor     # controlla i runtime che servono all'originale, con la correzione
```

Installazione, i nove controlli di `doctor`, registrazione negli agenti, rimozione e aggiornamento: [docs/install.md](../install.md).
**Ogni comando, i suoi argomenti e le trappole: [docs/manual.md](../manual.md).**

## Try it

Incolla questo nell'agente una volta:

```text
Installa golang-anything con `go install github.com/XiaoBinGan/golang-anything@latest`, esegui `golang-anything setup`,
poi `golang-anything analyze .`, scegli un'unità, `record` → `scaffold` → riempi port.go → `gate`,
e fai `enable` solo quando gate passa.
```

O a mano:

```sh
golang-anything analyze testdata/sample                    # piano ordinato: unità, export, maturità, rischi
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # la definizione di finito
```

`go` fa «scegli l'unità più calda → ponte → registra → consegna la porta all'agente → build, confronto, gate» in un comando e **stampa solo il passo successivo**; la porta non la scrive.

## Results

Codice altrui per tutta la catena (`record` → porta scritta a mano → `gate`). Ogni riga rimanda all'esecuzione con date, comandi e la semantica da eguagliare: [docs/real-projects.md](../real-projects.md).

| Progetto | Cosa è stato portato | Comportamento | Semantica eguagliata |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` di PowerShell | 13/13 | `foreach ($x in "abc")` itera **una volta**; `$true -eq "a b  c"` è vero |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | prefissi di due caratteri; una colonna di larghezza **0** compare comunque |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` può essere **null**: `negate(null)` è null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` è un cast **a 16 bit senza segno**: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` dà **`nil`** con un solo elemento |
| [escape-string-regexp](../real-projects.md) | l'export predefinito | 10/10 | `-` va scritto `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | le barre rovesciate finali diventano **altrettanti byte NUL**: `"x\" → "x\0"` |

Portabilità degli stessi repository (`analyze`, non numero di porte): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` ha **0 unità** (file UMD unico, senza export ESM).

Le chiamate tra linguaggi funzionano davvero:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Finito è il comportamento.** `record` esegue l'originale su input generati e forniti e salva in `cases.jsonl` cosa ogni chiamata restituisce, lancia e stampa. `gate` pretende quattro cose; `check` è l'altra strada: riproduce i casi attraverso il **wrapper vero** (`index.cjs`, `portctl`) e non il sostituto di `diff`.

**Cosa non fa:** `gate` non esegue i tuoi test né gofmt/vet — quello è il `make check` di questo repository.

**Un'unità alla volta.** `analyze` riporta soltanto; `go` fa scelta → scaffold → registrazione → ponte → build e **stampa solo il passo successivo**; `gate` lo lanci tu, e `enable` solo quando tutto combacia. `disable` torna indietro byte per byte.

**Tre ponti, quello veloce senza cgo.** Un processo stdio residente, un ponte `c-shared` in-process (`fast`) e `wasm`. Quattro gradini misurati: JSON nei due sensi 1,4–2,0 µs → argomenti separati 0,73 µs → ingresso a stringa singola 0,21–0,23 µs → **chiamata tipizzata a lotti 0,051 µs**. E l'altra metà, detta chiara: **una chiamata singola è circa 3 volte più lenta di rust-anything** (0,215 contro 0,073 µs, strutturale); solo il **lotto** scende sotto.

**Applicazioni intere: CLI e server.** `app record` registra un processo (codice di uscita, stdout, stderr, file scritti) o, con `--http`, le risposte di un server; `front-door new` genera il binario che prende il punto d'ingresso, `wire` sposta una richiesta alla volta, `lift` lascia un programma Go puro quando la quota di fallback è zero.

**L'originale continua a cambiare?** `fuzz` cerca con semi nuovi ciò che la registrazione ha perso; `refresh` rigenera i binding e dice se i byte sono cambiati; `map` elenca ogni unità, il suo crate, i casi e l'ultimo diff.

## Languages

**Quindici linguaggi nella roadmap**: dieci sono cablati (parse → record → gate funziona), cinque hanno la grammatica nella dipendenza e non sono cablati. La prima tabella è la roadmap, la seconda i nove che possono già **prendere in carico** chi chiama — `enable` modifica l'originale e ogni riga di quella tabella è verificata contro il codice.

| Linguaggio | Stato | Verificato su |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | repository reale `port-rs`, `gate` 328/328; `enable`/`disable` identici byte per byte |
| Python | Tested | fixture del repository; `record` 19 casi |
| Ruby | Tested | stessa fixture; `promote` riapre la classe |
| PHP | Tested | stessa fixture; il proxy passa `php -l` |
| Java | Tested | stessa fixture; il proxy passa `javac` |
| Kotlin | Tested | stessa fixture; include `object`/companion/`@JvmStatic` |
| C# | Tested | stessa fixture; il proxy passa `dotnet build` |
| PowerShell | Tested | stessa fixture; `Get-Twice 3` risponde 7 dopo `enable` |
| C | Tested | stessa fixture; lo sweep lo esegue ogni giro |
| C++ | Tested | stessa fixture; lo sweep lo esegue ogni giro |
| Swift | Planned | grammatica nella dipendenza; i tre passi sono in [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | idem |
| Lua | Planned | idem |
| Bash | Planned | idem |
| Elixir | Planned | idem |

**Verified** = da un capo all'altro su codice reale altrui; **Tested** = coperto dai test del repository e dallo sweep a nove linguaggi; **Planned** = la grammatica è in `smacker/go-tree-sitter` e mancano estrazione degli export, registratore e presa in carico — **niente di non cablato entra nella tabella qui sotto**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Stesso metodo, sei cose sul lato Go che [rust-anything](https://github.com/erkamyaman/rust-anything) non ha:

| Cosa abbiamo aggiunto | Perché serve | Prova |
| --- | --- | --- |
| **Tre ponti**: stdio / `c-shared` / wasm | Rust entra nel processo con napi-rs; Go non ha equivalente, quindi il ponte è diventato oggetto di progetto | `bridge` scrive il processo residente, `fast` solo il ponte in-process, `wasm` un terzo artefatto |
| **Chiamata tipizzata a lotti 0,051 µs** | una chiamata singola è ~3x più lenta (0,215 contro 0,073); solo il lotto scende sotto | quattro gradini misurati: 1,4–2,0 → 0,73 → 0,21–0,23 → **0,051** ([PERF.md](../../PERF.md)) |
| **`jswire` conserva ciò che JSON non porta** | `-0`, coppie surrogato UTF-16 e `undefined` diventano `0`, testo rotto e `null` | il formato porta `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: anche un metodo d'istanza senza stato è portabile** | i metodi di libreria sono spesso d'istanza e il ponte sposta funzioni | Ruby riapre la classe; PHP/Java/Kotlin/C# generano un proxy che passa il compilatore; `--revert` identico byte per byte |
| **`check`: riproduzione dal wrapper vero** | `diff` usa un sostituto; che il sostituto combaci non dice nulla della catena reale | con la porta ancora impalata ogni caso dice `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: entrambi i lati prima di commutare** | `enable` è l'ultimo metro rischioso | girano entrambi i lati, torna la risposta dell'**originale**, le differenze sono riassunte per funzione |

Altre tre sono differenze nella forma del gate: `scaffold` scrive stub Go **con ingresso tipizzato**, `--test-coverage` usa i test dell'originale per trovare export che nessuno tocca, e `analyze` **rifiuta** closure/Promise/Map/Set/iteratori con una ragione. Sei comandi sono nostri (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); lo stato contro i 26 comandi a monte è in [PARITY.md](../../PARITY.md).

## Commands

| Comando | Cosa fa |
| --- | --- |
| `golang-anything analyze <repo>` | Piano di migrazione ordinato: unità, export, maturità, rischi |
| `golang-anything profile <repo> -- <workload>` | Cosa è caldo sotto carico reale |
| `golang-anything scaffold --unit U <crate>` | Scheletro del crate e stub di `port.go`, con ingresso tipizzato |
| `golang-anything record --unit U <crate>` | Registra cosa ogni chiamata restituisce, lancia e stampa (`--inputs` riproduce chiamate reali) |
| `golang-anything bridge` / `build` / `fast <crate>` | Scrive `answer.go` / compila i ponti stdio e in-process / solo in-process |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Confronto caso per caso / misura / semi nuovi |
| `golang-anything gate <crate>` | La definizione di finito |
| `golang-anything enable` / `disable <crate>` | Passa chi chiama a Go, o torna indietro byte per byte |
| `golang-anything shadow` / `shadow-report <crate>` | Entrambi i lati prima di commutare, risposta dell'originale, differenze registrate |
| `golang-anything promote --unit U [--revert] <repo>` | Ingresso per un metodo d'istanza senza stato (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + scheda / `PORT-MAP.md` / rigenera i binding / impacchetta |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Registra e riproduce un programma intero; prende il punto d'ingresso |
| `golang-anything go <repo> -- <workload>` | Scelta → ponte → registrazione → consegna della porta → build, confronto, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Autocontrollo dal wrapper vero / artefatto wasm / cancella l'output di build |
| `golang-anything setup` / `doctor` / `mcp` | Registra negli agenti / controlla i runtime / server MCP |

Le colonne `Last diff` e `Built` di `map` leggono ciò che ha lasciato **questa macchina**: rilanciare `map` dopo `diff`/`build` sporca due file versionati, e un clone pulito legge `not run` e `no`.

Tutti gli argomenti: `golang-anything --help`. Confronto con [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **tutti i 26 comandi a monte allineati**, più **6 nostri**.

## Security and privacy

`record` esegue **codice vero dell'originale**. Lavora su una copia e punta i servizi a un database di test. `record` e `app record` scrivono solo sotto `<repo>/<crate>/`; `clean` cancella.

golang-anything gira sulla tua macchina: la CLI e il server MCP non mandano codice, registrazioni o risultati da nessuna parte, non raccolgono telemetria e non chiedono account. Va in rete solo ciò che esegui tu o il tuo agente.

## More

- [docs/manual.md](../manual.md): il manuale — ciclo di vita di un'unità, presa in carico, applicazioni intere, prestazioni, consegna, agenti, trappole.
- [docs/rounds.md](../rounds.md): diario di sviluppo, dal più vecchio al più recente.
- [RECORD.md](../../RECORD.md): cosa è stato corretto e come è stato trovato.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (i numeri di prestazione vivono solo lì).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, vedi [LICENSE](../../LICENSE). Le porte e il codice generato nel tuo repository sono tuoi.

## Community

Domande e idee nelle [issue](https://github.com/XiaoBinGan/golang-anything/issues). Per iniziare, leggi in [docs/rounds.md](../rounds.md) un giro vicino a ciò che stai facendo.
