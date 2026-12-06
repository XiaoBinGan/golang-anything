<h1 align="center">golang-anything</h1>

<p align="center"><b>Kodu parça parça Go'ya taşıyın; her adım, özgün kodun gerçekte ne yaptığına karşı doğrulanır. Ücretsiz ve açık kaynak, kendi makinenizde çalışır, hesap gerekmez.</b></p>

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="../../PARITY.md"><img src="https://img.shields.io/badge/rust--anything-parity%2026%2F26-111111?style=flat&colorA=111111&colorB=b34a1a" alt="parity"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<p align="center"><b>On dil · gerçek depolardan on bir port <code>gate</code> yeşil · her adımda yeniden çalıştırılabilir bir komut var (2026-12-05 itibarıyla)</b></p>

<sub>[English](README_en.md) · [简体中文](../../README.md) · [繁體中文](README_zh-TW.md) · [日本語](README_ja.md) · [한국어](README_ko.md) · [Deutsch](README_de.md) · [Español](README_es.md) · [Français](README_fr.md) · [Русский](README_ru.md) · [Português (Brasil)](README_pt-BR.md) · [Italiano](README_it.md) · **Türkçe** · [Tiếng Việt](README_vi.md) · [ไทย](README_th.md) · [Bahasa Indonesia](README_id.md)</sub>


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

<p align="center"><sub>Örnek crate üzerinde üç komut: bir port, derlendiğinde değil, özgün kodun cevapları yeniden üretildiğinde biter.</sub></p>

> golang-anything'in içinde çevirici yok. Go'yu sizin kod ajanınız yazar. golang-anything özgün kodun ne yaptığını kaydeder, kaydedilen her durumu porta karşı yeniden oynatır ve ancak hepsi tutunca bitmiş sayar. [Belgeler](../install.md)
>
> [rust-anything](https://github.com/erkamyaman/rust-anything) projesinin **ikinci görevi**: aynı yöntem — davranışı kaydet, portu kanıtla — hedef dil Go. Go'nun karşılığı olmayan yerlerde kendi cevabını verir. [PARITY.md](../../PARITY.md)

**İçindekiler:** [Neden](#why) · [Kurulum](#install) · [Deneyin](#try-it) · [Sonuçlar](#results) · [Nasıl çalışır](#how-it-works) · [Diller](#languages) · [Bu portun Rust'ta olmayan yanı](#this-port-does-what-the-rust-one-cannot) · [Komutlar](#commands) · [Güvenlik ve gizlilik](#security-and-privacy) · [Daha fazla](#more) · [Lisans](#license) · [Topluluk](#community)

## Why

Kod ajanları yeniden yazmayı ucuzlattı. Zor olan sonraki soru: Go sürümü aynı şey mi? Aynı çıktı, aynı hatalar, aynı sınır durumları.

- **Bitmiş, davranıştır; testleriniz değil.** `gate` ancak dört şey sağlanınca geçer: her durum tutar, her dışa aktarımın en az bir durumu vardır, her istisna yolunun başarısız bir durumu vardır, özgün kodda bırakılan her dışa aktarımın bir gerekçesi vardır.
- **Tek seferde tek birim.** Çağıranlar aynı API'yi görür, gerisi yerinde kalır, `disable` bayt bayt geri alır.
- **Bütün uygulamalar da.** Go'dan bir ön kapı girişi tutar, taşınmayan istekler özgün koda gider; program her adımda çalışır.
- **Kendi makinenizde çalışır.** Telemetri yok, hesap yok; `analyze` model kullanmaz, token harcamaz.
- **Başkasının yazdığı gerçek kodda doğrulandı.** Pester 13/13, click 28/28 ve 31/31, commons-lang 10/10 ve 6/6, Newtonsoft.Json 16/16 ve 17/17, rack 35/35 ve 30/30, escape-string-regexp 10/10, symfony/console 29/29.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # kurulu ajanların MCP ayarını yazar; codex TOML yazdırır
golang-anything doctor     # özgün kodun gerektirdiği çalışma ortamlarını, her biri için çözümle denetler
```

Kurulum, `doctor`'ın dokuz denetimi, ajanlara kayıt, kaldırma ve güncelleme: [docs/install.md](../install.md).
**Her komut, argümanları ve tuzaklar: [docs/manual.md](../manual.md).**

## Try it

Bunu ajana bir kez yapıştırın:

```text
golang-anything'i `go install github.com/XiaoBinGan/golang-anything@latest` ile kur, `golang-anything setup` çalıştır,
sonra `golang-anything analyze .` ile bir birim seç, `record` → `scaffold` → port.go doldur → `gate`,
ve ancak gate geçince `enable` yap.
```

Ya da elle:

```sh
golang-anything analyze testdata/sample                    # sıralı plan: birimler, dışa aktarımlar, olgunluk, riskler
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # bitmiş tanımı
```

`go`, "en sıcak birimi seç → köprü → kaydet → portu ajana ver → derle, karşılaştır, gate" zincirini tek komutta yapar ve **yalnızca sıradaki adımı yazdırır**; portu sizin yerinize yazmaz.

## Results

Başkasının kodu, zincirin tamamından geçti (`record` → elle yazılan port → `gate`). Her satır tarih, komut ve eşleştirilmesi gereken anlamla birlikte çalıştırmaya bağlanır: [docs/real-projects.md](../real-projects.md).

| Proje | Taşınan | Davranış | Eşleştirilen anlam |
| --- | --- | --- | --- |
| [Pester](../real-projects.md) | PowerShell `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")` **bir kez** döner; `$true -eq "a b  c"` doğrudur |
| [click](../real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | iki karakterli önekler; genişliği **0** olan sütun da sonuçta görünür |
| [commons-lang](../real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` **null** olabilir: `negate(null)` null'dır |
| [Newtonsoft.Json](../real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` **16 bit işaretsiz** dönüşümdür: `-13 → '#'` |
| [rack](../real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` tek öğede **`nil`** verir |
| [escape-string-regexp](../real-projects.md) | varsayılan dışa aktarım | 10/10 | `-` için `\x2d` yazılmalı |
| [symfony/console](../real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | sondaki ters eğik çizgiler **aynı sayıda NUL baytına** dönüşür: `"x\" → "x\0"` |

Aynı depoların **taşınabilirlik** sayıları (`analyze`, port sayısı değil): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` **0 birim** (ESM dışa aktarımı olmayan tek UMD dosyası).

Diller arası çağrılar gerçekten çalışıyor:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Bitmiş, davranıştır.** `record` özgün kodu üretilmiş ve verilmiş girdilerle çalıştırır; her çağrının döndürdüğü, fırlattığı ve yazdırdığı şeyi `cases.jsonl` içine kaydeder. `gate` dört şey ister; `check` öteki yol: durumları `diff`'in vekili yerine **gerçek sarmalayıcıdan** (`index.cjs`, `portctl`) geçirir.

**Yapmadığı şey:** `gate` sizin testlerinizi de gofmt/vet'i de çalıştırmaz — o, bu deponun kendi `make check`'idir.

**Tek seferde tek birim.** `analyze` yalnızca rapor eder; `go` seç → scaffold → kaydet → köprü → derle yapar ve **yalnızca sıradaki adımı** yazdırır; `gate`'i siz çalıştırırsınız, `enable` ancak hepsi tutunca. `disable` bayt bayt geri alır.

**Üç köprü, hızlısı cgo'suz.** Uzun ömürlü stdio süreci, `c-shared` süreç içi köprü (`fast`) ve `wasm`. Ölçülen dört adım: JSON iki yönlü 1.4–2.0 µs → ayrı argümanlar 0.73 µs → tek dizge girişi 0.21–0.23 µs → **toplu tipli çağrı 0.051 µs**. Diğer yarısı da açık: **tek çağrı rust-anything'den yaklaşık 3 kat yavaş** (0.215'a karşı 0.073 µs, yapısal); aşağı inen tek biçim **toplu** olan.

**Bütün uygulamalar: CLI ve sunucular.** `app record` bir süreci (çıkış kodu, stdout, stderr, yazılan dosyalar) ya da `--http` ile sunucunun yanıtlarını kaydeder; `front-door new` girişi devralan ikiliyi üretir, `wire` istekleri tek tek taşır, `lift` geri düşme oranı sıfırlanınca saf Go programı bırakır.

**Özgün kod değişmeye devam mı ediyor?** `fuzz` yeni tohumlarla kaydın kaçırdığını arar; `refresh` bağları yeniden üretir ve baytların değişip değişmediğini söyler; `map` her birimi, crate'ini, durum sayısını ve son diff'i listeler.

## Languages

**Yol haritasında on beş dil var**: onu bağlı (parse → record → gate çalışıyor), beşinin dilbilgisi bağımlılıkta ama bağlanmadı. İlk tablo yol haritası, ikincisi çağıranları **devralabilen** dokuz dil; `enable` özgün kodu değiştirir ve o tablonun her satırı kodla denetlenir.

| Dil | Durum | Nerede doğrulandı |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | gerçek depo `port-rs`, `gate` 328/328; `enable`/`disable` bayt bayt aynı |
| Python | Tested | bu deponun fixture'ı; `record` 19 durum |
| Ruby | Tested | aynı fixture; `promote` sınıfı yeniden açar |
| PHP | Tested | aynı fixture; vekil `php -l` geçer |
| Java | Tested | aynı fixture; vekil `javac` geçer |
| Kotlin | Tested | aynı fixture; `object`/companion/`@JvmStatic` dahil |
| C# | Tested | aynı fixture; vekil `dotnet build` geçer |
| PowerShell | Tested | aynı fixture; `enable` sonrası `Get-Twice 3` 7 döner |
| C | Tested | aynı fixture; sweep her turda çalıştırır |
| C++ | Tested | aynı fixture; sweep her turda çalıştırır |
| Swift | Planned | dilbilgisi bağımlılıkta; üç adım [ROADMAP](../../ROADMAP.md) §6'da |
| Scala | Planned | aynı |
| Lua | Planned | aynı |
| Bash | Planned | aynı |
| Elixir | Planned | aynı |

**Verified** = başkasının gerçek kodunda uçtan uca geçti; **Tested** = bu deponun testleri ve dokuz dilli sweep kapsıyor; **Planned** = dilbilgisi `smacker/go-tree-sitter` içinde, dışa aktarım çıkarımı, kaydedici ve devralma henüz yok — **bağlanmadan aşağıdaki tabloya yazılmaz**. [docs/enable.md](../enable.md), [docs/python.md](../python.md).

## This port does what the Rust one cannot

Aynı yöntem, Go tarafında [rust-anything](https://github.com/erkamyaman/rust-anything)'de olmayan altı şey:

| Eklediğimiz | Neden gerekli | Kanıt |
| --- | --- | --- |
| **Üç köprü**: stdio / `c-shared` / wasm | Rust napi-rs ile sürece girer; Go'nun karşılığı yok, bu yüzden köprünün kendisi tasarım nesnesi oldu | `bridge` uzun ömürlü süreci yazar, `fast` yalnızca süreç içi köprüyü, `wasm` üçüncü ürünü |
| **Toplu tipli çağrı 0.051 µs** | tek çağrı ~3 kat yavaş (0.215'a karşı 0.073); aşağı inen tek biçim toplu olan | ölçülen dört adım: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051** ([PERF.md](../../PERF.md)) |
| **`jswire` JSON'un taşıyamadığını korur** | `-0`, UTF-16 vekil çiftleri ve `undefined` JSON'da `0`, bozuk metin ve `null` olur | tel biçiminde `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` var |
| **`promote`: durum tutmayan örnek yöntemi de taşınır** | kütüphane yöntemleri çoğunlukla örnek yöntemi, köprü ise işlev taşır | Ruby sınıfı yeniden açar; PHP/Java/Kotlin/C# vekil üretip kendi derleyicisinden geçirir; `--revert` bayt bayt aynı |
| **`check`: gerçek sarmalayıcıdan yeniden oynatma** | `diff` vekil kullanır; vekilin tutması gerçek çağrı zincirinin tutması değildir | port iskeletken her durum `want <nil>, got not implemented` der |
| **`shadow` / `shadow-report`: geçişten önce iki tarafı çalıştır** | `enable` son metrenin riski | iki taraf çalışır, **özgün kodun** cevabı döner, farklar işlev bazında özetlenir |

Üç fark daha gate biçiminde: `scaffold` **tipli girişi olan** Go iskeleti yazar, `--test-coverage` özgün testlerle kimsenin dokunmadığı dışa aktarımları bulur, `analyze` closure/Promise/Map/Set/yineleyicileri **gerekçesiyle reddeder**. Altı komut bizim (`check` `fast` `scaffold` `shadow-report` `wasm` `promote`); yukarı akıştaki 26 komutla durum [PARITY.md](../../PARITY.md).

## Commands

| Komut | Ne yapar |
| --- | --- |
| `golang-anything analyze <repo>` | Sıralı taşıma planı: birimler, dışa aktarımlar, olgunluk, riskler |
| `golang-anything profile <repo> -- <workload>` | Gerçek yük altında ne sıcak |
| `golang-anything scaffold --unit U <crate>` | crate iskeleti ve `port.go` taslakları, tipli girişle |
| `golang-anything record --unit U <crate>` | Her çağrının döndürdüğünü, fırlattığını ve yazdırdığını kaydeder (`--inputs` gerçek çağrıları oynatır) |
| `golang-anything bridge` / `build` / `fast <crate>` | `answer.go` yazar / stdio ve süreç içi köprüyü derler / yalnızca süreç içi |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Durum durum karşılaştırma / süre ölçümü / yeni tohumlar |
| `golang-anything gate <crate>` | Bitmiş tanımı |
| `golang-anything enable` / `disable <crate>` | Çağıranları Go'ya geçirir ya da bayt bayt geri alır |
| `golang-anything shadow` / `shadow-report <crate>` | Geçişten önce iki tarafı çalıştırır, özgün cevabı döndürür, farkları kaydeder |
| `golang-anything promote --unit U [--revert] <repo>` | Durum tutmayan örnek yöntem için giriş (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + kart / `PORT-MAP.md` / bağları yenile / paketle |
| `golang-anything app record` / `app replay` / `front-door new` / `wire` / `lift` | Bütün programı kaydet ve oynat; girişi devral |
| `golang-anything go <repo> -- <workload>` | Seç → köprü → kaydet → portu devret → derle, karşılaştır, gate |
| `golang-anything check` / `wasm` / `clean <crate>` | Gerçek sarmalayıcıdan öz denetim / wasm ürünü / derleme çıktısını sil |
| `golang-anything setup` / `doctor` / `mcp` | Ajanlara kaydet / ortamları denetle / MCP sunucusu |

`map`'in `Last diff` ve `Built` sütunları **bu makinenin** bıraktığını okur: `diff`/`build` sonrası `map`'i yeniden çalıştırmak sürümdeki iki dosyayı kirletir; temiz bir klon `not run` ve `no` okur.

Tüm argümanlar: `golang-anything --help`. [rust-anything](https://github.com/erkamyaman/rust-anything) ile karşılaştırma: [PARITY.md](../../PARITY.md) — **yukarı akıştaki 26 komutun tamamı hizalı**, artı **6 kendi komutumuz**.

## Security and privacy

`record` **özgün kodun gerçek kodunu çalıştırır**. Bir kopya üzerinde çalışın, servisleri test veritabanına yönlendirin. `record` ve `app record` yalnızca `<repo>/<crate>/` altına yazar; `clean` temizler.

golang-anything kendi makinenizde çalışır: CLI ve MCP sunucusu kodu, kaydı ve sonucu hiçbir yere göndermez, telemetri toplamaz, hesap istemez. Ağa yalnızca sizin ya da ajanınızın çalıştırdığı şey çıkar.

## More

- [docs/manual.md](../manual.md): kılavuz — bir birimin yaşam döngüsü, devralma, bütün uygulamalar, başarım, teslim, ajanlar, tuzaklar.
- [docs/rounds.md](../rounds.md): geliştirme günlüğü, eskiden yeniye.
- [RECORD.md](../../RECORD.md): ne düzeltildi, nasıl bulundu.
- [PARITY.md](../../PARITY.md), [PERF.md](../../PERF.md) (başarım sayıları yalnızca orada).
- [docs/real-projects.md](../real-projects.md), [docs/enable.md](../enable.md), [docs/install.md](../install.md), [docs/python.md](../python.md).
- [ROADMAP.md](../../ROADMAP.md), [CONTRACT.md](../../CONTRACT.md), [CHANGELOG.md](../../CHANGELOG.md), [CONTRIBUTING.md](../../CONTRIBUTING.md), [RELEASE.md](../../RELEASE.md).

## License

MIT, bkz. [LICENSE](../../LICENSE). Deponuzdaki portlar ve üretilen kod sizindir.

## Community

Sorular ve fikirler [issues](https://github.com/XiaoBinGan/golang-anything/issues) üzerinden. Başlarken, yaptığınız işe yakın bir turu [docs/rounds.md](../rounds.md) içinde okuyun.
