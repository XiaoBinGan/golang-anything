<h1 align="center">golang-anything</h1>

<p align="center"><b>Porte um código para Go peça por peça, com cada passo conferido contra o que o original realmente faz. Gratuito e aberto, roda na sua máquina, sem conta.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Dez linguagens · onze portes de repositórios reais verdes no <code>gate</code> · cada passo com um comando que você pode repetir (lido em 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · **Português (Brasil)** · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>Três comandos no crate de exemplo: um porte está pronto quando as respostas do original são reproduzidas, não quando compila.</sub></p>

> Não há tradutor dentro do golang-anything. O Go quem escreve é o seu agente de código. O golang-anything grava o que o original faz, reproduz cada caso gravado contra o porte e só o considera pronto quando tudo confere. [Documentação](../install.md)
>
> É o **segundo projeto** do [rust-anything](https://github.com/erkamyaman/rust-anything): mesmo método — gravar comportamento, provar o porte — com Go como alvo. Onde Go não tem equivalente, a resposta é própria. [PARITY.md](../../PARITY.md)

**Conteúdo:** [Por quê](#why) · [Instalação](#install) · [Experimente](#try-it) · [Resultados](#results) · [Como funciona](#how-it-works) · [Linguagens](#languages) · [O que este porte faz e o de Rust não](#this-port-does-what-the-rust-one-cannot) · [Comandos](#commands) · [Segurança e privacidade](#security-and-privacy) · [Mais](#more) · [Licença](#license) · [Comunidade](#community)

## Why

Agentes de código baratearam reescrever. O difícil é a pergunta seguinte: a versão em Go é a mesma coisa? Mesma saída, mesmos erros, mesmos casos-limite.

- **Pronto é comportamento, não os seus testes.** O `gate` só passa se quatro coisas valerem: todo caso confere, todo export tem ao menos um caso, todo caminho de exceção tem um caso que falha, e todo export mantido no original leva um motivo.
- **Uma unidade por vez.** Quem chama mantém a mesma API, o resto não se mexe, e `disable` volta byte a byte.
- **Aplicações inteiras também.** Uma porta de entrada em Go fica com o ponto de entrada e manda ao original o que ainda não foi portado: o programa funciona em cada passo.
- **Roda na sua máquina.** Sem telemetria e sem conta; `analyze` não usa modelo nem gasta tokens.
- **Conferido em código alheio.** Pester 13/13, click 28/28 e 31/31, commons-lang 10/10 e 6/6, Newtonsoft.Json 16/16 e 17/17, rack 35/35 e 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # grava a configuração MCP dos agentes instalados; o codex imprime TOML
golang-anything doctor     # confere os runtimes que o original precisa, com a correção de cada um
```

Instalação, as nove verificações do `doctor`, registro nos agentes, remoção e atualização: [docs/install.md](../install.md).
**Cada comando, seus argumentos e as armadilhas: [docs/manual.md](../manual.md).**

## Try it

Cole isto no agente uma vez:

```text
Instale o golang-anything com `go install github.com/XiaoBinGan/golang-anything@latest`, rode `golang-anything setup`,
depois `golang-anything analyze .`, escolha uma unidade, `record` → `scaffold` → preencha port.go → `gate`,
e só faça `enable` quando o gate passar.
```

Ou à mão:

```sh
golang-anything analyze testdata/sample                    # plano ordenado: unidades, exports, maturidade, riscos
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # a definição de pronto
```

O `go` faz “escolher a unidade mais quente → ponte → gravar → entregar o porte ao agente → compilar, comparar, gate” em um comando e **só imprime o próximo passo**; ele não escreve o porte.

## Results

Código alheio pela cadeia inteira (`record` → porte escrito à mão → `gate`). Cada linha leva à execução com datas, comandos e a semântica que teve de ser igualada: [docs/real-projects.md](../real-projects.md).

| Projeto | O que foi portado | Comportamento | Semântica igualada |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` do PowerShell | 13/13 | `foreach ($x in "abc")` itera **uma vez**; `$true -eq "a b  c"` é verdadeiro |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | prefixos de dois caracteres; coluna de largura **0** ainda aparece |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` pode ser **null**: `negate(null)` é null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` é cast **de 16 bits sem sinal**: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` dá **`nil`** com um único elemento |
| [escape-string-regexp](../real-projects.md) | o export padrão | 10/10 | `-` precisa ser escrito `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | barras invertidas finais viram **a mesma quantidade de bytes NUL**: `"x\" → "x\0"` |

Portabilidade dos mesmos repositórios (`analyze`, não número de portes): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. O `lodash` tem **0 unidades** (arquivo UMD único, sem exports ESM).

Chamadas entre linguagens funcionam de verdade:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Pronto é comportamento.** O `record` executa o original em entradas geradas e fornecidas e grava em `cases.jsonl` o que cada chamada retorna, lança e imprime. O `gate` exige quatro coisas; o `check` é o outro caminho e reproduz os casos pelo **wrapper real** (`index.cjs`, `portctl`), não pelo substituto do `diff`.

**O que ele não faz:** o `gate` não roda seus testes nem gofmt/vet — isso é o `make check` deste repositório.

**Uma unidade por vez.** O `analyze` só relata; o `go` faz escolher → scaffold → gravar → ponte → build e **só imprime o próximo passo**; o `gate` você roda, e o `enable` só quando tudo confere. O `disable` volta byte a byte.

**Três pontes, a rápida sem cgo.** Um processo stdio residente, uma ponte `c-shared` em processo (`fast`) e `wasm`. Quatro patamares medidos: JSON nos dois sentidos 1,4–2,0 µs → argumentos separados 0,73 µs → entrada de uma string 0,21–0,23 µs → **chamada tipada em lote 0,051 µs**. E a outra metade, dita com clareza: **uma chamada isolada é ~3x mais lenta que o rust-anything** (0,215 contra 0,073 µs, estrutural); só o **lote** fica abaixo.

**Aplicações inteiras: CLIs e servidores.** O `app record` grava um processo (código de saída, stdout, stderr, arquivos escritos) ou, com `--http`, as respostas de um servidor; o `front-door new` gera o binário que assume o ponto de entrada, o `wire` move uma requisição por vez, o `lift` deixa um programa Go puro quando a taxa de fallback zera.

**O original continua mudando?** O `fuzz` procura com sementes novas o que a gravação não cobriu; o `refresh` regenera os bindings e diz se os bytes mudaram; o `map` lista cada unidade, seu crate, seus casos e o último diff.

## Languages

**Quinze linguagens no roteiro**: dez já ligadas (parse → record → gate funciona), cinco têm a gramática na dependência e não estão ligadas. A primeira tabela é o roteiro; a segunda são as nove que já **assumem** as chamadas — o `enable` edita o original, e cada linha daquela tabela é conferida contra o código.

| Linguagem | Estado | Conferido em |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | repositório real `port-rs`, `gate` 328/328; `enable`/`disable` idênticos byte a byte |
| Python | Tested | fixture deste repositório; `record` 19 casos |
| Ruby | Tested | mesma fixture; `promote` reabre a classe |
| PHP | Tested | mesma fixture; o proxy passa no `php -l` |
| Java | Tested | mesma fixture; o proxy passa no `javac` |
| Kotlin | Tested | mesma fixture; inclui `object`/companion/`@JvmStatic` |
| C# | Tested | mesma fixture; o proxy passa no `dotnet build` |
| PowerShell | Tested | mesma fixture; `Get-Twice 3` responde 7 após o `enable` |
| C | Tested | mesma fixture; o sweep roda a cada rodada |
| C++ | Tested | mesma fixture; o sweep roda a cada rodada |
| Swift | Planned | gramática na dependência; os três passos estão no [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | idem |
| Lua | Planned | idem |
| Bash | Planned | idem |
| Elixir | Planned | idem |

**Verified** = de ponta a ponta em código real alheio; **Tested** = coberto pelos testes deste repositório e pelo sweep de nove linguagens; **Planned** = a gramática está no `smacker/go-tree-sitter` e ainda faltam extração de exports, gravador e assunção — **nada sem ligação entra na tabela abaixo**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Mesmo método, seis coisas do lado Go que o [rust-anything](https://github.com/erkamyaman/rust-anything) não tem:

| O que acrescentamos | Por que é necessário | Evidência |
| --- | --- | --- |
| **Três pontes**: stdio / `c-shared` / wasm | Rust entra no processo com napi-rs; Go não tem equivalente, então a ponte virou objeto de projeto | `bridge` escreve o processo residente, `fast` só a ponte em processo, `wasm` um terceiro artefato |
| **Chamada tipada em lote a 0,051 µs** | uma chamada isolada é ~3x mais lenta (0,215 contra 0,073); só o lote fica abaixo | quatro patamares medidos: 1,4–2,0 → 0,73 → 0,21–0,23 → **0,051** ([PERF.md](../../PERF.md)) |
| **`jswire` preserva o que JSON não carrega** | `-0`, pares substitutos UTF-16 e `undefined` viram `0`, texto quebrado e `null` | o formato leva `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: método de instância sem estado também é portável** | métodos de biblioteca costumam ser de instância e a ponte move funções | Ruby reabre a classe; PHP/Java/Kotlin/C# geram um proxy que passa no compilador; `--revert` idêntico byte a byte |
| **`check`: reprodução pelo wrapper real** | o `diff` usa substituto; substituto conferir não é a cadeia real conferir | com o porte ainda em andaime, cada caso diz `want <nil>, got not implemented` |
| **`shadow` / `shadow-report`: os dois lados antes de trocar** | o `enable` é o último metro com risco | os dois lados rodam, a resposta do **original** volta, as diferenças são resumidas por função |

Outras três são diferenças de forma do gate: o `scaffold` escreve stubs Go **com entrada tipada**, o `--test-coverage` usa os testes do original para achar exports que ninguém toca, e o `analyze` **recusa** closures/Promises/Map/Set/iteradores com motivo. Seis comandos são nossos (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); o estado frente aos 26 comandos de cima está no [PARITY.md](../../PARITY.md).

## Commands

| Comando | O que faz |
| --- | --- |
| `golang-anything analyze <repo>` | Plano de migração ordenado: unidades, exports, maturidade, riscos |
| `golang-anything profile <repo> -- <workload>` | O que está quente sob carga real |
| `golang-anything scaffold --unit U <crate>` | Esqueleto do crate e stubs de `port.go`, com entrada tipada |
| `golang-anything record --unit U <crate>` | Grava o que cada chamada retorna, lança e imprime (`--inputs` reproduz chamadas reais) |
| `golang-anything bridge` / `build` / `fast <crate>` | Escreve `answer.go` / compila as pontes stdio e em processo / só em processo |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Compara caso a caso / mede / sementes novas |
| `golang-anything gate <crate>` | A definição de pronto |
| `golang-anything enable` / `disable <crate>` | Passa quem chama para Go, ou volta byte a byte |
| `golang-anything shadow` / `shadow-report <crate>` | Roda os dois lados antes de trocar, devolve a resposta do original, registra diferenças |
| `golang-anything promote --unit U [--revert] <repo>` | Entrada para um método de instância sem estado (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + cartão / `PORT-MAP.md` / regenerar bindings / empacotar |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Gravar e reproduzir um programa inteiro; assumir o ponto de entrada |
| `golang-anything go <repo> -- <workload>` | Escolher → ponte → gravar → entregar o porte → compilar, comparar, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Autoconferência pelo wrapper real / artefato wasm / apagar saída de build |
| `golang-anything setup` / `doctor` / `mcp` | Registrar nos agentes / conferir runtimes / servidor MCP |

As colunas `Last diff` e `Built` do `map` leem o que **esta máquina** deixou: rodar `map` de novo após `diff`/`build` suja dois arquivos versionados, e um clone limpo lê `not run` e `no`.

Todos os argumentos: `golang-anything --help`. Comparação com o [rust-anything](https://github.com/erkamyaman/rust-anything): [PARITY.md](../../PARITY.md) — **os 26 comandos de cima alinhados**, mais **6 nossos**.

## Security and privacy

O `record` executa **código real do original**. Trabalhe numa cópia e aponte serviços para um banco de teste. `record` e `app record` só escrevem sob `<repo>/<crate>/`; o `clean` apaga.

O golang-anything roda na sua máquina: a CLI e o servidor MCP não enviam código, gravações nem resultados a lugar nenhum, não coletam telemetria e não pedem conta. Só vai à rede o que você ou seu agente executam.

## More

- [docs/manual.md](../manual.md): o manual — ciclo de vida de uma unidade, assunção, aplicações inteiras, desempenho, entrega, agentes, armadilhas.
- [docs/rounds.md](../rounds.md): diário de desenvolvimento, do mais antigo ao mais novo.
- [RECORD.md](../../RECORD.md): o que foi corrigido e como foi encontrado.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (números de desempenho só ali).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, veja [LICENSE](../../LICENSE). Os portes e o código gerado no seu repositório são seus.

## Community

Dúvidas e ideias nas [issues](https://github.com/XiaoBinGan/golang-anything/issues). Para começar, leia em [docs/rounds.md](../rounds.md) uma rodada parecida com o que você está fazendo.
