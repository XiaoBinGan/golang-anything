//go:build cgo

package ts

import (
	"context"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/javascript"
	"github.com/smacker/go-tree-sitter/typescript/tsx"
	"github.com/smacker/go-tree-sitter/typescript/typescript"
)

var browserGlobals = map[string]bool{
	"window": true, "document": true, "navigator": true, "localStorage": true,
	"sessionStorage": true, "location": true, "HTMLElement": true,
}

var nodeGlobals = map[string]bool{"process": true, "Buffer": true, "__dirname": true, "__filename": true}

var stringOffsetMethods = map[string]bool{
	"slice": true, "substring": true, "substr": true, "charAt": true, "charCodeAt": true,
	"codePointAt": true, "indexOf": true, "lastIndexOf": true, "padStart": true, "padEnd": true,
}

var localTimeMethods = map[string]bool{
	"getHours": true, "getMinutes": true, "getSeconds": true, "getMilliseconds": true,
	"getDay": true, "getDate": true, "getMonth": true, "getFullYear": true, "getYear": true,
	"getTimezoneOffset": true, "setHours": true, "setMinutes": true, "setSeconds": true,
	"setMilliseconds": true, "setDate": true, "setMonth": true, "setFullYear": true,
	"toDateString": true, "toTimeString": true,
}

var mathTranscendental = map[string]bool{
	"sin": true, "cos": true, "tan": true, "asin": true, "acos": true, "atan": true,
	"atan2": true, "sinh": true, "cosh": true, "tanh": true, "asinh": true, "acosh": true,
	"atanh": true, "exp": true, "expm1": true, "log": true, "log2": true, "log10": true,
	"log1p": true, "pow": true, "cbrt": true, "hypot": true,
}

var processMembers = map[string]bool{
	"env": true, "pid": true, "ppid": true, "argv": true, "argv0": true, "execArgv": true,
	"execPath": true, "getuid": true, "geteuid": true, "getgid": true, "getegid": true,
	"getgroups": true, "platform": true, "arch": true, "version": true, "versions": true,
	"memoryUsage": true, "cpuUsage": true, "resourceUsage": true,
}

var osSharedStateMethods = map[string]bool{
	"homedir": true, "hostname": true, "tmpdir": true, "userInfo": true, "cpus": true,
	"availableParallelism": true, "freemem": true, "totalmem": true, "loadavg": true,
	"uptime": true, "platform": true, "type": true, "release": true, "version": true,
	"arch": true, "machine": true, "networkInterfaces": true,
}

// scanSource parses once with tree-sitter and collects the facts scan.rs collects from the AST.
func scanSource(path, source string) FileFacts {
	grammar := scanGrammar(path)
	p := sitter.NewParser()
	p.SetLanguage(grammar)
	src := []byte(source)
	tree, err := p.ParseCtx(context.Background(), nil, src)
	if err != nil {
		return FileFacts{ParseErrors: 1}
	}
	defer tree.Close()
	root := tree.RootNode()
	s := &factScanner{src: src, facts: FileFacts{LOC: tsLoc(source)}}
	if root.HasError() {
		s.facts.ParseErrors = 1
	}
	s.moduleState = map[string]bool{}
	s.collectModuleState(root)
	s.walk(root)
	platformSeen := map[Platform]bool{}
	for _, p := range s.facts.Platforms {
		platformSeen[p] = true
	}
	for _, imp := range s.facts.Imports {
		if imp.TypeOnly {
			continue
		}
		if p, ok := PlatformOf(imp.Specifier); ok && !platformSeen[p] {
			platformSeen[p] = true
			s.facts.Platforms = append(s.facts.Platforms, p)
		}
	}
	s.facts.Platforms = sortPlatforms(s.facts.Platforms)
	s.facts.Decoded = decodedParamsAST(root, src)
	return s.facts
}

func scanGrammar(path string) *sitter.Language {
	switch {
	case strings.HasSuffix(path, ".tsx"), strings.HasSuffix(path, ".jsx"):
		return tsx.GetLanguage()
	case strings.HasSuffix(path, ".js"), strings.HasSuffix(path, ".mjs"), strings.HasSuffix(path, ".cjs"):
		return javascript.GetLanguage()
	default:
		return typescript.GetLanguage()
	}
}

type factScanner struct {
	src          []byte
	facts        FileFacts
	moduleState  map[string]bool
	processParam bool
	osParam      bool
}

func (s *factScanner) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Content(s.src)
}

func (s *factScanner) line(n *sitter.Node) uint32 {
	return uint32(n.StartPoint().Row) + 1
}

func (s *factScanner) addRisk(kind string, n *sitter.Node) {
	if s.facts.Risks == nil {
		s.facts.Risks = map[string][]uint32{}
	}
	s.facts.Risks[kind] = append(s.facts.Risks[kind], s.line(n))
}

func (s *factScanner) addPlatform(p Platform) {
	s.facts.Platforms = appendPlatform(s.facts.Platforms, p)
}

func (s *factScanner) addImport(n *sitter.Node, specifier string, typeOnly, dynamic bool) {
	s.facts.Imports = append(s.facts.Imports, Import{
		Specifier: specifier, TypeOnly: typeOnly, Dynamic: dynamic, Line: int(s.line(n)),
	})
}

func (s *factScanner) walkChildren(n *sitter.Node) {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		s.walk(n.NamedChild(i))
	}
}

func (s *factScanner) walk(n *sitter.Node) {
	if n == nil {
		return
	}
	switch n.Type() {
	case "import_statement":
		if source := n.ChildByFieldName("source"); source != nil {
			if spec, ok := jsStringValue(source, s.src); ok {
				s.addImport(n, spec, declarationTypeOnly(n, s.src), false)
			}
		}
	case "export_statement":
		if source := n.ChildByFieldName("source"); source != nil {
			if spec, ok := jsStringValue(source, s.src); ok {
				s.addImport(n, spec, declarationTypeOnly(n, s.src), false)
			}
		}
	case "call_expression":
		s.callExpression(n)
	case "new_expression":
		s.newExpression(n)
	case "member_expression":
		s.memberExpression(n)
	case "regex":
		s.regexLiteral(n)
	case "throw_statement", "try_statement":
		s.addRisk(riskExceptions, n)
	case "await_expression":
		s.addRisk(riskAsync, n)
	case "function_declaration", "generator_function_declaration", "function_expression", "generator_function", "arrow_function", "method_definition":
		outerProcess, outerOS := s.processParam, s.osParam
		if n.Type() == "generator_function_declaration" || n.Type() == "generator_function" || hasDirectToken(n, s.src, "*") {
			s.addRisk(riskGenerators, n)
		}
		if hasDirectToken(n, s.src, "async") {
			s.addRisk(riskAsync, n)
		}
		params := functionParams(n)
		s.processParam = s.processParam || bindsName(params, s.src, "process")
		s.osParam = s.osParam || bindsName(params, s.src, "os")
		s.walkChildren(n)
		s.processParam, s.osParam = outerProcess, outerOS
		return
	case "yield_expression":
		s.addRisk(riskGenerators, n)
	case "class_declaration", "class", "abstract_class_declaration":
		for i := 0; i < int(n.NamedChildCount()); i++ {
			if child := n.NamedChild(i); child.Type() == "class_heritage" && hasNamedDescendant(child, "extends_clause") {
				s.addRisk(riskClassInheritance, n)
				break
			}
		}
	case "for_in_statement":
		s.facts.Loops++
		if op := n.ChildByFieldName("operator"); op != nil && s.text(op) == "in" {
			s.addRisk(riskOrderedCollections, n)
		}
	case "for_statement", "while_statement", "do_statement":
		s.facts.Loops++
	case "binary_expression":
		op := s.text(n.ChildByFieldName("operator"))
		if isBitwiseBinary(op) {
			s.addRisk(riskNumberSemantics, n)
		} else if op == "in" || op == "==" || op == "!=" {
			s.addRisk(riskDynamicTyping, n)
		}
	case "unary_expression":
		if s.text(n.ChildByFieldName("operator")) == "~" {
			s.addRisk(riskNumberSemantics, n)
		}
	case "update_expression":
		if arg := n.ChildByFieldName("argument"); arg != nil && arg.Type() == "identifier" && s.moduleState[s.text(arg)] {
			s.addRisk(riskSharedState, n)
		}
	case "assignment_expression", "augmented_assignment_expression":
		if left := n.ChildByFieldName("left"); left != nil && left.Type() == "identifier" && s.moduleState[s.text(left)] {
			s.addRisk(riskSharedState, n)
		}
		if isBitwiseAssignment(s.text(n.ChildByFieldName("operator"))) {
			s.addRisk(riskNumberSemantics, n)
		}
	case "predefined_type":
		if s.text(n) == "any" {
			s.addRisk(riskDynamicTyping, n)
		}
	case "function_type", "method_signature":
		s.addRisk(riskCallbacks, n)
	case "identifier", "shorthand_property_identifier":
		if !isBindingPosition(n) {
			name := s.text(n)
			if browserGlobals[name] {
				s.addPlatform(PlatformBrowser)
			} else if nodeGlobals[name] && !(name == "process" && s.processParam) {
				s.addPlatform(PlatformNode)
			} else if name == "Symbol" {
				s.addRisk(riskReflection, n)
			}
		}
	}
	s.walkChildren(n)
}

func (s *factScanner) callExpression(n *sitter.Node) {
	callee := n.ChildByFieldName("function")
	if callee == nil {
		return
	}
	args := argumentsOf(n.ChildByFieldName("arguments"))
	first := firstArg(args)
	if callee.Type() == "import" {
		if spec, ok := jsStringValue(first, s.src); ok {
			s.addImport(n, spec, false, true)
		} else {
			s.addRisk(riskDynamicCode, n)
		}
		return
	}
	switch callee.Type() {
	case "member_expression":
		object := callee.ChildByFieldName("object")
		property := callee.ChildByFieldName("property")
		prop := s.text(property)
		receiver := ""
		if object != nil && object.Type() == "identifier" {
			id := s.text(object)
			if (id != "process" || !s.processParam) && (id != "os" || !s.osParam) {
				receiver = id
			}
		}
		switch {
		case receiver == "JSON":
			s.addRisk(riskJson, n)
		case receiver == "Object" && (prop == "keys" || prop == "values" || prop == "entries" || prop == "fromEntries"):
			s.addRisk(riskOrderedCollections, n)
		case receiver == "Object" && (prop == "defineProperty" || prop == "getPrototypeOf" || prop == "setPrototypeOf" || prop == "freeze"),
			receiver == "Reflect":
			s.addRisk(riskReflection, n)
		case receiver == "Promise":
			s.addRisk(riskAsync, n)
		case receiver == "Math" && prop == "random",
			(receiver == "Date" || receiver == "performance") && prop == "now",
			receiver == "process" && (prop == "hrtime" || prop == "uptime"),
			receiver == "crypto" && (prop == "randomUUID" || prop == "getRandomValues" || prop == "randomInt" || prop == "randomBytes" || prop == "randomFillSync" || prop == "randomFill"):
			s.addRisk(riskClockAndRandom, n)
		case receiver == "" && prop == "bigint" && !s.processParam && isProcessHrtime(object, s.src):
			s.addRisk(riskClockAndRandom, n)
		case receiver == "process" && prop == "cwd",
			receiver == "path" && prop == "resolve",
			receiver == "os" && osSharedStateMethods[prop]:
			s.addRisk(riskSharedState, n)
		case receiver == "" && prop == "resolve" && isPathPlatform(object, s.src):
			s.addRisk(riskSharedState, n)
		case receiver == "Math" && prop == "round",
			receiver == "Number" && (prop == "parseInt" || prop == "parseFloat"),
			prop == "toFixed":
			s.addRisk(riskNumberSemantics, n)
		case receiver == "Intl",
			prop == "localeCompare" || prop == "toLocaleLowerCase" || prop == "toLocaleUpperCase" || prop == "toLocaleString" || prop == "toLocaleDateString" || prop == "toLocaleTimeString":
			s.addRisk(riskIntl, n)
		case prop == "normalize" && (len(args) == 0 || startsWithNF(stringArg(first, s.src))):
			s.addRisk(riskIntl, n)
		case receiver == "Date" && prop == "parse":
			s.addRisk(riskDateParsing, n)
		case receiver == "Math" && mathTranscendental[prop]:
			s.addRisk(riskNumberSemantics, n)
		case prop == "toString" && isNumberLiteral(first, s.src):
			s.addRisk(riskNumberSemantics, n)
		case prop == "toPrecision" || prop == "toExponential":
			s.addRisk(riskNumberSemantics, n)
		case (prop == "sort" || prop == "toSorted") && len(args) == 0:
			s.addRisk(riskOrderedCollections, n)
		case prop == "split" && stringArg(first, s.src) == "" && first != nil && first.Type() == "string":
			s.addRisk(riskStringOffsets, n)
		case localTimeMethods[prop]:
			s.addRisk(riskDateParsing, n)
		case prop == "matchAll" || prop == "exec":
			s.addRisk(riskStringOffsets, n)
		case stringOffsetMethods[prop]:
			s.addRisk(riskStringOffsets, n)
		}
	case "identifier":
		name := s.text(callee)
		switch name {
		case "eval":
			s.addRisk(riskDynamicCode, n)
		case "Date":
			s.addRisk(riskClockAndRandom, n)
		case "parseInt", "parseFloat":
			s.addRisk(riskNumberSemantics, n)
		case "atob", "btoa":
			s.addRisk(riskWebApis, n)
		case "require":
			if spec, ok := jsStringValue(first, s.src); ok {
				s.addImport(n, spec, false, true)
			} else {
				s.addRisk(riskDynamicCode, n)
			}
		case "RegExp":
			s.regexpConstructor(args, n)
		}
	}
}

func (s *factScanner) newExpression(n *sitter.Node) {
	ctor := n.ChildByFieldName("constructor")
	args := argumentsOf(n.ChildByFieldName("arguments"))
	if ctor == nil {
		return
	}
	if ctor.Type() == "identifier" {
		switch s.text(ctor) {
		case "RegExp":
			s.regexpConstructor(args, n)
		case "Map", "Set":
			s.addRisk(riskOrderedCollections, n)
		case "Date":
			switch {
			case len(args) == 0:
				s.addRisk(riskClockAndRandom, n)
			case len(args) >= 2:
				s.addRisk(riskDateParsing, n)
			case len(args) == 1 && !isNumberLiteral(args[0], s.src):
				s.addRisk(riskDateParsing, n)
			}
		case "URL", "URLSearchParams", "TextEncoder", "TextDecoder":
			s.addRisk(riskWebApis, n)
		case "Function":
			s.addRisk(riskDynamicCode, n)
		case "Proxy", "WeakRef", "FinalizationRegistry":
			s.addRisk(riskReflection, n)
		case "Promise":
			s.addRisk(riskAsync, n)
		}
	} else if ctor.Type() == "member_expression" && isIntlMember(ctor, s.src) {
		s.addRisk(riskIntl, n)
	}
}

func (s *factScanner) memberExpression(n *sitter.Node) {
	object := n.ChildByFieldName("object")
	prop := s.text(n.ChildByFieldName("property"))
	if object != nil && object.Type() == "identifier" && s.text(object) == "process" && !s.processParam && processMembers[prop] {
		s.addRisk(riskSharedState, n)
	}
	if prop == "indices" || prop == "lastIndex" {
		s.addRisk(riskStringOffsets, n)
	}
}

func (s *factScanner) regexpConstructor(args []*sitter.Node, n *sitter.Node) {
	pattern, ok := jsStringValue(firstArg(args), s.src)
	if !ok {
		s.addRisk(riskDynamicRegex, n)
		return
	}
	flags := ""
	if len(args) > 1 {
		flags, _ = jsStringValue(args[1], s.src)
	}
	s.checkRegex(pattern, flags, n)
}

func (s *factScanner) regexLiteral(n *sitter.Node) {
	pattern := s.text(n.ChildByFieldName("pattern"))
	flags := s.text(n.ChildByFieldName("flags"))
	s.checkRegex(pattern, flags, n)
}

func (s *factScanner) checkRegex(pattern, flags string, n *sitter.Node) {
	if regexNeedsFancy(pattern, flags) || regexFoldsDifferently(pattern, flags) || regexClassesDiffer(pattern) {
		s.addRisk(riskRegexSyntax, n)
	}
	if strings.Contains(flags, "d") {
		s.addRisk(riskStringOffsets, n)
	}
}

func (s *factScanner) collectModuleState(root *sitter.Node) {
	for i := 0; i < int(root.NamedChildCount()); i++ {
		stmt := root.NamedChild(i)
		switch stmt.Type() {
		case "lexical_declaration", "variable_declaration":
			s.collectVarDeclaration(stmt)
		case "export_statement":
			if decl := stmt.ChildByFieldName("declaration"); decl != nil {
				s.collectVarDeclaration(decl)
			}
		}
	}
}

func (s *factScanner) collectVarDeclaration(decl *sitter.Node) {
	if decl.Type() != "lexical_declaration" && decl.Type() != "variable_declaration" {
		return
	}
	kind := ""
	for i := 0; i < int(decl.ChildCount()); i++ {
		switch decl.Child(i).Type() {
		case "let", "var", "const":
			kind = decl.Child(i).Type()
		}
	}
	if kind != "let" && kind != "var" {
		return
	}
	for i := 0; i < int(decl.NamedChildCount()); i++ {
		declarator := decl.NamedChild(i)
		if declarator.Type() != "variable_declarator" {
			continue
		}
		names := map[string]bool{}
		collectPatternNames(declarator.ChildByFieldName("name"), s.src, names)
		for name := range names {
			s.moduleState[name] = true
		}
	}
}

func argumentsOf(args *sitter.Node) []*sitter.Node {
	if args == nil {
		return nil
	}
	var out []*sitter.Node
	for i := 0; i < int(args.NamedChildCount()); i++ {
		child := args.NamedChild(i)
		if child.Type() == "comment" {
			continue
		}
		out = append(out, child)
	}
	return out
}

func firstArg(args []*sitter.Node) *sitter.Node {
	if len(args) == 0 {
		return nil
	}
	return args[0]
}

func hasDirectToken(n *sitter.Node, src []byte, token string) bool {
	for i := 0; i < int(n.ChildCount()); i++ {
		if n.Child(i).Content(src) == token {
			return true
		}
	}
	return false
}

func hasNamedDescendant(n *sitter.Node, typ string) bool {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		if child.Type() == typ || hasNamedDescendant(child, typ) {
			return true
		}
	}
	return false
}

// declarationTypeOnly reports `import type` / `export type` at declaration level. Inline
// `import { type X }` and `export { type X }` do not make the whole declaration type-only.
func declarationTypeOnly(n *sitter.Node, src []byte) bool {
	for i := 0; i < int(n.ChildCount()); i++ {
		child := n.Child(i)
		if !child.IsNamed() {
			if child.Type() == "type" && i > 0 {
				return true
			}
			continue
		}
		// The old typescript grammar parses `export type * from` with an ERROR around `type`.
		if child.Type() == "ERROR" {
			for j := 0; j < int(child.ChildCount()); j++ {
				if child.Child(j).Type() == "type" {
					return true
				}
			}
		}
	}
	text := strings.TrimSpace(n.Content(src))
	for _, prefix := range []string{"import type", "export type"} {
		if strings.HasPrefix(text, prefix) {
			rest := strings.TrimSpace(text[len(prefix):])
			switch {
			case rest == "":
			case strings.HasPrefix(rest, "*"), strings.HasPrefix(rest, "{"):
				return true
			}
		}
	}
	return false
}

func (s *factScanner) exprNames(n *sitter.Node) []string {
	var out []string
	if n == nil {
		return out
	}
	var walk func(*sitter.Node)
	walk = func(node *sitter.Node) {
		switch node.Type() {
		case "function_declaration", "generator_function_declaration", "function_expression", "generator_function", "arrow_function", "method_definition":
			return
		case "identifier", "shorthand_property_identifier":
			out = append(out, s.text(node))
			return
		case "property_identifier", "private_property_identifier", "comment":
			return
		}
		for i := 0; i < int(node.NamedChildCount()); i++ {
			walk(node.NamedChild(i))
		}
	}
	walk(n)
	return out
}

func isBindingPosition(n *sitter.Node) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	field := childFieldName(p, n)
	switch p.Type() {
	case "import_statement", "import_clause", "named_imports", "import_specifier", "namespace_import":
		return true
	case "variable_declarator":
		return field == "name"
	case "required_parameter", "optional_parameter":
		return field == "pattern"
	case "rest_pattern":
		return true
	case "assignment_pattern":
		return field == "left"
	case "object_pattern", "array_pattern", "pair_pattern", "object_assignment_pattern":
		return true
	case "catch_clause":
		return field == "parameter"
	case "formal_parameters":
		return true
	case "for_in_statement":
		return field == "left"
	case "arrow_function":
		return field == "parameter"
	case "function_declaration", "generator_function_declaration", "function_expression", "generator_function":
		return field == "name"
	}
	return false
}

func childFieldName(parent, child *sitter.Node) string {
	for i := 0; i < int(parent.ChildCount()); i++ {
		c := parent.Child(i)
		if c.StartByte() == child.StartByte() && c.EndByte() == child.EndByte() && c.Type() == child.Type() {
			return parent.FieldNameForChild(i)
		}
	}
	return ""
}

func collectPatternNames(n *sitter.Node, src []byte, out map[string]bool) {
	if n == nil {
		return
	}
	switch n.Type() {
	case "identifier", "shorthand_property_identifier_pattern":
		out[n.Content(src)] = true
		return
	case "type_annotation", "type_parameters", "type_identifier", "comment", "property_identifier":
		return
	case "required_parameter", "optional_parameter":
		collectPatternNames(n.ChildByFieldName("pattern"), src, out)
		return
	case "assignment_pattern":
		collectPatternNames(n.ChildByFieldName("left"), src, out)
		return
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		collectPatternNames(n.NamedChild(i), src, out)
	}
}

func bindsName(params *sitter.Node, src []byte, name string) bool {
	if params == nil {
		return false
	}
	names := map[string]bool{}
	if params.Type() != "formal_parameters" {
		collectPatternNames(params, src, names)
		return names[name]
	}
	for i := 0; i < int(params.NamedChildCount()); i++ {
		param := params.NamedChild(i)
		switch param.Type() {
		case "comment":
			continue
		case "required_parameter", "optional_parameter":
			collectPatternNames(param.ChildByFieldName("pattern"), src, names)
		default:
			collectPatternNames(param, src, names)
		}
	}
	return names[name]
}

func functionParams(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	if params := n.ChildByFieldName("parameters"); params != nil {
		return params
	}
	return n.ChildByFieldName("parameter")
}

func stringArg(n *sitter.Node, src []byte) string {
	value, _ := jsStringValue(n, src)
	return value
}

func startsWithNF(s string) bool { return strings.HasPrefix(s, "NF") }

func isNumberLiteral(n *sitter.Node, src []byte) bool {
	if n == nil {
		return false
	}
	if n.Type() == "number" {
		return true
	}
	if n.Type() == "unary_expression" {
		op := n.ChildByFieldName("operator")
		arg := n.ChildByFieldName("argument")
		return op != nil && op.Content(src) == "-" && arg != nil && arg.Type() == "number"
	}
	return false
}

func isProcessHrtime(n *sitter.Node, src []byte) bool {
	if n == nil || n.Type() != "member_expression" {
		return false
	}
	obj := n.ChildByFieldName("object")
	return obj != nil && obj.Type() == "identifier" && obj.Content(src) == "process" && n.ChildByFieldName("property") != nil && n.ChildByFieldName("property").Content(src) == "hrtime"
}

func isPathPlatform(n *sitter.Node, src []byte) bool {
	if n == nil || n.Type() != "member_expression" {
		return false
	}
	obj := n.ChildByFieldName("object")
	prop := n.ChildByFieldName("property")
	return obj != nil && obj.Type() == "identifier" && obj.Content(src) == "path" && prop != nil && (prop.Content(src) == "posix" || prop.Content(src) == "win32")
}

func isIntlMember(n *sitter.Node, src []byte) bool {
	if n == nil || n.Type() != "member_expression" {
		return false
	}
	obj := n.ChildByFieldName("object")
	return obj != nil && obj.Type() == "identifier" && obj.Content(src) == "Intl"
}

func isBitwiseBinary(op string) bool {
	switch op {
	case "&", "|", "^", "<<", ">>", ">>>":
		return true
	}
	return false
}

func isBitwiseAssignment(op string) bool {
	switch op {
	case "&=", "|=", "^=", "<<=", ">>=", ">>>=":
		return true
	}
	return false
}

// jsStringValue decodes a single- or double-quoted JS string literal. Template literals and
// non-string expressions are not string literals, matching scan.rs's string_arg.
func jsStringValue(n *sitter.Node, src []byte) (string, bool) {
	if n == nil || n.Type() != "string" {
		return "", false
	}
	raw := n.Content(src)
	if len(raw) < 2 {
		return "", false
	}
	inner := raw[1 : len(raw)-1]
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(inner) {
			break
		}
		switch inner[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case '0':
			b.WriteByte(0)
		case '\\', '\'', '"', '`':
			b.WriteByte(inner[i])
		case '\n':
			// line continuation
		case 'x':
			if i+2 < len(inner) {
				if v, ok := parseHex(inner[i+1 : i+3]); ok {
					b.WriteByte(byte(v))
					i += 2
					continue
				}
			}
			b.WriteByte('x')
		case 'u':
			if i+1 < len(inner) && inner[i+1] == '{' {
				end := strings.IndexByte(inner[i+2:], '}')
				if end >= 0 {
					if v, ok := parseHex(inner[i+2 : i+2+end]); ok {
						b.WriteRune(rune(v))
						i += 2 + end
						continue
					}
				}
			} else if i+4 < len(inner) {
				if v, ok := parseHex(inner[i+1 : i+5]); ok {
					b.WriteRune(rune(v))
					i += 4
					continue
				}
			}
			b.WriteByte('u')
		default:
			b.WriteByte(inner[i])
		}
	}
	return b.String(), true
}

func parseHex(s string) (uint32, bool) {
	if s == "" {
		return 0, false
	}
	var v uint32
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint32(c-'A') + 10
		default:
			return 0, false
		}
		v = v*16 + d
	}
	return v, true
}

// regexNeedsFancy ports regex_needs_fancy from risks.rs: sticky flag, lookaround and backrefs.
func regexNeedsFancy(pattern, flags string) bool {
	if strings.Contains(flags, "y") {
		return true
	}
	bytes := []byte(pattern)
	inClass := false
	for i := 0; i < len(bytes); i++ {
		switch bytes[i] {
		case '\\':
			if !inClass && i+1 < len(bytes) {
				rest := bytes[i+1:]
				if (rest[0] >= '1' && rest[0] <= '9') || strings.HasPrefix(string(rest), "k<") {
					return true
				}
			}
			i++
		case '[':
			if !inClass {
				inClass = true
			}
		case ']':
			if inClass {
				inClass = false
			}
		case '(':
			if !inClass {
				rest := string(bytes[i+1:])
				if strings.HasPrefix(rest, "?=") || strings.HasPrefix(rest, "?!") || strings.HasPrefix(rest, "?<=") || strings.HasPrefix(rest, "?<!") {
					return true
				}
			}
		}
	}
	return false
}

func regexFoldsDifferently(pattern, flags string) bool {
	if !strings.Contains(flags, "i") || strings.Contains(flags, "u") || strings.Contains(flags, "v") {
		return false
	}
	escaped := false
	for _, c := range pattern {
		letter := !escaped && (c == 's' || c == 'S' || c == 'k' || c == 'K')
		escaped = !escaped && c == '\\'
		if letter {
			return true
		}
	}
	return false
}

func regexClassesDiffer(pattern string) bool {
	runes := []rune(pattern)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\\' && i+1 < len(runes) {
			next := runes[i+1]
			if next == 'd' || next == 'D' || next == 'w' || next == 'W' || next == 's' || next == 'S' || next == 'b' || next == 'B' {
				return true
			}
			i++
		}
	}
	return false
}

// ---- decoded parameters ----

func decodedParamsAST(root *sitter.Node, src []byte) []Decoded {
	type callable struct {
		name string
		node *sitter.Node
	}
	local := map[string]*sitter.Node{}
	var exported []callable

	callablesOf := func(decl *sitter.Node) map[string]*sitter.Node {
		out := map[string]*sitter.Node{}
		for i := 0; i < int(decl.NamedChildCount()); i++ {
			d := decl.NamedChild(i)
			if d.Type() != "variable_declarator" {
				continue
			}
			nameNode := d.ChildByFieldName("name")
			value := d.ChildByFieldName("value")
			if nameNode == nil || nameNode.Type() != "identifier" || value == nil {
				continue
			}
			if value.Type() == "arrow_function" || value.Type() == "function_expression" {
				out[nameNode.Content(src)] = value
			}
		}
		return out
	}
	addLocalDeclaration := func(decl *sitter.Node) {
		switch decl.Type() {
		case "function_declaration", "generator_function_declaration":
			if name := decl.ChildByFieldName("name"); name != nil {
				local[name.Content(src)] = decl
			}
		case "lexical_declaration", "variable_declaration":
			for name, node := range callablesOf(decl) {
				local[name] = node
			}
		}
	}

	// First pass: local callables, and exports written as `export function` or `export const`.
	for i := 0; i < int(root.NamedChildCount()); i++ {
		stmt := root.NamedChild(i)
		switch stmt.Type() {
		case "function_declaration", "generator_function_declaration":
			addLocalDeclaration(stmt)
		case "lexical_declaration", "variable_declaration":
			addLocalDeclaration(stmt)
		case "export_statement":
			if hasDirectToken(stmt, src, "default") {
				continue
			}
			decl := stmt.ChildByFieldName("declaration")
			if decl == nil {
				continue
			}
			addLocalDeclaration(decl)
			switch decl.Type() {
			case "function_declaration", "generator_function_declaration":
				if name := decl.ChildByFieldName("name"); name != nil {
					exported = append(exported, callable{name: name.Content(src), node: decl})
				}
			case "lexical_declaration", "variable_declaration":
				var names []string
				for i := 0; i < int(decl.NamedChildCount()); i++ {
					d := decl.NamedChild(i)
					if d.Type() != "variable_declarator" {
						continue
					}
					nameNode := d.ChildByFieldName("name")
					value := d.ChildByFieldName("value")
					if nameNode == nil || nameNode.Type() != "identifier" || value == nil {
						continue
					}
					if value.Type() == "arrow_function" || value.Type() == "function_expression" {
						names = append(names, nameNode.Content(src))
					}
				}
				for _, name := range names {
					exported = append(exported, callable{name: name, node: local[name]})
				}
			}
		}
	}

	// Second pass: local callables named in `export { f as g }`.
	for i := 0; i < int(root.NamedChildCount()); i++ {
		stmt := root.NamedChild(i)
		if stmt.Type() != "export_statement" || declarationTypeOnly(stmt, src) || hasDirectToken(stmt, src, "default") {
			continue
		}
		for j := 0; j < int(stmt.NamedChildCount()); j++ {
			clause := stmt.NamedChild(j)
			if clause.Type() != "export_clause" {
				continue
			}
			for k := 0; k < int(clause.NamedChildCount()); k++ {
				spec := clause.NamedChild(k)
				if spec.Type() != "export_specifier" {
					continue
				}
				localName := spec.ChildByFieldName("name")
				exportedName := spec.ChildByFieldName("alias")
				if localName == nil {
					continue
				}
				if exportedName == nil {
					exportedName = localName
				}
				if node, ok := local[localName.Content(src)]; ok {
					exported = append(exported, callable{name: exportedName.Content(src), node: node})
				}
			}
		}
	}

	var found []Decoded
	for _, fn := range exported {
		if fn.node == nil {
			continue
		}
		params := simpleParams(fn.node, src)
		if len(params) == 0 {
			continue
		}
		finder := &decodeFinder{src: src, params: params, locals: map[string]string{}, seen: map[string]bool{}}
		finder.walk(fn.node)
		for _, hit := range finder.hits {
			found = append(found, Decoded{
				Function: fn.name,
				Param:    hit.param,
				Call:     oneLine(string(hit.node.Content(src))),
				Line:     uint32(hit.node.StartPoint().Row) + 1,
			})
		}
	}
	return found
}

func simpleParams(fn *sitter.Node, src []byte) map[string]bool {
	params := map[string]bool{}
	node := functionParams(fn)
	if node == nil {
		return params
	}
	if node.Type() == "identifier" {
		params[node.Content(src)] = true
		return params
	}
	if node.Type() != "formal_parameters" {
		return params
	}
	for i := 0; i < int(node.NamedChildCount()); i++ {
		p := node.NamedChild(i)
		switch p.Type() {
		case "required_parameter", "optional_parameter":
			// A default value makes the parameter an assignment pattern in oxc, not the
			// simple binding identifier scan.rs counts.
			if p.ChildByFieldName("value") != nil {
				continue
			}
			pattern := p.ChildByFieldName("pattern")
			if pattern != nil && pattern.Type() == "identifier" {
				params[pattern.Content(src)] = true
			}
		case "identifier":
			params[p.Content(src)] = true
		}
	}
	return params
}

type decodeHit struct {
	param string
	node  *sitter.Node
}

type decodeFinder struct {
	src    []byte
	params map[string]bool
	locals map[string]string
	hits   []decodeHit
	seen   map[string]bool
}

func (d *decodeFinder) walk(n *sitter.Node) {
	if n == nil {
		return
	}
	switch n.Type() {
	case "variable_declarator":
		nameNode := n.ChildByFieldName("name")
		value := n.ChildByFieldName("value")
		if nameNode != nil && nameNode.Type() == "identifier" && value != nil {
			for _, name := range d.exprNames(value) {
				if d.params[name] {
					d.locals[nameNode.Content(d.src)] = name
					break
				}
			}
		}
	case "call_expression":
		if d.isDecoderCall(n) {
			args := argumentsOf(n.ChildByFieldName("arguments"))
			if d.decodes(firstArg(args), n) {
				return
			}
		}
	case "new_expression":
		ctor := n.ChildByFieldName("constructor")
		if ctor != nil && ctor.Type() == "identifier" && ctor.Content(d.src) == "URLSearchParams" {
			args := argumentsOf(n.ChildByFieldName("arguments"))
			if d.decodes(firstArg(args), n) {
				return
			}
		}
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		d.walk(n.NamedChild(i))
	}
}

func (d *decodeFinder) isDecoderCall(n *sitter.Node) bool {
	callee := n.ChildByFieldName("function")
	if callee == nil {
		return false
	}
	switch callee.Type() {
	case "identifier":
		name := callee.Content(d.src)
		return name == "atob" || name == "decodeURIComponent"
	case "member_expression":
		object := callee.ChildByFieldName("object")
		property := callee.ChildByFieldName("property")
		if object == nil || object.Type() != "identifier" || property == nil {
			return false
		}
		switch object.Content(d.src) + "." + property.Content(d.src) {
		case "JSON.parse":
			return true
		case "Buffer.from":
			args := argumentsOf(n.ChildByFieldName("arguments"))
			if len(args) < 2 {
				return false
			}
			encoding := stringArg(args[1], d.src)
			return encoding == "base64" || encoding == "base64url" || encoding == "hex"
		}
	}
	return false
}

func (d *decodeFinder) exprNames(n *sitter.Node) []string {
	var out []string
	var walk func(*sitter.Node)
	walk = func(node *sitter.Node) {
		switch node.Type() {
		case "function_declaration", "generator_function_declaration", "function_expression", "generator_function", "arrow_function", "method_definition":
			return
		case "identifier", "shorthand_property_identifier":
			out = append(out, node.Content(d.src))
			return
		case "property_identifier", "private_property_identifier", "comment":
			return
		}
		for i := 0; i < int(node.NamedChildCount()); i++ {
			walk(node.NamedChild(i))
		}
	}
	walk(n)
	return out
}

func (d *decodeFinder) decodes(arg *sitter.Node, call *sitter.Node) bool {
	if arg == nil {
		return false
	}
	var reached []string
	for _, name := range d.exprNames(arg) {
		param := ""
		if d.params[name] {
			param = name
		} else if p, ok := d.locals[name]; ok {
			param = p
		}
		if param == "" {
			continue
		}
		found := false
		for _, have := range reached {
			if have == param {
				found = true
				break
			}
		}
		if !found {
			reached = append(reached, param)
		}
	}
	for _, param := range reached {
		if d.seen[param] {
			continue
		}
		d.seen[param] = true
		d.hits = append(d.hits, decodeHit{param: param, node: call})
	}
	return len(reached) > 0
}

func oneLine(s string) string {
	line := strings.Join(strings.Fields(s), " ")
	runes := []rune(line)
	if len(runes) > 80 {
		return string(runes[:77]) + "..."
	}
	return line
}
