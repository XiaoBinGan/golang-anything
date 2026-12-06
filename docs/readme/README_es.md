<h1 align="center">golang-anything</h1>

<p align="center"><b>Porta un código a Go pieza por pieza, con cada paso comprobado contra lo que el original hace de verdad. Gratis y de código abierto, se ejecuta en tu máquina, sin cuenta.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Diez lenguajes · once puertos de repositorios reales en verde en <code>gate</code> · cada paso con un comando que puedes repetir (leído el 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · **Español** · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>Tres comandos sobre el crate de ejemplo: un puerto está terminado cuando se reproducen las respuestas del original, no cuando compila.</sub></p>

> Dentro de golang-anything no hay traductor. El Go lo escribe tu agente de código. golang-anything graba qué hace el original, reproduce cada caso grabado contra el puerto y solo lo da por terminado cuando todos coinciden. [Documentación](../install.md)
>
> Es el **segundo proyecto** de [rust-anything](https://github.com/erkamyaman/rust-anything): el mismo método —grabar comportamiento, demostrar el puerto— con Go como destino. Donde Go no tiene equivalente, responde distinto. [PARITY.md](../../PARITY.md)

**Contenido:** [Por qué](#why) · [Instalación](#install) · [Pruébalo](#try-it) · [Resultados](#results) · [Cómo funciona](#how-it-works) · [Lenguajes](#languages) · [Lo que este port tiene y el de Rust no](#this-port-does-what-the-rust-one-cannot) · [Comandos](#commands) · [Seguridad y privacidad](#security-and-privacy) · [Más](#more) · [Licencia](#license) · [Comunidad](#community)

## Why

Los agentes de código abarataron reescribir. Lo difícil es la pregunta siguiente: ¿la versión en Go es lo mismo? Misma salida, mismos errores, mismos casos límite.

- **Terminado es comportamiento, no tus tests.** `gate` pasa solo si se cumplen cuatro cosas: cada caso coincide, cada export tiene al menos un caso, cada ruta de error tiene un caso que falla, y cada export dejado en el original lleva un motivo.
- **Una unidad a la vez.** Quien llama conserva la API, el resto no se mueve, y `disable` revierte byte a byte.
- **También apps completas.** Una puerta de entrada en Go se queda el punto de entrada y pasa al original lo aún no portado: el programa funciona en cada paso.
- **Se ejecuta en tu máquina.** Sin telemetría ni cuenta; `analyze` no usa modelo ni gasta tokens.
- **Comprobado en código ajeno.** Pester 13/13, click 28/28 y 31/31, commons-lang 10/10 y 6/6, Newtonsoft.Json 16/16 y 17/17, rack 35/35 y 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # escribe la configuración MCP de los agentes instalados; codex imprime TOML
golang-anything doctor     # comprueba los runtimes que el original necesita, con el arreglo de cada uno
```

Instalación, las nueve comprobaciones de `doctor`, alta en agentes, desinstalación y actualización: [docs/install.md](../install.md).
**Cada comando, sus argumentos y las trampas: [docs/manual.md](../manual.md).**

## Try it

Pega esto en tu agente una vez:

```text
Instala golang-anything con `go install github.com/XiaoBinGan/golang-anything@latest`, ejecuta `golang-anything setup`,
luego `golang-anything analyze .`, elige una unidad, `record` → `scaffold` → rellena port.go → `gate`,
y solo `enable` cuando gate pase.
```

O a mano:

```sh
golang-anything analyze testdata/sample                    # plan ordenado: unidades, exports, madurez, riesgos
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # la definición de terminado
```

`go` hace «elegir la unidad más caliente → puente → grabar → entregar el puerto a tu agente → compilar, comparar, gate» en un comando y **solo imprime el paso siguiente**; no escribe el puerto por ti.

## Results

Código ajeno por toda la cadena (`record` → puerto escrito a mano → `gate`). Cada fila enlaza la ejecución con fechas, comandos y la semántica que hubo que igualar: [docs/real-projects.md](../real-projects.md).

| Proyecto | Qué se portó | Comportamiento | Semántica que hubo que igualar |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` de PowerShell | 13/13 | `foreach ($x in "abc")` itera **una vez**; `$true -eq "a b  c"` es verdadero |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | prefijos de dos caracteres; una columna de ancho **0** también aparece |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` puede ser **null**: `negate(null)` es null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` es un cast **de 16 bits sin signo**: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` da **`nil`** con un solo elemento |
| [escape-string-regexp](../real-projects.md) | el export por defecto | 10/10 | `-` debe escribirse `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | las barras invertidas finales se vuelven **el mismo número de bytes NUL**: `"x\" → "x\0"` |

Portabilidad de esos mismos repositorios (`analyze`, no número de puertos): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` tiene **0 unidades** (un solo archivo UMD sin exports ESM).

Las llamadas entre lenguajes funcionan de verdad:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Terminado es comportamiento.** `record` ejecuta el original con entradas generadas y dadas, y guarda en `cases.jsonl` lo que devuelve, lanza e imprime cada llamada. `gate` exige cuatro cosas; `check` es el otro camino y reproduce los casos por el **wrapper real** (`index.cjs`, `portctl`) en vez del sustituto de `diff`.

**Lo que no hace:** `gate` no ejecuta tus tests ni gofmt/vet — eso es el `make check` de este repositorio.

**Una unidad a la vez.** `analyze` solo informa; `go` hace elegir → scaffold → grabar → puente → build y **solo imprime el paso siguiente**; `gate` lo corres tú, y `enable` solo cuando todo coincide. `disable` revierte byte a byte.

**Tres puentes, el rápido sin cgo.** Un proceso stdio residente, un puente `c-shared` en proceso (`fast`) y `wasm`. Cuatro pasos medidos: JSON en ambos sentidos 1.4–2.0 µs → argumentos separados 0.73 µs → entrada de una cadena 0.21–0.23 µs → **llamada tipada por lotes 0.051 µs**. Con la otra mitad dicha: **una llamada suelta es ~3 veces más lenta que rust-anything** (0.215 frente a 0.073 µs, estructural); solo el **lote** baja de ahí.

**Apps completas: CLIs y servidores.** `app record` graba un proceso (código de salida, stdout, stderr, archivos escritos) o, con `--http`, las respuestas de un servidor; `front-door new` genera el binario que toma el relevo, `wire` mueve una petición cada vez, `lift` deja un programa Go puro cuando la tasa de fallback llega a cero.

**¿El original sigue cambiando?** `fuzz` busca con semillas nuevas lo que la grabación no cubrió; `refresh` regenera los bindings y dice si cambiaron los bytes; `map` lista cada unidad, su crate, sus casos y el último diff.

## Languages

**Quince lenguajes en la hoja de ruta**: diez ya están conectados (parse → record → gate funciona), cinco tienen la gramática en la dependencia y no están conectados. La primera tabla es la hoja de ruta; la segunda son los nueve que ya pueden **tomar el relevo** de quien llama — `enable` edita el original, y cada fila de esa tabla se comprueba contra el código.

| Lenguaje | Estado | Comprobado en |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | repositorio real `port-rs`, `gate` 328/328; `enable`/`disable` idénticos byte a byte |
| Python | Tested | fixture de este repositorio; `record` 19 casos |
| Ruby | Tested | misma fixture; `promote` reabre la clase |
| PHP | Tested | misma fixture; el proxy pasa `php -l` |
| Java | Tested | misma fixture; el proxy pasa `javac` |
| Kotlin | Tested | misma fixture; incluye `object`/companion/`@JvmStatic` |
| C# | Tested | misma fixture; el proxy pasa `dotnet build` |
| PowerShell | Tested | misma fixture; `Get-Twice 3` responde 7 tras `enable` |
| C | Tested | misma fixture; el sweep lo ejecuta cada ronda |
| C++ | Tested | misma fixture; el sweep lo ejecuta cada ronda |
| Swift | Planned | gramática en la dependencia; los tres pasos están en [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | igual |
| Lua | Planned | igual |
| Bash | Planned | igual |
| Elixir | Planned | igual |

**Verified** = de extremo a extremo sobre código real ajeno; **Tested** = cubierto por los tests de este repositorio y el sweep de nueve lenguajes; **Planned** = la gramática está en `smacker/go-tree-sitter` y aún faltan extracción de exports, grabador y relevo — **nada sin conectar entra en la tabla de abajo**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Mismo método, seis cosas del lado Go que [rust-anything](https://github.com/erkamyaman/rust-anything) no tiene:

| Lo que añadimos | Por qué hace falta | Evidencia |
| --- | --- | --- |
| **Tres puentes**: stdio / `c-shared` / wasm | Rust entra al proceso con napi-rs; Go no tiene equivalente, así que el puente pasó a ser objeto de diseño | `bridge` escribe el proceso residente, `fast` solo el puente en proceso, `wasm` un tercer artefacto |
| **Llamada tipada por lotes a 0.051 µs** | una llamada suelta es ~3x más lenta (0.215 frente a 0.073); solo el lote baja de ahí | cuatro pasos medidos: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051** ([PERF.md](../../PERF.md)) |
| **`jswire` conserva lo que JSON no puede llevar** | `-0`, pares sustitutos UTF-16 y `undefined` se vuelven `0`, texto roto y `null` en JSON | el formato lleva `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: un método de instancia sin estado también se porta** | los métodos de biblioteca suelen ser de instancia y el puente mueve funciones | Ruby reabre la clase; PHP/Java/Kotlin/C# generan un proxy que pasa su compilador; `--revert` idéntico byte a byte |
| **`check`: repetición por el wrapper real** | `diff` usa un sustituto; que el sustituto coincida no es que la cadena real coincida | con el puerto en andamiaje informa por caso `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: ejecuta ambos lados antes de cambiar** | `enable` es el último metro con riesgo | ambos lados corren, se devuelve la respuesta del **original** y las diferencias se resumen por función |

Otras tres son diferencias de forma del gate: `scaffold` escribe stubs de Go **con entrada tipada**, `--test-coverage` usa los tests del original para encontrar exports que nadie toca, y `analyze` **rechaza** cierres/Promises/Map/Set/iteradores con motivo. Seis comandos son nuestros (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); el estado frente a los 26 comandos de arriba está en [PARITY.md](../../PARITY.md).

## Commands

| Comando | Qué hace |
| --- | --- |
| `golang-anything analyze <repo>` | Plan de migración ordenado: unidades, exports, madurez, riesgos |
| `golang-anything profile <repo> -- <workload>` | Qué está caliente bajo carga real |
| `golang-anything scaffold --unit U <crate>` | Esqueleto del crate y stubs de `port.go`, con entrada tipada |
| `golang-anything record --unit U <crate>` | Graba lo que cada llamada devuelve, lanza e imprime (`--inputs` reproduce llamadas reales) |
| `golang-anything bridge` / `build` / `fast <crate>` | Escribe `answer.go` / compila puentes stdio y en proceso / solo en proceso |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Compara caso a caso / mide / semillas nuevas |
| `golang-anything gate <crate>` | La definición de terminado |
| `golang-anything enable` / `disable <crate>` | Pasa quien llama a Go, o revierte byte a byte |
| `golang-anything shadow` / `shadow-report <crate>` | Corre ambos lados antes de cambiar, devuelve la respuesta del original, registra diferencias |
| `golang-anything promote --unit U [--revert] <repo>` | Entrada para un método de instancia sin estado (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + tarjeta / `PORT-MAP.md` / regenerar bindings / empaquetar |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Grabar y reproducir un programa entero; tomar el relevo del punto de entrada |
| `golang-anything go <repo> -- <workload>` | Elegir → puente → grabar → entregar el puerto → compilar, comparar, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Autocomprobación por el wrapper real / artefacto wasm / borrar salida de build |
| `golang-anything setup` / `doctor` / `mcp` | Registrar en agentes / comprobar runtimes / servidor MCP |

Las columnas `Last diff` y `Built` de `map` leen lo que dejó **esta máquina**: volver a correr `map` tras `diff`/`build` ensucia dos archivos versionados, y un clon limpio lee `not run` y `no`.

Todos los argumentos: `golang-anything --help`. Comparación con [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **los 26 comandos de arriba alineados**, más **6 propios**.

## Security and privacy

`record` ejecuta **código real del original**. Trabaja sobre una copia y apunta los servicios a una base de datos de pruebas. `record` y `app record` solo escriben bajo `<repo>/<crate>/`; `clean` lo borra.

golang-anything corre en tu máquina: la CLI y el servidor MCP no envían código, grabaciones ni resultados a ningún sitio, no recogen telemetría y no necesitan cuenta. Solo sale a la red lo que ejecuten tú o tu agente.

## More

- [docs/manual.md](../manual.md): manual — ciclo de vida de una unidad, relevo, apps completas, rendimiento, entrega, agentes, trampas.
- [docs/rounds.md](../rounds.md): registro de desarrollo, del más antiguo al más nuevo.
- [RECORD.md](../../RECORD.md): qué se arregló y cómo se encontró.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (las cifras de rendimiento solo viven ahí).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, ver [LICENSE](../../LICENSE). Los puertos y el código generado en tu repositorio son tuyos.

## Community

Preguntas e ideas en [issues](https://github.com/XiaoBinGan/golang-anything/issues). Para empezar, lee una ronda de [docs/rounds.md](../rounds.md) parecida a lo que estás haciendo.
