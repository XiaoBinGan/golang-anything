// Package ts reads TypeScript and JavaScript: the declarations a bridge can carry, the parameter and
// return types, and the calls that usually cost a rewrite its correctness.
//
// The parse itself is tree-sitter and needs cgo. Everything a caller touches without parsing — the
// types below and LangOf — lives in this file so a build without cgo can still name them; the parse
// is compiled in only when cgo is available.
package ts

import "strings"

type Param struct {
	Name     string `json:"name"`
	Type     string `json:"type"`     // "any" when the source does not say
	Optional bool   `json:"optional"` // `a?: T` or a default
	Rest     bool   `json:"rest"`     // `...rest: T[]`
	// Default is the source text of a default value, when the parameter has one.
	Default string `json:"default,omitempty"`
	// Label is Swift's external label: `text s: String` is called as `text:`; "_" means no label.
	Label string `json:"label,omitempty"`
	// KeywordOnly marks a Python parameter after `*`: it is passed by keyword.
	KeywordOnly bool `json:"keyword_only,omitempty"`
}

// Fn is one callable a bridge can carry.
type Fn struct {
	Name      string  `json:"name"`
	Params    []Param `json:"params"`
	Returns   string  `json:"returns"`
	Line      int     `json:"line"`
	EndLine   int     `json:"end_line"`
	Async     bool    `json:"async,omitempty"`
	Generator bool    `json:"generator,omitempty"`
	Method    bool    `json:"method,omitempty"`
	Receiver  string  `json:"receiver,omitempty"` // the class, for a static method
	// Extension marks a Kotlin extension function: the receiver is Params[0] and the call is receiver.name(...).
	Extension bool `json:"extension,omitempty"`
	// ThrowLines are the lines of `throw` statements: each needs a recorded failing case.
	ThrowLines []int `json:"throw_lines,omitempty"`
	// Blocked says why the bridge cannot carry this function, when the parse can tell. A blocked export is listed
	// rather than dropped: "nothing here" and "something the bridge cannot take" are different answers.
	Blocked string `json:"blocked,omitempty"`
	// State marks a method whose body reads or writes state outside its arguments: `$this->`, `self::$x`,
	// `@ivar`. It cannot cross a bridge — the port has no instance — and pretending otherwise records
	// answers that depend on a call order nobody wrote down.
	State bool `json:"state,omitempty"`
	// Generic marks a declaration with type parameters, which a bridge cannot carry as-is.
	Generic bool `json:"generic,omitempty"`
}

// Import is one ES import, kept for the wave order.
type Import struct {
	Specifier string `json:"specifier"`
	TypeOnly  bool   `json:"type_only,omitempty"`
	Dynamic   bool   `json:"dynamic,omitempty"`
	Line      int    `json:"line"`
}

// Risk is one suspicious construct, with the line that raised it.
type Risk struct {
	Kind string `json:"kind"`
	Line int    `json:"line"`
	Code string `json:"code"`
}

// File is one parsed source file.
type File struct {
	Path string `json:"path"`
	Loc  int    `json:"loc"`
	// InstanceMethods counts the methods that are not exports and never will be: a bridge has no instance to
	// call them on. Counted rather than dropped, because a library whose whole surface is instance methods
	// then reads "0 exports, 6 of them need an object" instead of just "0".
	InstanceMethods int `json:"instance_methods,omitempty"`
	// InstanceFree counts the subset of those whose body touches no `@ivar`/`$this`: the only ones that could
	// ever be promoted to `Owner.name(...)`, and the number ROADMAP's first item is about.
	InstanceFree int `json:"instance_free,omitempty"`
	// InstancePromotable is the subset of InstanceFree that lives in a class: `allocate` can supply the instance
	// for those, while a module cannot be instantiated at all.
	InstancePromotable int `json:"instance_promotable,omitempty"`
	// Promotable names those methods, from the same walk as the count: a count is what a plan prints, a name is
	// what a shim generator needs, and one must not be able to drift from the other.
	Promotable []Promotable `json:"promotable,omitempty"`
	Fns        []Fn         `json:"fns"`
	Imports    []Import     `json:"imports"`
	Risks      []Risk       `json:"risks"`
	// Loops counts every loop form in a parsed TS/JS file. analyze uses it for
	// the density and priority terms without parsing the same source twice.
	Loops   int  `json:"loops,omitempty"`
	ParseOK bool `json:"parse_ok"`
}

// Promotable is one state-free instance method in a class: `Owner.name` is how a shim would call it.
type Promotable struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
	// Params and Returns are the method's own types: a PHP shim has to declare them, or the proxy is variadic and
	// analyze refuses a variadic method as unbridgeable.
	Params  []Param `json:"params,omitempty"`
	Returns string  `json:"returns,omitempty"`
}

// Lang picks the grammar.
type Lang string

const (
	TypeScript Lang = "typescript"
	TSX        Lang = "tsx"
	JavaScript Lang = "javascript"
	// Python is the second language: it needs its own grammar and its own recorder, because the original
	// has to be run by python3 rather than node. Everything after that — the driver, the bridge, gate,
	// diff, check — is language-agnostic.
	Python Lang = "python"
	Ruby   Lang = "ruby"
	Java   Lang = "java"
	// C and C++ share a grammar in this tree-sitter binding: the same walker reads both, and the compile
	// step is what differs.
	C   Lang = "c"
	Cpp Lang = "cpp"
	// The four that arrived last: each records through its own runtime (php, kotlinc, dotnet, pwsh).
	Php        Lang = "php"
	Kotlin     Lang = "kotlin"
	CSharp     Lang = "csharp"
	PowerShell Lang = "powershell"
	// Rust is the eleventh: `analyze` reads it through the grammar already in the parser dependency, and
	// `record` drives a generated cargo harness. It arrived because a real project — a 405k-line Rust
	// workspace — could not be planned at all, and "which files did you skip" was the whole answer.
	Rust Lang = "rust"
	// Swift is wired for `analyze` only: the grammar it its dependency, exports are extracted, and record has no
	// driver for it yet.
	Swift Lang = "swift"
	// Lua is wired for `analyze` only: the grammar ships in the parser dependency and top-level functions are
	// extracted; record and takeover are not written yet.
	Lua Lang = "lua"
	// Scala is wired for `analyze` only: object methods and top-level defs are extracted; record and takeover
	// are not written yet.
	Scala Lang = "scala"
	// Bash is wired for `analyze` only: shell function definitions are extracted; record and takeover are not
	// written yet.
	Bash Lang = "bash"
	// Elixir is wired for `analyze` only: `defmodule` public `def` functions are extracted; record and takeover
	// are not written yet.
	Elixir Lang = "elixir"
	// Go is wired for `analyze` only. It is read by go/parser, not tree-sitter, so the same code works in a
	// CGO_ENABLED=0 build; P0 extracts exported package-level free functions with scalar signatures.
	Go Lang = "go"
)

// LangOf picks a grammar from a file name, and reports whether it knows the language.
func LangOf(path string) (Lang, bool) {
	switch {
	case strings.HasSuffix(path, ".tsx"), strings.HasSuffix(path, ".jsx"):
		return TSX, true
	case strings.HasSuffix(path, ".ts"), strings.HasSuffix(path, ".mts"), strings.HasSuffix(path, ".cts"):
		return TypeScript, true
	case strings.HasSuffix(path, ".js"), strings.HasSuffix(path, ".mjs"), strings.HasSuffix(path, ".cjs"):
		return JavaScript, true
	case strings.HasSuffix(path, ".py"), strings.HasSuffix(path, ".pyi"):
		return Python, true
	case strings.HasSuffix(path, ".rb"), strings.HasSuffix(path, ".rake"):
		return Ruby, true
	case strings.HasSuffix(path, ".java"):
		return Java, true
	case strings.HasSuffix(path, ".c"):
		return C, true
	case strings.HasSuffix(path, ".cc"), strings.HasSuffix(path, ".cpp"), strings.HasSuffix(path, ".cxx"),
		strings.HasSuffix(path, ".hpp"), strings.HasSuffix(path, ".hh"):
		return Cpp, true
	case strings.HasSuffix(path, ".php"):
		return Php, true
	case strings.HasSuffix(path, ".kt"), strings.HasSuffix(path, ".kts"):
		return Kotlin, true
	case strings.HasSuffix(path, ".cs"):
		return CSharp, true
	case strings.HasSuffix(path, ".ps1"), strings.HasSuffix(path, ".psm1"):
		return PowerShell, true
	case strings.HasSuffix(path, ".rs"):
		return Rust, true
	case strings.HasSuffix(path, ".swift"):
		return Swift, true
	case strings.HasSuffix(path, ".lua"):
		return Lua, true
	case strings.HasSuffix(path, ".scala"), strings.HasSuffix(path, ".sc"):
		return Scala, true
	case strings.HasSuffix(path, ".sh"), strings.HasSuffix(path, ".bash"):
		return Bash, true
	case strings.HasSuffix(path, ".ex"), strings.HasSuffix(path, ".exs"):
		return Elixir, true
	case strings.HasSuffix(path, ".go"):
		return Go, true
	}
	return "", false
}
