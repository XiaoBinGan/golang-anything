package analyze

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Severity is a risk's weight class. The values match rust-anything's serialized
// Severity enum, so a catalog reader sees the same low/medium/high scale.
type Severity string

const (
	SeverityLow    Severity = "low"
	SeverityMedium Severity = "medium"
	SeverityHigh   Severity = "high"
)

// Weight is the readiness penalty a risk of this severity contributes per occurrence.
func (s Severity) Weight() float64 {
	switch s {
	case SeverityHigh:
		return 6
	case SeverityMedium:
		return 3
	default:
		return 1
	}
}

// Label is the human spelling used in reports.
func (s Severity) Label() string {
	label := string(s)
	if label == "" {
		return label
	}
	return strings.ToUpper(label[:1]) + label[1:]
}

// RiskSpec is one entry in the source-language risk catalog: what the risk is,
// how heavy it is, and how to account for it when porting to Go.
type RiskSpec struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Severity Severity `json:"severity"`
	Weight   float64  `json:"weight"`
	Guidance string   `json:"guidance"`
}

type riskCatalogEntry struct {
	spec    RiskSpec
	aliases []string
}

// riskCatalog follows rust-anything's src/risks.rs order and severity table. The
// wording targets Go, not Rust: the tool on this side emits Go. Old sentence-shaped
// risk kinds stay aliases so existing analyzers and JSON readers keep working.
var riskCatalog = []riskCatalogEntry{
	{
		spec: RiskSpec{
			ID: "string-offsets", Title: "String offsets and slicing", Severity: SeverityHigh, Weight: 6,
			Guidance: "Go slices strings at UTF-8 byte offsets and indexes bytes (`s[i]`). Convert offsets from the source's indexing units (UTF-16 code units, runes or grapheme clusters) as needed, and test with non-ASCII text.",
		},
	},
	{
		spec: RiskSpec{
			ID: "regex-syntax", Title: "Regex features the `regexp` package lacks", Severity: SeverityHigh, Weight: 6,
			Guidance: "Go's `regexp` package (RE2) has no lookaround or backreferences, and source regexes may use a different escaping and Unicode model. Rewrite unsupported patterns or keep that part in the source language, and test `\\w`, `\\b` and case folding on non-ASCII text.",
		},
		aliases: []string{"Regex features the `regex` crate lacks"},
	},
	{
		spec: RiskSpec{
			ID: "dynamic-regex", Title: "Regexes built at runtime", Severity: SeverityHigh, Weight: 6,
			Guidance: "Patterns come from data or config in the source language's regex syntax. Go's `regexp` syntax differs and rejects constructs such as lookaround, so user-visible behavior can change. Pin it with tests on real patterns.",
		},
	},
	{
		spec: RiskSpec{
			ID: "dynamic-code", Title: "Dynamic code (eval, new Function, computed import)", Severity: SeverityHigh, Weight: 6,
			Guidance: "eval, code built and run at runtime, and computed imports have no Go equivalent. Keep this part in the source language or replace it with an explicit registry.",
		},
		aliases: []string{"Dynamic code (eval, code built at runtime, computed import)"},
	},
	{
		spec: RiskSpec{
			ID: "dynamic-typing", Title: "Dynamic typing", Severity: SeverityMedium, Weight: 3,
			Guidance: "Values whose shape is checked at runtime need an explicit Go struct, interface or `any` with checked type assertions.",
		},
	},
	{
		spec: RiskSpec{
			ID: "ordered-collections", Title: "Insertion-ordered maps and object keys", Severity: SeverityMedium, Weight: 3,
			Guidance: "JS Map, Set and object keys keep insertion order. Go maps do not: keep a separate key slice or ordered structure wherever order reaches output, and preserve delete and reinsert position.",
		},
	},
	{
		spec: RiskSpec{
			ID: "exceptions", Title: "Exceptions", Severity: SeverityLow, Weight: 1,
			Guidance: "Represent source exceptions as returned `error` values (or panic only where the source panics). Preserve the original exception type and message when errors cross the bridge.",
		},
	},
	{
		spec: RiskSpec{
			ID: "async", Title: "Async and promises", Severity: SeverityMedium, Weight: 3,
			Guidance: "Promises and futures become goroutines, channels or synchronous calls. Bridge with an async-capable boundary, or keep the async shell in the source language and port the synchronous core.",
		},
	},
	{
		spec: RiskSpec{
			ID: "generators", Title: "Generators", Severity: SeverityMedium, Weight: 3,
			Guidance: "Lazy generators become iterators (Go 1.23 `iter.Seq`), callbacks, or a collected slice across the bridge.",
		},
	},
	{
		spec: RiskSpec{
			ID: "class-inheritance", Title: "Class inheritance", Severity: SeverityMedium, Weight: 3,
			Guidance: "Class hierarchies become interfaces plus composition; `instanceof` checks become type switches or explicit tags.",
		},
	},
	{
		spec: RiskSpec{
			ID: "reflection", Title: "Reflection and prototypes", Severity: SeverityMedium, Weight: 3,
			Guidance: "Proxy, Reflect, Symbol and prototype tricks need a redesign, not a line-by-line translation.",
		},
	},
	{
		spec: RiskSpec{
			ID: "callbacks", Title: "Callback-shaped APIs", Severity: SeverityMedium, Weight: 3,
			Guidance: "Function-typed values cross the bridge on every call. Keep boundaries coarse: pass data in, get data out.",
		},
	},
	{
		spec: RiskSpec{
			ID: "number-semantics", Title: "Number semantics", Severity: SeverityLow, Weight: 1,
			Guidance: "Numbers differ between languages in width, rounding, parsing and printing. Pick Go integer and float types deliberately and record values at the edges.",
		},
	},
	{
		spec: RiskSpec{
			ID: "json", Title: "JSON round-trips", Severity: SeverityLow, Weight: 1,
			Guidance: "JSON key order and number formatting must match the source if the result is user-visible: Go's `encoding/json` sorts map keys and formats floats differently. Check the exact output at the edges.",
		},
	},
	{
		spec: RiskSpec{
			ID: "integer-semantics", Title: "Integer width and overflow", Severity: SeverityMedium, Weight: 3,
			Guidance: "Python ints never overflow; C, Go and Java ints wrap or are undefined on overflow. Pick int64, big.Int or fixed-width types deliberately, and use explicit wrapping where the source wraps.",
		},
	},
	{
		spec: RiskSpec{
			ID: "division-semantics", Title: "Division and modulo", Severity: SeverityMedium, Weight: 3,
			Guidance: "Languages differ in rounding, the sign of the remainder, a zero divisor and `MIN / -1`. Go's `/` and `%` truncate toward zero, the remainder takes the sign of the dividend, integer division by zero panics, and the most negative value divided by -1 wraps to itself: use explicit checks or helpers where the source differs.",
		},
	},
	{
		spec: RiskSpec{
			ID: "unordered-iteration", Title: "Hash iteration order", Severity: SeverityHigh, Weight: 6,
			Guidance: "Set and map iteration order comes from the source language's hash function. A Go map also randomizes iteration: sort before output, or make the order part of the contract.",
		},
	},
	{
		spec: RiskSpec{
			ID: "pointers", Title: "Pointers and manual memory", Severity: SeverityHigh, Weight: 6,
			Guidance: "Pointer arithmetic and manual memory become slices, indices and owned values. Code that exposes pointers across the boundary needs `unsafe`, isolated and explained.",
		},
	},
	{
		spec: RiskSpec{
			ID: "concurrency", Title: "Concurrency", Severity: SeverityMedium, Weight: 3,
			Guidance: "Threads, goroutines and locks need an explicit Go design (channels, `sync`, context cancellation), not a line-by-line translation; keep concurrency in the caller where possible.",
		},
	},
	{
		spec: RiskSpec{
			ID: "null-references", Title: "Null references", Severity: SeverityMedium, Weight: 3,
			Guidance: "Any reference may be null in the source: decide per parameter whether it is a pointer, a checked interface or `nil`, or a zero value, and what null means.",
		},
	},
	{
		spec: RiskSpec{
			ID: "monkeypatching", Title: "Runtime changes to code", Severity: SeverityHigh, Weight: 6,
			Guidance: "Code that rewrites classes or modules at runtime has no Go equivalent: keep it in the source language and port the stable parts.",
		},
	},
	{
		spec: RiskSpec{
			ID: "already-compiled", Title: "Already compiled (numba, Cython, JAX)", Severity: SeverityMedium, Weight: 3,
			Guidance: "numba, Cython and JAX already compile this code to machine code: a Go port is unlikely to run much faster. Port it for a pure Go app, not for speed, and profile first. Its floats may not match Go's bit for bit (fastmath, operation order): record with `--float-tolerance`.",
		},
	},
	{
		spec: RiskSpec{
			ID: "array-parameters", Title: "numpy array parameters", Severity: SeverityHigh, Weight: 6,
			Guidance: "`record` passes JSON values, never numpy arrays, so a function that takes `np.ndarray` gets no valid cases on the unit path. Record the app instead (`app record`, `app replay`), or port the function together with a caller that takes and returns plain lists.",
		},
	},
	{
		spec: RiskSpec{
			ID: "platform-specific", Title: "Platform-specific C (asm, volatile, bitfields, packing)", Severity: SeverityHigh, Weight: 6,
			Guidance: "This C depends on its target: register access, memory layout, the compiler's type sizes or its assembly. A recording on this machine says nothing about the target, and battle-tested driver or firmware code gains little from a rewrite: keep it in C and port the portable logic around it.",
		},
	},
	{
		spec: RiskSpec{
			ID: "clock-and-random", Title: "Clock and random numbers", Severity: SeverityLow, Weight: 1,
			Guidance: "Results that depend on the time or on random numbers differ on every run, so a plain recording cannot pin them down. Record with `record --pin-clock` where available (TS/JS and Python), which supplies fixed time and random values, or pass the time and seed in as parameters.",
		},
	},
	{
		spec: RiskSpec{
			ID: "pipeline-output", Title: "Implicit output and the pipeline", Severity: SeverityMedium, Weight: 3,
			Guidance: "Every value a PowerShell function does not assign or discard is output, not only what `return` names, and arrays unroll on the way out: no output reads as `$null`, one item as that item, `,@(x)` keeps the array. `$r = f ...` is what callers see, so the bridge records and compares that value; the port returns it whole (a slice for several items). `Write-Host` text and non-terminating `Write-Error` records go to other streams: recorded as `output`, which a port cannot produce, so such cases fail until the function stops writing them.",
		},
	},
	{
		spec: RiskSpec{
			ID: "case-insensitive", Title: "Case-insensitive comparison", Severity: SeverityMedium, Weight: 3,
			Guidance: "`-eq`, `-ne`, `-like`, `-match`, `-replace`, `-split`, `-contains`, `-in`, `switch` and `@{}` keys ignore case unless written `-ceq`, `-cmatch`, `switch -CaseSensitive`. Go's `==`, `strings.Contains` and map keys do not: compare with `strings.EqualFold` or a folded key, and write regexes with `(?i)`. Test with non-ASCII letters: .NET folds with invariant culture rules.",
		},
	},
	{
		spec: RiskSpec{
			ID: "loose-conversion", Title: "Implicit type conversion", Severity: SeverityMedium, Weight: 3,
			Guidance: "PowerShell converts the right operand to the left one's type (`'10' -eq 10` is true, `10 -eq '10.0'` is true, `'a' + 1` is `a1`), `/` on two integers gives a double (`5 / 2` is 2.5), an `[int]` that overflows becomes a `[double]`, and `[int]` casts round halves to even (`[int]2.5` is 2). `$null -eq $x` and `$x -eq $null` differ when `$x` is an array (the second filters it). Write each conversion out in Go and record cases at the edges.",
		},
	},
	{
		spec: RiskSpec{
			ID: "intl", Title: "Intl and locale-aware strings", Severity: SeverityHigh, Weight: 6,
			Guidance: "`Intl.Segmenter`, `Intl.Collator`, `normalize` and the `toLocale*` methods run on the engine's ICU data. Go's standard library lacks these APIs; use `golang.org/x/text` for collation and normalization and an explicit grapheme-segmentation library where needed, but engines still differ at the edges: V8 splits a katakana compound such as \"ドラゴンクエスト\" with its CJK dictionary where ICU4X keeps it whole. Record CJK, Thai and accented inputs, and list a difference you accept in `known-diffs.jsonl`.",
		},
	},
	{
		spec: RiskSpec{
			ID: "date-parsing", Title: "Date parsing", Severity: SeverityHigh, Weight: 6,
			Guidance: "`Date.parse` and `new Date(string)` accept implementation-defined formats: V8 takes `Wed, 25 Nov 2026 10:00:00 GMT`, `May 1, 21` and `Wed Sep 1 2021 08:43:51 (Coordinated Universal Time)`, rolls `2026-02-30` over to 2 March, and reads a date-time without a zone in local time. Go's `time.Parse` accepts an explicit layout only. Port the formats the data really holds, and test them with a generator of date strings, not only the recorded cases: dates inside other encodings rarely come out of `record` or `fuzz`.",
		},
	},
	{
		spec: RiskSpec{
			ID: "web-apis", Title: "URL and encoding APIs", Severity: SeverityMedium, Weight: 3,
			Guidance: "`new URL` and `URLSearchParams` follow the WHATWG URL standard, while Go's `net/url` is looser and keeps different escaping and default-port behavior. `atob` validates its input before decoding, `TextDecoder` replaces bad UTF-8 and drops a leading BOM, `btoa` takes Latin-1: port each exactly, and record malformed inputs.",
		},
	},
	{
		spec: RiskSpec{
			ID: "swift-traps", Title: "Runtime traps (overflow, `!`, index out of range)", Severity: SeverityMedium, Weight: 3,
			Guidance: "Swift stops on integer overflow, `!` on `nil`, out-of-range indexing, `Int(Double)` out of range and division by zero, while Go wraps integer overflow, has no force unwrap, and panics on out-of-range indexing and integer division by zero. `record` keeps such a case as a trap: reproduce Swift's trap with explicit checks and panic or error propagation at the bridge, and record both the failing and nearby valid cases.",
		},
	},
	{
		spec: RiskSpec{
			ID: "grapheme-strings", Title: "Strings counted in grapheme clusters", Severity: SeverityMedium, Weight: 3,
			Guidance: "A Swift `String`'s `count`, indices, `prefix`, `reversed` and `first` work on grapheme clusters (\"👍🏽\" is 1, \"e\\u{301}\" is 1), and `==` compares canonical equivalence (\"é\" equals \"e\\u{301}\"). Go's `len`, `utf8.RuneCountInString`, range and `==` count bytes or runes and compare bytes: use a grapheme segmenter for counting and slicing, and compare NFC forms (`golang.org/x/text/unicode/norm`). Record emoji, flags and combining marks.",
		},
	},
	{
		spec: RiskSpec{
			ID: "double-formatting", Title: "Double to text", Severity: SeverityLow, Weight: 1,
			Guidance: "`\\(x)`, `String(x)` and `description` of a `Double` print the shortest digits that read back the same, with `.0` on whole numbers (`1.0`), exponents from 1e16 and below 1e-4 (`1e+16`, `1e-05`), and `inf`, `-inf`, `nan`. Go's `strconv.FormatFloat` and `%v` follow different rules (`1`, `1e+16`, `1e-05`, `+Inf`, `NaN`). Write Swift's rules out in the port and record whole numbers, tiny and huge values.",
		},
	},
	{
		spec: RiskSpec{
			ID: "shared-state", Title: "State outside the arguments (globals, environment)", Severity: SeverityMedium, Weight: 3,
			Guidance: "A function that reads or changes a module, package or global variable, or reads the environment, does not depend on its arguments alone: a port owns a second copy of the variable (other code of the source module no longer sees its changes) and a recording holds this machine's value. `bridge` keeps such an export in the source language; port it together with the state, or pass the state in as a parameter.",
		},
	},
	{
		spec: RiskSpec{
			ID: "app-state", Title: "Global and app state", Severity: SeverityMedium, Weight: 3,
			Guidance: "The result depends on state the running app owns: a singleton reached through a static accessor (`LocaleManager.instance()`, `getInstance()`) or a static field that changes. A port has no such state to read, so `bridge` keeps a function that reads it, directly or through the unit's other functions, in the original. Port the pure part with that state as parameters (the locale, the visitor id) and leave the read in the caller.",
		},
	},
}

// RiskCatalog returns the catalog in upstream order. Each call returns a fresh copy,
// so a caller changing a spec cannot change what later readers see.
func RiskCatalog() []RiskSpec {
	out := make([]RiskSpec, len(riskCatalog))
	for i, entry := range riskCatalog {
		out[i] = entry.spec
	}
	return out
}

var riskIndex = sync.OnceValue(func() map[string]int {
	index := make(map[string]int, len(riskCatalog)*4)
	for i, entry := range riskCatalog {
		keys := append([]string{entry.spec.ID, entry.spec.Title}, entry.aliases...)
		for _, key := range keys {
			index[key] = i
			index[strings.ToLower(key)] = i
		}
	}
	return index
})

var riskOrder = sync.OnceValue(func() map[string]int {
	order := make(map[string]int, len(riskCatalog))
	for i, entry := range riskCatalog {
		order[entry.spec.ID] = i
	}
	return order
})

// LookupRisk finds a risk by catalog id, title or legacy title, ignoring surrounding
// whitespace and ASCII case.
func LookupRisk(kind string) (RiskSpec, bool) {
	kind = strings.TrimSpace(kind)
	if i, ok := riskIndex()[kind]; ok {
		return riskCatalog[i].spec, true
	}
	if i, ok := riskIndex()[strings.ToLower(kind)]; ok {
		return riskCatalog[i].spec, true
	}
	return RiskSpec{}, false
}

// GuidanceFor returns the catalog guidance for one source language. A report with
// several different languages gets the neutral guidance instead of guessing.
func (s RiskSpec) GuidanceFor(language string) string {
	lang := normalizeRiskLanguage(language)
	switch s.ID {
	case "number-semantics":
		switch lang {
		case "ts":
			return "JS numbers are f64; bitwise ops truncate to i32; parseInt is lenient. Pick Go integer types deliberately. Printing differs: `${n}` gives `1e+21`, `1e-7` and `0` for -0 where Go's `strconv.FormatFloat(..., 'g', -1, 64)` and `fmt` differ, so pin the formatting. `Math.round` rounds halves up (-2.5 gives -2), Go's `math.Round` rounds away from zero: port the rule. `toFixed` rounds exact halves up ((2.5).toFixed(0) is \"3\"), Go's `fmt` rounds to even."
		case "python":
			return "Python ints have no width: `&`, `|`, `^` and `>>` work on any size and read a negative number as two's complement with endless sign bits (`(1 << 70) | 1` is exact). A Go integer has a fixed width: pick `int64`, `big.Int` or explicit width deliberately, and test negative values and values past 64 bits."
		case "php":
			return "PHP `/` gives an int when both operands are ints, or numeric strings that read as ints, and divide exactly (`6 / 3` and `\"6\" / \"3\"` are `2`), and a float otherwise (`7 / 2` is `3.5`), where Go's `/` on two integers truncates. Decide the result type per call, and record exact and inexact divisions. `PHP_INT_MIN / -1` is a float, and a zero divisor throws DivisionByZeroError."
		case "csharp":
			return "C# `decimal` is a base-10 type with 28 to 29 digits: `0.1m + 0.2m` is exactly `0.3m` and `1.10m` keeps its trailing zero. Go has no such built-in type, and no JSON number or `float64` keeps it exactly. Keep that method in C#, or pass the value as a string through a wrapper and use a decimal library inside the port."
		}
	case "division-semantics":
		switch lang {
		case "python", "ruby":
			ops, example, floats := "`//` and `%`", "Python's `7 // -2`", "Floats floor too, but the formulas are for ints: `1.0 // 0.1` is 9.0 where `math.Floor(1.0 / 0.1)` is 10. A zero divisor raises ZeroDivisionError for ints and floats; Go panics on integer division by zero and gives an infinity or NaN for floats. Python ints never overflow, but Go's minimum integer divided by -1 wraps to itself and its remainder is 0: check the source's behavior and use explicit helpers where needed."
			if lang == "ruby" {
				ops, example, floats = "`/` and `%`", "Ruby's `7 / -2`", "The quotient formula is for integers: a float `/` does not floor, and by zero it gives an infinity or NaN. A float `%` floors too (`-7.5 % 2` is 0.5). An integer zero divisor raises ZeroDivisionError, where Go panics on integer division by zero and gives an infinity or NaN for floats."
			}
			name := riskLanguageName(lang)
			return fmt.Sprintf("%s integer %s floor toward negative infinity and the remainder takes the sign of the divisor. Go's `/` and `%%` truncate. `div_euclid` and `rem_euclid` equal the floor forms only for a positive divisor (`7.div_euclid(-2)` is -3, %s is -4): write `q := a / b; if a%%b != 0 && (a < 0) != (b < 0) { q-- }` and `r := a %% b; if r != 0 && (r < 0) != (b < 0) { r += b }`, and record negative divisors. %s", name, ops, example, floats)
		case "c":
			return "C integer `/` and `%` truncate toward zero and the remainder takes the sign of the dividend, matching Go: do not add a floor correction or switch to Euclidean forms, since each changes results when an operand is negative. Integer division by zero and `INT_MIN / -1` (also `INT_MIN % -1`) are undefined behavior in C, where Go panics or wraps: check the divisor first or use explicit helpers. A `short` or `char` divides as `int`: widen it first."
		case "go":
			return "Go integer `/` and `%` truncate toward zero and the remainder takes the sign of the dividend. Keep that behavior: do not add a floor correction or switch to Euclidean forms, since each changes results when an operand is negative. An integer zero divisor panics in Go, so return an error where the source reports one. The most negative value divided by -1 wraps to itself and its remainder is 0; choose the same width as the source and check for a zero divisor explicitly."
		case "java", "kotlin":
			return "Java and Kotlin integer `/` and `%` truncate toward zero and the remainder takes the sign of the dividend, matching Go: do not add a floor correction or switch to Euclidean forms, since each changes results when an operand is negative. An integer zero divisor throws ArithmeticException: return an error, since Go panics. `MIN_VALUE / -1` wraps to `MIN_VALUE` and `MIN_VALUE % -1` is 0; choose Go's type width deliberately (`int32` for an int, short or byte, `int64` for a long) and check the zero divisor first. Float division by zero gives an infinity or NaN, as in Go."
		case "csharp":
			return "C# integer `/` and `%` truncate toward zero and the remainder takes the sign of the dividend, matching Go: do not add a floor correction or switch to Euclidean forms, since each changes results when an operand is negative. An integer or `decimal` zero divisor throws DivideByZeroException, and `int.MinValue / -1` and `int.MinValue % -1` throw OverflowException on .NET, also in `unchecked`: return an error for both, with explicit checks at the source's width (`int32` for `int`, `short` and `sbyte`, which C# divides as `int`, and `int64` for `long`). `double` and `float` division by zero gives an infinity or NaN, as in Go."
		case "php":
			return "PHP integer `/` and `%` truncate toward zero and the remainder takes the sign of the dividend, matching Go: do not add a floor correction or switch to Euclidean forms, since each changes results when an operand is negative. A zero divisor throws DivisionByZeroError for `%` and `intdiv`, and `intdiv(PHP_INT_MIN, -1)` throws ArithmeticError: return errors at the bridge. `PHP_INT_MIN % -1` is 0, matching Go; `%` turns float operands into ints first. `fmod` with a zero divisor gives NAN and float signs differ from Go's `math.Mod`: port that rule separately."
		}
	case "ordered-collections":
		switch lang {
		case "php":
			return "PHP arrays keep insertion order. Go maps do not: keep a separate key slice or ordered map wherever order reaches output, and preserve the position rules of `unset($a[$k])` (including whether a later insert reuses the slot)."
		case "ruby":
			return "A Ruby `Hash` keeps insertion order. Go maps do not: keep a separate key slice or ordered map wherever order reaches output, and preserve `Hash#delete` and reinsert position semantics."
		case "powershell":
			return "A PowerShell `[ordered]` table keeps insertion order. Go maps do not: keep a separate key slice or ordered map wherever order reaches output, and preserve the `.Remove(key)` and reinsert position semantics."
		}
	case "clock-and-random":
		if lang != "" && lang != "ts" && lang != "python" {
			name := riskLanguageName(lang)
			return fmt.Sprintf("Results that depend on the time or on random numbers differ on every run, so a recording cannot pin them down, and `record` cannot fix the clock or the seed of a %s original. `bridge` keeps a function that takes nothing and reads the clock or randomness in %s, since its one recorded case is one moment. For the others, pass the time and the seed in as parameters, so the same arguments give the same result in the original and in the port.", name, name)
		}
	}
	return s.Guidance
}

// RiskGuideEntry is one risk present in a report, resolved through the catalog when
// possible. Unknown kinds stay visible instead of disappearing from the guide.
type RiskGuideEntry struct {
	ID       string   `json:"id,omitempty"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Severity Severity `json:"severity"`
	Weight   float64  `json:"weight"`
	Guidance string   `json:"guidance"`
}

// RiskGuide returns one entry per distinct risk in the report, in catalog order.
// Catalog aliases collapse to one entry; kinds outside the catalog follow, sorted
// by name, with their reported weight.
func (r *Report) RiskGuide() []RiskGuideEntry {
	if r == nil {
		return nil
	}
	collected := map[string]RiskGuideEntry{}
	for _, unit := range r.Units {
		for _, risk := range unit.Risks {
			if _, ok := collected[guideKey(risk.Kind)]; ok {
				continue
			}
			if spec, ok := LookupRisk(risk.Kind); ok {
				entry := RiskGuideEntry{
					ID: spec.ID, Kind: spec.Title, Title: spec.Title,
					Severity: spec.Severity, Weight: spec.Weight,
					Guidance: spec.GuidanceFor(r.Language),
				}
				collected[guideKey(risk.Kind)] = entry
				continue
			}
			severity := severityForWeight(risk.Weight)
			collected[guideKey(risk.Kind)] = RiskGuideEntry{
				Kind: risk.Kind, Title: risk.Kind, Severity: severity, Weight: risk.Weight,
				Guidance: "No catalog guidance is available for this risk kind; review the reported lines before porting.",
			}
		}
	}
	if len(collected) == 0 {
		return nil
	}
	out := make([]RiskGuideEntry, 0, len(collected))
	for _, entry := range collected {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		oi, iKnown := riskOrder()[out[i].ID]
		oj, jKnown := riskOrder()[out[j].ID]
		switch {
		case iKnown && jKnown:
			return oi < oj
		case iKnown != jKnown:
			return iKnown
		default:
			return out[i].Kind < out[j].Kind
		}
	})
	return out
}

// guideKey collapses catalog ids, titles and aliases to one key per risk.
func guideKey(kind string) string {
	if spec, ok := LookupRisk(kind); ok {
		return "id:" + spec.ID
	}
	return "kind:" + kind
}

func severityForWeight(weight float64) Severity {
	switch {
	case weight >= SeverityHigh.Weight():
		return SeverityHigh
	case weight >= SeverityMedium.Weight():
		return SeverityMedium
	default:
		return SeverityLow
	}
}

// RenderRiskGuide renders the report's distinct risks as the Markdown section
// upstream report.rs prints. An empty report returns an empty string.
func RenderRiskGuide(r *Report) string {
	entries := r.RiskGuide()
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Risk guide\n\n")
	for _, entry := range entries {
		fmt.Fprintf(&b, "- **%s** (%s): %s\n", entry.Title, entry.Severity.Label(), entry.Guidance)
	}
	return b.String()
}

// normalizeRiskLanguage folds a Report.Language value to one supported source
// language. Mixed or unknown language names return "", selecting neutral guidance.
func normalizeRiskLanguage(language string) string {
	parts := strings.FieldsFunc(strings.ToLower(language), func(r rune) bool {
		switch r {
		case '+', ',', '/', ' ', '\t', '\r', '\n':
			return true
		}
		return false
	})
	if len(parts) == 0 {
		return ""
	}
	lang := ""
	for _, part := range parts {
		var next string
		switch part {
		case "typescript", "tsx", "javascript", "jsx", "js", "ts", "mts", "cts", "mjs", "cjs":
			next = "ts"
		case "python", "py":
			next = "python"
		case "ruby", "rb":
			next = "ruby"
		case "php":
			next = "php"
		case "csharp", "c#", "cs":
			next = "csharp"
		case "powershell", "ps1":
			next = "powershell"
		case "c":
			next = "c"
		case "go", "golang":
			next = "go"
		case "java":
			next = "java"
		case "kotlin", "kt":
			next = "kotlin"
		case "swift":
			next = "swift"
		case "rust", "rs":
			next = "rust"
		default:
			return ""
		}
		if lang == "" {
			lang = next
		} else if lang != next {
			return ""
		}
	}
	return lang
}

func riskLanguageName(lang string) string {
	switch lang {
	case "ts":
		return "TypeScript"
	case "python":
		return "Python"
	case "ruby":
		return "Ruby"
	case "php":
		return "PHP"
	case "csharp":
		return "C#"
	case "powershell":
		return "PowerShell"
	case "c":
		return "C"
	case "go":
		return "Go"
	case "java":
		return "Java"
	case "kotlin":
		return "Kotlin"
	case "swift":
		return "Swift"
	case "rust":
		return "Rust"
	}
	return lang
}
