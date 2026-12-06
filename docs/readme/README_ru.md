<h1 align="center">golang-anything</h1>

<p align="center"><b>Перенос кодовой базы на Go по частям, и каждый шаг проверяется по тому, что оригинал делает на самом деле. Бесплатно, открытый код, работает на вашей машине, без аккаунта.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Десять языков · одиннадцать портов из настоящих репозиториев прошли <code>gate</code> · на каждом шаге есть команда, которую можно повторить (данные на 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · **Русский** · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>Три команды на примере crate: порт готов, когда воспроизведены ответы оригинала, а не когда он компилируется.</sub></p>

> Внутри golang-anything переводчика нет. Go пишет ваш кодовый агент. golang-anything записывает, что делает оригинал, проигрывает каждый записанный случай против порта и называет работу законченной только когда всё совпало. [Документация](../install.md)
>
> Это **второй проект** [rust-anything](https://github.com/erkamyaman/rust-anything): тот же метод — записать поведение, доказать порт — с Go в качестве цели. Там, где у Go нет аналога, ответ свой. [PARITY.md](../../PARITY.md)

**Содержание:** [Зачем](#why) · [Установка](#install) · [Попробовать](#try-it) · [Результаты](#results) · [Как это работает](#how-it-works) · [Языки](#languages) · [Что этот порт умеет, а порт на Rust — нет](#this-port-does-what-the-rust-one-cannot) · [Команды](#commands) · [Безопасность и приватность](#security-and-privacy) · [Дальше](#more) · [Лицензия](#license) · [Сообщество](#community)

## Why

Кодовые агенты удешевили переписывание. Трудный вопрос — следующий: версия на Go это то же самое? Тот же вывод, те же ошибки, те же граничные случаи.

- **Готово — это поведение, а не ваши тесты.** `gate` проходит, только если верны четыре вещи: каждый случай совпал, у каждого экспорта есть хотя бы один случай, у каждого пути с исключением есть падающий случай, у каждого оставленного в оригинале экспорта есть причина.
- **По одной единице.** Вызывающий код сохраняет тот же API, остальное не двигается, `disable` откатывает байт в байт.
- **И целые приложения.** Входная точка на Go забирает вход, всё неперенесённое уходит в оригинал — программа работает на каждом шаге.
- **Работает на вашей машине.** Без телеметрии и аккаунта; `analyze` не требует модели и не тратит токены.
- **Проверено на чужом коде.** Pester 13/13, click 28/28 и 31/31, commons-lang 10/10 и 6/6, Newtonsoft.Json 16/16 и 17/17, rack 35/35 и 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # пишет MCP-конфиг установленных агентов; codex печатает TOML
golang-anything doctor     # проверяет среды, нужные оригиналу, с рецептом для каждой
```

Установка, девять проверок `doctor`, подключение к агентам, удаление и обновление: [docs/install.md](../install.md).
**Каждая команда, её аргументы и подводные камни: [docs/manual.md](../manual.md).**

## Try it

Вставьте это агенту один раз:

```text
Установи golang-anything через `go install github.com/XiaoBinGan/golang-anything@latest`, выполни `golang-anything setup`,
затем `golang-anything analyze .`, выбери одну единицу, `record` → `scaffold` → заполни port.go → `gate`,
и делай `enable` только когда gate пройдёт.
```

Или вручную:

```sh
golang-anything analyze testdata/sample                    # план по приоритету: единицы, экспорты, готовность, риски
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # определение «готово»
```

`go` выполняет «выбрать самую горячую единицу → мост → запись → передать порт агенту → сборка, сравнение, gate» одной командой и **печатает только следующий шаг**; порт он не пишет.

## Results

Чужой код, прошедший всю цепочку (`record` → порт, написанный руками → `gate`). Каждая строка ведёт к запуску с датами, командами и семантикой, которую пришлось повторить: [docs/real-projects.md](../real-projects.md).

| Проект | Что перенесено | Поведение | Семантика, которую пришлось повторить |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` из PowerShell | 13/13 | `foreach ($x in "abc")` перебирает **один раз**; `$true -eq "a b  c"` истинно |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | двухсимвольные префиксы; столбец ширины **0** тоже попадает в результат |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` может быть **null**: `negate(null)` равен null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` — **16-битное беззнаковое** приведение: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` при одном элементе даёт **`nil`** |
| [escape-string-regexp](../real-projects.md) | экспорт по умолчанию | 10/10 | `-` нужно писать как `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | завершающие обратные слэши становятся **столькими же NUL-байтами**: `"x\" → "x\0"` |

Переносимость тех же репозиториев (`analyze`, не число портов): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. У `lodash` **0 единиц** (один UMD-файл без ESM-экспортов).

Межъязыковые вызовы действительно работают:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Готово — это поведение.** `record` запускает оригинал на сгенерированных и заданных входах и сохраняет в `cases.jsonl` то, что каждый вызов вернул, выбросил и напечатал. `gate` требует четырёх вещей; `check` — другой путь: он проигрывает случаи через **настоящую обёртку** (`index.cjs`, `portctl`), а не через подставку из `diff`.

**Чего он не делает:** `gate` не запускает ваши тесты и не запускает gofmt/vet — это `make check` самого репозитория.

**По одной единице.** `analyze` только отчитывается; `go` делает выбор → scaffold → запись → мост → сборку и **печатает только следующий шаг**; `gate` вы запускаете сами, `enable` — только когда всё совпало. `disable` откатывает байт в байт.

**Три моста, быстрый без cgo.** Долгоживущий stdio-процесс, мост `c-shared` внутри процесса (`fast`) и `wasm`. Четыре измеренных шага: JSON в обе стороны 1.4–2.0 µs → раздельные аргументы 0.73 µs → одна строка 0.21–0.23 µs → **пакетный типизированный вызов 0.051 µs**. Честно про вторую половину: **одиночный вызов примерно в 3 раза медленнее, чем в rust-anything** (0.215 против 0.073 µs, это структурно), и только **пакет** уходит ниже.

**Целые приложения: CLI и серверы.** `app record` записывает процесс (код выхода, stdout, stderr, записанные файлы) или, с `--http`, ответы сервера; `front-door new` создаёт бинарь, забирающий вход, `wire` переносит по одному запросу, `lift` оставляет чистую Go-программу, когда доля откатов стала нулевой.

**Оригинал продолжает меняться?** `fuzz` ищет новыми сидами то, что запись пропустила; `refresh` пересоздаёт привязки и говорит, изменились ли байты; `map` перечисляет каждую единицу, её crate, число случаев и последний diff.

## Languages

**В дорожной карте пятнадцать языков**: десять подключены (parse → record → gate работает), у пяти грамматика уже в зависимости, подключение не сделано. Первая таблица — карта, вторая — девять языков, которые уже могут **забрать вызовы**; `enable` правит оригинал, и каждая строка этой таблицы сверяется с кодом.

| Язык | Статус | На чём проверено |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | настоящий репозиторий `port-rs`, `gate` 328/328; `enable`/`disable` байт в байт |
| Python | Tested | фикстура репозитория; `record` 19 случаев |
| Ruby | Tested | та же фикстура; `promote` переоткрывает класс |
| PHP | Tested | та же фикстура; прокси проходит `php -l` |
| Java | Tested | та же фикстура; прокси проходит `javac` |
| Kotlin | Tested | та же фикстура; включая `object`/companion/`@JvmStatic` |
| C# | Tested | та же фикстура; прокси проходит `dotnet build` |
| PowerShell | Tested | та же фикстура; после `enable` `Get-Twice 3` даёт 7 |
| C | Tested | та же фикстура; sweep гоняет каждый раунд |
| C++ | Tested | та же фикстура; sweep гоняет каждый раунд |
| Swift | Planned | грамматика в зависимости; три шага — в [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | так же |
| Lua | Planned | так же |
| Bash | Planned | так же |
| Elixir | Planned | так же |

**Verified** = от начала до конца на чужом реальном коде; **Tested** = покрыто тестами репозитория и sweep по девяти языкам; **Planned** = грамматика есть в `smacker/go-tree-sitter`, а извлечение экспортов, рекордер и перехват вызовов ещё не написаны — **неподключённое в таблицу ниже не попадает**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Тот же метод, шесть вещей на стороне Go, которых у [rust-anything](https://github.com/erkamyaman/rust-anything) нет:

| Что добавлено | Зачем нужно | Доказательство |
| --- | --- | --- |
| **Три моста**: stdio / `c-shared` / wasm | Rust заходит в процесс через napi-rs; у Go аналога нет, поэтому мост сам стал предметом проектирования | `bridge` пишет долгоживущий процесс, `fast` собирает только внутрипроцессный мост, `wasm` — третий артефакт |
| **Пакетный типизированный вызов 0.051 µs** | одиночный примерно в 3 раза медленнее (0.215 против 0.073); ниже уходит только пакет | четыре измеренных шага: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051** ([PERF.md](../../PERF.md)) |
| **`jswire` сохраняет то, что JSON не несёт** | `-0`, суррогатные пары UTF-16 и `undefined` в JSON становятся `0`, «кракозябрами» и `null` | в формате есть `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: метод экземпляра без состояния тоже переносим** | методы библиотек часто методы экземпляра, а мост переносит функции | Ruby переоткрывает класс; PHP/Java/Kotlin/C# генерируют прокси, проходящий свой компилятор; `--revert` байт в байт |
| **`check`: проигрывание через настоящую обёртку** | `diff` использует подставку; совпадение подставки не значит совпадение реальной цепочки | пока порт — заготовка, каждый случай пишет `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: прогнать обе стороны до переключения** | `enable` — рискованный последний метр | обе стороны работают, ответ возвращает **оригинал**, расхождения сводятся по функциям |

Ещё три отличия — в форме гейта: `scaffold` пишет заготовки Go **с типизированной точкой входа**, `--test-coverage` ищет тестами оригинала экспорты, которых никто не касается, а `analyze` **отказывает** замыканиям/Promise/Map/Set/итераторам с объяснением. Шесть команд наши (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); состояние против 26 вышестоящих команд — в [PARITY.md](../../PARITY.md).

## Commands

| Команда | Что делает |
| --- | --- |
| `golang-anything analyze <repo>` | План миграции по приоритету: единицы, экспорты, готовность, риски |
| `golang-anything profile <repo> -- <workload>` | Что горячо под реальной нагрузкой |
| `golang-anything scaffold --unit U <crate>` | Скелет crate и заготовки `port.go` с типизированной точкой входа |
| `golang-anything record --unit U <crate>` | Записывает, что каждый вызов вернул, выбросил и напечатал (`--inputs` проигрывает реальные вызовы) |
| `golang-anything bridge` / `build` / `fast <crate>` | Пишет `answer.go` / собирает stdio- и внутрипроцессный мосты / только внутрипроцессный |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Сравнение по случаям / замер времени / новые сиды |
| `golang-anything gate <crate>` | Определение «готово» |
| `golang-anything enable` / `disable <crate>` | Перевести вызывающих на Go или откатить байт в байт |
| `golang-anything shadow` / `shadow-report <crate>` | Прогнать обе стороны до переключения, вернуть ответ оригинала, записать расхождения |
| `golang-anything promote --unit U [--revert] <repo>` | Точка входа для метода экземпляра без состояния (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + карточка / `PORT-MAP.md` / пересоздать привязки / собрать пакет |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Запись и проигрывание целой программы; перехват входа |
| `golang-anything go <repo> -- <workload>` | Выбор → мост → запись → передать порт → сборка, сравнение, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Самопроверка через настоящую обёртку / артефакт wasm / удалить результат сборки |
| `golang-anything setup` / `doctor` / `mcp` | Подключить к агентам / проверить среды / MCP-сервер |

Столбцы `Last diff` и `Built` в `map` читают то, что оставила **эта машина**: повторный `map` после `diff`/`build` пачкает два файла под контролем версий, а чистый клон читает `not run` и `no`.

Полные аргументы: `golang-anything --help`. Сравнение с [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **все 26 команд вышестоящего проекта согласованы**, плюс **6 наших**.

## Security and privacy

`record` запускает **настоящий код оригинала**. Работайте на копии, сервисы направляйте в тестовую базу. `record` и `app record` пишут только под `<repo>/<crate>/`; `clean` это удаляет.

golang-anything работает на вашей машине: CLI и MCP-сервер никуда не отправляют код, записи и результаты, не собирают телеметрию и не требуют аккаунта. В сеть уходит только то, что запускаете вы или ваш агент.

## More

- [docs/manual.md](../manual.md) — руководство: жизненный цикл единицы, перехват вызовов, целые приложения, производительность, поставка, агенты, подводные камни.
- [docs/rounds.md](../rounds.md) — журнал разработки, от старых к новым.
- [RECORD.md](../../RECORD.md) — что исправлено и как найдено.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (цифры производительности живут только там).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, см. [LICENSE](../../LICENSE). Порты и сгенерированный код в вашем репозитории принадлежат вам.

## Community

Вопросы и идеи — в [issues](https://github.com/XiaoBinGan/golang-anything/issues). Для начала прочитайте в [docs/rounds.md](../rounds.md) раунд, близкий к вашей задаче.
