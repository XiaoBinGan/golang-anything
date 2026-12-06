<h1 align="center">golang-anything</h1>

<p align="center"><b>Porter un code vers Go pièce par pièce, chaque étape vérifiée contre ce que l'original fait vraiment. Libre et open source, tourne chez vous, sans compte.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>Dix langages · onze ports issus de dépôts réels au vert sur <code>gate</code> · chaque étape a une commande réexécutable (relevé le 2026-12-05)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · **Français** · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · [Türkçe](README_tr.md) · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>Trois commandes sur le crate d’exemple : un port est terminé quand les réponses de l’original sont reproduites, pas quand il compile.</sub></p>

> Il n'y a pas de traducteur dans golang-anything. Le Go, c'est votre agent de code qui l'écrit. golang-anything enregistre ce que fait l'original, rejoue chaque cas enregistré contre le port, et ne le déclare terminé que lorsque tout concorde. [Docs](../install.md)
>
> C'est le **deuxième projet** de [rust-anything](https://github.com/erkamyaman/rust-anything) : même méthode — enregistrer le comportement, prouver le port — avec Go comme cible. Là où Go n'a pas d'équivalent, il répond autrement. [PARITY.md](../../PARITY.md)

**Sommaire :** [Pourquoi](#why) · [Installation](#install) · [Essayer](#try-it) · [Résultats](#results) · [Comment ça marche](#how-it-works) · [Langages](#languages) · [Ce que ce port fait et pas celui en Rust](#this-port-does-what-the-rust-one-cannot) · [Commandes](#commands) · [Sécurité et vie privée](#security-and-privacy) · [Plus](#more) · [Licence](#license) · [Communauté](#community)

## Why

Les agents de code ont rendu la réécriture bon marché. Le difficile, c'est la question d'après : la version Go est-elle la même chose ? Même sortie, mêmes erreurs, mêmes cas limites.

- **Terminé, c'est le comportement, pas vos tests.** `gate` ne passe que si quatre choses tiennent : chaque cas concorde, chaque export a au moins un cas, chaque chemin d'exception a un cas qui échoue, et chaque export laissé dans l'original porte une raison.
- **Une unité à la fois.** Les appelants gardent la même API, le reste ne bouge pas, `disable` revient à l'octet près.
- **Des applications entières aussi.** Une porte d'entrée Go tient le point d'entrée et renvoie à l'original ce qui n'est pas encore porté : le programme marche à chaque étape.
- **Tourne chez vous.** Pas de télémétrie, pas de compte ; `analyze` n'utilise aucun modèle et ne consomme pas de tokens.
- **Vérifié sur du code écrit par d'autres.** Pester 13/13, click 28/28 et 31/31, commons-lang 10/10 et 6/6, Newtonsoft.Json 16/16 et 17/17, rack 35/35 et 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # écrit la config MCP des agents installés ; codex affiche du TOML à coller
golang-anything doctor     # vérifie les environnements dont l'original a besoin, avec le correctif
```

Installation, les neuf vérifications de `doctor`, l'ajout aux agents, la désinstallation et la mise à jour : [docs/install.md](../install.md).
**Chaque commande, ses arguments et les pièges : [docs/manual.md](../manual.md).**

## Try it

Collez ceci une fois dans votre agent :

```text
Installe golang-anything avec `go install github.com/XiaoBinGan/golang-anything@latest`, lance `golang-anything setup`,
puis `golang-anything analyze .`, choisis une unité, `record` → `scaffold` → remplis port.go → `gate`,
et ne fais `enable` qu'une fois gate passé.
```

Ou à la main :

```sh
golang-anything analyze testdata/sample                    # plan classé : unités, exports, maturité, risques
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # la définition de terminé
```

`go` enchaîne « choisir l'unité la plus chaude → pont → enregistrement → remise du port à votre agent → build, diff, gate » et **n'affiche que l'étape suivante** ; il n'écrit pas le port.

## Results

Du code écrit par d'autres, sur toute la chaîne (`record` → port écrit à la main → `gate`). Chaque ligne renvoie à l'exécution, avec dates, commandes et la sémantique à respecter : [docs/real-projects.md](../real-projects.md).

| Projet | Ce qui a été porté | Comportement | Sémantique à respecter |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | `Is-CollectionSubsequence` en PowerShell | 13/13 | `foreach ($x in "abc")` itère **une seule fois** ; `$true -eq "a b  c"` est vrai |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | préfixes de deux caractères ; une colonne de largeur **0** apparaît quand même |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` peut être **null** : `negate(null)` vaut null |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` est un cast **16 bits non signé** : `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` donne **`nil`** pour un seul élément |
| [escape-string-regexp](../real-projects.md) | l'export par défaut | 10/10 | `-` doit s'écrire `\x2d` |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | les barres obliques inverses finales deviennent **autant d'octets NUL** : `"x\" → "x\0"` |

Portabilité des mêmes dépôts (`analyze`, pas un nombre de ports) : commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` : **0 unité** (fichier UMD unique, sans exports ESM).

Les appels entre langages marchent vraiment :

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Terminé, c'est le comportement.** `record` exécute l'original sur des entrées générées et fournies, et range dans `cases.jsonl` ce que chaque appel renvoie, lève et imprime. `gate` exige quatre choses ; `check` est l'autre chemin : il rejoue les cas par le **vrai wrapper** (`index.cjs`, `portctl`) et non par le substitut de `diff`.

**Ce qu'il ne fait pas :** `gate` ne lance ni vos tests ni gofmt/vet — c'est le `make check` de ce dépôt.

**Une unité à la fois.** `analyze` ne fait que rapporter ; `go` fait choisir → scaffold → enregistrer → pont → build et **n'affiche que l'étape suivante** ; `gate`, vous le lancez, et `enable` seulement quand tout concorde. `disable` revient à l'octet près.

**Trois ponts, le rapide sans cgo.** Un processus stdio résident, un pont `c-shared` en processus (`fast`) et `wasm`. Quatre paliers mesurés : JSON dans les deux sens 1,4–2,0 µs → arguments séparés 0,73 µs → entrée à une chaîne 0,21–0,23 µs → **appel typé par lots 0,051 µs**. Et l'autre moitié, dite franchement : **un appel isolé est ~3 fois plus lent que rust-anything** (0,215 contre 0,073 µs, structurel) ; seul le **lot** passe en dessous.

**Applications entières : CLI et serveurs.** `app record` enregistre un processus (code de sortie, stdout, stderr, fichiers écrits) ou, avec `--http`, les réponses d'un serveur ; `front-door new` génère le binaire qui prend la main, `wire` déplace une requête à la fois, `lift` laisse un programme Go pur quand le taux de repli tombe à zéro.

**L'original continue d'évoluer ?** `fuzz` cherche avec de nouvelles graines ce que l'enregistrement a manqué ; `refresh` régénère les bindings et dit si les octets ont changé ; `map` liste chaque unité, son crate, ses cas et son dernier diff.

## Languages

**Quinze langages sur la feuille de route** : dix sont câblés (parse → record → gate fonctionne), cinq ont leur grammaire dans la dépendance et ne sont pas câblés. La première table est la feuille de route, la seconde les neuf qui peuvent déjà **prendre la main** sur les appelants — `enable` modifie l'original, chaque ligne de cette table est vérifiée contre le code.

| Langage | État | Vérifié sur |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | dépôt réel `port-rs`, `gate` 328/328 ; `enable`/`disable` identiques à l'octet |
| Python | Tested | fixture du dépôt ; `record` 19 cas |
| Ruby | Tested | même fixture ; `promote` rouvre la classe |
| PHP | Tested | même fixture ; le proxy passe `php -l` |
| Java | Tested | même fixture ; le proxy passe `javac` |
| Kotlin | Tested | même fixture ; inclut `object`/companion/`@JvmStatic` |
| C# | Tested | même fixture ; le proxy passe `dotnet build` |
| PowerShell | Tested | même fixture ; `Get-Twice 3` répond 7 après `enable` |
| C | Tested | même fixture ; le sweep le lance à chaque tour |
| C++ | Tested | même fixture ; le sweep le lance à chaque tour |
| Swift | Planned | grammaire dans la dépendance ; les trois étapes sont dans [ROADMAP](../../ROADMAP.md) §6 |
| Scala | Planned | idem |
| Lua | Planned | idem |
| Bash | Planned | idem |
| Elixir | Planned | idem |

**Verified** = de bout en bout sur du code réel écrit par d'autres ; **Tested** = couvert par les tests du dépôt et le sweep neuf langages ; **Planned** = la grammaire est dans `smacker/go-tree-sitter`, extraction des exports, enregistreur et prise de main restent à écrire — **rien de non câblé n'entre dans la table ci-dessous**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Même méthode, six choses côté Go que [rust-anything](https://github.com/erkamyaman/rust-anything) n'a pas :

| Ce que nous avons ajouté | Pourquoi c'est nécessaire | Preuve |
| --- | --- | --- |
| **Trois ponts** : stdio / `c-shared` / wasm | Rust entre dans le processus avec napi-rs ; Go n'a pas d'équivalent, le pont est donc devenu un objet de conception | `bridge` écrit le processus résident, `fast` ne construit que le pont en processus, `wasm` un troisième artefact |
| **Appel typé par lots à 0,051 µs** | un appel isolé est ~3x plus lent (0,215 contre 0,073) ; seul le lot passe en dessous | quatre paliers mesurés : 1,4–2,0 → 0,73 → 0,21–0,23 → **0,051** ([PERF.md](../../PERF.md)) |
| **`jswire` préserve ce que JSON ne peut pas porter** | `-0`, les paires de substitution UTF-16 et `undefined` deviennent `0`, du texte cassé et `null` en JSON | le format porte `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote` : une méthode d'instance sans état est portable** | les méthodes de bibliothèque sont souvent d'instance, et un pont déplace des fonctions | Ruby rouvre la classe ; PHP/Java/Kotlin/C# génèrent un proxy qui passe son compilateur ; `--revert` identique à l'octet |
| **`check` : rejouer par le vrai wrapper** | `diff` utilise un substitut ; que le substitut concorde ne dit rien de la vraie chaîne d'appel | sur un port encore échafaudé, chaque cas dit `want <nil>, got not implemented` |
| **`shadow` / `shadow-report` : les deux côtés avant de basculer** | `enable` est le dernier mètre risqué | les deux côtés tournent, la réponse de l'**original** est rendue, les écarts sont résumés par fonction |

Trois autres différences portent sur la forme du gate : `scaffold` écrit des stubs Go **avec un point d'entrée typé**, `--test-coverage` utilise les tests de l'original pour trouver les exports que personne ne touche, et `analyze` **refuse** closures/Promises/Map/Set/itérateurs avec une raison. Six commandes sont les nôtres (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`) ; l'état face aux 26 commandes amont est dans [PARITY.md](../../PARITY.md).

## Commands

| Commande | Ce qu'elle fait |
| --- | --- |
| `golang-anything analyze <repo>` | Plan de migration classé : unités, exports, maturité, risques |
| `golang-anything profile <repo> -- <workload>` | Ce qui chauffe sous une charge réelle |
| `golang-anything scaffold --unit U <crate>` | Squelette du crate et stubs `port.go`, avec point d'entrée typé |
| `golang-anything record --unit U <crate>` | Enregistre ce que chaque appel renvoie, lève et imprime (`--inputs` rejoue de vrais appels) |
| `golang-anything bridge` / `build` / `fast <crate>` | Écrit `answer.go` / construit les ponts stdio et en processus / seulement en processus |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Compare cas par cas / mesure / nouvelles graines |
| `golang-anything gate <crate>` | La définition de terminé |
| `golang-anything enable` / `disable <crate>` | Bascule les appelants vers Go, ou revient à l'octet près |
| `golang-anything shadow` / `shadow-report <crate>` | Les deux côtés avant bascule, réponse de l'original, écarts enregistrés |
| `golang-anything promote --unit U [--revert] <repo>` | Point d'entrée pour une méthode d'instance sans état (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + carte / `PORT-MAP.md` / régénérer les bindings / empaqueter |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Enregistrer et rejouer un programme entier ; prendre le point d'entrée |
| `golang-anything go <repo> -- <workload>` | Choisir → pont → enregistrer → remettre le port → build, diff, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Auto-contrôle par le vrai wrapper / artefact wasm / supprimer la sortie de build |
| `golang-anything setup` / `doctor` / `mcp` | Enregistrer auprès des agents / vérifier les environnements / serveur MCP |

Les colonnes `Last diff` et `Built` de `map` lisent ce que **cette machine** a laissé : relancer `map` après `diff`/`build` salit deux fichiers versionnés ; un clone propre lit `not run` et `no`.

Tous les arguments : `golang-anything --help`. Comparaison avec [rust-anything](https://github.com/erkamyaman/rust-anything) : [PARITY.md](../../PARITY.md) — **les 26 commandes amont alignées**, plus **6 des nôtres**.

## Security and privacy

`record` exécute **le vrai code de l'original**. Travaillez sur une copie et pointez les services vers une base de test. `record` et `app record` n'écrivent que sous `<repo>/<crate>/` ; `clean` efface.

golang-anything tourne chez vous : la CLI et le serveur MCP n'envoient ni code, ni enregistrements, ni résultats, ne collectent aucune télémétrie et n'exigent aucun compte. Seul sort sur le réseau ce que vous ou votre agent exécutez.

## More

- [docs/manual.md](../manual.md) : le manuel — cycle de vie d'une unité, prise de main, applications entières, performance, livraison, agents, pièges.
- [docs/rounds.md](../rounds.md) : le journal de développement, du plus ancien au plus récent.
- [RECORD.md](../../RECORD.md) : ce qui a été réparé et comment ça a été trouvé.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (les chiffres de performance ne vivent que là).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, voir [LICENSE](../../LICENSE). Les ports et le code généré dans votre dépôt vous appartiennent.

## Community

Questions et idées dans les [issues](https://github.com/XiaoBinGan/golang-anything/issues). Pour démarrer, lisez un tour de [docs/rounds.md](../rounds.md) proche de ce que vous faites.
