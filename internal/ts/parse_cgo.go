//go:build cgo

// The parse: tree-sitter, and everything that walks its nodes. Without cgo this file is not compiled
// and Parse/ParseSource come from parser_stub.go instead.
package ts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/bash"
	"github.com/smacker/go-tree-sitter/c"
	"github.com/smacker/go-tree-sitter/cpp"
	"github.com/smacker/go-tree-sitter/csharp"
	"github.com/smacker/go-tree-sitter/elixir"
	"github.com/smacker/go-tree-sitter/java"
	"github.com/smacker/go-tree-sitter/javascript"
	"github.com/smacker/go-tree-sitter/kotlin"
	"github.com/smacker/go-tree-sitter/lua"
	"github.com/smacker/go-tree-sitter/php"
	"github.com/smacker/go-tree-sitter/python"
	"github.com/smacker/go-tree-sitter/ruby"
	"github.com/smacker/go-tree-sitter/rust"
	"github.com/smacker/go-tree-sitter/scala"
	"github.com/smacker/go-tree-sitter/swift"
	"github.com/smacker/go-tree-sitter/typescript/tsx"
	"github.com/smacker/go-tree-sitter/typescript/typescript"
)

func language(l Lang) *sitter.Language {
	switch l {
	case TSX:
		return tsx.GetLanguage()
	case JavaScript:
		return javascript.GetLanguage()
	case Python:
		return python.GetLanguage()
	case Ruby:
		return ruby.GetLanguage()
	case Java:
		return java.GetLanguage()
	case C:
		return c.GetLanguage()
	case Cpp:
		return cpp.GetLanguage()
	case Php:
		return php.GetLanguage()
	case Kotlin:
		return kotlin.GetLanguage()
	case CSharp:
		return csharp.GetLanguage()
	case Rust:
		// The grammar was already in the dependency when a 405k-line Rust workspace asked to be planned.
		return rust.GetLanguage()
	case Swift:
		// Grammar only: analyze extracts exports; there is no Swift recorder or takeover yet.
		return swift.GetLanguage()
	case Lua:
		// Grammar only: analyze extracts top-level functions; record and takeover are not written yet.
		return lua.GetLanguage()
	case Scala:
		// Grammar only: analyze extracts object methods and top-level defs; no recorder yet.
		return scala.GetLanguage()
	case Bash:
		// Grammar only: analyze extracts shell function definitions; no recorder yet.
		return bash.GetLanguage()
	case Elixir:
		// Grammar only: analyze extracts defmodule public functions; no recorder yet.
		return elixir.GetLanguage()
	case PowerShell:
		// The powershell grammar lives in another module; until it is a dependency, a .ps1 file is named
		// as unread rather than half-read.
		return nil
	case Go:
		// Go is read by go/parser in go.go, before the grammar lookup. Returning nil here keeps
		// tree-sitter from ever being asked for a grammar it does not ship.
		return nil
	default:
		return typescript.GetLanguage()
	}
}

// Warm exists so a caller can say "I will parse" before it does: with the parser in this build there is
// nothing to start, so it does nothing.
func Warm() {}

// Parse reads one file.
func Parse(path string) (*File, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lang, ok := LangOf(path)
	if !ok {
		return &File{Path: path}, nil
	}
	return ParseSource(src, lang, path)
}

// ParseSource parses bytes, so tests do not need files.
func ParseSource(src []byte, lang Lang, path string) (*File, error) {
	if lang == Go {
		// Native parser: no tree-sitter grammar is involved, so a .go file is never handed to the
		// TypeScript default in language().
		return parseGoSource(src, path), nil
	}
	grammar := language(lang)
	if grammar == nil {
		// A language with a scanner instead of a grammar takes that path before this point.
		return ScanPowerShell(src, path), nil
	}
	p := sitter.NewParser()
	p.SetLanguage(grammar)
	tree, err := p.ParseCtx(context.Background(), nil, src)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	out := &File{Path: path, ParseOK: !tree.RootNode().HasError()}
	text := func(n *sitter.Node) string {
		if n == nil {
			return ""
		}
		return n.Content(src)
	}
	if string(src) != "" {
		out.Loc = 1 + strings.Count(strings.TrimRight(string(src), "\n"), "\n")
	}

	root := tree.RootNode()
	if lang == PowerShell {
		// No grammar: the scanner in powershell.go reads the shapes PowerShell code uses.
		scanned := ScanPowerShell(src, path)
		scanned.Imports = out.Imports
		return scanned, nil
	}
	if lang == Php {
		fns, instanceMethods, free, promotable, names := phpExports(root, text)
		out.Fns = append(out.Fns, fns...)
		out.InstanceMethods, out.InstanceFree, out.InstancePromotable = instanceMethods, free, promotable
		out.Promotable = names
		return out, nil
	}
	if lang == Kotlin || lang == CSharp {
		fns, instances, free, promotable := typedExports(root, text)
		out.Fns = append(out.Fns, fns...)
		out.InstanceMethods, out.InstanceFree = instances, free
		out.InstancePromotable, out.Promotable = len(promotable), promotable
		return out, nil
	}
	if lang == C || lang == Cpp {
		out.Fns = append(out.Fns, cExports(root, text)...)
		return out, nil
	}
	if lang == Lua {
		out.Fns = append(out.Fns, luaExports(root, text)...)
		return out, nil
	}
	if lang == Scala {
		out.Fns = append(out.Fns, scalaExports(root, text)...)
		return out, nil
	}
	if lang == Bash {
		out.Fns = append(out.Fns, bashExports(root, src, text)...)
		return out, nil
	}
	if lang == Elixir {
		out.Fns = append(out.Fns, elixirExports(root, text)...)
		return out, nil
	}
	if lang == Swift {
		out.Fns = append(out.Fns, swiftExports(root, text)...)
		out.Risks = append(out.Risks, swiftRisks(root, text)...)
		return out, nil
	}
	if lang == Java {
		fns, instances, free, promotable := javaExports(root, text)
		out.Fns = append(out.Fns, fns...)
		out.InstanceMethods, out.InstanceFree = instances, free
		out.InstancePromotable, out.Promotable = len(promotable), promotable
		return out, nil
	}
	if lang == Ruby {
		fns, instanceMethods, free, promotable, names := rbExports(root, text)
		out.Fns = append(out.Fns, fns...)
		out.InstanceMethods, out.InstanceFree, out.InstancePromotable = instanceMethods, free, promotable
		out.Promotable = names
		return out, nil
	}
	if lang == Rust {
		out.Fns = append(out.Fns, rsExports(root, text)...)
		return out, nil
	}
	if lang == Python {
		out.Fns = append(out.Fns, pyExports(root, src, text)...)
		for i := 0; i < int(root.NamedChildCount()); i++ {
			n := root.NamedChild(i)
			if n.Type() == "import_from_statement" || n.Type() == "import_statement" {
				out.Imports = append(out.Imports, Import{
					Specifier: strings.TrimSpace(text(n)),
					Line:      int(n.StartPoint().Row) + 1,
				})
			}
		}
		return out, nil
	}
	out.Loops = countTSLoops(root)

	var walk func(n *sitter.Node, inClass string)
	walk = func(n *sitter.Node, inClass string) {
		switch n.Type() {
		case "function_declaration", "generator_function_declaration":
			name := text(n.ChildByFieldName("name"))
			exported := false
			if parent := n.Parent(); parent != nil && parent.Type() == "export_statement" {
				exported = true
			}
			if exported || inClass != "" {
				fn := readFn(n, text, name)
				fn.Method = inClass != ""
				fn.Receiver = inClass
				out.Fns = append(out.Fns, fn)
			}
		case "lexical_declaration", "variable_declaration":
			// `export const f = (a: string) => …`: a function a bridge can carry, spelled as a value.
			for i := 0; i < int(n.NamedChildCount()); i++ {
				decl := n.NamedChild(i)
				if decl.Type() != "variable_declarator" {
					continue
				}
				value := decl.ChildByFieldName("value")
				if value == nil || (value.Type() != "arrow_function" && value.Type() != "function_expression") {
					continue
				}
				exported := false
				if parent := n.Parent(); parent != nil && parent.Type() == "export_statement" {
					exported = true
				}
				if !exported {
					continue
				}
				fn := readFn(value, text, text(decl.ChildByFieldName("name")))
				fn.Line = int(decl.StartPoint().Row) + 1
				fn.EndLine = int(decl.EndPoint().Row) + 1
				out.Fns = append(out.Fns, fn)
			}
		case "method_definition":
			if inClass != "" && text(methodModifiers(n)) == "static" {
				fn := readFn(n, text, text(n.ChildByFieldName("name")))
				fn.Method = true
				fn.Receiver = inClass
				out.Fns = append(out.Fns, fn)
			}
		case "class_declaration":
			name := text(n.ChildByFieldName("name"))
			for i := 0; i < int(n.NamedChildCount()); i++ {
				child := n.NamedChild(i)
				if child.Type() == "class_body" {
					walk(child, name)
					return
				}
			}
		case "import_statement":
			if source := n.ChildByFieldName("source"); source != nil {
				out.Imports = append(out.Imports, Import{
					Specifier: strings.Trim(text(source), `"'`),
					Line:      int(n.StartPoint().Row) + 1,
				})
			}
		case "call_expression":
			if fn := n.ChildByFieldName("function"); fn != nil && fn.Type() == "import" {
				if args := n.ChildByFieldName("arguments"); args != nil && args.NamedChildCount() > 0 {
					out.Imports = append(out.Imports, Import{
						Specifier: strings.Trim(text(args.NamedChild(0)), `"'`),
						Dynamic:   true,
						Line:      int(n.StartPoint().Row) + 1,
					})
				}
			}
		}
		for i := 0; i < int(n.NamedChildCount()); i++ {
			walk(n.NamedChild(i), inClass)
		}
	}
	walk(root, "")
	out.Risks = risks(root, src, text)
	return out, nil
}

// readFn turns a function node into a Fn.
func readFn(n *sitter.Node, text func(*sitter.Node) string, name string) Fn {
	fn := Fn{
		Name:      name,
		Line:      int(n.StartPoint().Row) + 1,
		EndLine:   int(n.EndPoint().Row) + 1,
		Async:     strings.HasPrefix(text(n), "async"),
		Generator: n.Type() == "generator_function_declaration" || strings.Contains(text(n.ChildByFieldName("parameters")), "*"),
	}
	if tp := n.ChildByFieldName("type_parameters"); tp != nil {
		fn.Generic = true
	}
	if params := n.ChildByFieldName("parameters"); params != nil {
		for i := 0; i < int(params.NamedChildCount()); i++ {
			p := params.NamedChild(i)
			param := Param{Type: "any"}
			switch p.Type() {
			case "required_parameter", "optional_parameter":
				param.Name = text(p.ChildByFieldName("pattern"))
				if p.Type() == "optional_parameter" {
					param.Optional = true
				}
				if t := p.ChildByFieldName("type"); t != nil {
					param.Type = normalizeType(text(t))
				}
				if v := p.ChildByFieldName("value"); v != nil {
					param.Optional = true
				}
			case "rest_pattern":
				param.Rest = true
				param.Name = strings.TrimPrefix(text(p), "...")
			case "identifier":
				param.Name = text(p)
			default:
				param.Name = text(p)
			}
			fn.Params = append(fn.Params, param)
		}
	}
	if ret := n.ChildByFieldName("return_type"); ret != nil {
		fn.Returns = normalizeType(text(ret))
	}
	// Every `throw` is an error path that needs a recorded failing case.
	var throws func(node *sitter.Node)
	throws = func(node *sitter.Node) {
		if node.Type() == "throw_statement" {
			fn.ThrowLines = append(fn.ThrowLines, int(node.StartPoint().Row)+1)
		}
		for i := 0; i < int(node.NamedChildCount()); i++ {
			throws(node.NamedChild(i))
		}
	}
	throws(n)
	return fn
}

func methodModifiers(n *sitter.Node) *sitter.Node {
	for i := 0; i < int(n.ChildCount()); i++ {
		child := n.Child(i)
		if child.Type() == "static" || child.Type() == "public" || child.Type() == "private" ||
			child.Type() == "async" || child.Type() == "get" || child.Type() == "set" {
			return child
		}
	}
	return nil
}

// normalizeType strips the annotation's colon and maps the handful of shorthands the dialect has.
func normalizeType(t string) string {
	t = strings.TrimSpace(t)
	for _, prefix := range []string{": ", ":"} {
		t = strings.TrimPrefix(t, prefix)
	}
	t = strings.TrimSpace(t)
	switch t {
	case "":
		return "any"
	case "String":
		return "string"
	case "Number":
		return "number"
	case "Boolean":
		return "boolean"
	}
	return t
}

// ParseBatch parses files concurrently and returns one result per path in the caller's order.
// Analyze reads every file of a repository at once; with the parser in this process, parsing
// them one after another leaves all but one core idle. Each result and error belongs to the
// index it came from, including a read or parse failure.
func ParseBatch(paths []string) ([]*File, []error) {
	files := make([]*File, len(paths))
	errs := make([]error, len(paths))
	if len(paths) == 0 {
		return files, errs
	}
	// Tree-sitter creates a parser and tree per call, so separate calls share no mutable parser
	// state. The fan-out policy lives in BatchWorkers so the helper and this in-process parser
	// make the same choice for a small, medium or large repository.
	workers := BatchWorkers(len(paths))
	jobs := make(chan int)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range jobs {
				files[i], errs[i] = Parse(paths[i])
			}
		}()
	}
	for i := range paths {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return files, errs
}

// ParserPath answers where a separate parser would be. This build is the parser, so there is none: the
// function exists so the code that asks compiles in both builds.
func ParserPath() (string, error) { return "", errors.New("this build parses TypeScript itself") }

// blockOnParseError marks an export whose own subtree carries a syntax error. The parser recovers and produces a node
// anyway; offering it invites a recording of a signature the parser guessed at. The check is per node, so the intact
// functions beside it stay offerable.
func blockOnParseError(n *sitter.Node, fn *Fn) {
	if n != nil && n.HasError() && fn.Blocked == "" {
		fn.Blocked = "sits inside a parse error: the parser recovered around it, so its signature is a guess"
	}
}

// pyExports reads the module-level functions of a Python file.
//
// A name that starts with an underscore is private, and a function defined inside a class has `self` as its
// first parameter: both are left out, because a bridge carries plain functions.
func pyExports(root *sitter.Node, src []byte, text func(*sitter.Node) string) []Fn {
	var out []Fn
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() != "function_definition" {
			continue
		}
		name := text(n.ChildByFieldName("name"))
		if name == "" || strings.HasPrefix(name, "_") {
			continue
		}
		fn := Fn{Name: name, Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1}
		if n.HasError() {
			// The function's own subtree contains the syntax error: `def bad(:` still produces a node, and offering it
			// would invite a recording of something the parser only guessed at.
			fn.Blocked = "sits inside a parse error: the parser recovered around it, so its signature is a guess"
		}
		params := n.ChildByFieldName("parameters")
		if params != nil {
			for j := 0; j < int(params.NamedChildCount()); j++ {
				param := params.NamedChild(j)
				switch param.Type() {
				case "identifier":
					fn.Params = append(fn.Params, Param{Name: text(param), Type: "any"})
				case "typed_parameter", "typed_default_parameter":
					name := ""
					for k := 0; k < int(param.NamedChildCount()); k++ {
						if c := param.NamedChild(k); c.Type() == "identifier" {
							name = text(c)
							break
						}
					}
					typ := "any"
					if t := param.ChildByFieldName("type"); t != nil {
						typ = text(t)
					}
					fn.Params = append(fn.Params, Param{Name: name, Type: typ})
				case "default_parameter":
					if name := param.ChildByFieldName("name"); name != nil {
						fn.Params = append(fn.Params, Param{Name: text(name), Type: "any", Optional: true})
					}
				}
			}
		}
		// Python annotates the return type as `-> int`, and this reader ignored it: every Python export in a plan came out with
		// `returns: ""` while the same function in TypeScript carried its type.
		if ret := n.ChildByFieldName("return_type"); ret != nil {
			fn.Returns = normalizeType(text(ret))
		}
		// `raise X` anywhere in the body means the original has a path that throws; a `yield` makes the
		// function a generator, which answers a generator object rather than a value.
		body := n.ChildByFieldName("body")
		if body != nil {
			walkRaises(body, func(line int) {
				fn.ThrowLines = append(fn.ThrowLines, line)
			})
			if hasYield(body) {
				fn.Generator = true
			}
		}
		if len(fn.Params) == 0 {
			fn.Params = []Param{}
		}
		out = append(out, fn)
	}
	return out
}

// walkRaises reports the line of every raise it finds, depth first.
func walkRaises(n *sitter.Node, report func(int)) {
	if n == nil {
		return
	}
	if n.Type() == "raise_statement" {
		report(int(n.StartPoint().Row) + 1)
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		walkRaises(n.NamedChild(i), report)
	}
}

// rbExports reads the top-level methods of a Ruby file. A name starting with an underscore is private by
// convention here too, and a method defined inside a class belongs to that class.
func rbExports(root *sitter.Node, text func(*sitter.Node) string) ([]Fn, int, int, int, []Promotable) {
	var out []Fn
	// Instance methods are still not exports — the bridge has no instance to call them on — but they are
	// counted, because "0 exports" and "0 exports, 6 instance methods" are different answers for a library
	// like Carbon where every method needs an object.
	instances, free, promotable := 0, 0, 0
	var promotableNames []Promotable
	// A Ruby library keeps its callable units in three shapes: a top-level def, a module function
	// (`def self.x` or `module_function`), and a class method. The last two are what a real gem is made of —
	// sinatra has ten `def self.` and Carbon is all class methods — and only the first was read before.
	var walk func(n *sitter.Node, owner string, ownerKind string)
	walk = func(n *sitter.Node, owner, ownerKind string) {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			switch child.Type() {
			case "module", "class":
				name := ""
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if c := child.NamedChild(j); c.Type() == "constant" {
						name = text(c)
						break
					}
				}
				kind := "module"
				if child.Type() == "class" {
					kind = "class"
				}
				// Nesting is part of the name: `module Rack; module Utils` is `Rack::Utils`, and the recorder
				// wrote `Utils.parse_query` — a constant that does not exist (`uninitialized constant Utils`).
				// Found on rack 2.2.8.
				if owner != "" {
					name = owner + "::" + name
				}
				moduleFunction := strings.Contains(text(child), "module_function")
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if body := child.NamedChild(j); body.Type() == "body_statement" {
						walk(body, name, kind+map[bool]string{true: ":module_function", false: ""}[moduleFunction])
					}
				}
			case "singleton_method":
				// `def self.name` inside a module or a class: callable as Owner.name.
				name := text(singletonName(child))
				if !usableRbName(name) {
					continue
				}
				fn := rbFn(child, name, text)
				if owner != "" {
					fn.Method = true
					fn.Receiver = owner
				}
				if rbTouchesState(rbBodyNode(child)) {
					fn.State = true
				}
				out = append(out, fn)
			case "method":
				name := text(child.ChildByFieldName("name"))
				if !usableRbName(name) {
					continue
				}
				if owner != "" && !strings.Contains(ownerKind, "module_function") {
					// Inside a module or class, a plain def is an instance method: it needs an instance that
					// a bridge cannot supply. Reading it as a free function was wrong — the recorder called
					// it on Object and got NoMethodError, or worse, hit another class's method of the same
					// name.
					// A body that touches no state is the only kind that could ever be promoted, and counting
					// those separately is what ROADMAP's first item needs to start from.
					if !rbTouchesState(rbBodyNode(child)) {
						free++
						// A class can be instantiated without its initialize (`allocate`); a module cannot be
						// instantiated at all, so its state-free methods are the one case promotion cannot
						// reach without changing what the module means.
						if ownerKind == "class" {
							promotable++
							promotableNames = append(promotableNames, Promotable{Owner: owner, Name: name})
						}
					}
					instances++
					continue
				}
				fn := rbFn(child, name, text)
				if strings.Contains(ownerKind, "module_function") && owner != "" {
					fn.Method = true
					fn.Receiver = owner
				}
				if rbTouchesState(rbBodyNode(child)) {
					fn.State = true
				}
				out = append(out, fn)
			}
		}
	}
	walk(root, "", "")
	return out, instances, free, promotable, promotableNames
}

// singletonName is the identifier after `self.` in `def self.name`.
func singletonName(n *sitter.Node) *sitter.Node {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if c := n.NamedChild(i); c.Type() == "identifier" {
			return c
		}
	}
	return nil
}

// usableRbName keeps the names a bridge can call: not private by convention, not a predicate or a bang
// method (the first answers a boolean, the second mutates), and not an operator.
func usableRbName(name string) bool {
	return name != "" && !strings.HasPrefix(name, "_") && !strings.HasSuffix(name, "?") &&
		!strings.HasSuffix(name, "!") && !strings.HasSuffix(name, "=")
}

// rbFn reads one Ruby method definition.
func rbFn(n *sitter.Node, name string, text func(*sitter.Node) string) Fn {
	fn := Fn{Name: name, Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1, Params: []Param{}}
	blockOnParseError(n, &fn)
	if params := n.ChildByFieldName("parameters"); params != nil {
		for j := 0; j < int(params.NamedChildCount()); j++ {
			p := params.NamedChild(j)
			// Ruby has no annotations, so every parameter is "any" and the recorder generates across types.
			if p.Type() == "identifier" {
				fn.Params = append(fn.Params, Param{Name: text(p), Type: "any"})
			}
		}
	}
	walkRaises(n, func(line int) { fn.ThrowLines = append(fn.ThrowLines, line) })
	return fn
}

// javaExports reads the public static methods of the classes in a file: those are the ones a bridge can
// call without an instance.
// blockUnsupportedTypes marks an export whose parameter or return type fell through to "any" as blocked
// for the typed languages: their recorders write literals, and a literal for an array, a collection or an
// unknown class cannot be written. Leaving such an export in the plan made the whole unit's recording fail to
// compile (Java int[] produced 19 javac errors, C# List<int> similar). The export is listed with the reason,
// not silently dropped — the same rule generics and native methods follow.
func blockUnsupportedTypes(fn *Fn) {
	if fn.Blocked != "" {
		return
	}
	for _, p := range fn.Params {
		if p.Type == "any" {
			fn.Blocked = "has a parameter type the recorder has no literal for (arrays, collections and unknown classes stay in the original)"
			return
		}
	}
	if fn.Returns == "any" {
		fn.Blocked = "returns a type the recorder cannot print (arrays, collections, void and unknown classes stay in the original)"
	}
}

// javaCalls lists the calls a Java method body makes, as upstream java::calls does: a
// method_invocation with an identifier or field_access receiver becomes `Owner.name`, a bare call
// becomes `Class.name`; other receivers (`f().g()`) are skipped, their inner calls still visited.
// Only AST nodes count, so a clock name inside a comment or string is not a call.
func javaCalls(body *sitter.Node, text func(*sitter.Node) string, class string) []string {
	var out []string
	var walk func(*sitter.Node)
	walk = func(n *sitter.Node) {
		if n == nil {
			return
		}
		if n.Type() == "method_invocation" {
			if name := text(n.ChildByFieldName("name")); name != "" {
				call := ""
				object := n.ChildByFieldName("object")
				if object == nil {
					call = class + "." + name
				} else if object.Type() == "identifier" || object.Type() == "field_access" {
					owner := strings.Join(strings.Fields(text(object)), "")
					call = owner + "." + name
				}
				if call != "" && !containsString(out, call) {
					out = append(out, call)
				}
			}
		}
		for i := 0; i < int(n.NamedChildCount()); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(body)
	return out
}

// kotlinCalls lists the calls a Kotlin declaration makes, as upstream kotlin::calls does: the
// callee text of every call_expression, whitespace removed, kept only while it spells a dotted
// name (a chained `getInstance().language` is skipped; the inner call is still recorded).
func kotlinCalls(n *sitter.Node, text func(*sitter.Node) string) []string {
	var out []string
	var walk func(*sitter.Node)
	walk = func(node *sitter.Node) {
		if node == nil {
			return
		}
		if node.Type() == "call_expression" && node.NamedChildCount() > 0 {
			call := strings.Join(strings.Fields(text(node.NamedChild(0))), "")
			valid := call != ""
			for _, r := range call {
				if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.') {
					valid = false
					break
				}
			}
			if valid && !containsString(out, call) {
				out = append(out, call)
			}
		}
		for i := 0; i < int(node.NamedChildCount()); i++ {
			walk(node.NamedChild(i))
		}
	}
	walk(n)
	return out
}

func javaExports(root *sitter.Node, text func(*sitter.Node) string) ([]Fn, int, int, []Promotable) {
	var out []Fn
	// Java is the language where a library is a set of classes full of instance methods (jadx is one), and the plan
	// said nothing about them: no count, no sentence. Counted here, not promoted — a Java proxy class is a separate
	// piece of work.
	instances, free := 0, 0
	var promotable []Promotable
	var walkClass func(n *sitter.Node, className string, hasFields, noArgCtor, isInterface bool)
	walkClass = func(n *sitter.Node, className string, hasFields, noArgCtor, isInterface bool) {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			switch child.Type() {
			case "enum_body_declarations":
				// An enum keeps its constructors and methods in a nested declarations node; walking only
				// the outer enum body found every constant and no static method.
				walkClass(child, className, hasFields, noArgCtor, isInterface)
			case "class_declaration", "enum_declaration", "interface_declaration", "record_declaration":
				name := text(child.ChildByFieldName("name"))
				// A nested type is reachable through its outer type (`Outer.Inner`), not by its
				// simple name in the unit's file. The simple receiver generated a call the compiler
				// could not resolve once the unit was in a package.
				if className != "" {
					name = className + "." + name
				}
				for j := 0; j < int(child.NamedChildCount()); j++ {
					body := child.NamedChild(j)
					switch body.Type() {
					case "class_body", "interface_body", "enum_body":
						// An abstract class and an interface cannot be instantiated: `new Base()` answers "Base is abstract;
						// cannot be instantiated", which is how this was found.
						header := text(child)
						instantiable := child.Type() != "interface_declaration" && !strings.Contains(header, "abstract")
						walkClass(body, name, classHasInstanceFields(body, text),
							classHasNoArgCtor(body, text) && instantiable, body.Type() == "interface_body")
					}
				}
			case "method_declaration":
				mods := ""
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if c := child.NamedChild(j); c.Type() == "modifiers" {
						mods = text(c)
						break
					}
				}
				publicMethod := strings.Contains(mods, "public") || (isInterface && !strings.Contains(mods, "private"))
				if !strings.Contains(mods, "static") || !publicMethod {
					if strings.Contains(mods, "public") && !strings.Contains(mods, "static") &&
						!strings.Contains(mods, "abstract") && !strings.Contains(mods, "native") {
						instances++
						// A method is only state-free if the class declares no instance fields: `return n + offset;`
						// reads the same state as `this.offset`, and looking for "this." alone called that free.
						if body := child.ChildByFieldName("body"); body != nil && !hasFields &&
							!strings.Contains(text(body), "this.") {
							free++
							// Promotable needs one more thing a proxy cannot invent: a no-arg constructor to call.
							// Java supplies an implicit one when the class declares none.
							if noArgCtor {
								promotable = append(promotable, Promotable{
									Owner: className, Name: text(child.ChildByFieldName("name")),
									Params: javaParams(child, text), Returns: javaReturns(child, text),
								})
							}
						}
					}
					continue
				}
				name := text(child.ChildByFieldName("name"))
				if name == "" || name == "main" {
					continue
				}
				fn := Fn{Name: name, Returns: javaReturns(child, text), Method: true, Receiver: className,
					Line: int(child.StartPoint().Row) + 1, EndLine: int(child.EndPoint().Row) + 1,
					Params: javaParams(child, text)}
				blockOnParseError(child, &fn)
				if strings.Contains(mods, "native") {
					// A `native` method has no body in the crate: the JVM links it at run time. Recording one answers
					// UnsatisfiedLinkError, so it is listed with that reason instead of offered as an export.
					fn.Blocked = "is native: its implementation is not in this file, so there is nothing to record"
				}
				walkRaises(child, func(line int) { fn.ThrowLines = append(fn.ThrowLines, line) })
				blockUnsupportedTypes(&fn)
				// A port would read the machine it runs on, not the one the original ran on: a method
				// that reads the clock, the default locale or a singleton stays in the original.
				blockOnMachineState(&fn, javaCalls(child.ChildByFieldName("body"), text, className))
				out = append(out, fn)
			}
		}
	}
	walkClass(root, "", false, false, false)
	return out, instances, free, promotable
}

// classHasInstanceFields reports whether a Java class body declares a non-static field: the only stateless methods a
// proxy could reach are in a class that has no instance state to miss.
func classHasInstanceFields(body *sitter.Node, text func(*sitter.Node) string) bool {
	for i := 0; i < int(body.NamedChildCount()); i++ {
		child := body.NamedChild(i)
		if child.Type() != "field_declaration" {
			continue
		}
		mods := ""
		for j := 0; j < int(child.NamedChildCount()); j++ {
			if c := child.NamedChild(j); c.Type() == "modifiers" {
				mods = text(c)
				break
			}
		}
		if !strings.Contains(mods, "static") {
			return true
		}
	}
	return false
}

// classHasNoArgCtor reports whether `new Owner()` will compile: no constructor at all (Java's implicit one), or one
// declared without parameters. A constructor with parameters means a proxy cannot supply them.
func classHasNoArgCtor(body *sitter.Node, text func(*sitter.Node) string) bool {
	declared := false
	for i := 0; i < int(body.NamedChildCount()); i++ {
		child := body.NamedChild(i)
		if child.Type() != "constructor_declaration" {
			continue
		}
		declared = true
		if params := child.ChildByFieldName("parameters"); params == nil || int(params.NamedChildCount()) == 0 {
			// A `private` constructor is unreachable from the generated proxy, which lives in its own file: javac
			// answers `Maths() has private access in Maths`. Package-private and protected are callable here.
			mods := ""
			for j := 0; j < int(child.NamedChildCount()); j++ {
				if c := child.NamedChild(j); c.Type() == "modifiers" {
					mods = text(c)
					break
				}
			}
			if !strings.Contains(mods, "private") {
				return true
			}
		}
	}
	return !declared
}

// javaReturns reads a Java method's return type: the first child that is neither a modifier, the name, the parameter
// list nor the body, and that has no children of its own (a qualified name would).
func javaReturns(n *sitter.Node, text func(*sitter.Node) string) string {
	for j := 0; j < int(n.NamedChildCount()); j++ {
		c := n.NamedChild(j)
		switch c.Type() {
		case "modifiers", "identifier", "formal_parameters", "block":
			continue
		case "integral_type", "floating_point_type", "void_type", "boolean_type":
			// These have children of their own (`int` is an `integral_type` with a keyword), so the "no children"
			// rule skipped them and the return type came out empty — a proxy written from that would not compile.
			return javaDialect(text(c))
		}
		if c.ChildCount() == 0 {
			return javaDialect(text(c))
		}
	}
	return ""
}

// javaParams reads a Java method's parameters. Shared by the export path and the promotion path, which needs the same
// names and types to write a proxy that forwards them.
func javaParams(n *sitter.Node, text func(*sitter.Node) string) []Param {
	params := []Param{}
	list := n.ChildByFieldName("parameters")
	if list == nil {
		return params
	}
	for k := 0; k < int(list.NamedChildCount()); k++ {
		param := list.NamedChild(k)
		if param.Type() != "formal_parameter" {
			continue
		}
		typ, name := "any", ""
		if t := param.ChildByFieldName("type"); t != nil {
			typ = text(t)
		}
		if nm := param.ChildByFieldName("name"); nm != nil {
			name = text(nm)
		}
		params = append(params, Param{Name: name, Type: javaDialect(typ)})
	}
	return params
}

// javaDialect narrows a Java type to one of the generator's tables, the way dialectType does for TypeScript.
func javaDialect(t string) string {
	switch strings.TrimSpace(t) {
	case "int", "Integer":
		return "int"
	case "long", "Long":
		return "long"
	case "short":
		return "short"
	case "byte":
		return "byte"
	case "float", "Float":
		return "float32"
	case "double", "Double":
		return "float"
	case "BigDecimal":
		return "decimal"
	case "boolean":
		return "boolean"
	case "Boolean":
		return "boolean?"
	case "String", "CharSequence":
		return "String"
	case "char", "Character":
		return "char"
	}
	return "any"
}

// srcText exists so the C walker can look at a node's own text without threading src through every call.
func srcText(src []byte) func(*sitter.Node) string {
	return func(n *sitter.Node) string {
		if n == nil {
			return ""
		}
		return n.Content(src)
	}
}

// cExports reads the functions a C or C++ file defines at file scope. A static function is private and is
// left out. C++ namespace functions are kept under their qualified name (f3d::detail::levenshtein): their
// definitions live in a namespace_definition body and the recorder can call the qualified name.
func cExports(root *sitter.Node, text func(*sitter.Node) string) []Fn {
	return cExportsIn(root, text, "")
}

func cExportsIn(root *sitter.Node, text func(*sitter.Node) string, prefix string) []Fn {
	var out []Fn
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() == "namespace_definition" {
			ns := strings.TrimSpace(text(n.ChildByFieldName("name")))
			body := n.ChildByFieldName("body")
			if ns == "" || body == nil {
				continue // anonymous namespaces are file-private
			}
			out = append(out, cExportsIn(body, text, prefix+ns+"::")...)
			continue
		}
		if n.Type() != "function_definition" {
			continue
		}
		decl := n.ChildByFieldName("declarator")
		pointerReturn := false
		for decl != nil && decl.Type() != "function_declarator" {
			if decl.Type() == "pointer_declarator" || decl.Type() == "abstract_pointer_declarator" {
				pointerReturn = true
			}
			decl = decl.ChildByFieldName("declarator")
		}
		if decl == nil {
			continue
		}
		name := text(decl.ChildByFieldName("declarator"))
		if name == "" || strings.HasPrefix(name, "_") || name == "main" {
			continue
		}
		// static means file-private in C, which is not something a bridge can call.
		private := false
		for j := 0; j < int(n.NamedChildCount()); j++ {
			if c := n.NamedChild(j); c.Type() == "storage_class_specifier" && text(c) == "static" {
				private = true
			}
		}
		// zlib spells it `local`, a macro for static: a name that starts with it is file-private too.
		if head := text(n); strings.HasPrefix(strings.TrimSpace(head), "local") {
			private = true
		}
		if private {
			continue
		}
		fn := Fn{Name: prefix + name, Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1, Params: []Param{}}
		if n.HasError() && !cOnlyExportMacroError(n, text) {
			blockOnParseError(n, &fn)
		}
		if typ := n.ChildByFieldName("type"); typ != nil {
			ret := cDialect(text(typ))
			// `const char *echo(...)`: the pointer lives in the declarator, not in the type node, so the
			// type alone said "char" and the recorder emitted the pointer through emit_int (a long) — clang
			// rejected every call. A char pointer return is a string, the same rule the parameters use.
			if pointerReturn && ret == "char" {
				ret = "String"
			}
			fn.Returns = ret
		}
		if params := decl.ChildByFieldName("parameters"); params != nil {
			for j := 0; j < int(params.NamedChildCount()); j++ {
				p := params.NamedChild(j)
				if p.Type() == "parameter_declaration" {
					typ := "any"
					if t := p.ChildByFieldName("type"); t != nil {
						typ = cDialect(text(t))
					}
					// `char *` is a string, not a char: the pointer is in the declarator, so the type alone
					// says "char" and the recorder would generate a character for a string parameter.
					declarator := p.ChildByFieldName("declarator")
					if declarator != nil && hasPointer(declarator) && typ != "char" {
						// A pointer that is not `char *` is a buffer whose length the caller passes
						// separately: generating one without the other reads past the end, which is
						// undefined behaviour rather than a case. zlib's adler32_z(adler, buf, len) is
						// exactly that shape.
						typ = "buffer"
					}
					if typ == "char" && declarator != nil && hasPointer(declarator) {
						typ = "String"
						// `const char *` is a string; a plain `char *` is a buffer the function writes into,
						// and the effect is the buffer, which JSON cannot carry. Handing it a literal is
						// undefined behaviour, and the recorder did exactly that once: it recorded `5` for a
						// truncation, because strlen was called on read-only memory nothing had written.
						if !strings.Contains(text(p), "const") {
							typ = "buffer"
						}
					}
					fn.Params = append(fn.Params, Param{Name: text(declarator), Type: typ})
					continue
				}
				// In C++ the parameter type may be a bare qualified name.
				if p.Type() == "identifier" || p.Type() == "type_identifier" {
					fn.Params = append(fn.Params, Param{Name: text(p), Type: "any"})
				}
			}
		}
		walkRaises(n, func(line int) { fn.ThrowLines = append(fn.ThrowLines, line) })
		// Structs and other unknown C/C++ types fall through cDialect to "any"; the recorder writes
		// literals for "any" (an int, a string, a bool) and clang rejected every call on a struct parameter
		// or a struct return (20 errors on one unit). Block the export the way the typed languages do.
		blockUnsupportedTypes(&fn)
		out = append(out, fn)
	}
	return out
}

// cDialect narrows a C or C++ type to one of the generator's tables.
func cDialect(t string) string {
	t = strings.TrimSpace(t)
	// C libraries are full of typedefs (uLong, z_size_t, Bytef). A name with none of string, char or pointer
	// in it is an integer: generating a string for it does not compile, which is how zlib's adler32 blocked
	// on twenty errors before this rule existed.
	lower := strings.ToLower(t)
	switch {
	case strings.Contains(lower, "char") && strings.Contains(lower, "*"):
		return "String"
	case strings.Contains(lower, "*"):
		return "buffer"
	case strings.Contains(lower, "double"), strings.Contains(lower, "float"):
		return "float"
	case strings.Contains(lower, "bool"):
		return "boolean"
	case strings.Contains(lower, "char"):
		return "char"
	case strings.Contains(lower, "int"), strings.Contains(lower, "long"), strings.Contains(lower, "short"),
		strings.Contains(lower, "size"), strings.Contains(lower, "off"), strings.Contains(lower, "ulong"):
		// z_off64_t, z_size_t, uLong: a typedef whose name says it is a number. Testing for "off_t" was not
		// enough — the name is off64_t — and the parameter fell through to "any", which generated strings for
		// a length and did not compile.
		return "int"
	}
	switch t {
	case "int", "long", "short", "unsigned", "unsigned int", "size_t", "int32_t", "int64_t":
		return "int"
	case "double", "float", "long double":
		return "float"
	case "bool", "_Bool":
		return "boolean"
	case "char *", "const char *", "std::string", "string", "char*", "std::string_view", "string_view", "const std::string_view":
		return "String"
	case "char":
		return "char"
	}
	return "any"
}

// hasPointer reports whether a C declarator involves a pointer.
func hasPointer(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if n.Type() == "pointer_declarator" {
		return true
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if hasPointer(n.NamedChild(i)) {
			return true
		}
	}
	return n.Type() == "pointer_expression"
}

// phpParamName drops the sigil PHP puts in front of every parameter. Keeping it made the typed stub fall back to `arg0`, which
// is where the name goes when it is not a Go identifier.
func phpParamName(name string) string {
	return strings.TrimPrefix(name, "$")
}

// phpExports reads the free functions of a PHP file: those are the ones a bridge can call.
// Every PHP method lives in a class, so every state-free one is promotable: `(new Owner)->name(...)` needs no
// constructor arguments to exist.
func phpExports(root *sitter.Node, text func(*sitter.Node) string) ([]Fn, int, int, int, []Promotable) {
	var out []Fn
	instances, free := 0, 0
	var promotableNames []Promotable
	// A namespaced class is only callable under its full name: the recorder wrote `TreeStyle::default`, PHP
	// answered "not callable", the call was skipped and the recording said "0 cases". Found on symfony/console.
	ns := phpNamespace(root, text)
	var walk func(n *sitter.Node, inside string)
	walk = func(n *sitter.Node, owner string) {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			switch child.Type() {
			case "method_declaration":
				// `public static function x()` inside a class is callable as Class::x(), which needs no
				// instance: that is the shape a real PHP library is made of (Carbon has hundreds).
				head := text(child)
				if !strings.Contains(head, "static") || !strings.Contains(head, "public") {
					if strings.Contains(head, "public") && !strings.Contains(head, "static") {
						if !phpTouchesState(rbBody(child, text)) {
							free++
							var params []Param
							if list := child.ChildByFieldName("parameters"); list != nil {
								for j := 0; j < int(list.NamedChildCount()); j++ {
									p := list.NamedChild(j)
									if p.Type() != "simple_parameter" {
										continue
									}
									typ := "any"
									if t := p.ChildByFieldName("type"); t != nil {
										typ = cDialect(text(t))
									}
									params = append(params, Param{Name: phpParamName(text(p.ChildByFieldName("name"))), Type: typ})
								}
							}
							returns := ""
							if typ := child.ChildByFieldName("return_type"); typ != nil {
								returns = cDialect(text(typ))
							}
							promotableNames = append(promotableNames, Promotable{
								Owner: owner, Name: text(child.ChildByFieldName("name")),
								Params: params, Returns: returns,
							})
						}
						instances++
					}
					continue
				}
				name := text(child.ChildByFieldName("name"))
				if name == "" || strings.HasPrefix(name, "__") {
					continue
				}
				fn := Fn{Name: name, Method: true, Receiver: phpQualified(ns, owner),
					Line: int(child.StartPoint().Row) + 1, EndLine: int(child.EndPoint().Row) + 1, Params: []Param{}}
				if typ := child.ChildByFieldName("return_type"); typ != nil {
					fn.Returns = cDialect(text(typ))
				}
				if params := child.ChildByFieldName("parameters"); params != nil {
					for j := 0; j < int(params.NamedChildCount()); j++ {
						p := params.NamedChild(j)
						if p.Type() != "simple_parameter" {
							continue
						}
						typ := "any"
						if t := p.ChildByFieldName("type"); t != nil {
							typ = cDialect(text(t))
						}
						fn.Params = append(fn.Params, Param{Name: phpParamName(text(p.ChildByFieldName("name"))), Type: typ})
					}
				}
				walkRaises(child, func(line int) { fn.ThrowLines = append(fn.ThrowLines, line) })
				if phpTouchesState(rbBody(child, text)) {
					fn.State = true
				}
				out = append(out, fn)
			case "function_definition":
				if owner != "" {
					continue
				}
				fn := Fn{Name: text(child.ChildByFieldName("name")),
					Line: int(child.StartPoint().Row) + 1, EndLine: int(child.EndPoint().Row) + 1, Params: []Param{}}
				if typ := child.ChildByFieldName("return_type"); typ != nil {
					fn.Returns = cDialect(text(typ))
				}
				if params := child.ChildByFieldName("parameters"); params != nil {
					for j := 0; j < int(params.NamedChildCount()); j++ {
						p := params.NamedChild(j)
						if p.Type() != "simple_parameter" {
							continue
						}
						typ := "any"
						if t := p.ChildByFieldName("type"); t != nil {
							typ = cDialect(text(t))
						}
						fn.Params = append(fn.Params, Param{Name: phpParamName(text(p.ChildByFieldName("name"))), Type: typ})
					}
				}
				walkRaises(child, func(line int) { fn.ThrowLines = append(fn.ThrowLines, line) })
				out = append(out, fn)
			case "class_declaration", "interface_declaration", "trait_declaration":
				name := ""
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if c := child.NamedChild(j); c.Type() == "name" {
						name = text(c)
						break
					}
				}
				walk(child, name)
			case "declaration_list":
				walk(child, owner)
			}
		}
	}
	walk(root, "")
	return out, instances, free, free, promotableNames
}

// typedExports reads Kotlin and C# functions: top-level `fun` for Kotlin, public static methods for C#.
func typedExports(root *sitter.Node, text func(*sitter.Node) string) ([]Fn, int, int, []Promotable) {
	var out []Fn
	// Kotlin's libraries are classes full of member functions, and the plan said nothing about them. Counted, not
	// promoted: a Kotlin proxy is a separate piece of work.
	instances, free := 0, 0
	var promotable []Promotable
	// countInstances is false inside a Kotlin `object`: a singleton has no instance to create, so its members are not
	// instance methods — and offering them would write `Timer()`, which does not compile.
	var walk func(n *sitter.Node, className string, hasProps, noArgCtor, countInstances bool)
	walk = func(n *sitter.Node, className string, hasProps, noArgCtor, countInstances bool) {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			switch child.Type() {
			case "namespace_declaration", "file_scoped_namespace_declaration":
				// Real C# libraries put their classes in a namespace and this walk never looked inside one:
				// Newtonsoft.Json answered "0 units" over 22 MB while Pester's namespace-less Tracer.cs worked.
				// The classes sit one level deeper still, in the namespace's `declaration_list` (the same node
				// name a class body uses), so the walk enters that rather than the namespace node itself.
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if b := child.NamedChild(j); b.Type() == "declaration_list" {
						walk(b, className, hasProps, noArgCtor, countInstances)
					}
				}
			case "function_declaration":
				// Kotlin: name and parameters are fields, the return type is a field called "type".
				name := kotlinName(child, text)
				if name == "" || strings.HasPrefix(name, "_") || name == "main" {
					continue
				}
				fn := Fn{Name: name, Line: int(child.StartPoint().Row) + 1, EndLine: int(child.EndPoint().Row) + 1, Params: []Param{}}
				blockOnParseError(child, &fn)
				if className != "" {
					fn.Method = true
					fn.Receiver = className
				}
				// Direct children of a Kotlin function: [modifiers] [receiver user_type] name parameters
				// [: return user_type] body. kotlinField's first user_type was the extension receiver
				// (String.escaped()), so the real return type was hidden and the receiver became no
				// parameter at all. Walk direct children in order: a user_type before the name is the
				// receiver; one after the parameter list is the return.
				paramsNode := kotlinParams(child)
				paramIndex := -1
				for i := 0; i < int(child.NamedChildCount()); i++ {
					if child.NamedChild(i) == paramsNode {
						paramIndex = i
						break
					}
				}
				nameSeen := false
				receiver := ""
				for i := 0; i < int(child.NamedChildCount()); i++ {
					c := child.NamedChild(i)
					switch c.Type() {
					case "simple_identifier":
						if text(c) == name {
							nameSeen = true
						}
					case "user_type", "nullable_type":
						if !nameSeen {
							receiver = text(c)
						} else if paramIndex >= 0 && i > paramIndex {
							fn.Returns = ktDialect(text(c))
						}
					}
				}
				if receiver != "" {
					fn.Extension = true
					fn.Params = append(fn.Params, Param{Name: "receiver", Type: ktDialect(receiver)})
				}
				if params := paramsNode; params != nil {
					for j := 0; j < int(params.NamedChildCount()); j++ {
						p := params.NamedChild(j)
						if p.Type() != "parameter" && p.Type() != "class_parameter" {
							continue
						}
						name, typ := "", "any"
						for k := 0; k < int(p.NamedChildCount()); k++ {
							c := p.NamedChild(k)
							switch c.Type() {
							case "simple_identifier":
								if name == "" {
									name = text(c)
								}
							case "user_type", "nullable_type":
								typ = ktDialect(text(c))
							}
						}
						fn.Params = append(fn.Params, Param{Name: name, Type: typ})
					}
				}
				walkRaises(child, func(line int) { fn.ThrowLines = append(fn.ThrowLines, line) })
				if strings.Contains(text(child), "external fun") {
					// `external fun` is implemented outside the crate (a JNI binding): recording it answers
					// UnsatisfiedLinkError. Same reason Java's `native` carries now.
					fn.Blocked = "is external: its implementation is not in this file, so there is nothing to record"
				}
				if fn.Returns == "" && kotlinExpressionBody(child) {
					fn.Blocked = "has an expression body without an explicit return type: Kotlin infers one, so the bridge cannot name it"
				}
				blockUnsupportedTypes(&fn)
				// As in Java: a function that reads the clock, the default locale or a singleton
				// answers from the machine it runs on, so a port would disagree with the original.
				blockOnMachineState(&fn, kotlinCalls(child, text))
				out = append(out, fn)
				if className != "" && countInstances {
					instances++
					// A member function is only state-free when the class declares no property: `n + offset` reads
					// the same state `this.offset` reads, so looking for `this.` alone is not enough.
					if !hasProps && !strings.Contains(text(child), "this.") {
						free++
						// A Kotlin proxy is `Owner().name(args)`, so the class needs a no-arg constructor: none
						// declared (the implicit one) or one declared without parameters.
						if noArgCtor {
							promotable = append(promotable, Promotable{
								Owner: className, Name: fn.Name, Params: fn.Params, Returns: fn.Returns,
							})
						}
					}
				}
			case "method_declaration":
				name := text(child.ChildByFieldName("name"))
				if name == "" || className == "" || name == "Main" {
					continue
				}
				mods := ""
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if c := child.NamedChild(j); c.Type() == "modifier" || c.Type() == "modifiers" {
						mods += text(c) + " "
					}
				}
				if !strings.Contains(mods, "static") || !strings.Contains(mods, "public") {
					// A C# library is classes full of instance methods too, and the plan said nothing about them.
					if strings.Contains(mods, "public") && !strings.Contains(mods, "static") &&
						!strings.Contains(mods, "abstract") && className != "" {
						instances++
						if body := csMethodBody(child); body != nil && !hasProps && !strings.Contains(text(body), "this.") {
							free++
							if noArgCtor {
								promotable = append(promotable, Promotable{
									Owner: className, Name: name, Params: fnParams(child, text, csDialect),
									Returns: csReturns(child, text),
								})
							}
						}
					}
					continue
				}
				fn := Fn{Name: name, Method: true, Receiver: className,
					Line: int(child.StartPoint().Row) + 1, EndLine: int(child.EndPoint().Row) + 1, Params: []Param{}}
				blockOnParseError(child, &fn)
				if typ := child.ChildByFieldName("returns"); typ != nil {
					fn.Returns = csDialect(text(typ))
				}
				if params := child.ChildByFieldName("parameters"); params != nil {
					for j := 0; j < int(params.NamedChildCount()); j++ {
						p := params.NamedChild(j)
						if p.Type() != "parameter" {
							continue
						}
						typ := "any"
						if t := p.ChildByFieldName("type"); t != nil {
							typ = csDialect(text(t))
						}
						fn.Params = append(fn.Params, Param{Name: text(p.ChildByFieldName("name")), Type: typ})
					}
				}
				walkRaises(child, func(line int) { fn.ThrowLines = append(fn.ThrowLines, line) })
				if strings.Contains(mods, "extern") {
					// The third spelling of "implemented elsewhere": C# `extern` with a DllImport. Recording it
					// answers an EntryPointNotFoundException.
					fn.Blocked = "is extern: its implementation is not in this file, so there is nothing to record"
				}
				blockUnsupportedTypes(&fn)
				out = append(out, fn)
			case "companion_object":
				// A `companion object` holds functions reachable as `Owner.name(...)` only when they are annotated
				// `@JvmStatic`; otherwise the JVM entry is `Owner.Companion.name(...)`. Reported as blocked, because
				// "nothing here" is what this unit used to say, and it is not nothing.
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if body := child.NamedChild(j); body.Type() == "class_body" {
						for k := 0; k < int(body.NamedChildCount()); k++ {
							fn := body.NamedChild(k)
							if fn.Type() != "function_declaration" {
								continue
							}
							name := kotlinName(fn, text)
							if name == "" {
								continue
							}
							entry := kotlinFn(fn, "", text)
							if strings.Contains(text(fn), "@JvmStatic") {
								// With @JvmStatic the function IS callable as `Owner.name(...)`: a real export, not a
								// blocked one. Without it the JVM entry is `Owner.Companion.name(...)`.
								entry.Method = true
								entry.Receiver = className
							} else {
								entry.Blocked = "sits in a companion object: it is callable as Owner.name(...) only " +
									"with @JvmStatic, and the port would have to pick one spelling"
							}
							out = append(out, entry)
						}
					}
				}
			case "object_declaration":
				// A Kotlin `object` is a singleton whose members are reachable as `Object.name(...)`: the same shape a
				// generated proxy needs, and the parser used to ignore the body entirely.
				name := text(child.ChildByFieldName("name"))
				if name == "" {
					for j := 0; j < int(child.NamedChildCount()); j++ {
						if c := child.NamedChild(j); c.Type() == "type_identifier" {
							name = text(c)
							break
						}
					}
				}
				// Inside another object, the name callers use is the qualified one (`Outer.Inner.name(...)`); reporting only `Inner`
				// made a block land on the wrong level.
				if className != "" {
					name = className + "." + name
				}
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if body := child.NamedChild(j); body.Type() == "class_body" {
						walk(body, name, kotlinClassHasProps(child), kotlinHasNoArgCtor(child, text), false)
					}
				}
			case "class_declaration":
				// Kotlin puts the class name in a `type_identifier` child, not in a `name` field: reading the field
				// answered "", so every member function came out with no owner and no way to say whose method it is.
				name := text(child.ChildByFieldName("name"))
				if name == "" {
					for j := 0; j < int(child.NamedChildCount()); j++ {
						if c := child.NamedChild(j); c.Type() == "type_identifier" {
							name = text(c)
							break
						}
					}
				}
				for j := 0; j < int(child.NamedChildCount()); j++ {
					if body := child.NamedChild(j); body.Type() == "class_body" || body.Type() == "declaration_list" {
						// C# reports `declaration_list`, Kotlin `class_body`: the shape helper follows the syntax.
						// An abstract class cannot be instantiated in either language: `new Maths()` and `Maths()` are both
						// refused by their compilers, which is how this was found.
						header := text(child)
						// Kotlin reports an interface as a class declaration and C# as an interface one: neither can be
						// instantiated, and `Shape()` / `new IShape()` are what the proxy would write.
						// `sealed` keeps its constructor protected and an `enum` has none to call: kotlinc answers "cannot
						// access constructor(): it is protected" for the first, which is how this was found.
						// Kotlin needs the type arguments spelled (`Box()` answers "cannot infer type for type parameter
						// T"), and the port cannot invent them. Java's raw `new Bag()` compiles, so its generic classes stay.
						generic := child.Type() == "class_declaration" && strings.Contains(header, "<")
						instantiable := !strings.Contains(header, "abstract") && !strings.Contains(header, "interface") &&
							!strings.Contains(header, "sealed") && !strings.Contains(header, "enum") &&
							!generic && child.Type() != "interface_declaration"
						if body.Type() == "declaration_list" {
							fields, noArg := csClassShape(body, text)
							walk(body, name, fields, noArg && instantiable, true)
						} else {
							walk(body, name, kotlinClassHasProps(child), kotlinHasNoArgCtor(child, text) && instantiable, true)
						}
					}
				}
			}
		}
	}
	walk(root, "", false, false, true)
	return out, instances, free, promotable
}

// csClassShape reports what a C# proxy needs: whether the class declares instance fields, and whether `new Owner()`
// compiles (no constructor, or one without parameters).
func csClassShape(body *sitter.Node, text func(*sitter.Node) string) (hasFields, noArgCtor bool) {
	noArgCtor, declared := true, false
	for i := 0; i < int(body.NamedChildCount()); i++ {
		child := body.NamedChild(i)
		switch child.Type() {
		case "field_declaration":
			mods := ""
			for j := 0; j < int(child.NamedChildCount()); j++ {
				if c := child.NamedChild(j); c.Type() == "modifier" || c.Type() == "modifiers" {
					mods += text(c) + " "
				}
			}
			if !strings.Contains(mods, "static") && !strings.Contains(mods, "const") {
				hasFields = true
			}
		case "constructor_declaration":
			declared = true
			params := child.ChildByFieldName("parameters")
			// `private` is unreachable from the generated proxy, which lives in its own file.
			noArgCtor = params != nil && int(params.NamedChildCount()) == 0 &&
				!strings.Contains(text(child), "private")
		}
	}
	return hasFields, noArgCtor && (!declared || noArgCtor)
}

// csMethodBody finds the block of a C# method, whose body is a `block` child rather than a field.
func csMethodBody(n *sitter.Node) *sitter.Node {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if c := n.NamedChild(i); c.Type() == "block" {
			return c
		}
	}
	return nil
}

// fnParams reads a parameter list with the language's own dialect, shared by the languages whose nodes agree.
func fnParams(n *sitter.Node, text func(*sitter.Node) string, dialect func(string) string) []Param {
	params := []Param{}
	list := n.ChildByFieldName("parameters")
	if list == nil {
		return params
	}
	for k := 0; k < int(list.NamedChildCount()); k++ {
		p := list.NamedChild(k)
		if p.Type() != "parameter" {
			continue
		}
		typ := "any"
		if t := p.ChildByFieldName("type"); t != nil {
			typ = dialect(text(t))
		}
		params = append(params, Param{Name: text(p.ChildByFieldName("name")), Type: typ})
	}
	return params
}

// csReturns reads a C# method's return type.
func csReturns(n *sitter.Node, text func(*sitter.Node) string) string {
	if t := n.ChildByFieldName("returns"); t != nil {
		return csDialect(text(t))
	}
	return ""
}

// kotlinHasNoArgCtor reports whether `Owner()` compiles: no primary constructor at all, or one that declares no
// parameter carrying `val`/`var` (a plain parameter without those is still an argument the proxy cannot supply).
func kotlinHasNoArgCtor(class *sitter.Node, text func(*sitter.Node) string) bool {
	// A secondary constructor lives inside the class body, not beside it: reading only the class's own children found
	// none and answered "no arguments", which is how a proxy came to call `Timer()` on a class whose only constructor
	// takes one.
	var body *sitter.Node
	for i := 0; i < int(class.NamedChildCount()); i++ {
		if c := class.NamedChild(i); c.Type() == "class_body" {
			body = c
			break
		} else if c.Type() == "primary_constructor" {
			// `class Maths private constructor()` cannot be built from the proxy file either.
			return int(c.NamedChildCount()) == 0 && !strings.Contains(text(c), "private")
		}
	}
	if body == nil {
		return true
	}
	sawSecondary := false
	for i := 0; i < int(body.NamedChildCount()); i++ {
		c := body.NamedChild(i)
		if c.Type() != "secondary_constructor" {
			continue
		}
		sawSecondary = true
		// Kotlin spells the parameter list `function_value_parameters`, and it is a child, not the `parameters` field.
		params := 0
		for j := 0; j < int(c.NamedChildCount()); j++ {
			if p := c.NamedChild(j); p.Type() == "function_value_parameters" {
				params = int(p.NamedChildCount())
				break
			}
		}
		if params == 0 && !strings.Contains(text(c), "private") {
			return true
		}
	}
	return !sawSecondary
}

// kotlinExpressionBody reports whether a Kotlin function uses `= expr` rather than a braced
// block. A block body without a return type is Unit; an expression body without one gets an
// inferred type the bridge cannot know, so it stays in the original.
func kotlinExpressionBody(fn *sitter.Node) bool {
	for i := 0; i < int(fn.NamedChildCount()); i++ {
		body := fn.NamedChild(i)
		if body.Type() != "function_body" {
			continue
		}
		for j := 0; j < int(body.NamedChildCount()); j++ {
			if body.NamedChild(j).Type() == "statements" {
				return false
			}
		}
		return true
	}
	return false
}

// kotlinFn builds an Fn for a function found outside the main walk's code path, reading the same fields the walk does.
func kotlinFn(fn *sitter.Node, className string, text func(*sitter.Node) string) Fn {
	out := Fn{Name: kotlinName(fn, text), Line: int(fn.StartPoint().Row) + 1,
		EndLine: int(fn.EndPoint().Row) + 1, Params: []Param{}}
	if className != "" {
		out.Method = true
		out.Receiver = className
	}
	if typ := kotlinField(fn, text, "user_type", "nullable_type"); typ != "" {
		out.Returns = ktDialect(typ)
	}
	if params := kotlinParams(fn); params != nil {
		for i := 0; i < int(params.NamedChildCount()); i++ {
			p := params.NamedChild(i)
			if p.Type() != "parameter" {
				continue
			}
			name, typ := "", "any"
			for k := 0; k < int(p.NamedChildCount()); k++ {
				c := p.NamedChild(k)
				switch c.Type() {
				case "simple_identifier":
					if name == "" {
						name = text(c)
					}
				case "user_type", "nullable_type":
					typ = ktDialect(text(c))
				}
			}
			out.Params = append(out.Params, Param{Name: name, Type: typ})
		}
	}
	return out
}

// kotlinClassHasProps reports whether a Kotlin class body declares a property: a `val`/`var` inside the body, or a
// constructor parameter marked `val`/`var` (which the parse reports as `class_parameter`).
func kotlinClassHasProps(class *sitter.Node) bool {
	// Two places hold state: `val x = …` in the body, and a constructor parameter marked `val`/`var`, which lives in
	// the primary constructor beside the body. Checking only the body said a class with `(private val offset: Int)`
	// had no state.
	var found bool
	var scan func(n *sitter.Node, depth int)
	scan = func(n *sitter.Node, depth int) {
		if found || depth > 3 {
			return
		}
		switch n.Type() {
		case "property_declaration":
			found = true
			return
		case "class_parameter":
			for i := 0; i < int(n.NamedChildCount()); i++ {
				if c := n.NamedChild(i); c.Type() == "binding_pattern_kind" {
					found = true
					return
				}
			}
		}
		for i := 0; i < int(n.NamedChildCount()); i++ {
			scan(n.NamedChild(i), depth+1)
		}
	}
	scan(class, 0)
	return found
}

// ktDialect narrows a Kotlin type.
func ktDialect(t string) string {
	switch strings.TrimSpace(t) {
	case "Int":
		return "int"
	case "Long":
		return "long"
	case "Short":
		return "short"
	case "Byte":
		return "byte"
	case "Double":
		return "float"
	case "Float":
		return "float32"
	case "Boolean":
		return "boolean"
	case "Boolean?":
		return "boolean?"
	case "String", "String?", "CharSequence":
		return "String"
	case "Char":
		return "char"
	}
	return "any"
}

// csDialect narrows a C# type.
func csDialect(t string) string {
	switch strings.TrimSpace(t) {
	// `ulong` was missing, so `MathUtils.IntLength(ulong)` came out with the type "any" and the recorder handed
	// it `1`, `-1` and `true` — dotnet answered CS1503 for every case. Found on `Newtonsoft.Json`.
	case "int", "Int32":
		return "int"
	case "long", "Int64":
		return "long"
	case "short", "Int16":
		return "short"
	case "ulong", "UInt64":
		// ulong was folded into uint, and CsLiteral then wrote (uint)1099511627776 — a literal the C#
		// compiler refuses (CS0221). Keeping it as its own dialect gives the recorder the 64-bit value table.
		return "ulong"
	case "uint", "UInt32":
		return "uint"
	case "ushort", "UInt16":
		return "ushort"
	case "byte", "Byte":
		return "byte"
	case "sbyte", "SByte":
		return "sbyte"
	case "float", "Single":
		return "float32"
	case "double", "Double":
		return "float"
	case "decimal", "Decimal":
		return "decimal"
	case "bool", "Boolean":
		return "boolean"
	case "bool?", "Boolean?":
		return "boolean?"
	case "string", "String", "string?":
		return "String"
	case "char", "Char":
		return "char"
	}
	return "any"
}

// kotlinName reads the simple identifier a Kotlin function is declared with.
func kotlinName(n *sitter.Node, text func(*sitter.Node) string) string {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if c := n.NamedChild(i); c.Type() == "simple_identifier" {
			return text(c)
		}
	}
	return ""
}

// kotlinField answers the text of the first child of one of the given types.
func kotlinField(n *sitter.Node, text func(*sitter.Node) string, types ...string) string {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		c := n.NamedChild(i)
		for _, want := range types {
			if c.Type() == want {
				return text(c)
			}
		}
	}
	return ""
}

// kotlinParams finds the parameter list of a Kotlin function.
func kotlinParams(n *sitter.Node) *sitter.Node {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if c := n.NamedChild(i); c.Type() == "function_value_parameters" {
			return c
		}
	}
	return nil
}

// hasYield reports whether a function body contains a yield or yield from.
func hasYield(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if n.Type() == "yield" {
		return true
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if hasYield(n.NamedChild(i)) {
			return true
		}
	}
	return false
}

// rbTouchesState reports whether a Ruby method body reads or writes state outside its arguments: an
// instance variable, a class variable, or an explicit `self` receiver. It walks the tree rather than the
// body text: the first version looked for "@" anywhere, and shellwords' pure `shellescape` has an "@"
// inside its regex character class — the export was blocked as stateful when it touches no state at all.
func rbTouchesState(body *sitter.Node) bool {
	if body == nil {
		return false
	}
	switch body.Type() {
	case "instance_variable", "class_variable", "self":
		return true
	}
	for i := 0; i < int(body.NamedChildCount()); i++ {
		if rbTouchesState(body.NamedChild(i)) {
			return true
		}
	}
	return false
}

// rbBodyNode answers the method's body node the way rbBody answers its text.
func rbBodyNode(n *sitter.Node) *sitter.Node {
	for _, field := range []string{"body", "body_statement"} {
		if b := n.ChildByFieldName(field); b != nil {
			return b
		}
	}
	if n.NamedChildCount() > 0 {
		return n.NamedChild(int(n.NamedChildCount()) - 1)
	}
	return nil
}

// phpTouchesState reports whether a PHP method body reads or writes class state.
func phpTouchesState(body string) bool {
	for _, marker := range []string{"$this", "self::", "static::", "parent::"} {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}

// rbBody answers a method's body text: the state check must not see the definition line, which says
// `def self.name` whether or not the body touches anything.
func rbBody(n *sitter.Node, text func(*sitter.Node) string) string {
	for _, field := range []string{"body", "body_statement"} {
		if b := n.ChildByFieldName(field); b != nil {
			return text(b)
		}
	}
	// None of the grammars agree on the field name: fall back to the last named child, which is the body in
	// every one of them.
	if n.NamedChildCount() > 0 {
		return text(n.NamedChild(int(n.NamedChildCount()) - 1))
	}
	return ""
}

// phpNamespace is the file's namespace, or "" when it declares none.
func phpNamespace(root *sitter.Node, text func(*sitter.Node) string) string {
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() != "namespace_definition" && n.Type() != "namespace_declaration" {
			continue
		}
		for j := 0; j < int(n.NamedChildCount()); j++ {
			if c := n.NamedChild(j); c.Type() == "namespace_name" {
				return strings.TrimSpace(text(c))
			}
		}
	}
	return ""
}

// phpQualified joins a namespace and a class the way PHP spells a callable name.
func phpQualified(ns, class string) string {
	if ns == "" || class == "" {
		return class
	}
	return ns + "\\" + class
}

// cOnlyExportMacroError reports whether a C function's only parse error is an exported-API macro token
// between the return type and the declarator: `uLong ZEXPORT compressBound(...)` parses as ERROR(identifier
// ZEXPORT) because tree-sitter has no macro table. zlib's public headers put ZEXPORT on every function,
// and blocking every one of them hid compressBound from the plan. Any other error (missing brace, broken
// parameter list) still blocks the export.
func cOnlyExportMacroError(n *sitter.Node, text func(*sitter.Node) string) bool {
	errors := 0
	for i := 0; i < int(n.NamedChildCount()); i++ {
		c := n.NamedChild(i)
		if c.Type() != "ERROR" {
			if c.HasError() {
				return false
			}
			continue
		}
		errors++
		if errors > 1 {
			return false
		}
		tok := strings.TrimSpace(text(c))
		if tok == "" {
			return false
		}
		for j, r := range tok {
			if r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (j > 0 && r >= '0' && r <= '9') {
				continue
			}
			return false
		}
	}
	return errors == 1
}

// luaExports reads top-level `function name(...)` and `local function name(...)` declarations. Lua has no
// static types in the header, so parameters are `any`; dotted/colon methods and table fields are left out
// until a recorder knows how to carry a receiver.
func luaExports(root *sitter.Node, text func(*sitter.Node) string) []Fn {
	var out []Fn
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() != "function_statement" {
			continue
		}
		name := ""
		var params *sitter.Node
		for j := 0; j < int(n.NamedChildCount()); j++ {
			c := n.NamedChild(j)
			switch c.Type() {
			case "function_name":
				if c.NamedChildCount() == 1 && c.NamedChild(0).Type() == "identifier" {
					name = text(c.NamedChild(0))
				}
			case "identifier":
				if name == "" {
					name = text(c)
				}
			case "parameter_list":
				params = c
			}
		}
		if name == "" || strings.HasPrefix(name, "_") {
			continue
		}
		fn := Fn{Name: name, Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1, Params: []Param{}}
		if params != nil {
			for j := 0; j < int(params.NamedChildCount()); j++ {
				if c := params.NamedChild(j); c.Type() == "identifier" {
					fn.Params = append(fn.Params, Param{Name: text(c), Type: "any"})
				}
			}
		}
		if n.HasError() {
			fn.Blocked = "sits inside a parse error: the parser recovered around it, so its signature is a guess"
		}
		out = append(out, fn)
	}
	return out
}

// scalaExports reads methods of `object` definitions and Scala 3 top-level `def`s. Class instance methods
// need an instance and stay out until a recorder can carry one; params/types are extracted for analysis.
func scalaExports(root *sitter.Node, text func(*sitter.Node) string) []Fn {
	var out []Fn
	addDef := func(n *sitter.Node, owner string, method bool) {
		name := ""
		for i := 0; i < int(n.NamedChildCount()); i++ {
			if c := n.NamedChild(i); c.Type() == "identifier" {
				name = text(c)
				break
			}
		}
		if name == "" || strings.HasPrefix(name, "_") {
			return
		}
		fn := Fn{Name: name, Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1, Method: method, Receiver: owner, Params: []Param{}}
		var params *sitter.Node
		for i := 0; i < int(n.NamedChildCount()); i++ {
			c := n.NamedChild(i)
			if c.Type() == "parameters" {
				params = c
				continue
			}
			if params != nil && fn.Returns == "" && c.Type() != "identifier" && c.Type() != "parameters" &&
				(strings.Contains(c.Type(), "type") || c.Type() == "generic_type") {
				fn.Returns = text(c)
			}
		}
		if params != nil {
			for i := 0; i < int(params.NamedChildCount()); i++ {
				p := params.NamedChild(i)
				if p.Type() != "parameter" {
					continue
				}
				pname, ptype := "", "any"
				for j := 0; j < int(p.NamedChildCount()); j++ {
					c := p.NamedChild(j)
					if c.Type() == "identifier" && pname == "" {
						pname = text(c)
					} else if j > 0 && (strings.Contains(c.Type(), "type") || c.Type() == "generic_type") {
						ptype = text(c)
					}
				}
				if pname != "" {
					fn.Params = append(fn.Params, Param{Name: pname, Type: ptype})
				}
			}
		}
		if n.HasError() {
			fn.Blocked = "sits inside a parse error: the parser recovered around it, so its signature is a guess"
		}
		out = append(out, fn)
	}
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		switch n.Type() {
		case "function_definition":
			addDef(n, "", false)
		case "object_definition":
			owner := ""
			for j := 0; j < int(n.NamedChildCount()); j++ {
				if c := n.NamedChild(j); c.Type() == "identifier" {
					owner = text(c)
					break
				}
			}
			if owner == "" {
				continue
			}
			for j := 0; j < int(n.NamedChildCount()); j++ {
				body := n.NamedChild(j)
				if body.Type() != "template_body" {
					continue
				}
				for k := 0; k < int(body.NamedChildCount()); k++ {
					if m := body.NamedChild(k); m.Type() == "function_definition" {
						addDef(m, owner, true)
					}
				}
			}
		}
	}
	return out
}

// bashExports reads top-level shell function definitions and infers positional parameters from `$1`,
// `${2}` and similar expansions in the body. Shell has no declared types or return annotations.
func bashExports(root *sitter.Node, src []byte, text func(*sitter.Node) string) []Fn {
	var out []Fn
	var walkParams func(n *sitter.Node, seen map[int]bool)
	walkParams = func(n *sitter.Node, seen map[int]bool) {
		if n == nil {
			return
		}
		if n.Type() == "variable_name" {
			name := text(n)
			if len(name) == 1 && name[0] >= '1' && name[0] <= '9' {
				seen[int(name[0]-'0')] = true
			}
		}
		for i := 0; i < int(n.NamedChildCount()); i++ {
			walkParams(n.NamedChild(i), seen)
		}
	}
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() != "function_definition" {
			continue
		}
		name := ""
		for j := 0; j < int(n.NamedChildCount()); j++ {
			if c := n.NamedChild(j); c.Type() == "word" {
				name = text(c)
				break
			}
		}
		if name == "" || strings.HasPrefix(name, "_") {
			continue
		}
		fn := Fn{Name: name, Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1, Params: []Param{}}
		seen := map[int]bool{}
		walkParams(n, seen)
		max := 0
		for idx := range seen {
			if idx > max {
				max = idx
			}
		}
		for idx := 1; idx <= max; idx++ {
			fn.Params = append(fn.Params, Param{Name: "arg" + fmt.Sprint(idx), Type: "any"})
		}
		if n.HasError() {
			fn.Blocked = "sits inside a parse error: the parser recovered around it, so its signature is a guess"
		}
		out = append(out, fn)
	}
	_ = src
	return out
}

// elixirExports reads `defmodule M do ... def name(args), do: ... end` public functions. Private `defp`
// and macros are left out; Elixir has no static types, so parameter types are any.
func elixirExports(root *sitter.Node, text func(*sitter.Node) string) []Fn {
	var out []Fn
	for i := 0; i < int(root.NamedChildCount()); i++ {
		call := root.NamedChild(i)
		if call.Type() != "call" {
			continue
		}
		head := ""
		for j := 0; j < int(call.NamedChildCount()); j++ {
			if c := call.NamedChild(j); c.Type() == "identifier" {
				head = text(c)
				break
			}
		}
		if head != "defmodule" {
			continue
		}
		mod := ""
		var body *sitter.Node
		for j := 0; j < int(call.NamedChildCount()); j++ {
			switch c := call.NamedChild(j); c.Type() {
			case "arguments":
				for k := 0; k < int(c.NamedChildCount()); k++ {
					if a := c.NamedChild(k); a.Type() == "alias" && mod == "" {
						mod = text(a)
					}
				}
			case "do_block":
				body = c
			}
		}
		if mod == "" || body == nil {
			continue
		}
		for j := 0; j < int(body.NamedChildCount()); j++ {
			d := body.NamedChild(j)
			if d.Type() != "call" {
				continue
			}
			kind := ""
			for k := 0; k < int(d.NamedChildCount()); k++ {
				if c := d.NamedChild(k); c.Type() == "identifier" {
					kind = text(c)
					break
				}
			}
			if kind != "def" {
				continue
			}
			fn := Fn{Name: "", Line: int(d.StartPoint().Row) + 1, EndLine: int(d.EndPoint().Row) + 1, Method: true, Receiver: mod, Params: []Param{}}
			var arguments *sitter.Node
			for k := 0; k < int(d.NamedChildCount()); k++ {
				if c := d.NamedChild(k); c.Type() == "arguments" {
					arguments = c
					break
				}
			}
			if arguments == nil {
				continue
			}
			var headCall *sitter.Node
			for k := 0; k < int(arguments.NamedChildCount()); k++ {
				if c := arguments.NamedChild(k); c.Type() == "call" {
					headCall = c
					break
				}
			}
			if headCall == nil {
				continue
			}
			for k := 0; k < int(headCall.NamedChildCount()); k++ {
				c := headCall.NamedChild(k)
				switch c.Type() {
				case "identifier":
					if fn.Name == "" {
						fn.Name = text(c)
					}
				case "arguments":
					for m := 0; m < int(c.NamedChildCount()); m++ {
						if p := c.NamedChild(m); p.Type() == "identifier" {
							fn.Params = append(fn.Params, Param{Name: text(p), Type: "any"})
						}
					}
				}
			}
			if fn.Name == "" || strings.HasPrefix(fn.Name, "_") {
				continue
			}
			if d.HasError() {
				fn.Blocked = "sits inside a parse error: the parser recovered around it, so its signature is a guess"
			}
			out = append(out, fn)
		}
	}
	return out
}

// countTSLoops counts the loop forms scan.rs reports for TS/JS. It walks the
// parse tree that ParseSource already built, so analyze's density term costs no
// second parse.
func countTSLoops(node *sitter.Node) int {
	if node == nil {
		return 0
	}
	count := 0
	switch node.Type() {
	case "for_statement", "for_in_statement", "while_statement", "do_statement":
		count++
	}
	for i := 0; i < int(node.NamedChildCount()); i++ {
		count += countTSLoops(node.NamedChild(i))
	}
	return count
}
