// Package explain holds the short documentation, language type/status tables and crate-brief views
// used by the docs command. It is the golang-anything counterpart of rust-anything's src/explain.rs:
// one screen about a crate, and answers from the docs in a few KB.
package explain

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/rustguide"
)

// Topic is one docs explain topic and the one-line help shown when no topic is named.
type Topic struct {
	Name string
	Help string
}

// topicList is the order topics are listed in, matching rust-anything's explain topics.
// topicList is the order topics are listed in, matching rust-anything's explain topics.
func topicList() []Topic {
	return []Topic{
		{"inputs", "How record and fuzz draw inputs from the declared types."},
		{"messages", "What record keeps of error messages, and when gate compares them."},
		{"values", "How the wire carries values JSON cannot: $number, $utf16, $undefined and the rest."},
		{"types", "The source types of one language and the Go types they become."},
		{"status", "What works, verified or tested, for one language (all languages without one)."},
		{"dev", "The fast loop for changing golang-anything itself."},
		{"rust", "Look up a Rust diagnostic or topic and an optional caller-domain check."},
	}
}

func topicText() map[string]string {
	return map[string]string{
		"inputs":   "record/fuzz draw boundary values from declared parameter types; pass --inputs for real calls.",
		"messages": "record records error messages; gate compares them when the recording includes them.",
		"values":   "the wire keeps values JSON cannot carry as markers: $number for -0/NaN/Infinity, $utf16 for lone surrogates, $undefined for undefined.",
		"dev":      "the fast loop is analyze -> scaffold -> record -> edit port.go -> diff -> gate.",
		"rust":     "this Go port targets Go; Rust is supported as a source language, and Rust migration checks are answered by `golang-anything docs explain rust`.",
	}
}

// Topics lists the docs explain topics in the order they are shown.
func Topics() []string {
	out := make([]string, len(topicList()))
	for i, topic := range topicList() {
		out[i] = topic.Name
	}
	return out
}

// Languages lists the languages the types and status topics answer for.
func Languages() []string {
	out := make([]string, len(languages()))
	for i, lang := range languages() {
		out[i] = lang.Key
	}
	return out
}

// typeRow is one source type and the Go type scaffold writes for it.
type typeRow struct {
	Source string
	Port   string
	Note   string
}

// languageStatus is the runtime capability table for one source language.
type languageStatus struct {
	Record   string
	Fuzz     string
	Bench    string
	Coverage string
	Profile  string
	Enable   string
}

// language is one source language: the names it answers to, the types its analyzer records, and
// what the commands do with it. The status cells follow docs/manual.md's runtime table.
type language struct {
	Key      string
	Name     string
	Aliases  []string
	TypeNote string
	Types    []typeRow
	Status   languageStatus
}

// languages is ordered the way the README's runtime table reads: the upstream languages first,
// then the ones this port added, with Go last (analyze plus a P1 recorder).
var languagesOnce sync.Once
var languagesValue []language

// languages is built on first use: docs data never needs to be allocated by analyze.
func languages() []language {
	languagesOnce.Do(func() {
		languagesValue = []language{
			{
				Key:      "typescript",
				Name:     "TypeScript / JavaScript",
				Aliases:  []string{"typescript", "ts", "javascript", "js", "tsx", "node"},
				TypeNote: "Every JavaScript number is a float64; a value JSON cannot carry travels as a wire marker.",
				Types: []typeRow{
					{"string", "string", ""},
					{"number", "float64", ""},
					{"boolean", "bool", ""},
					{"string[] / number[]", "any", "recorded as an array; the generic wrapper carries it, no typed stub"},
					{"object / union / Uint8Array", "any", "crosses as JSON or a wire marker; no typed stub"},
					{"void", "any", "no typed stub; the port still has to reproduce the recorded effect"},
				},
				Status: languageStatus{"yes", "node", "yes", "V8 (NODE_V8_COVERAGE)", "node --cpu-prof", "yes"},
			},
			{
				Key:      "python",
				Name:     "Python",
				Aliases:  []string{"python", "py"},
				TypeNote: "Annotations are read as written, so `str` and containers stay `any` in the Go port.",
				Types: []typeRow{
					{"int", "int", ""},
					{"float", "float64", ""},
					{"bool", "bool", ""},
					{"str", "any", "crosses as JSON; no typed stub"},
					{"list / dict / tuple", "any", "crosses as JSON; no typed stub"},
					{"Optional[T]", "any", "the union is not reduced to a pointer"},
				},
				Status: languageStatus{"yes", "python3", "yes", "sys.settrace line tracer", "cProfile", "yes"},
			},
			{
				Key:      "ruby",
				Name:     "Ruby",
				Aliases:  []string{"ruby", "rb"},
				TypeNote: "Ruby annotations are not required; unannotated parameters are recorded as `any`.",
				Types: []typeRow{
					{"(no type annotations)", "any", "parameters and results cross as JSON"},
				},
				Status: languageStatus{"yes", "ruby", "yes", "TracePoint(:line)", "TracePoint(:call/:return)", "yes"},
			},
			{
				Key:      "java",
				Name:     "Java",
				Aliases:  []string{"java"},
				TypeNote: "Java widths are kept: an `int` port is int32, because Java integers wrap at 32 bits.",
				Types: []typeRow{
					{"int", "int32", "wraps at 32 bits"},
					{"long", "int64", ""},
					{"float", "float32", ""},
					{"double", "float64", ""},
					{"boolean", "bool", ""},
					{"String / char", "string", ""},
					{"BigDecimal / class", "any", "crosses as JSON; no typed stub"},
				},
				Status: languageStatus{"yes", "javac + java", "yes", "built-in ASM -javaagent", "JFR", "yes"},
			},
			{
				Key:      "kotlin",
				Name:     "Kotlin",
				Aliases:  []string{"kotlin", "kt"},
				TypeNote: "Kotlin widths follow Java's: Int is int32, Long is int64 and Double is float64.",
				Types: []typeRow{
					{"Int", "int32", ""},
					{"Long", "int64", ""},
					{"Float", "float32", ""},
					{"Double", "float64", ""},
					{"Boolean", "bool", ""},
					{"Boolean?", "any", "a nullable value records as `boolean?`; no typed stub"},
					{"String / Char", "string", ""},
					{"class / generic", "any", "crosses as JSON; no typed stub"},
				},
				Status: languageStatus{"yes", "kotlinc + java", "yes", "built-in ASM -javaagent", "JFR", "yes"},
			},
			{
				Key:      "csharp",
				Name:     "C#",
				Aliases:  []string{"csharp", "c#", "cs"},
				TypeNote: "C# widths are kept where the Go mapping has them; `decimal` crosses as JSON.",
				Types: []typeRow{
					{"int", "int32", ""},
					{"long", "int64", ""},
					{"float", "float32", ""},
					{"double", "float64", ""},
					{"bool", "bool", ""},
					{"string / char", "string", ""},
					{"decimal / class", "any", "crosses as JSON; no typed stub"},
				},
				Status: languageStatus{"yes", "dotnet", "yes", "coverlet.console (optional tool)", "dotnet-trace (optional tool)", "yes"},
			},
			{
				Key:      "php",
				Name:     "PHP",
				Aliases:  []string{"php"},
				TypeNote: "Declared scalar types are narrowed; arrays and classes cross as JSON.",
				Types: []typeRow{
					{"int", "int", ""},
					{"float", "float64", ""},
					{"bool", "bool", ""},
					{"string", "string", ""},
					{"array / class", "any", "crosses as JSON; no typed stub"},
				},
				Status: languageStatus{"yes", "php", "yes", "phpdbg opcode log", "xhprof", "yes"},
			},
			{
				Key:      "powershell",
				Name:     "PowerShell",
				Aliases:  []string{"powershell", "pwsh", "ps"},
				TypeNote: "Type accelerators are narrowed to the scalar mapping; anything else is `any`.",
				Types: []typeRow{
					{"int / int32 / int64", "int", ""},
					{"double / float / decimal", "float64", ""},
					{"bool / switch", "bool", ""},
					{"string / char", "string", ""},
					{"object / hashtable", "any", "crosses as JSON; no typed stub"},
				},
				Status: languageStatus{"yes", "pwsh", "yes", "Set-PSBreakpoint per line", "Set-PSBreakpoint -Command", "yes"},
			},
			{
				Key:      "c",
				Name:     "C",
				Aliases:  []string{"c"},
				TypeNote: "C scalars keep their recorded width through the C ABI; pointers other than strings are buffers.",
				Types: []typeRow{
					{"int / long / short / size_t", "int", ""},
					{"float / double", "float64", ""},
					{"bool / _Bool", "bool", ""},
					{"char * / const char *", "string", ""},
					{"char", "string", ""},
					{"struct / buffer / pointer", "any", "crosses as JSON; the export is blocked"},
				},
				Status: languageStatus{"yes", "clang", "yes", "LLVM profile (+ llvm-profdata/llvm-cov)", "macOS sample (needs -g)", "—"},
			},
			{
				Key:      "cpp",
				Name:     "C++",
				Aliases:  []string{"cpp", "c++", "cxx"},
				TypeNote: "C++ is read by the C walker; `std::string` and `std::string_view` cross as strings.",
				Types: []typeRow{
					{"int / long / short / size_t", "int", ""},
					{"float / double", "float64", ""},
					{"bool", "bool", ""},
					{"char * / std::string / std::string_view", "string", ""},
					{"char", "string", ""},
					{"struct / buffer / pointer", "any", "crosses as JSON; the export is blocked"},
				},
				Status: languageStatus{"yes", "clang++", "yes", "LLVM profile (+ llvm-profdata/llvm-cov)", "macOS sample (needs -g)", "—"},
			},
			{
				Key:      "rust",
				Name:     "Rust",
				Aliases:  []string{"rust", "rs"},
				TypeNote: "Rust types keep their Rust spelling; only `String` and `bool` have a typed Go mapping.",
				Types: []typeRow{
					{"String", "string", ""},
					{"bool", "bool", ""},
					{"i64 / u64 / &str / Vec<u8>", "any", "the recorder keeps the Rust spelling; no typed stub"},
					{"Result<T, E>", "any", "a trailing error is not dropped"},
				},
				Status: languageStatus{"yes (standalone rustc or a cargo crate)", "rustc / cargo", "yes", "rustc -C instrument-coverage + rustup llvm-tools", "macOS sample (native -g binary)", "yes (top-level, Display parameters)"},
			},
			{
				Key:      "swift",
				Name:     "Swift",
				Aliases:  []string{"swift"},
				TypeNote: "Swift's narrow numeric types keep their widths where the Go mapping has them.",
				Types: []typeRow{
					{"Int / Int32 / Int64", "int", "the analyzer records Int64 as `long`, which the scalar table maps to int"},
					{"UInt / UInt32", "uint", ""},
					{"UInt8", "byte", ""},
					{"Float", "float32", ""},
					{"Double / CGFloat", "float64", ""},
					{"Bool", "bool", ""},
					{"String / Character", "string", ""},
					{"Int8 / Int16 / UInt16 / UInt64", "any", "not in the scalar mapping; no typed stub"},
				},
				Status: languageStatus{"yes", "swiftc", "yes", "swiftc -profile-generate + xcrun llvm-profdata/llvm-cov", "macOS sample", "yes (top-level and single-type static/class funcs)"},
			},
			{
				Key:      "lua",
				Name:     "Lua",
				Aliases:  []string{"lua"},
				TypeNote: "Lua is dynamic; values cross as JSON.",
				Types: []typeRow{
					{"(no type annotations)", "any", "parameters and results cross as JSON"},
				},
				Status: languageStatus{"yes (generated harness)", "LuaAnswersSource", "yes", "debug.sethook line events", "debug.sethook call/return timing", "yes (redefine at chunk end)"},
			},
			{
				Key:      "bash",
				Name:     "Bash",
				Aliases:  []string{"bash", "sh", "shell"},
				TypeNote: "Bash is dynamic; values cross as JSON.",
				Types: []typeRow{
					{"(no type annotations)", "any", "parameters and results cross as JSON"},
				},
				Status: languageStatus{"yes (generated harness)", "BashAnswersSource", "yes", "xtrace / BASH_XTRACEFD", "xtrace EPOCHREALTIME deltas", "yes (redefine the function)"},
			},
			{
				Key:      "scala",
				Name:     "Scala",
				Aliases:  []string{"scala"},
				TypeNote: "Scala type names are recorded as written; only the shared scalar spelling becomes a typed Go port.",
				Types: []typeRow{
					{"String", "string", ""},
					{"Int / Long / Double", "any", "recorded as written; no typed stub"},
					{"Option[T] / collection", "any", "crosses as JSON"},
				},
				Status: languageStatus{"yes (generated harness, scala-cli)", "ScalaAnswersSource", "yes", "Java ASM coverage agent", "JFR", "yes (rename + GoPort)"},
			},
			{
				Key:      "elixir",
				Name:     "Elixir",
				Aliases:  []string{"elixir", "ex"},
				TypeNote: "Elixir is dynamic; values cross as JSON.",
				Types: []typeRow{
					{"(no type annotations)", "any", "parameters and results cross as JSON"},
				},
				Status: languageStatus{"yes (generated harness)", "ElixirAnswersSource", "yes", ":cover line coverage", "Erlang eprof", "yes (defoverridable + GoPort)"},
			},
			{
				Key:      "go",
				Name:     "Go",
				Aliases:  []string{"go", "golang"},
				TypeNote: "Go is this tool's target language; it is read by go/parser and recorded at P1.",
				Types: []typeRow{
					{"string / bool", "string / bool", "kept as written"},
					{"int8..int64 / uint..uint64", "same Go spelling", "kept as written"},
					{"float32 / float64", "float32 / float64", "kept as written"},
					{"slice / array / struct", "any", "only scalar signatures are recorded; the rest is blocked"},
				},
				Status: languageStatus{"P1 record/scaffold; gate/check loop not wired", "—", "—", "—", "—", "—"},
			},
		}
	})
	return languagesValue
}

// findLanguage resolves a name or alias. The canonical names are matched case-insensitively.
func findLanguage(name string) (*language, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return nil, false
	}
	for i := range languages() {
		lang := &languages()[i]
		if strings.ToLower(lang.Name) == key || lang.Key == key {
			return lang, true
		}
		for _, alias := range lang.Aliases {
			if alias == key {
				return lang, true
			}
		}
	}
	return nil, false
}

// Explain answers one topic with no subject. It is kept for callers that only name a topic.
func Explain(topic string) (string, error) {
	return Answer(topic, "", "")
}

// Answer answers one docs topic. Topic is inputs, messages, values, types, status, dev or rust;
// subject is a language for types/status (and an optional one for status), or a Rust code/topic for
// rust. Domain applies only to rust. An unknown topic names the available topics.
func Answer(topic, subject, domain string) (string, error) {
	if topic == "" {
		if domain != "" {
			return "", fmt.Errorf("--domain applies only to `docs explain rust`")
		}
		return topicIndex(), nil
	}
	key := strings.ToLower(strings.TrimSpace(topic))
	if _, ok := topicText()[key]; !ok && key != "types" && key != "status" {
		return "", fmt.Errorf("unknown docs topic %q; topics: %s", topic, strings.Join(Topics(), ", "))
	}
	if key != "rust" && domain != "" {
		return "", fmt.Errorf("--domain applies only to `docs explain rust`")
	}
	if subject != "" && key != "types" && key != "status" && key != "rust" {
		return "", fmt.Errorf("only `types`, `status` and `rust` take another argument")
	}
	switch key {
	case "types":
		return types(key, subject)
	case "status":
		return status(subject)
	case "rust":
		var issue *string
		if subject != "" {
			value := subject
			issue = &value
		}
		var domainPtr *string
		if domain != "" {
			value := domain
			domainPtr = &value
		}
		return rustguide.Explain(issue, domainPtr)
	default:
		return topicText()[key], nil
	}
}

// topicIndex lists every topic with its help, then the languages types and status accept.
func topicIndex() string {
	var out strings.Builder
	out.WriteString("Topics (golang-anything docs explain <topic>):\n")
	for _, topic := range topicList() {
		fmt.Fprintf(&out, "  %-9s %s\n", topic.Name, topic.Help)
	}
	out.WriteString("Languages for `types` and `status`: ")
	out.WriteString(strings.Join(Languages(), ", "))
	out.WriteString("\n")
	return out.String()
}

// types renders the source-to-Go type table for one language.
func types(topic, subject string) (string, error) {
	if strings.TrimSpace(subject) == "" {
		return "", fmt.Errorf("name a language: golang-anything docs explain %s <lang> (%s)", topic, primaryLanguages())
	}
	lang, ok := findLanguage(subject)
	if !ok {
		return "", fmt.Errorf("unknown language %q. Run `golang-anything docs explain` for the list", subject)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# Types: %s\n\n", lang.Name)
	out.WriteString("The analyzer records a source type; `scaffold` writes the Go port type from that recorded\n")
	out.WriteString("spelling when it is in the scalar table. A type the table does not know crosses as `any`, and\n")
	out.WriteString("no typed stub is generated. `record` still blocks an export when its recorder has no literal\n")
	out.WriteString("for the type.\n\n")
	if lang.TypeNote != "" {
		out.WriteString(lang.TypeNote + "\n\n")
	}
	out.WriteString("| Source type | Go port type | Notes |\n| --- | --- | --- |\n")
	for _, row := range lang.Types {
		fmt.Fprintf(&out, "| `%s` | `%s` | %s |\n", row.Source, row.Port, row.Note)
	}
	return out.String(), nil
}

// primaryLanguages is the short list in the "name a language" hint, using canonical short names.
func primaryLanguages() string {
	return strings.Join(Languages(), ", ")
}

// status renders the runtime capability table, for all languages or one.
func status(subject string) (string, error) {
	var only *language
	if strings.TrimSpace(subject) != "" {
		lang, ok := findLanguage(subject)
		if !ok {
			return "", fmt.Errorf("unknown language %q. Run `golang-anything docs explain` for the list", subject)
		}
		only = lang
		if err := requireLanguageRow(subject, lang); err != nil {
			return "", err
		}
	}
	var out strings.Builder
	if only == nil {
		full := 0
		for i := range languages() {
			if strings.HasPrefix(languages()[i].Status.Record, "yes") {
				full++
			}
		}
		fmt.Fprintf(&out, "# Status\n\n%d languages are wired into `analyze`; %d have the `record` → `diff` → `gate` → `check`\n", len(languages()), full)
		out.WriteString("loop, and Go has `analyze` plus a P1 `record`/`scaffold`. C and C++ have no takeover\n")
		out.WriteString("(`enable`), and `shadow` has a TypeScript/JavaScript driver only. A missing coverage\n")
		out.WriteString("measurement means not measured, not 0%.\n\n")
	} else {
		fmt.Fprintf(&out, "# Status: %s\n\n", only.Name)
	}
	out.WriteString("| Language | record / gate | fuzz | bench | coverage | profile | enable |\n")
	out.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	for i := range languages() {
		lang := &languages()[i]
		if only != nil && lang != only {
			continue
		}
		s := lang.Status
		fmt.Fprintf(&out, "| %s | %s | %s | %s | %s | %s | %s |\n",
			lang.Name, s.Record, s.Fuzz, s.Bench, s.Coverage, s.Profile, s.Enable)
	}
	if only == nil {
		return out.String(), nil
	}
	out.WriteString("\n## Commands that apply to " + only.Name + "\n\n")
	out.WriteString("| Command | Status |\n| --- | --- |\n")
	fmt.Fprintln(&out, "| `analyze` | yes, every supported language |")
	fmt.Fprintln(&out, "| `scaffold` | yes; writes the Go stubs, driver and manifest |")
	fmt.Fprintf(&out, "| `record`, `diff`, `gate`, `check` | %s |\n", only.Status.Record)
	fmt.Fprintf(&out, "| `fuzz` | %s |\n", only.Status.Fuzz)
	fmt.Fprintf(&out, "| `bench` | %s |\n", only.Status.Bench)
	fmt.Fprintf(&out, "| `coverage` | %s |\n", only.Status.Coverage)
	fmt.Fprintf(&out, "| `profile` | %s |\n", only.Status.Profile)
	fmt.Fprintf(&out, "| `enable` | %s |\n", only.Status.Enable)
	if only.Name == "TypeScript / JavaScript" {
		fmt.Fprintln(&out, "| `shadow` | yes |")
	} else {
		fmt.Fprintln(&out, "| `shadow` | no driver for this language; the TypeScript/JavaScript driver only |")
	}
	return out.String(), nil
}

// requireLanguageRow is a guard for the table lookup: a language without a runtime row would have
// rendered an empty status, so it is reported rather than answered with a blank table.
func requireLanguageRow(name string, lang *language) error {
	if lang.Status == (languageStatus{}) {
		return fmt.Errorf("no status row for %q", name)
	}
	return nil
}

type manifestExport struct {
	Name       string   `json:"name"`
	Params     []string `json:"params"`
	ParamNames []string `json:"param_names"`
	Returns    string   `json:"returns"`
	Line       int      `json:"line"`
	Blocked    string   `json:"blocked"`
	Receiver   string   `json:"receiver"`
	Extension  bool     `json:"extension"`
	ThrowLines []int    `json:"throw_lines"`
}

type manifest struct {
	Crate   string           `json:"crate"`
	Unit    string           `json:"unit"`
	Files   []string         `json:"files"`
	Exports []manifestExport `json:"exports"`
}

// Brief describes a crate: its exports, what stayed in the original, the recording and the last
// diff. It reads instead of the source, as rust-anything's explain brief does.
func Brief(crateDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return "", err
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", fmt.Errorf("golang-anything.json: %w", err)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s: unit `%s` (%s)\n", m.Crate, m.Unit, plural(len(m.Files), "file"))
	if len(m.Files) > 0 {
		fmt.Fprintf(&out, "files: %s\n", strings.Join(m.Files, ", "))
	}

	shown := 0
	for _, e := range m.Exports {
		if e.Blocked == "" {
			shown++
		}
	}
	fmt.Fprintf(&out, "\nexports (%d):\n", shown)
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		writeExport(&out, &m, e)
	}
	var kept []manifestExport
	for _, e := range m.Exports {
		if e.Blocked != "" {
			kept = append(kept, e)
		}
	}
	if len(kept) > 0 {
		fmt.Fprintf(&out, "kept in the original (%d):\n", len(kept))
		for _, e := range kept {
			fmt.Fprintf(&out, "  %s   %s: %s\n", exportName(e), exportLocation(&m, e), e.Blocked)
		}
	}

	out.WriteString("\n")
	out.WriteString(briefRecording(crateDir, &m))
	if port, err := os.ReadFile(filepath.Join(crateDir, "port.go")); err == nil {
		fmt.Fprintf(&out, "port: port.go, %s\n", plural(strings.Count(string(port), "\n"), "line"))
	} else {
		out.WriteString("port: port.go not written yet\n")
	}
	return out.String(), nil
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func exportName(e manifestExport) string {
	if e.Receiver != "" {
		return e.Receiver + "." + e.Name
	}
	return e.Name
}

func exportLocation(m *manifest, e manifestExport) string {
	if e.Line <= 0 {
		return m.Unit
	}
	return fmt.Sprintf("%s:%d", m.Unit, e.Line)
}

func writeExport(out *strings.Builder, m *manifest, e manifestExport) {
	params := make([]string, len(e.Params))
	for i, typ := range e.Params {
		if i < len(e.ParamNames) && e.ParamNames[i] != "" {
			params[i] = e.ParamNames[i] + ": " + typ
		} else {
			params[i] = typ
		}
	}
	prefix := ""
	if e.Receiver != "" {
		prefix = e.Receiver + "."
	}
	ret := e.Returns
	if ret == "" {
		ret = "void"
	}
	fmt.Fprintf(out, "  %s%s(%s): %s   %s\n", prefix, e.Name, strings.Join(params, ", "), ret, exportLocation(m, e))
}

// briefRecording renders the recording lines and its state. A missing recording points at the
// command that makes one, as upstream's brief does.
func briefRecording(crateDir string, m *manifest) string {
	casesPath := filepath.Join(crateDir, "cases.jsonl")
	if _, err := os.Stat(casesPath); err != nil {
		return fmt.Sprintf("recording: none (golang-anything record %s; docs explain inputs says what it draws)\n", crateDir)
	}
	var out strings.Builder
	list, err := cases.Read(casesPath)
	if err != nil {
		fmt.Fprintf(&out, "recording: cases.jsonl could not be read: %v\n", err)
	} else {
		fmt.Fprintf(&out, "recording: %s\n", plural(len(list), "case"))
		for _, summary := range cases.Summarize(list, false) {
			threw := ""
			if summary.Errors > 0 {
				threw = fmt.Sprintf(", %d threw (%.0f%%)", summary.Errors, summary.ErrorRate)
			}
			fmt.Fprintf(&out, "  %s: %s%s\n", summary.Fn, plural(summary.Cases, "case"), threw)
			for _, top := range summary.TopErrors {
				fmt.Fprintf(&out, "    %d x %s\n", top.Count, top.Message)
			}
		}
	}
	out.WriteString("recording state: " + recordingState(crateDir, m) + "\n")
	if passed, total, ok := recording.LastDiff(crateDir); ok {
		fmt.Fprintf(&out, "last diff: %d/%d\n", passed, total)
	} else {
		out.WriteString("last diff: none yet\n")
	}
	return out.String()
}

// recordingState says what the provenance file establishes. It does not re-run gate's fingerprint
// check: the brief is a read, and "run gate" is the honest pointer to verification.
func recordingState(crateDir string, m *manifest) string {
	raw, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return "no recorded-from.json: record again"
		}
		return fmt.Sprintf("recorded-from.json could not be read: %v", err)
	}
	var saved struct {
		Unit string `json:"unit"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		return fmt.Sprintf("recorded-from.json could not be read: %v", err)
	}
	if saved.Unit == "" {
		return "stale: recorded-from.json names no unit"
	}
	if saved.Unit != m.Unit {
		return fmt.Sprintf("stale: recorded from %s, not %s", saved.Unit, m.Unit)
	}
	return fmt.Sprintf("recorded from %s; run gate to verify the fingerprint", saved.Unit)
}
